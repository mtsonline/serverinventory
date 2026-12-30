package warn

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/backups"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
)

// Warning as people see it.
type Warning struct {
	ID         int64           `json:"id"`
	HostID     int64           `json:"host_id"`
	HostName   string          `json:"host_name"`
	Rule       string          `json:"rule"`
	Subject    string          `json:"subject"` // e.g. the file system
	Level      int             `json:"level"`   // 1 soft, 2 hard, 3 critical
	Value      float64         `json:"value"`   // in the unit of the rule
	Detail     json.RawMessage `json:"detail"`
	Since      time.Time       `json:"since"`     // it has been so since then
	Raised     time.Time       `json:"raised_at"` // it has been a warning since then
	Resolved   *time.Time      `json:"resolved_at"`
	Acked      *time.Time      `json:"acked_at"`
	AckedBy    string          `json:"acked_by"`
	Muted      bool            `json:"muted"`
	MutedUntil *time.Time      `json:"muted_until"` // nil with muted: without an end
	MutedBy    string          `json:"muted_by"`
	Note       string          `json:"note"`
	CanHandle  bool            `json:"can_handle"`
}

// Filter of the warnings.
type Filter struct {
	State string // open (default), new (not acknowledged), acked, muted, resolved
	Level int    // at least
	Only  bool   // exactly this level
	Rule  string
	Host  int64
	// Network and List: of the host.
	Network, List int64
	Page, Limit   int
}

const warningsFrom = `warnings w JOIN hosts h ON h.id=w.host_id`

func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	state, ok := states[f.State]
	if _, known := rule(f.Rule); !ok || f.Rule != "" && !known || f.Level < 0 || f.Level > Critical {
		return "", nil, apperr.BadRequest("err.filter")
	}
	c := Seeable(p) + ` AND ` + state + ` AND w.level >= @level AND (@rule = '' OR w.rule = @rule) AND (@host = 0 OR w.host_id = @host)`
	if f.Only {
		c += ` AND w.level = @level`
	}
	if f.Network != 0 {
		c += ` AND h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND ` + inventory.NetworksWith(p, inventory.PermView) + `)`
	}
	if f.List != 0 {
		c += ` AND h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND ` + inventory.ListsWith(p, inventory.PermView) + `)`
	}
	return c, inventory.Args(p, pgx.NamedArgs{"level": f.Level, "rule": f.Rule, "host": f.Host, "network": f.Network, "list": f.List}), nil
}

// Page of warnings, the most urgent first.
type Page struct {
	Warnings []Warning `json:"warnings"`
	Total    int       `json:"total"`
	Page     int       `json:"page"`
	Limit    int       `json:"limit"`
}

const pageSize = 50

// muted: 'infinity' has no end.
const muted = `coalesce(w.muted_until > now(), false)`

var states = map[string]string{
	"":         `w.resolved_at IS NULL AND NOT ` + muted,
	"open":     `w.resolved_at IS NULL AND NOT ` + muted,
	"new":      `w.resolved_at IS NULL AND NOT ` + muted + ` AND w.acked_at IS NULL`,
	"acked":    `w.resolved_at IS NULL AND NOT ` + muted + ` AND w.acked_at IS NOT NULL`,
	"muted":    `w.resolved_at IS NULL AND ` + muted,
	"resolved": `w.resolved_at IS NOT NULL`,
}

// Seeable is the condition that the person may see the warning w of the host h.
// It needs inventory.Args.
func Seeable(p *auth.Principal) string {
	return `w.level > 0 AND h.deleted_at IS NULL AND ` + inventory.HostsWith(p, inventory.PermView) + ` AND ` + inventory.HostsWith(p, PermView)
}

