package collect

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/sources"
	"github.com/mtsonline/serverinventory/internal/vault"
)

const (
	sourceTime     = 10 * time.Minute
	sourceLease    = 15 * time.Minute
	visitTime      = 4 * time.Minute // the model may take half of it
	visitLease     = 5 * time.Minute
	visitsAtOnce   = 4
	visitAgain     = 30 * 24 * time.Hour // a website that was read
	visitRetry     = 7 * 24 * time.Hour  // one that was not
	visitPause     = 10 * time.Second    // between two looks for websites, when there are none
	sourceRetryMin = time.Hour
	modelPause     = 30 * time.Second // when the model does not answer, or to see that it does
)

// source is a source to read.
type source struct {
	ID                                                int64
	Kind, URL, Branch, Path, Login, Username, HostKey string
	Sealed                                            []byte
	Place                                             sources.Place
	Hours                                             int
	Lease                                             time.Time
}

// sources reads the sources that are due, one after the other.
func (c *Collector) sources(ctx context.Context, every time.Duration) {
	c.each(ctx, every, func() (bool, error) {
		s, err := c.claimSource(ctx)
		if s != nil {
			c.source(ctx, s)
		}
		return s != nil, err
	})
}

// each does work until ctx ends; without work it looks again after a while.
func (c *Collector) each(ctx context.Context, every time.Duration, work func() (bool, error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		did, err := work()
		if err != nil && ctx.Err() == nil {
			slog.Error("look for work", "err", err)
		}
		if did && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// asker is the model, nil without one.
func (c *Collector) asker() sources.Asker {
	if c.Model == nil {
		return nil
	}
	return c.Model
}

// model gives the model one passage after the other and writes down how it is.
func (c *Collector) model(ctx context.Context, every time.Duration) {
	if c.Model == nil {
		if err := sources.SetModel(ctx, c.Pool, "off", ""); err != nil && ctx.Err() == nil {
			slog.Error("model", "err", err)
		}
		return
	}
	pause := min(modelPause, 15*every) // shorter in tests
	var looked time.Time
	ready := false
	c.each(ctx, every, func() (bool, error) {
		if time.Since(looked) > pause {
			name, err := c.Model.Name(ctx)
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			state := "ok"
			if err != nil {
				state = "unreachable"
			}
			if ready != (err == nil) || looked.IsZero() {
				slog.Info("model", "state", state, "name", name, "err", err)
			}
			ready, looked = err == nil, time.Now()
			if err := sources.SetModel(ctx, c.Pool, state, name); err != nil {
				return false, err
			}
		}
		if !ready {
			return false, nil
		}
		did, err := sources.AskNext(ctx, c.Pool, c.Model)
		if errors.Is(err, model.ErrNotReady) {
			looked = time.Time{} // look at once, and then after a pause
			return false, nil
		}
		return did, err
	})
}

// claimSource takes the next source; folders on servers are read with the check of the server.
func (c *Collector) claimSource(ctx context.Context) (*source, error) {
	var s source
	err := c.Pool.QueryRow(ctx, `UPDATE sources SET lease_until=now() + $1::interval WHERE id = (SELECT id FROM sources WHERE enabled AND kind <> 'server' AND next_at <= now()
		AND (lease_until IS NULL OR lease_until < now()) ORDER BY next_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING id, kind, url, branch, path, login, username, host_key, sealed, coalesce(host_id, 0), coalesce(list_id, 0), coalesce(network_id, 0), coalesce(site_id, 0), every_hours, lease_until`, sourceLease).
		Scan(&s.ID, &s.Kind, &s.URL, &s.Branch, &s.Path, &s.Login, &s.Username, &s.HostKey, &s.Sealed, &s.Place.Host, &s.Place.List, &s.Place.Network, &s.Place.Site, &s.Hours, &s.Lease)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (c *Collector) source(ctx context.Context, s *source) {
	run, cancel := context.WithTimeout(ctx, sourceTime)
	defer cancel()
	r, err := c.readSource(run, s)
	if err == nil {
		err = sources.Keep(run, c.Pool, s.ID, s.Place, r, &s.Lease)
	}
	if err == nil || errors.Is(err, sources.ErrChanged) {
		return
	}
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	if ctx.Err() != nil { // the program ends: again after the start
		if _, err := c.Pool.Exec(save, `UPDATE sources SET lease_until=NULL WHERE id=$1 AND lease_until=$2`, s.ID, s.Lease); err != nil {
			slog.Error("give back a source", "source", s.ID, "err", err)
		}
		return
	}
	var p *sources.Problem
	state := "error"
	if errors.As(err, &p) {
		state = p.State
	}
	if state == "error" {
		slog.Error("read a source", "source", s.ID, "err", err)
	}
	if err := sources.Fail(save, c.Pool, s.ID, state, sources.Offered(err), max(sourceRetryMin, time.Duration(s.Hours)*time.Hour), s.Lease); err != nil {
		slog.Error("record a source", "source", s.ID, "err", err)
	}
}

func (c *Collector) readSource(ctx context.Context, s *source) (*sources.Reading, error) {
	if s.Kind == "folder" {
		// the first folder is a real place below the shared one; os.Root keeps everything inside
		return sources.ReadFolder(ctx, filepath.Clean(c.Sources), s.Path)
	}
	l := sources.GitLogin{Kind: s.Login, Username: s.Username, HostKey: s.HostKey}
	if s.Sealed != nil {
		secret, err := c.Key.Open(vault.SourceID(s.ID), s.Sealed)
		if err != nil || s.Login == "password" && (!secret.Bound || secret.URL != s.URL || secret.Username != s.Username) {
			return nil, sources.NewProblem("key_lost", vault.ErrValue)
		}
		l.Secret = secret.Value
	}
	return sources.ReadGit(ctx, s.URL, s.Branch, s.Path, l)
}

// visits reads the contact pages of websites nobody is responsible for.
func (c *Collector) visits(ctx context.Context, every time.Duration) {
	if every >= time.Second { // tests want it at once
		every = visitPause
	}
	c.each(ctx, every, func() (bool, error) {
		list, err := c.claimVisits(ctx)
		var wg sync.WaitGroup
		for _, v := range list {
			wg.Add(1)
			go func() { defer wg.Done(); c.visit(ctx, v) }()
		}
		wg.Wait()
		return len(list) > 0, err
	})
}

type visit struct {
	sources.Site
	host  target
	asked bool
	lease time.Time
}

func (c *Collector) claimVisits(ctx context.Context) ([]*visit, error) {
	rows, err := c.Pool.Query(ctx, `WITH due AS (SELECT s.id FROM sites s JOIN hosts h ON h.id=s.host_id JOIN host_checks k ON k.host_id=h.id LEFT JOIN site_visits v ON v.site_id=s.id
			WHERE h.deleted_at IS NULL AND s.gone_at IS NULL AND s.container_id IS NULL AND s.running IS DISTINCT FROM false AND s.name ~ `+sources.Visitable+` AND k.state IN ('ok', 'partial')
			AND (v.site_id IS NULL OR v.next_at <= now() AND (v.lease_until IS NULL OR v.lease_until < now()))
			AND (coalesce(v.asked, false) OR NOT EXISTS (SELECT 1 FROM duties d WHERE d.site_id=s.id) AND NOT `+hostDuty+` AND NOT `+inventory.TestSystem("sites", "s")+`)
			ORDER BY v.asked DESC NULLS LAST, v.next_at NULLS LAST, s.id LIMIT $1),
		mine AS (INSERT INTO site_visits AS v (site_id, lease_until) SELECT id, now() + $2::interval FROM due
			ON CONFLICT (site_id) DO UPDATE SET lease_until=excluded.lease_until WHERE v.next_at <= now() AND (v.lease_until IS NULL OR v.lease_until < now()) RETURNING v.site_id, v.asked, v.lease_until)
		SELECT s.id, s.name, s.aliases, s.ports, s.tls, m.asked, m.lease_until, h.id, h.address, h.ip FROM mine m JOIN sites s ON s.id=m.site_id JOIN hosts h ON h.id=s.host_id`, visitsAtOnce, visitLease)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*visit, error) {
		var v visit
		var aliases, ports string
		err := r.Scan(&v.ID, &v.Name, &aliases, &ports, &v.TLS, &v.asked, &v.lease, &v.host.ID, &v.host.Address, &v.host.IP)
		v.Aliases = strings.FieldsFunc(aliases, func(r rune) bool { return r == ',' || r == ' ' })
		for _, p := range strings.FieldsFunc(ports, func(r rune) bool { return r < '0' || r > '9' }) {
			if n, err := strconv.Atoi(p); err == nil && n > 0 && n < 65536 {
				v.Ports = append(v.Ports, n)
			}
		}
		return &v, err
	})
}

// hostDuty: somebody is responsible for the server of website s.
const hostDuty = `(EXISTS (SELECT 1 FROM duties d WHERE d.host_id=s.host_id) OR EXISTS (SELECT 1 FROM host_list_members m JOIN duties d ON d.list_id=m.list_id WHERE m.host_id=s.host_id)
	OR EXISTS (SELECT 1 FROM networks dn JOIN duties d ON d.network_id=dn.id WHERE h.ip <<= dn.cidr))`

func (c *Collector) visit(ctx context.Context, v *visit) {
	run, cancel := context.WithTimeout(ctx, visitTime)
	defer cancel()
	state, pages, outside := "ok", 0, false
	next := visitAgain
	err := func() error {
		e, err := connect.Resolve(run, c.Pool, v.host.ID)
		if err != nil {
			return err
		}
		if !e.Visit {
			return sources.NewProblem("off", errors.New("not wanted here"))
		}
		items, n, failed, err := sources.Visit(run, v.Site, c.asker(), func(ctx context.Context, port int) (net.Conn, error) {
			to := *e
			to.Port = port
			conn, _, release, err := c.dial(ctx, &v.host, &to, true)
			if err != nil {
				outside = outside || errors.Is(err, errOutside)
				return nil, err
			}
			return &released{Conn: conn, release: release}, nil
		})
		if err != nil {
			return err
		}
		pages = n
		return sources.Store(run, c.Pool, v.ID, true, items, failed, nil)
	}()
	save, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	if ctx.Err() != nil {
		if _, err := c.Pool.Exec(save, `UPDATE site_visits SET lease_until=NULL WHERE site_id=$1 AND lease_until=$2`, v.ID, v.lease); err != nil {
			slog.Error("give back a visit", "site", v.ID, "err", err)
		}
		return
	}
	if err != nil {
		next = visitRetry
		var p *sources.Problem
		if errors.As(err, &p) {
			if state = p.State; outside {
				state = "outside"
			}
		} else {
			state = "error"
			slog.Error("visit a website", "site", v.ID, "err", err)
		}
	}
	next = time.Duration(float64(next) * (0.9 + 0.2*rand.Float64())) // #nosec G404 -- spreads the load, no secret
	if _, err := c.Pool.Exec(save, `UPDATE site_visits SET lease_until=NULL, asked=false, state=$3, tried_at=now(), next_at=now() + $4::interval, pages=CASE WHEN $3='ok' THEN $5 ELSE pages END,
		read_at=CASE WHEN $3='ok' THEN now() ELSE read_at END WHERE site_id=$1 AND lease_until=$2`, v.ID, v.lease, state, next, pages); err != nil {
		slog.Error("record a visit", "site", v.ID, "err", err)
	}
}

// released gives back the way through a jump host when the connection ends.
type released struct {
	net.Conn
	release func()
	once    sync.Once
}

func (r *released) Close() error {
	err := r.Conn.Close()
	r.once.Do(r.release)
	return err
}
