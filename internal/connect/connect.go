// Package connect keeps how the collector reaches the hosts: credentials,
// settings for hosts, lists, networks and everywhere, and the host keys
// people have confirmed. It can encrypt a secret but not read one (see
// package vault).
package connect

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/vault"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView  = "connect.view"
	PermEdit  = "connect.edit"
	PermTrust = "connect.trust"
	PermCheck = "connect.check"
	PermScan  = "connect.scan"
)

// Service is the part for the web.
type Service struct{ Pool *pgxpool.Pool }

func need(p *auth.Principal, perms ...string) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	for _, perm := range perms {
		if p.Has(perm) {
			return nil
		}
	}
	return apperr.Forbidden("err.forbidden")
}

// alive: a collector that has not been seen for longer does not run.
const alive = `interval '90 seconds'`

// keyOf returns the public key of who will log in: the collector, or an outpost.
func keyOf(ctx context.Context, q db.Querier, outpost *int64) (*vault.PublicKey, error) {
	var b []byte
	if outpost != nil {
		err := q.QueryRow(ctx, `SELECT seal_key FROM outposts WHERE id=$1 FOR SHARE`, *outpost).Scan(&b)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.BadRequest("err.credential")
		}
		if err == nil && b == nil {
			return nil, apperr.Conflict("err.outpost_no_key")
		}
		if err != nil {
			return nil, err
		}
		return vault.ParsePublic(b)
	}
	err := q.QueryRow(ctx, `SELECT public_key FROM collector`).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Conflict("err.no_collector")
	}
	if err != nil {
		return nil, err
	}
	return vault.ParsePublic(b)
}

// CollectorKey is the key only the collector can open.
func CollectorKey(ctx context.Context, q db.Querier) (*vault.PublicKey, error) {
	return keyOf(ctx, q, nil)
}

// Collector is what a person sees of the collector and its queue.
type Collector struct {
	Running       bool           `json:"running"`
	Seen          *time.Time     `json:"seen_at"`
	Version       string         `json:"version"`
	Fingerprint   string         `json:"fingerprint"`
	Unreadable    int            `json:"unreadable"` // credentials encrypted for another key
	States        map[string]int `json:"states"`     // hosts by the result of their last check
	Waiting       int            `json:"waiting"`    // checks that are due
	Checking      int            `json:"checking"`   // checks that run right now
	NewKeys       int            `json:"new_keys"`   // host keys that wait for a decision
	CheckMinutes  int            `json:"check_minutes"`
	CheckParallel int            `json:"check_parallel"`
}

// Collector returns the state of the collector.
func (s *Service) Collector(ctx context.Context, p *auth.Principal) (*Collector, error) {
	if err := need(p, PermView, PermEdit); err != nil {
		return nil, err
	}
	c := &Collector{States: map[string]int{}}
	err := s.Pool.QueryRow(ctx, `SELECT coalesce(c.seen_at > now() - `+alive+`, false), c.seen_at, coalesce(c.version, ''), coalesce(c.fingerprint, ''),
		(SELECT count(*) FROM credentials WHERE outpost_id IS NULL AND sealed_for IS DISTINCT FROM c.fingerprint),
		(SELECT count(*) FROM host_checks k JOIN hosts h ON h.id=k.host_id WHERE h.deleted_at IS NULL AND k.next_at <= now() AND (k.lease_until IS NULL OR k.lease_until < now())),
		(SELECT count(*) FROM host_checks WHERE lease_until > now()),
		(SELECT count(*) FROM host_keys k JOIN hosts h ON h.id=k.host_id WHERE k.state='new' AND h.deleted_at IS NULL),
		s.check_minutes, s.check_parallel FROM settings s LEFT JOIN collector c ON true`).
		Scan(&c.Running, &c.Seen, &c.Version, &c.Fingerprint, &c.Unreadable, &c.Waiting, &c.Checking, &c.NewKeys, &c.CheckMinutes, &c.CheckParallel)
	if err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT k.state, count(*) FROM host_checks k JOIN hosts h ON h.id=k.host_id WHERE h.deleted_at IS NULL GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	var state string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&state, &n}, func() error { c.States[state] = n; return nil })
	return c, err
}

// Pace is how often and how many hosts at once are checked.
type Pace struct {
	Minutes  int `json:"check_minutes"`
	Parallel int `json:"check_parallel"`
}

// SavePace changes it. Checks already planned further ahead move closer.
func (s *Service) SavePace(ctx context.Context, p *auth.Principal, in Pace) error {
	if err := need(p, PermEdit); err != nil {
		return err
	}
	if in.Minutes < 5 || in.Minutes > 10080 || in.Parallel < 1 || in.Parallel > 500 {
		return apperr.BadRequest("err.pace")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before Pace
		if err := tx.QueryRow(ctx, `SELECT check_minutes, check_parallel FROM settings FOR UPDATE`).Scan(&before.Minutes, &before.Parallel); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET check_minutes=$1, check_parallel=$2`, in.Minutes, in.Parallel); err != nil {
			return err
		}
		// spread over the new interval, so they do not all start at once
		if _, err := tx.Exec(ctx, `UPDATE host_checks SET next_at = now() + random() * make_interval(mins => $1)
			WHERE state IN ('ok', 'partial') AND next_at > now() + make_interval(mins => $1)`, in.Minutes); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "collector.save", "settings", 0, before, in)
	})
}

// Retry is retry for all hosts, for changes made elsewhere.
func Retry(ctx context.Context, tx pgx.Tx) error { return retry(ctx, tx, `true`) }

// retry checks hosts again soon whose last check failed for a reason that a
// change of the settings can solve, and those that are being checked right
// now with the old settings. where narrows the hosts (alias k).
// The time is that of the change, not of the start of the transaction: a
// check that began in between must run again.
func retry(ctx context.Context, tx pgx.Tx, where string, args ...any) error {
	_, err := tx.Exec(ctx, `UPDATE host_checks k SET next_at=clock_timestamp(), failures=0, skip=0
		WHERE (k.lease_until IS NOT NULL OR k.state IN ('new', 'off', 'conflict', 'no_access', 'no_helper', 'login_failed', 'refused', 'unreachable', 'jump', 'outpost', 'outside', 'key_new', 'key_changed', 'key_rejected')) AND `+where, args...)
	return err
}
