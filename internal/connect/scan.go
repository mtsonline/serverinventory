package connect

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/ownnet"
)

// Smallest prefixes that are searched: 65,536 addresses with IPv4, as many
// with IPv6. Larger networks would take days.
const (
	scanBits4 = 16
	scanBits6 = 112
)

// Scannable reports whether a network is small enough for a search.
func Scannable(n netip.Prefix) bool {
	if n.Addr().Is4() {
		return n.Bits() >= scanBits4
	}
	return n.Bits() >= scanBits6
}

// ScanSettings say how a network is searched.
type ScanSettings struct {
	Ports     []int `json:"ports"`       // a host is found when one of them is open
	Hours     int   `json:"every_hours"` // 0: only when somebody asks
	PerSecond int   `json:"per_second"`  // new connections
}

// Scan is the search for hosts in a network and how it stands.
type Scan struct {
	ScanSettings
	State     string     `json:"state"`
	Detail    string     `json:"detail"`
	Running   bool       `json:"running"`
	Waiting   bool       `json:"waiting"` // due, but not started yet
	Done      int        `json:"done"`    // addresses of the search that runs or was stopped
	Total     int        `json:"total"`
	Next      *time.Time `json:"next_at"`
	Finished  *time.Time `json:"finished_at"`
	Found     int        `json:"found"`     // hosts nobody has decided about yet
	Possible  bool       `json:"possible"`  // the network is small enough
	Own       string     `json:"own"`       // how much of it is in the own network: all, part, none
	Collector bool       `json:"collector"` // the collector runs
}

const scanCols = `s.ports, s.every_hours, s.per_second`

func scanSettings(ctx context.Context, q db.Querier, network int64) (*ScanSettings, error) {
	s := &ScanSettings{Ports: []int{22}, PerSecond: 50}
	err := q.QueryRow(ctx, `SELECT `+scanCols+` FROM network_scans s WHERE s.network_id=$1 FOR UPDATE`, network).Scan(&s.Ports, &s.Hours, &s.PerSecond)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return s, err
}

// Scan returns the search of a network.
func (s *Service) Scan(ctx context.Context, p *auth.Principal, network int64) (*Scan, error) {
	if err := inventory.May(ctx, s.Pool, p, "networks", network, PermScan); err != nil {
		return nil, err
	}
	out := &Scan{ScanSettings: ScanSettings{Ports: []int{22}, PerSecond: 50}, State: "new"}
	var cidr netip.Prefix
	err := s.Pool.QueryRow(ctx, `SELECT n.cidr, EXISTS (SELECT 1 FROM collector WHERE seen_at > now() - `+alive+`),
		(SELECT count(*) FROM found_hosts f WHERE f.ip <<= n.cidr AND NOT f.ignored AND `+unknown+`) FROM networks n WHERE n.id=$1`, network).Scan(&cidr, &out.Collector, &out.Found)
	if err != nil {
		return nil, err
	}
	out.Possible = Scannable(cidr)
	own, err := ownnet.Read(ctx, s.Pool)
	if err != nil {
		return nil, err
	}
	out.Own = own.Covers(cidr)
	err = s.Pool.QueryRow(ctx, `SELECT `+scanCols+`, s.state, s.detail, coalesce(s.lease_until > now(), false), s.next_at IS NOT NULL AND s.next_at <= now() AND (s.lease_until IS NULL OR s.lease_until <= now()),
		s.done, s.total, CASE WHEN s.next_at > now() THEN s.next_at END, s.finished_at FROM network_scans s WHERE s.network_id=$1`, network).
		Scan(&out.Ports, &out.Hours, &out.PerSecond, &out.State, &out.Detail, &out.Running, &out.Waiting, &out.Done, &out.Total, &out.Next, &out.Finished)
	if err == pgx.ErrNoRows {
		err = nil
	}
	return out, err
}

// scanTx runs fn for a network the person may search.
func (s *Service) scanTx(ctx context.Context, p *auth.Principal, network int64, fn func(tx pgx.Tx, before *ScanSettings) error) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := inventory.May(ctx, tx, p, "networks", network, PermScan); err != nil {
			return err
		}
		var cidr netip.Prefix
		if err := tx.QueryRow(ctx, `SELECT cidr FROM networks WHERE id=$1 FOR SHARE`, network).Scan(&cidr); err != nil {
			return err
		}
		if !Scannable(cidr) {
			return apperr.BadRequest("err.scan_size")
		}
		before, err := scanSettings(ctx, tx, network)
		if err != nil {
			return err
		}
		return fn(tx, before)
	})
}