// List returns warnings.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	if f.Limit == 0 {
		f.Limit = pageSize
	}
	if f.Page < 1 || f.Page > 1_000_000 {
		f.Page = 1
	}
	from := ` FROM ` + warningsFrom + ` WHERE ` + where
	a["offset"], a["limit"] = (f.Page-1)*f.Limit, f.Limit
	out := &Page{Page: f.Page, Limit: f.Limit}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*)`+from, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	order := `w.level DESC, w.raised_at DESC, w.id DESC`
	if f.State == "resolved" {
		order = `w.resolved_at DESC, w.id DESC`
	}
	rows, err := s.Pool.Query(ctx, `SELECT w.id, w.host_id, h.name::text, w.rule, w.subject, w.level, w.value, w.detail, w.since, w.raised_at, w.resolved_at,
		w.acked_at, coalesce((SELECT name FROM users WHERE id=w.acked_by), ''), `+muted+`, CASE WHEN isfinite(w.muted_until) THEN w.muted_until END,
		coalesce((SELECT name FROM users WHERE id=w.muted_by), ''), w.note, `+inventory.HostsWith(p, PermHandle)+from+` ORDER BY `+order+` LIMIT @limit OFFSET @offset`, a)
	if err != nil {
		return nil, err
	}
	out.Warnings, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Warning])
	if out.Warnings == nil {
		out.Warnings = []Warning{}
	}
	return out, err
}

// Event is one entry in the history of a warning.
type Event struct {
	Kind  string    `json:"kind"` // raised, higher, lower, more, resolved, unmuted
	Level int       `json:"level"`
	At    time.Time `json:"at"`
}

// Events returns the history of a warning, oldest first.
func (s *Service) Events(ctx context.Context, p *auth.Principal, id int64) ([]Event, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	var ok bool
	if err := s.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM warnings w JOIN hosts h ON h.id=w.host_id WHERE w.id=@id AND `+Seeable(p)+`)`, inventory.Args(p, pgx.NamedArgs{"id": id})).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, apperr.NotFound("err.not_found")
	}
	rows, err := s.Pool.Query(ctx, `SELECT kind, level, at FROM warning_events WHERE warning_id=$1 ORDER BY id LIMIT 500`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Event])
	if out == nil {
		out = []Event{}
	}
	return out, err
}

// Summary counts what a person sees.
type Summary struct {
	Hosts struct { // by the highest level nobody has muted
		OK       int `json:"ok"`
		Soft     int `json:"soft"`
		Hard     int `json:"hard"`
		Critical int `json:"critical"`
		Unknown  int `json:"unknown"` // no warning, but not everything could be checked
	} `json:"hosts"`
	New   int `json:"new"` // open warnings nobody has acknowledged
	Acked int `json:"acked"`
	Muted int `json:"muted"`
}

// Summary returns the numbers for the start page.
func (s *Service) Summary(ctx context.Context, p *auth.Principal) (*Summary, error) {
	if !p.HasSomewhere(PermView) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	var o Summary
	a := inventory.Args(p, nil)
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE x.level=0 AND x.unknown='{}'), count(*) FILTER (WHERE x.level=1), count(*) FILTER (WHERE x.level=2),
		count(*) FILTER (WHERE x.level=3), count(*) FILTER (WHERE x.level=0 AND x.unknown<>'{}') FROM host_health x JOIN hosts h ON h.id=x.host_id
		WHERE h.deleted_at IS NULL AND `+inventory.HostsWith(p, inventory.PermView)+` AND `+inventory.HostsWith(p, PermView), a).
		Scan(&o.Hosts.OK, &o.Hosts.Soft, &o.Hosts.Hard, &o.Hosts.Critical, &o.Hosts.Unknown); err != nil {
		return nil, err
	}
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE NOT `+muted+` AND w.acked_at IS NULL), count(*) FILTER (WHERE NOT `+muted+` AND w.acked_at IS NOT NULL), count(*) FILTER (WHERE `+muted+`)
		FROM warnings w JOIN hosts h ON h.id=w.host_id WHERE w.resolved_at IS NULL AND `+Seeable(p), a).Scan(&o.New, &o.Acked, &o.Muted)
	return &o, err
}

// OpenByLevel counts the open warnings the person sees that nobody has muted.
func OpenByLevel(ctx context.Context, q db.Querier, p *auth.Principal) (out [Critical + 1]int, err error) {
	if !p.HasSomewhere(PermView) {
		return out, nil
	}
	rows, err := q.Query(ctx, `SELECT w.level, count(*) FROM warnings w JOIN hosts h ON h.id=w.host_id WHERE `+states["open"]+` AND `+Seeable(p)+` GROUP BY w.level`, inventory.Args(p, nil))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var level, n int
		if err := rows.Scan(&level, &n); err != nil {
			return out, err
		}
		out[level] = n
	}
	return out, rows.Err()
}

// Handling is what a person does with warnings.
type Handling struct {
	IDs    []int64    `json:"ids"`
	Action string     `json:"action"` // ack, unack, mute, unmute
	Until  *time.Time `json:"until"`  // for mute; nil: without an end
	Note   string     `json:"note"`   // the reason; needed to mute
}

