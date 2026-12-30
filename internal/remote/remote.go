// Package remote is the counterpart of the helpers: small programs on the
// hosts that report on their own. They ask here whether there is something to
// do; nothing here ever contacts one, and no answer contains a command.
package remote

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/folders"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sources"
)

const (
	codePrefix  = "sic_"
	tokenPrefix = "sih_"

	hostCodeTime = time.Hour
	maxUses      = 10_000
	maxWaiting   = 10_000 // helpers that wait for a decision
)

// Service keeps the helpers and the outposts.
type Service struct {
	Pool  *pgxpool.Pool
	lines lines
}

func need(p *auth.Principal, perm string) error {
	if !p.Has(perm) && !p.Has(connect.PermEdit) {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// Code lets helpers join. The text itself is only shown once.
type Code struct {
	ID      int64     `json:"id"`
	Name    string    `json:"name"`
	Uses    int       `json:"uses_left"`
	Expires time.Time `json:"expires_at"`
	Created time.Time `json:"created_at"`
	By      string    `json:"created_by"`
}

// NewCode is what a person wants: for one host, or for many.
type NewCode struct {
	HostID int64  `json:"host_id"` // 0: for many, they wait for a decision
	Name   string `json:"name"`
	Uses   int    `json:"uses"`
	Hours  int    `json:"hours"`
}

// MadeCode is a new code with its text.
type MadeCode struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires_at"`
}

// MakeCode makes a code. A new one for the same host replaces the last one.
func (s *Service) MakeCode(ctx context.Context, p *auth.Principal, in NewCode) (*MadeCode, error) {
	if err := need(p, connect.PermEdit); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.HostID != 0 {
		in.Name, in.Uses, in.Hours = "", 1, int(hostCodeTime/time.Hour)
	}
	if in.HostID == 0 && in.Name == "" || len([]rune(in.Name)) > 200 || in.Uses < 1 || in.Uses > maxUses || in.Hours < 1 || in.Hours > 24*90 {
		return nil, apperr.BadRequest("err.helper_code")
	}
	code, hash := auth.NewToken(codePrefix)
	out := &MadeCode{Code: code}
	return out, db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var host *int64
		if in.HostID != 0 {
			if err := inventory.May(ctx, tx, p, "hosts", in.HostID, inventory.PermView); err != nil {
				return err
			}
			if err := alive(ctx, tx, in.HostID); err != nil {
				return err
			}
			host = &in.HostID
			if _, err := tx.Exec(ctx, `DELETE FROM helper_codes WHERE host_id=$1`, in.HostID); err != nil {
				return err
			}
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO helper_codes (name, code_hash, host_id, uses_left, expires_at, created_by) VALUES ($1,$2,$3,$4,now() + make_interval(hours => $5),$6) RETURNING id, expires_at`,
			in.Name, hash, host, in.Uses, in.Hours, p.UserID).Scan(&id, &out.Expires); err != nil {
			return err
		}
		if host != nil {
			return audit.Log(ctx, tx, p.UserID, "helper.code", "host", in.HostID, nil, map[string]any{"expires_at": out.Expires})
		}
		return audit.Log(ctx, tx, p.UserID, "helper.code", "helper_code", id, nil, map[string]any{"name": in.Name, "uses": in.Uses, "expires_at": out.Expires})
	})
}

func alive(ctx context.Context, tx pgx.Tx, host int64) error {
	var deleted bool
	if err := tx.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM hosts WHERE id=$1 FOR UPDATE`, host).Scan(&deleted); err != nil {
		return err
	}
	if deleted {
		return apperr.Conflict("err.host_deleted")
	}
	return nil
}

// DeleteCode ends a code for many. Helpers that already joined stay.
func (s *Service) DeleteCode(ctx context.Context, p *auth.Principal, id int64) error {
	if err := need(p, connect.PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(ctx, `DELETE FROM helper_codes WHERE id=$1 AND host_id IS NULL RETURNING name`, id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "helper.code_delete", "helper_code", id, map[string]string{"name": name}, nil)
	})
}

