package collect

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/ownnet"
	"github.com/mtsonline/serverinventory/internal/targets"
)

const (
	targetsAtOnce = 4
	targetLease   = 2 * time.Minute
	targetAgain   = 24 * time.Hour
	targetRetry   = 6 * time.Hour
	targetPause   = 10 * time.Second
)

// targets asks the places websites send their visitors to, or get their pages from.
func (c *Collector) targets(ctx context.Context, every time.Duration) {
	if every >= time.Second { // tests want it at once
		every = targetPause
	}
	c.each(ctx, every, func() (bool, error) {
		more, err := c.readTargets(ctx)
		if err != nil {
			return false, err
		}
		list, err := c.claimTargets(ctx)
		var wg sync.WaitGroup
		for _, t := range list {
			wg.Add(1)
			go func() { defer wg.Done(); c.askTarget(ctx, t) }()
		}
		wg.Wait()
		return more || len(list) > 0, err
	})
}

// readTargets brings the places up to date for websites whose target has changed.
func (c *Collector) readTargets(ctx context.Context) (bool, error) {
	rows, err := c.Pool.Query(ctx, `SELECT id, kind='redirect', name, aliases, target FROM sites WHERE target <> target_read ORDER BY id LIMIT 100`)
	if err != nil {
		return false, err
	}
	type site struct {
		ID                    int64
		Redirect              bool
		Name, Aliases, Target string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[site])
	if err != nil {
		return false, err
	}
	for _, s := range list {
		all := targets.Parse(s.Target)
		if s.Redirect { // from http to https of the same name: that is no other place
			own := strings.FieldsFunc(strings.ToLower(s.Name+","+s.Aliases), func(r rune) bool { return r == ',' || r == ' ' })
			all = slices.DeleteFunc(all, func(t targets.Target) bool { return t.Host != "" && slices.Contains(own, t.Host) })
		}
		hosts, ports, tls := []string{}, []int{}, []bool{}
		for _, t := range all {
			hosts, ports, tls = append(hosts, t.Host), append(ports, t.Port), append(tls, t.TLS)
		}
		if err := db.Tx(ctx, c.Pool, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE sites SET target_read=target WHERE id=$1 AND target=$2`, s.ID, s.Target)
			if err != nil || tag.RowsAffected() == 0 { // changed again, or gone
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM site_targets WHERE site_id=$1 AND (host, port) NOT IN (SELECT * FROM unnest($2::text[], $3::int[]))`, s.ID, hosts, ports); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO site_targets (site_id, position, host, port, tls) SELECT DISTINCT ON (host, port) $1::bigint, nr, host, port, tls FROM unnest($2::text[], $3::int[], $4::bool[]) WITH ORDINALITY n(host, port, tls, nr) ORDER BY host, port, nr
				ON CONFLICT (site_id, host, port) DO UPDATE SET position=excluded.position, tls=excluded.tls, next_at=CASE WHEN site_targets.tls=excluded.tls THEN site_targets.next_at ELSE now() END`, s.ID, hosts, ports, tls)
			return err
		}); err != nil {
			return false, err
		}
	}
	return len(list) > 0, nil
}

type place struct {
	targets.Target
	Site      int64
	Name      string
	Container bool
	On        int64 // the server of the website
	Lease     time.Time
}

func (c *Collector) claimTargets(ctx context.Context) ([]*place, error) {
	rows, err := c.Pool.Query(ctx, `UPDATE site_targets t SET lease_until=now() + $2::interval FROM sites s WHERE s.id=t.site_id AND (t.site_id, t.host, t.port) IN (
			SELECT x.site_id, x.host, x.port FROM site_targets x JOIN sites y ON y.id=x.site_id JOIN hosts h ON h.id=y.host_id
			WHERE x.next_at <= now() AND (x.lease_until IS NULL OR x.lease_until < now()) AND y.gone_at IS NULL AND h.deleted_at IS NULL ORDER BY x.next_at LIMIT $1 FOR UPDATE OF x SKIP LOCKED)
		RETURNING t.host, t.port, t.tls, t.site_id, s.name, s.container_id IS NOT NULL, s.host_id, t.lease_until`, targetsAtOnce, targetLease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*place, error) {
		var p place
		err := r.Scan(&p.Host, &p.Port, &p.TLS, &p.Site, &p.Name, &p.Container, &p.On, &p.Lease)
		return &p, err
	})
}

func (c *Collector) askTarget(ctx context.Context, p *place) {
	run, cancel := context.WithTimeout(ctx, targetLease-10*time.Second)
	defer cancel()
	state, ip, answer, err := c.answerOf(run, p)
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	const mine = ` WHERE site_id=$1 AND host=$2 AND port=$3 AND lease_until=$4`
	if ctx.Err() != nil { // the program ends: again after the start
		if _, err := c.Pool.Exec(save, `UPDATE site_targets SET lease_until=NULL`+mine, p.Site, p.Host, p.Port, p.Lease); err != nil {
			slog.Error("give back a target", "site", p.Site, "err", err)
		}
		return
	}
	next := targetAgain
	if err != nil {
		slog.Error("ask a target", "site", p.Site, "err", err)
		state = "error"
	}
	if state == "unreachable" || state == "error" || state == "no_name" {
		next = targetRetry
	}
	next = time.Duration(float64(next) * (0.9 + 0.2*rand.Float64())) // #nosec G404 -- spreads the load, no secret
	if answer == nil {
		_, err = c.Pool.Exec(save, `UPDATE site_targets SET state=$5, ip=$6, tried_at=now(), next_at=now() + $7::interval, lease_until=NULL`+mine, p.Site, p.Host, p.Port, p.Lease, state, ip, next)
	} else {
		_, err = c.Pool.Exec(save, `UPDATE site_targets SET state=$5, ip=$6, tried_at=now(), read_at=now(), next_at=now() + $7::interval, lease_until=NULL, status=$8, server=$9, product=$10, title=$11, location=$12`+mine,
			p.Site, p.Host, p.Port, p.Lease, state, ip, next, answer.Status, answer.Server, answer.Product, answer.Title, answer.Location)
	}
	if err != nil {
		slog.Error("record a target", "site", p.Site, "err", err)
		return
	}
	if answer == nil {
		return
	}
	// a server nobody knows yet: a person decides whether it belongs to the inventory
	name := p.Host
	if _, err := netip.ParseAddr(name); err == nil || !strings.Contains(name, ".") {
		name = ""
	}
	if _, err := c.Pool.Exec(save, `INSERT INTO found_hosts AS f (ip, ports, name) SELECT $1::inet, ARRAY[$2::int], $3 WHERE EXISTS (SELECT 1 FROM networks n WHERE $1::inet <<= n.cidr)
			AND NOT EXISTS (SELECT 1 FROM hosts h WHERE h.ip=$1::inet AND h.deleted_at IS NULL)
		ON CONFLICT (ip) DO UPDATE SET ports=(SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(f.ports || $2::int) x), name=CASE WHEN f.name='' THEN $3 ELSE f.name END, last_seen=now()`, ip, p.Port, name); err != nil {
		slog.Error("record a found host", "ip", ip, "err", err)
	}
}

// answerOf asks a target, if it may be asked. Without a list of the own
// network nothing is asked: the configuration of a server alone is no reason
// to connect to somewhere.
func (c *Collector) answerOf(ctx context.Context, p *place) (state string, ip *netip.Addr, a *targets.Answer, err error) {
	if p.Host == "" || p.Container && !strings.ContainsAny(p.Host, ".:") { // names between containers mean something only there
		return "local", nil, nil, nil
	}
	own, err := ownnet.Read(ctx, c.Pool)
	if err != nil {
		return "", nil, nil, err
	}
	// a server of the inventory tells its address and the way to it
	var known int64
	var address string
	err = c.Pool.QueryRow(ctx, `SELECT id, address, ip FROM hosts WHERE deleted_at IS NULL AND (host(ip)=$1 OR lower(address)=$1 OR lower(name::text)=$1) ORDER BY host(ip)=$1 DESC NULLS LAST, lower(address)=$1 DESC, id LIMIT 1`, p.Host).Scan(&known, &address, &ip)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, err
	}
	named := own.Name(p.Host) || known != 0 && own.Name(address)
	if literal, err := netip.ParseAddr(p.Host); err == nil {
		ip = &literal
	} else if ip == nil {
		if ip = c.resolve(ctx, p.Host, own, named); ip == nil {
			return map[bool]string{true: "no_name", false: "no_list"}[own.On()], nil, nil, nil
		}
	}
	switch {
	case !own.On():
		return "no_list", ip, nil, nil
	case !named && !own.IP(*ip), !targets.Reachable(*ip):
		return "outside", ip, nil, nil
	case !targets.Web(p.Port):
		return "no_web", ip, nil, nil
	}
	way := p.On
	if known != 0 {
		way = known
	}
	e, err := connect.Resolve(ctx, c.Pool, way)
	if err != nil {
		return "", ip, nil, err
	}
	if known != 0 && e.Method == "off" {
		return "off", ip, nil, nil
	}
	to := *e
	to.Port = p.Port
	connected := false
	a, err = targets.Ask(ctx, p.Target, p.Name, func(ctx context.Context) (net.Conn, error) {
		// always to the address that was looked at above, whatever the name means by now
		conn, _, release, err := c.reach(ctx, ip.String(), nil, &to)
		if err != nil {
			return nil, err
		}
		connected = true
		return &released{Conn: conn, release: release}, nil
	})
	if err != nil {
		return map[bool]string{true: "no_web", false: "unreachable"}[connected], ip, nil, nil
	}
	return "ok", ip, a, nil
}

// resolve looks up a name: an address of the own network before the others, IPv4 before IPv6.
func (c *Collector) resolve(ctx context.Context, name string, own ownnet.List, named bool) *netip.Addr {
	ctx, cancel := context.WithTimeout(ctx, scanDial)
	defer cancel()
	lookup := c.Names
	if lookup == nil {
		lookup = func(ctx context.Context, name string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", name+".") // the full name: no search domains of the collector
		}
	}
	all, err := lookup(ctx, name)
	if err != nil || len(all) == 0 {
		return nil
	}
	rank := func(ip netip.Addr) (n int) {
		if !named && !own.IP(ip) {
			n = 2
		}
		if !ip.Is4() {
			n++
		}
		return n
	}
	for i := range all {
		all[i] = all[i].Unmap().WithZone("")
	}
	best := slices.MinFunc(all, func(a, b netip.Addr) int { return rank(a) - rank(b) })
	return &best
}