// Handle acknowledges or mutes open warnings: all or none.
func (s *Service) Handle(ctx context.Context, p *auth.Principal, in Handling) error {
	if !p.HasSomewhere(PermHandle) {
		return apperr.Forbidden("err.forbidden")
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	note, err := inventory.Line(in.Note, 500, in.Action != "mute", "err.warning_note")
	if err != nil {
		return err
	}
	set := map[string]string{
		"ack":    `acked_at=now(), acked_by=@uid, note=@note`,
		"unack":  `acked_at=NULL, acked_by=NULL, note=''`,
		"mute":   `muted_until=coalesce(@until::timestamptz, 'infinity'), muted_by=@uid, note=@note`,
		"unmute": `muted_until=NULL, muted_by=NULL, note=''`,
	}[in.Action]
	if set == "" {
		return apperr.BadRequest("err.warning_action")
	}
	if in.Action == "mute" && in.Until != nil && (in.Until.Before(time.Now()) || in.Until.After(time.Now().AddDate(10, 0, 0))) {
		return apperr.BadRequest("err.warning_until")
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs)))
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		// first the host, then the warning: in the same order as the judge
		if _, err := tx.Exec(ctx, `SELECT 1 FROM host_health WHERE host_id IN (SELECT host_id FROM warnings WHERE id = ANY($1)) ORDER BY host_id FOR UPDATE`, ids); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `UPDATE warnings w SET `+set+` FROM hosts h WHERE h.id=w.host_id AND w.id = ANY(@ids) AND w.resolved_at IS NULL AND `+Seeable(p)+` AND `+
			inventory.HostsWith(p, PermHandle)+` RETURNING w.host_id, w.rule, w.subject`, inventory.Args(p, pgx.NamedArgs{"ids": ids, "note": note, "until": in.Until}))
		if err != nil {
			return err
		}
		type done struct {
			Host    int64
			Rule    string
			Subject string
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[done])
		if err != nil {
			return err
		}
		if len(list) != len(ids) { // resolved meanwhile, or not this person's
			return apperr.Conflict("err.warning_gone")
		}
		for _, d := range list {
			if err := audit.Log(ctx, tx, p.UserID, "warning."+in.Action, "host", d.Host, nil, map[string]any{"rule": d.Rule, "subject": d.Subject, "until": in.Until, "note": note}); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE host_health SET due_at=now() WHERE host_id IN (SELECT host_id FROM warnings WHERE id = ANY($1))`, ids)
		return err
	})
}

// HostHealth is the state of one host with its open warnings.
type HostHealth struct {
	Level   int        `json:"level"`
	Unknown []string   `json:"unknown"` // why it does not count as in order: new, off, check, old, updates, disk, certificate, wordpress, containers, folders
	Judged  *time.Time `json:"judged_at"`
	Pending bool       `json:"pending"` // something changed, it is judged again within seconds
}

// Health returns the state of a host.
func (s *Service) Health(ctx context.Context, p *auth.Principal, id int64) (*HostHealth, error) {
	if err := inventory.May(ctx, s.Pool, p, "hosts", id, PermView); err != nil {
		return nil, err
	}
	var o HostHealth
	err := s.Pool.QueryRow(ctx, `SELECT level, unknown, judged_at, due_at <= now() FROM host_health WHERE host_id=$1`, id).Scan(&o.Level, &o.Unknown, &o.Judged, &o.Pending)
	return &o, err
}

// Setting are the thresholds of one rule at one place.
type Setting struct {
	Rule
	Own  bool   `json:"own"`  // set right here
	From string `json:"from"` // here, global, area (a list or network around the host) or default
}

var columns = map[string]string{"hosts": "host_id", "lists": "list_id", "networks": "network_id"}

func (s *Service) mayRules(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, perm string) error {
	if kind == "" {
		if !p.Has(perm) {
			return apperr.Forbidden("err.forbidden")
		}
		return nil
	}
	return inventory.May(ctx, q, p, kind, id, perm)
}

func own(ctx context.Context, q db.Querier, kind string, id int64) (map[string]Thresholds, error) {
	where := `num_nonnulls(s.host_id, s.list_id, s.network_id) = 0 AND $1 = 0`
	if c := columns[kind]; c != "" {
		where = `s.` + c + ` = $1`
	}
	rows, err := q.Query(ctx, `SELECT `+ruleCols+` FROM warning_settings s WHERE `+where, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Thresholds{}
	for rows.Next() {
		var r string
		var t Thresholds
		if err := rows.Scan(&r, &t.Enabled, &t.Soft, &t.Hard, &t.Critical); err != nil {
			return nil, err
		}
		out[r] = t
	}
	return out, rows.Err()
}

// Settings returns all rules at a place: what is set there, and otherwise
// what counts there without it (for a host exactly, for a list or network the
// thresholds for everywhere).
func (s *Service) Settings(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Setting, error) {
	if err := s.mayRules(ctx, s.Pool, p, kind, id, PermView); err != nil {
		return nil, err
	}
	here, err := own(ctx, s.Pool, kind, id)
	if err != nil {
		return nil, err
	}
	global, err := own(ctx, s.Pool, "", 0)
	if err != nil {
		return nil, err
	}
	effective := ruleSet{}
	if kind == "hosts" {
		if effective, err = loadRules(ctx, s.Pool, []int64{id}); err != nil {
			return nil, err
		}
	}
	on, err := backups.On(ctx, s.Pool)
	if err != nil {
		return nil, err
	}
	out := []Setting{}
	for _, r := range Rules {
		if !on && strings.HasPrefix(r.ID, "backup") { // nobody looks after them
			continue
		}
		x := Setting{Rule: r, From: "default"}
		if t, ok := global[r.ID]; ok {
			x.Thresholds, x.From, x.Own = t, "global", kind == ""
		}
		if t, ok := effective.hosts[id][r.ID]; ok { // no names: the person may not see that list or network
			x.Thresholds, x.From = t, "area"
		}
		if t, ok := here[r.ID]; ok && kind != "" {
			x.Thresholds, x.From, x.Own = t, "here", true
		}
		out = append(out, x)
	}
	return out, nil
}

// SaveSetting sets the thresholds of a rule at a place; nil takes them away again.
func (s *Service) SaveSetting(ctx context.Context, p *auth.Principal, kind string, id int64, ruleID string, in *Thresholds) error {
	r, ok := rule(ruleID)
	if !ok {
		return apperr.NotFound("err.not_found")
	}
	if in != nil {
		if r.Unit == "own" { // only on or off: the level is set elsewhere
			on := in.Enabled
			in = &r.Thresholds
			in.Enabled = on
		}
		var last *float64
		for _, v := range in.steps() {
			if v == nil {
				continue
			}
			// every higher level later; for what is left, earlier
			if *v < 0 || *v > r.Max || *v != float64(int64(*v)) || last != nil && (*v == *last || (*v < *last) != (r.Unit == "left")) {
				return apperr.BadRequest("err.warning_rule")
			}
			last = v
		}
		if in.Enabled && last == nil {
			return apperr.BadRequest("err.warning_rule")
		}
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.mayRules(ctx, tx, p, kind, id, PermRules); err != nil {
			return err
		}
		all, err := own(ctx, tx, kind, id)
		if err != nil {
			return err
		}
		var before any
		if t, ok := all[ruleID]; ok {
			before = t
		}
		var ids [3]*int64
		if i := slices.Index([]string{"hosts", "lists", "networks"}, kind); i >= 0 {
			ids[i] = &id
		}
		var after any
		if in == nil {
			_, err = tx.Exec(ctx, `DELETE FROM warning_settings WHERE rule=$1 AND host_id IS NOT DISTINCT FROM $2 AND list_id IS NOT DISTINCT FROM $3 AND network_id IS NOT DISTINCT FROM $4`, ruleID, ids[0], ids[1], ids[2])
		} else {
			after = in
			_, err = tx.Exec(ctx, `INSERT INTO warning_settings (rule, host_id, list_id, network_id, enabled, soft, hard, critical) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
				ON CONFLICT (rule, host_id, list_id, network_id) DO UPDATE SET enabled=$5, soft=$6, hard=$7, critical=$8`, ruleID, ids[0], ids[1], ids[2], in.Enabled, in.Soft, in.Hard, in.Critical)
		}
		if err != nil {
			return err
		}
		entity := "settings"
		if kind != "" {
			entity = inventory.Entity(kind)
		}
		return audit.Log(ctx, tx, p.UserID, "warning.rule", entity, id, map[string]any{"rule": ruleID, "thresholds": before}, map[string]any{"rule": ruleID, "thresholds": after})
	})
}