// SaveScan changes how and how often a network is searched.
func (s *Service) SaveScan(ctx context.Context, p *auth.Principal, network int64, in ScanSettings) error {
	in.Ports = slices.Compact(slices.Sorted(slices.Values(in.Ports)))
	if len(in.Ports) == 0 || len(in.Ports) > 20 || in.Ports[0] < 1 || in.Ports[len(in.Ports)-1] > 65535 || in.Hours < 0 || in.Hours > 8760 || in.PerSecond < 1 || in.PerSecond > 1000 {
		return apperr.BadRequest("err.scan")
	}
	return s.scanTx(ctx, p, network, func(tx pgx.Tx, before *ScanSettings) error {
		// the next planned search counts from the last one; a search that runs or is due goes on
		_, err := tx.Exec(ctx, `INSERT INTO network_scans AS s (network_id, ports, every_hours, per_second, next_at) VALUES ($1,$2,$3,$4, CASE WHEN $3 > 0 THEN now() END)
			ON CONFLICT (network_id) DO UPDATE SET ports=$2, every_hours=$3, per_second=$4, next_at=CASE WHEN s.next_at <= now() THEN s.next_at WHEN $3 > 0 THEN greatest(now(), coalesce(s.finished_at, now()) + make_interval(hours => $3)) END`,
			network, in.Ports, in.Hours, in.PerSecond)
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scan.save", "network", network, before, in)
	})
}

// StartScan searches a network as soon as the collector has time, from the beginning.
func (s *Service) StartScan(ctx context.Context, p *auth.Principal, network int64) error {
	return s.scanTx(ctx, p, network, func(tx pgx.Tx, _ *ScanSettings) error {
		if _, err := tx.Exec(ctx, `INSERT INTO network_scans AS s (network_id, next_at) VALUES ($1, now())
			ON CONFLICT (network_id) DO UPDATE SET next_at=now(), done=0, total=0, started_at=NULL WHERE s.lease_until IS NULL OR s.lease_until <= now()`, network); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scan.start", "network", network, nil, nil)
	})
}

// StopScan ends a search that runs or is due. What it found stays.
func (s *Service) StopScan(ctx context.Context, p *auth.Principal, network int64) error {
	return s.scanTx(ctx, p, network, func(tx pgx.Tx, _ *ScanSettings) error {
		tag, err := tx.Exec(ctx, `UPDATE network_scans SET lease_until=NULL, state='stopped', detail='', finished_at=now(), next_at=CASE WHEN every_hours > 0 THEN now() + make_interval(hours => every_hours) END
			WHERE network_id=$1 AND (lease_until > now() OR next_at <= now())`, network)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scan.stop", "network", network, nil, nil)
	})
}

// unknown is the condition that no host has the address of f yet.
const unknown = `NOT EXISTS (SELECT 1 FROM hosts k WHERE k.ip=f.ip AND k.deleted_at IS NULL)`

// Found is something that answered in a network and is no host yet.
type Found struct {
	ID      int64      `json:"id"`
	IP      netip.Addr `json:"ip"`
	Name    string     `json:"name"`
	Ports   []int      `json:"ports"`
	Banner  string     `json:"banner"` // text of the other side
	First   time.Time  `json:"first_seen"`
	Last    time.Time  `json:"last_seen"`
	Ignored bool       `json:"ignored"`
	Network int64      `json:"network_id"`
	NetName string     `json:"network"`
	Also    string     `json:"also"` // a host that has this address as a further one, as far as the person may see it
}

// FoundPage is a part of the found hosts.
type FoundPage struct {
	Total int     `json:"total"`
	Hosts []Found `json:"hosts"`
}

// foundWhere limits to what the person may search and see.
func foundWhere(p *auth.Principal) string {
	return `FROM found_hosts f JOIN LATERAL (SELECT n.id, n.name FROM networks n WHERE f.ip <<= n.cidr AND ` + inventory.NetworksWith(p, inventory.PermView) + ` AND ` +
		inventory.NetworksWith(p, PermScan) + ` ORDER BY masklen(n.cidr) DESC LIMIT 1) n ON true WHERE ` + unknown
}