// Helper as people see it. Name, system and version are what it says about itself.
type Helper struct {
	ID       int64     `json:"id"`
	HostID   int64     `json:"host_id"` // 0: waits for a decision
	Host     string    `json:"host_name"`
	CodeName string    `json:"code_name"`
	Hostname string    `json:"hostname"`
	System   string    `json:"system"`
	Version  string    `json:"version"`
	Root     bool      `json:"root"`
	Address  string    `json:"address"`
	Used     bool      `json:"used"`
	Joined   time.Time `json:"joined_at"`
	Seen     time.Time `json:"seen_at"`
	Silent   bool      `json:"silent"`
	Known    *int64    `json:"known_host_id"` // while it waits: the host with this name or address
}

// Overview is the page about helpers.
type Overview struct {
	Codes   []Code   `json:"codes"`
	Waiting []Helper `json:"waiting"`
	Total   int      `json:"waiting_total"`
	Active  int      `json:"active"`
	Silent  int      `json:"silent"`
}

const (
	silent     = `f.seen_at < now() - interval '10 minutes'`
	helperCols = `f.id, coalesce(f.host_id, 0), coalesce(h.name::text, ''), f.code_name, f.hostname, f.system, f.version, f.root, f.address, f.used, f.joined_at, f.seen_at, ` + silent
)

func scanHelper(r pgx.CollectableRow) (Helper, error) {
	var h Helper
	err := r.Scan(&h.ID, &h.HostID, &h.Host, &h.CodeName, &h.Hostname, &h.System, &h.Version, &h.Root, &h.Address, &h.Used, &h.Joined, &h.Seen, &h.Silent, &h.Known)
	return h, err
}

