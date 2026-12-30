package connect

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// HostKey is a key a host has shown.
type HostKey struct {
	ID          int64      `json:"id"`
	Type        string     `json:"key_type"`
	Fingerprint string     `json:"fingerprint"`
	State       string     `json:"state"` // new, trusted, rejected, old
	First       time.Time  `json:"first_seen"`
	Last        time.Time  `json:"last_seen"`
	Decided     *time.Time `json:"decided_at"`
}

// WaitingKey is a new host key that needs a decision.
type WaitingKey struct {
	HostKey
	HostID   int64  `json:"host_id"`
	HostName string `json:"host_name"`
	Address  string `json:"address"`
	Known    string `json:"known"`  // fingerprint of the key confirmed before: the host shows another one now
	Shared   int    `json:"shared"` // so many other hosts show the same key
}

// WaitingKeys are the first of all new host keys.
type WaitingKeys struct {
	Keys  []WaitingKey `json:"keys"`
	Total int          `json:"total"`
}

const keyCols = `k.id, k.key_type, k.fingerprint, k.state, k.first_seen, k.last_seen, k.decided_at`

// WaitingKeys lists host keys that need a decision, changed ones first.
func (s *Service) WaitingKeys(ctx context.Context, p *auth.Principal) (*WaitingKeys, error) {
	if !p.HasSomewhere(PermTrust) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where := ` FROM host_keys k JOIN hosts h ON h.id=k.host_id WHERE k.state='new' AND h.deleted_at IS NULL AND ` +
		inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, PermTrust)
	out := &WaitingKeys{}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)`+where, inventory.Args(p, nil)).Scan(&out.Total); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+keyCols+`, h.id, h.name::text, h.address,
		coalesce((SELECT fingerprint FROM host_keys t WHERE t.host_id=h.id AND t.state='trusted'), ''),
		(SELECT count(DISTINCT o.host_id) FROM host_keys o WHERE o.fingerprint=k.fingerprint AND o.host_id<>h.id)`+where+` ORDER BY EXISTS (SELECT 1 FROM host_keys t WHERE t.host_id=h.id AND t.state='trusted') DESC, h.name, k.id LIMIT 200`, inventory.Args(p, nil))
	if err != nil {
		return nil, err
	}
	out.Keys, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (WaitingKey, error) {
		var k WaitingKey
		err := r.Scan(&k.ID, &k.Type, &k.Fingerprint, &k.State, &k.First, &k.Last, &k.Decided, &k.HostID, &k.HostName, &k.Address, &k.Known, &k.Shared)
		return k, err
	})
	if out.Keys == nil {
		out.Keys = []WaitingKey{}
	}
	return out, err
}

// DecideKeys confirms or refuses host keys: all or none. A host has one
// confirmed key; confirming another one replaces it.
func (s *Service) DecideKeys(ctx context.Context, p *auth.Principal, ids []int64, trust bool) error {
	if !p.HasSomewhere(PermTrust) {
		return apperr.Forbidden("err.forbidden")
	}
	if len(ids) == 0 || len(ids) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	state, action := "rejected", "hostkey.reject"
	if trust {
		state, action = "trusted", "hostkey.trust"
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
			var host int64
			var fingerprint, was string
			err := tx.QueryRow(ctx, `SELECT host_id, fingerprint, state FROM host_keys WHERE id=$1 FOR UPDATE`, id).Scan(&host, &fingerprint, &was)
			if err == pgx.ErrNoRows {
				return apperr.NotFound("err.not_found")
			}
			if err != nil {
				return err
			}
			if err := inventory.May(ctx, tx, p, "hosts", host, PermTrust); err != nil {
				return err
			}
			var known string
			if trust {
				err := tx.QueryRow(ctx, `UPDATE host_keys SET state='old', decided_at=now() WHERE host_id=$1 AND state='trusted' AND id<>$2 RETURNING fingerprint`, host, id).Scan(&known)
				if err != nil && err != pgx.ErrNoRows {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE host_keys SET state=$2, decided_at=now() WHERE id=$1`, id, state); err != nil {
				return err
			}
			if err := retry(ctx, tx, `k.host_id=$1`, host); err != nil {
				return err
			}
			if err := audit.Log(ctx, tx, p.UserID, action, "host", host, map[string]string{"fingerprint": known, "state": was}, map[string]string{"fingerprint": fingerprint, "state": state}); err != nil {
				return err
			}
		}
		// hosts behind these jump hosts
		return retry(ctx, tx, `k.state='jump'`)
	})
}