// Found lists what the searches found, at most 500. network 0: everywhere.
func (s *Service) Found(ctx context.Context, p *auth.Principal, network int64, ignored bool) (*FoundPage, error) {
	if !p.HasSomewhere(PermScan) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where := foundWhere(p) + ` AND f.ignored=@ignored AND (@network = 0 OR f.ip <<= (SELECT cidr FROM networks WHERE id=@network))`
	args := inventory.Args(p, pgx.NamedArgs{"ignored": ignored, "network": network})
	out := &FoundPage{}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) `+where, args).Scan(&out.Total); err != nil {
		return nil, err
	}
	if out.Total == 0 {
		out.Hosts = []Found{}
		return out, nil
	}
	// the names as one object: a join would compare every address with every other
	rows, err := s.Pool.Query(ctx, `WITH part AS (SELECT f.*, n.id AS network_id, n.name AS net `+where+` ORDER BY f.ip LIMIT 500),
		further AS (SELECT DISTINCT ON (ip) split_part(a->>'address', '/', 1) AS ip, h.name::text AS name FROM hosts h JOIN host_results r ON r.host_id=h.id AND r.module='system',
			jsonb_array_elements(CASE WHEN jsonb_typeof(r.data->'addresses')='array' THEN r.data->'addresses' ELSE '[]' END) a WHERE a->>'address' <> '' AND h.deleted_at IS NULL AND `+inventory.HostsWith(p, inventory.PermView)+` ORDER BY ip, h.name)
		SELECT f.id, f.ip, f.name, f.ports, f.banner, f.first_seen, f.last_seen, f.ignored, f.network_id, f.net, coalesce((SELECT jsonb_object_agg(ip, name) FROM further)->>host(f.ip), '') FROM part f ORDER BY f.ip`, args)
	if err != nil {
		return nil, err
	}
	out.Hosts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Found, error) {
		var f Found
		err := r.Scan(&f.ID, &f.IP, &f.Name, &f.Ports, &f.Banner, &f.First, &f.Last, &f.Ignored, &f.Network, &f.NetName, &f.Also)
		return f, err
	})
	return out, err
}

// IgnoreFound hides found hosts or shows them again: all or none.
func (s *Service) IgnoreFound(ctx context.Context, p *auth.Principal, ids []int64, ignored bool) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		list, err := foundByID(ctx, tx, p, &ids)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE found_hosts SET ignored=$2 WHERE id = ANY($1)`, ids, ignored); err != nil {
			return err
		}
		addresses := make([]string, 0, len(list))
		for _, f := range list {
			addresses = append(addresses, f.IP.String())
		}
		action := "found.ignore"
		if !ignored {
			action = "found.restore"
		}
		return audit.Log(ctx, tx, p.UserID, action, "settings", 0, nil, map[string]any{"addresses": addresses})
	})
}

func foundByID(ctx context.Context, q db.Querier, p *auth.Principal, ids *[]int64) ([]Found, error) {
	if !p.HasSomewhere(PermScan) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	if len(*ids) == 0 || len(*ids) > 1000 {
		return nil, apperr.BadRequest("err.bulk")
	}
	*ids = slices.Compact(slices.Sorted(slices.Values(*ids)))
	rows, err := q.Query(ctx, `SELECT f.id, f.ip, f.name `+foundWhere(p)+` AND f.id = ANY(@ids) ORDER BY f.ip`, inventory.Args(p, pgx.NamedArgs{"ids": *ids}))
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Found, error) {
		var f Found
		err := r.Scan(&f.ID, &f.IP, &f.Name)
		return f, err
	})
	if err == nil && len(list) != len(*ids) {
		err = apperr.NotFound("err.not_found")
	}
	return list, err
}

// AdoptFound returns the found hosts as lines for the import, which makes
// them hosts: the rights to add hosts are checked there.
func (s *Service) AdoptFound(ctx context.Context, p *auth.Principal, ids []int64) (string, error) {
	list, err := foundByID(ctx, s.Pool, p, &ids)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range list {
		b.WriteString(f.IP.String() + "; " + f.Name + "\n") // names are host names (collector), without ; or line breaks
	}
	return b.String(), nil
}