// Overview lists the codes for many and what waits for a decision.
func (s *Service) Overview(ctx context.Context, p *auth.Principal) (*Overview, error) {
	if err := need(p, connect.PermView); err != nil {
		return nil, err
	}
	out := &Overview{}
	rows, err := s.Pool.Query(ctx, `SELECT c.id, c.name, c.uses_left, c.expires_at, c.created_at, coalesce(u.name, '') FROM helper_codes c LEFT JOIN users u ON u.id=c.created_by
		WHERE c.host_id IS NULL AND c.expires_at > now() AND c.uses_left > 0 ORDER BY c.created_at DESC`)
	if err != nil {
		return nil, err
	}
	if out.Codes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Code]); err != nil {
		return nil, err
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE host_id IS NULL), count(*) FILTER (WHERE host_id IS NOT NULL), count(*) FILTER (WHERE host_id IS NOT NULL AND used AND `+silent+`) FROM helpers f`).
		Scan(&out.Total, &out.Active, &out.Silent); err != nil {
		return nil, err
	}
	rows, err = s.Pool.Query(ctx, `SELECT `+helperCols+`, (SELECT x.id FROM hosts x WHERE x.deleted_at IS NULL AND (lower(x.name::text)=lower(f.hostname) OR x.address=lower(f.hostname) OR x.address=f.address)
		AND NOT EXISTS (SELECT 1 FROM helpers o WHERE o.host_id=x.id) ORDER BY lower(x.name::text)=lower(f.hostname) DESC, x.id LIMIT 1)
		FROM helpers f LEFT JOIN hosts h ON h.id=f.host_id WHERE f.host_id IS NULL ORDER BY f.joined_at, f.id LIMIT 200`)
	if err != nil {
		return nil, err
	}
	if out.Waiting, err = pgx.CollectRows(rows, scanHelper); err != nil {
		return nil, err
	}
	for i, h := range out.Waiting { // the name of a host the person may not see is not told
		if h.Known != nil && inventory.May(ctx, s.Pool, p, "hosts", *h.Known, inventory.PermView) != nil {
			out.Waiting[i].Known = nil
		}
	}
	return out, nil
}

// OfHost returns the helper of a host, nil if there is none.
func (s *Service) OfHost(ctx context.Context, p *auth.Principal, host int64) (*Helper, error) {
	perm := connect.PermView
	if p.Has(connect.PermEdit) {
		perm = connect.PermEdit
	}
	if err := inventory.May(ctx, s.Pool, p, "hosts", host, perm); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+helperCols+`, NULL::bigint FROM helpers f JOIN hosts h ON h.id=f.host_id WHERE f.host_id=$1`, host)
	if err != nil {
		return nil, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHelper)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &h, err
}

// Confirm gives a waiting helper its host.
func (s *Service) Confirm(ctx context.Context, p *auth.Principal, id, host int64) error {
	if err := need(p, connect.PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := inventory.May(ctx, tx, p, "hosts", host, inventory.PermView); err != nil {
			return err
		}
		if err := alive(ctx, tx, host); err != nil {
			return err
		}
		var name string
		err := tx.QueryRow(ctx, `SELECT hostname FROM helpers WHERE id=$1 AND host_id IS NULL FOR UPDATE`, id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		return bind(ctx, tx, p.UserID, "helper.confirm", id, host, name)
	})
}

// bind makes a helper the one of a host. Whoever was it before is out.
func bind(ctx context.Context, tx pgx.Tx, by int64, action string, id, host int64, name string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM helpers WHERE host_id=$1 AND id<>$2`, host, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE helpers SET host_id=$2, used=true, code_name='' WHERE id=$1`, id, host); err != nil {
		return err
	}
	if err := connect.UseHelper(ctx, tx, host, true); err != nil {
		return err
	}
	return audit.Log(ctx, tx, by, action, "host", host, nil, map[string]string{"hostname": name})
}

// Remove throws a helper out: its token does not work any more. Then the
// settings count again that counted before it.
func (s *Service) Remove(ctx context.Context, p *auth.Principal, id int64) error {
	if err := need(p, connect.PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var host *int64
		err := tx.QueryRow(ctx, `SELECT host_id FROM helpers WHERE id=$1`, id).Scan(&host)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if host != nil {
			if err := inventory.May(ctx, tx, p, "hosts", *host, inventory.PermView); err != nil {
				return err
			}
		}
		return remove(ctx, tx, p.UserID, id)
	})
}

func remove(ctx context.Context, tx pgx.Tx, by, id int64) error {
	var host *int64
	var name string
	err := tx.QueryRow(ctx, `DELETE FROM helpers WHERE id=$1 RETURNING host_id, hostname`, id).Scan(&host, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if host == nil {
		return audit.Log(ctx, tx, by, "helper.refuse", "helper", id, map[string]string{"hostname": name}, nil)
	}
	if err := connect.UseHelper(ctx, tx, *host, false); err != nil {
		return err
	}
	return audit.Log(ctx, tx, by, "helper.remove", "host", *host, map[string]string{"hostname": name}, nil)
}

// ---- What the helpers themselves call ----

// About is what a helper says about its host.
type About struct {
	Hostname string `json:"hostname"`
	System   string `json:"system"`
	Version  string `json:"version"`
	Root     bool   `json:"root"`
}

func (a *About) clean() {
	a.Hostname, a.System, a.Version = probe.Clean(a.Hostname, 253), probe.Clean(a.System, 100), probe.Clean(a.Version, 50)
}

// Join trades a code for a token.
func (s *Service) Join(ctx context.Context, code string, about About, address string) (token string, err error) {
	about.clean()
	token, hash := auth.NewToken(tokenPrefix)
	return token, db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var host, by *int64
		var name string
		err := tx.QueryRow(ctx, `UPDATE helper_codes SET uses_left=uses_left-1 WHERE code_hash=$1 AND uses_left > 0 AND expires_at > now() RETURNING host_id, name, created_by`, auth.Hash(code)).Scan(&host, &name, &by)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Unauthorized("err.helper_code_used")
		}
		if err != nil {
			return err
		}
		if host == nil {
			var waiting int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM helpers WHERE host_id IS NULL`).Scan(&waiting); err != nil {
				return err
			}
			if waiting >= maxWaiting {
				return apperr.Conflict("err.helper_waiting")
			}
		}
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO helpers (token_hash, code_name, hostname, system, version, root, address) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
			hash, name, about.Hostname, about.System, about.Version, about.Root, address).Scan(&id); err != nil {
			return err
		}
		if host == nil {
			return audit.Log(ctx, tx, 0, "helper.join", "helper", id, nil, map[string]string{"hostname": about.Hostname, "address": address, "code": name})
		}
		if err := alive(ctx, tx, *host); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM helper_codes WHERE host_id=$1`, *host); err != nil {
			return err
		}
		return bind(ctx, tx, 0, "helper.join", id, *host, about.Hostname)
	})
}

// Task answers a helper that asks.
type Task struct {
	Waiting bool     `json:"waiting"` // nobody has confirmed it yet
	Check   bool     `json:"check"`
	Rest    []string `json:"rest"` // modules that read not long ago
	// Watches are the folders to read. The helper takes nothing but their names, and only in the strict form.
	Watches []probe.Watch `json:"watches"`
	// Backups are the places to look into for the last backup.
	Backups []probe.Backup `json:"backups"`
	// Texts are the folders that are a source for suggestions, in the strict form, too.
	Texts []string `json:"texts"`
}

// caller is the helper behind a token.
type caller struct {
	id   int64
	host *int64
}

func (s *Service) caller(ctx context.Context, q db.Querier, token string) (caller, error) {
	var c caller
	err := q.QueryRow(ctx, `SELECT f.id, f.host_id FROM helpers f WHERE f.token_hash=$1`, auth.Hash(token)).Scan(&c.id, &c.host)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apperr.Unauthorized("err.helper_token")
	}
	return c, err
}

// active is the host of a helper that may report.
func (s *Service) active(ctx context.Context, token string) (int64, error) {
	c, err := s.caller(ctx, s.Pool, token)
	if err != nil {
		return 0, err
	}
	if c.host == nil {
		return 0, apperr.Forbidden("err.helper_waits")
	}
	return *c.host, nil
}

// Known: the token belongs to a helper that may report.
func (s *Service) Known(ctx context.Context, token string) error {
	_, err := s.active(ctx, token)
	return err
}

// Next tells a helper whether it is time for a check.
func (s *Service) Next(ctx context.Context, token string, about About, address string) (*Task, error) {
	about.clean()
	var id int64
	var host *int64
	var due bool
	err := s.Pool.QueryRow(ctx, `UPDATE helpers f SET seen_at=now(), hostname=$2, system=$3, version=$4, root=$5, address=$6 WHERE token_hash=$1
		RETURNING id, host_id, EXISTS (SELECT 1 FROM host_checks k JOIN hosts h ON h.id=k.host_id WHERE k.host_id=f.host_id AND h.deleted_at IS NULL
			AND (k.next_at <= now() OR k.state IN ('unreachable', 'no_helper')) AND (k.lease_until IS NULL OR k.lease_until < now()))`,
		auth.Hash(token), about.Hostname, about.System, about.Version, about.Root, address).Scan(&id, &host, &due)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Unauthorized("err.helper_token")
	}
	if err != nil {
		return nil, err
	}
	out := &Task{Waiting: host == nil, Rest: []string{}, Watches: []probe.Watch{}, Texts: []string{}, Backups: []probe.Backup{}}
	if !due {
		return out, nil
	}
	e, err := connect.Resolve(ctx, s.Pool, *host)
	if err != nil {
		return nil, err
	}
	used := e.Method == "helper" && len(e.Conflicts) == 0
	if _, err := s.Pool.Exec(ctx, `UPDATE helpers SET used=$2 WHERE id=$1 AND used<>$2`, id, used); err != nil || !used {
		return out, err // the collector does it, or says why nobody does
	}
	if out.Check, err = collect.Lease(ctx, s.Pool, *host); err != nil || !out.Check {
		return out, err
	}
	if out.Rest, err = collect.Resting(ctx, s.Pool, *host); err != nil {
		return out, err
	}
	if out.Watches, err = folders.Due(ctx, s.Pool, *host); err != nil {
		return out, err
	}
	if out.Backups, err = backups.Due(ctx, s.Pool, *host); err != nil {
		return out, err
	}
	out.Texts, err = sources.DueFolders(ctx, s.Pool, *host)
	return out, err
}

// Folder takes what a helper read in a watched folder.
func (s *Service) Folder(ctx context.Context, token string, in probe.Folder) error {
	host, err := s.active(ctx, token)
	if err != nil {
		return err
	}
	f, ok := in.Checked()
	if !ok {
		return apperr.BadRequest("err.helper_report")
	}
	ok, err = collect.KeepLeased(ctx, s.Pool, host, f)
	if err == nil && !ok {
		return apperr.Conflict("err.helper_not_asked")
	}
	return err
}

// Backup takes what a helper found in a place with backups.
func (s *Service) Backup(ctx context.Context, token string, in probe.Backed) error {
	host, err := s.active(ctx, token)
	if err != nil {
		return err
	}
	b, ok := in.Checked()
	if !ok {
		return apperr.BadRequest("err.helper_report")
	}
	ok, err = collect.KeepBackupLeased(ctx, s.Pool, host, b)
	if err == nil && !ok {
		return apperr.Conflict("err.helper_not_asked")
	}
	return err
}

// Texts takes what a helper read in a folder that is a source.
func (s *Service) Texts(ctx context.Context, token string, in probe.Texts) error {
	host, err := s.active(ctx, token)
	if err != nil {
		return err
	}
	t, ok := in.Checked()
	if !ok {
		return apperr.BadRequest("err.helper_report")
	}
	ok, err = collect.KeepTextsLeased(ctx, s.Pool, host, t)
	if err == nil && !ok {
		return apperr.Conflict("err.helper_not_asked")
	}
	return err
}

// Report takes the result of one module.
func (s *Service) Report(ctx context.Context, token string, in probe.Report) error {
	host, err := s.active(ctx, token)
	if err != nil {
		return err
	}
	r, ok := in.Result()
	if !ok {
		return apperr.BadRequest("err.helper_report")
	}
	ok, err = collect.StoreLeased(ctx, s.Pool, host, r)
	if err == nil && !ok {
		return apperr.Conflict("err.helper_not_asked")
	}
	return err
}

// Done ends a check. problem: why it could not be finished.
func (s *Service) Done(ctx context.Context, token string, problem string) error {
	host, err := s.active(ctx, token)
	if err != nil {
		return err
	}
	ok, err := collect.Finish(ctx, s.Pool, host, probe.Clean(problem, 300))
	if err == nil && !ok {
		return apperr.Conflict("err.helper_not_asked")
	}
	return err
}

// Sums are the official checksums of a WordPress version. Wait: they may come soon.
type Sums struct {
	Files map[string]string `json:"files"`
	Wait  bool              `json:"wait"`
}

// Checksums returns them for a helper, which has no way to the internet of its own.
func (s *Service) Checksums(ctx context.Context, token, version, locale string) (*Sums, error) {
	if _, err := s.active(ctx, token); err != nil {
		return nil, err
	}
	if !probe.WordPressRelease(version, locale) {
		return nil, apperr.BadRequest("err.helper_report")
	}
	files, wait, err := collect.Checksums(ctx, s.Pool, version, locale)
	return &Sums{files, wait}, err
}

// PluginSums are the official checksums of a plugin for WordPress. Wait: they may come soon.
type PluginSums struct {
	Files probe.PluginFiles `json:"files"`
	Wait  bool              `json:"wait"`
}

// PluginChecksums returns them for a helper.
func (s *Service) PluginChecksums(ctx context.Context, token string, p probe.Plugin) (*PluginSums, error) {
	if _, err := s.active(ctx, token); err != nil {
		return nil, err
	}
	if !p.Released() {
		return nil, apperr.BadRequest("err.helper_report")
	}
	files, wait, err := collect.PluginChecksums(ctx, s.Pool, p)
	return &PluginSums{files, wait}, err
}

// Leave: the helper is being uninstalled.
func (s *Service) Leave(ctx context.Context, token string) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		c, err := s.caller(ctx, tx, token)
		if err != nil {
			return err
		}
		return remove(ctx, tx, 0, c.id)
	})
}

// Purge forgets codes nobody can use any more.
func (s *Service) Purge(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM helper_codes WHERE expires_at < now() OR uses_left = 0`)
	if err == nil {
		_, err = s.Pool.Exec(ctx, `DELETE FROM outpost_tickets WHERE expires_at < now()`)
	}
	return err
}
