package collect

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sources"
)

// Checks by the helper on a host itself. They use the same queue as those of
// the collector: a check that is due belongs to whoever takes it first, and
// the collector leaves it to a helper that has asked lately.

// helperSilent: a helper that has not asked for longer does not run.
const helperSilent = `interval '10 minutes'`

// errByHelper: nothing to do for the collector.
var errByHelper = errors.New("the helper of the host does this")

// byHelper ends a check of the collector when a helper is to do it.
func (c *Collector) byHelper(ctx context.Context, host int64) error {
	e, err := connect.Resolve(ctx, c.Pool, host)
	if err != nil {
		return err
	}
	if e.Method != "helper" || len(e.Conflicts) > 0 {
		return nil
	}
	var running bool
	err = c.Pool.QueryRow(ctx, `UPDATE helpers SET used=true WHERE host_id=$1 RETURNING seen_at > now() - `+helperSilent, host).Scan(&running)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fail("no_helper", "")
	case err != nil:
		return err
	case running:
		return errByHelper
	}
	return fail("unreachable", "helper")
}

// breaks says which modules do not read a host now: they have done so not
// long ago, or they are about backups and those are switched off.
func breaks(ctx context.Context, pool *pgxpool.Pool, host int64) (func(probe.Manifest) bool, error) {
	read, err := rested(ctx, pool, host)
	if err != nil {
		return nil, err
	}
	on, err := backups.On(ctx, pool)
	return func(m probe.Manifest) bool {
		return m.Hours > 0 && time.Since(read[m.ID]) < time.Duration(m.Hours)*time.Hour || !on && backups.Reads(m.ID)
	}, err
}

// Lease takes the check of a host for its helper. false: somebody else has it.
func Lease(ctx context.Context, pool *pgxpool.Pool, host int64) (bool, error) {
	tag, err := pool.Exec(ctx, `UPDATE host_checks SET lease_until=now() + $2::interval, started_at=now() WHERE host_id=$1 AND (lease_until IS NULL OR lease_until < now())`, host, leaseTime)
	return tag.RowsAffected() == 1, err
}

// Resting are the modules that have a break.
func Resting(ctx context.Context, pool *pgxpool.Pool, host int64) ([]string, error) {
	rests, err := breaks(ctx, pool, host)
	if err != nil {
		return nil, err
	}
	list := []string{}
	for _, m := range probe.Manifests() {
		if rests(m) {
			list = append(list, m.ID)
		}
	}
	return list, nil
}

func leased(ctx context.Context, pool *pgxpool.Pool, host int64) (*target, error) {
	rows, err := pool.Query(ctx, `SELECT `+targetCols+` FROM host_checks k JOIN hosts h ON h.id=k.host_id WHERE k.host_id=$1 AND k.lease_until > now()`, host)
	if err != nil {
		return nil, err
	}
	t, err := pgx.CollectExactlyOneRow(rows, scanTarget)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return t, err
}

// StoreLeased is Store for a helper: only while it does a check.
func StoreLeased(ctx context.Context, pool *pgxpool.Pool, host int64, r probe.Result) (bool, error) {
	t, err := leased(ctx, pool, host)
	if t == nil || err != nil {
		return false, err
	}
	return true, Store(ctx, pool, host, r)
}

// KeepLeased is folders.Keep for a helper: only while it does a check.
func KeepLeased(ctx context.Context, pool *pgxpool.Pool, host int64, f probe.Folder) (bool, error) {
	t, err := leased(ctx, pool, host)
	if t == nil || err != nil {
		return false, err
	}
	_, err = folders.Keep(ctx, pool, host, f)
	return true, err
}

// KeepBackupLeased is backups.Keep for a helper: only while it does a check.
func KeepBackupLeased(ctx context.Context, pool *pgxpool.Pool, host int64, b probe.Backed) (bool, error) {
	t, err := leased(ctx, pool, host)
	if t == nil || err != nil {
		return false, err
	}
	return true, backups.Keep(ctx, pool, host, b)
}

// KeepTextsLeased is sources.KeepFolder for a helper: only while it does a check.
func KeepTextsLeased(ctx context.Context, pool *pgxpool.Pool, host int64, x probe.Texts) (bool, error) {
	t, err := leased(ctx, pool, host)
	if t == nil || err != nil {
		return false, err
	}
	return true, sources.KeepFolder(ctx, pool, host, x)
}

// Finish ends the check of a helper. How it went follows from what it has
// reported, not from what it says; problem: it had to stop.
func Finish(ctx context.Context, pool *pgxpool.Pool, host int64, problem string) (bool, error) {
	t, err := leased(ctx, pool, host)
	if t == nil || err != nil {
		return false, err
	}
	r := result{state: "ok"}
	var there, partial bool
	if err := pool.QueryRow(ctx, `SELECT coalesce(bool_or(r.module='system'), false), coalesce(max(r.data->>'os_name') FILTER (WHERE r.module='system'), ''),
		coalesce(bool_or(EXISTS (SELECT 1 FROM jsonb_each_text(r.unread) u WHERE u.value NOT IN ('needs_root', 'part_root'))), false)
		FROM host_results r JOIN host_checks k ON k.host_id=r.host_id WHERE r.host_id=$1 AND r.checked_at >= k.started_at`, host).Scan(&there, &r.os, &partial); err != nil {
		return true, err
	}
	switch {
	case problem != "":
		r = result{state: "error", detail: problem}
	case !there || r.os == "":
		r = result{state: "unsupported"}
	case partial:
		r.state = "partial"
	}
	return true, record(ctx, pool, t, r)
}

// recordJump notes that a jump host could not be used, unless its own helper
// checks it: then its state is about that.
func (c *Collector) recordJump(ctx context.Context, t *target, r result) error {
	var own bool
	if err := c.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM helpers WHERE host_id=$1 AND used)`, t.ID).Scan(&own); err != nil || own {
		return err
	}
	return record(ctx, c.Pool, t, r)
}