// Check starts a check of these hosts as soon as the collector has time.
func (s *Service) Check(ctx context.Context, p *auth.Principal, ids []int64) error {
	if !p.HasSomewhere(PermCheck) {
		return apperr.Forbidden("err.forbidden")
	}
	if len(ids) == 0 || len(ids) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE host_checks k SET asked_at=clock_timestamp(), next_at=clock_timestamp() FROM hosts h WHERE h.id=k.host_id AND h.id = ANY(@ids) AND h.deleted_at IS NULL
			AND `+inventory.HostsWith(p, inventory.PermView)+` AND `+inventory.HostsWith(p, PermCheck), inventory.Args(p, pgx.NamedArgs{"ids": ids}))
		if err != nil {
			return err
		}
		if int(tag.RowsAffected()) != len(ids) {
			return apperr.NotFound("err.not_found")
		}
		return nil
	})
}

// Result of one module for a host.
type Result struct {
	Module  string            `json:"module"`
	Data    json.RawMessage   `json:"data"`
	Unread  map[string]string `json:"unread"` // field -> why it could not be read; its value is the last known one
	Checked time.Time         `json:"checked_at"`
	Changed time.Time         `json:"changed_at"`
}

// Status is what the last checks of a host found out.
type Status struct {
	State      string     `json:"state"`
	Detail     string     `json:"detail"` // technical text, partly from the host
	Since      time.Time  `json:"state_at"`
	Finished   *time.Time `json:"finished_at"`
	OK         *time.Time `json:"ok_at"`
	Next       *time.Time `json:"next_at"` // nil: runs now or is due
	Checking   bool       `json:"checking"`
	Asked      bool       `json:"asked"` // a check was asked for and has not finished
	Credential string     `json:"credential"`
	Collector  bool       `json:"collector"` // the collector runs
	Keys       []HostKey  `json:"keys"`
	Results    []Result   `json:"results"`
	CanCheck   bool       `json:"can_check"`
	CanTrust   bool       `json:"can_trust"`
	CanView    bool       `json:"can_view"` // may see how the host is reached
}

// Status returns the result of the last check of a host.
func (s *Service) Status(ctx context.Context, p *auth.Principal, host int64) (*Status, error) {
	if err := inventory.May(ctx, s.Pool, p, "hosts", host, inventory.PermView); err != nil {
		return nil, err
	}
	var st Status
	err := s.Pool.QueryRow(ctx, `SELECT k.state, k.detail, k.state_at, k.finished_at, k.ok_at, CASE WHEN k.next_at > now() THEN k.next_at END, coalesce(k.lease_until > now(), false),
		k.asked_at IS NOT NULL, coalesce(c.name, ''), EXISTS (SELECT 1 FROM collector WHERE seen_at > now() - `+alive+`),
		`+inventory.HostsWith(p, PermCheck)+`, `+inventory.HostsWith(p, PermTrust)+`, `+inventory.HostsWith(p, PermView)+` OR `+inventory.HostsWith(p, PermEdit)+`
		FROM host_checks k JOIN hosts h ON h.id=k.host_id LEFT JOIN credentials c ON c.id=k.credential_id WHERE k.host_id=@id`, inventory.Args(p, pgx.NamedArgs{"id": host})).
		Scan(&st.State, &st.Detail, &st.Since, &st.Finished, &st.OK, &st.Next, &st.Checking, &st.Asked, &st.Credential, &st.Collector, &st.CanCheck, &st.CanTrust, &st.CanView)
	if err != nil {
		return nil, err
	}
	if !st.CanView {
		st.Credential = ""
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+keyCols+` FROM host_keys k WHERE k.host_id=$1 ORDER BY array_position(ARRAY['new','trusted','rejected','old'], k.state), k.last_seen DESC LIMIT 50`, host)
	if err != nil {
		return nil, err
	}
	if st.Keys, err = pgx.CollectRows(rows, pgx.RowToStructByPos[HostKey]); err != nil {
		return nil, err
	}
	if st.Keys == nil {
		st.Keys = []HostKey{}
	}
	if rows, err = s.Pool.Query(ctx, `SELECT module, data, unread, checked_at, changed_at FROM host_results WHERE host_id=$1 AND (module <> 'backups' OR (SELECT backups FROM settings)) ORDER BY module`, host); err != nil {
		return nil, err
	}
	st.Results, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Result])
	if st.Results == nil {
		st.Results = []Result{}
	}
	return &st, err
}

// ChangeEntry is one change found on a host.
type ChangeEntry struct {
	ID     int64           `json:"id"`
	Module string          `json:"module"`
	Field  string          `json:"field"`
	Old    json.RawMessage `json:"old"`
	New    json.RawMessage `json:"new"`
	At     time.Time       `json:"at"`
}

// Changes lists what changed on a host, newest first, 50 at a time. before:
// id of the last entry of the page before (0: the first page).
func (s *Service) Changes(ctx context.Context, p *auth.Principal, host, before int64) ([]ChangeEntry, error) {
	if err := inventory.May(ctx, s.Pool, p, "hosts", host, inventory.PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT id, module, field, old, new, at FROM host_changes WHERE host_id=$1 AND ($2=0 OR id<$2) ORDER BY id DESC LIMIT 50`, host, before)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ChangeEntry])
	if out == nil {
		out = []ChangeEntry{}
	}
	return out, err
}
