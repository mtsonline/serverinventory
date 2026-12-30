package inventory

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/words"
)

// Host is one server of the inventory.
type Host struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Address     string     `json:"address"`
	IP          string     `json:"ip"` // '' while the name cannot be resolved
	Description string     `json:"description"`
	Tags        []string   `json:"tags"`
	Created     time.Time  `json:"created_at"`
	Updated     time.Time  `json:"updated_at"`
	Deleted     *time.Time `json:"deleted_at"`
	Lists       []Ref      `json:"lists"`   // only lists the person may see
	Network     *Ref       `json:"network"` // the smallest network around it (that the person may see)
	Comments    int        `json:"comments"`
	Responsible bool       `json:"responsible"` // somebody is responsible, set here or taken from a list or network
	State       string     `json:"state"`       // how the last check ended
	Checked     *time.Time `json:"checked_at"`
	OS          string     `json:"os"`
	Support     string     `json:"support"` // of the operating system: ok, soon, ended, unknown
	SupportEnds *string    `json:"support_ends"`
	Updates     *int64     `json:"updates"`  // missing ones; nil: not known
	Security    *int64     `json:"security"` // of these for security; nil: not known
	Flaws       *int64     `json:"flaws"`    // known ones in its packages with a correction; nil: not compared
	FlawsOpen   *int64     `json:"flaws_open"`
	Level       *int       `json:"level"`   // highest open warning: 0 none, 1 soft, 2 hard, 3 critical; nil: the person may not see warnings
	Unknown     []string   `json:"unknown"` // why it does not count as in order although there is no warning
	CanEdit     bool       `json:"can_edit"`
	CanComment  bool       `json:"can_comment"`
	Test        bool       `json:"test"` // a test system: does not count for data protection
}

// HostInput is what a person sends to create or change a host.
type HostInput struct {
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	Lists       []int64  `json:"lists"`
}

var hostName = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)

// CleanAddress checks a DNS name or an IP address and writes it one way.
func CleanAddress(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if ip, err := netip.ParseAddr(strings.Trim(s, "[]")); err == nil {
		ip = ip.Unmap()
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return "", apperr.BadRequest("err.host_address")
		}
		return ip.String(), nil
	}
	s = strings.TrimSuffix(s, ".")
	// only digits and dots: a mistyped IP address, not a name
	if len(s) > 253 || !hostName.MatchString(s) || strings.Trim(s, "0123456789.") == "" {
		return "", apperr.BadRequest("err.host_address")
	}
	return s, nil
}

// CleanTags writes tags one way (lower case, sorted, each once).
func CleanTags(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		t, err := line(strings.ToLower(t), 50, true, "err.host_tags")
		if err != nil || strings.ContainsAny(t, ",;") {
			return nil, apperr.BadRequest("err.host_tags")
		}
		if t != "" && !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	if len(out) > 50 {
		return nil, apperr.BadRequest("err.host_tags")
	}
	slices.Sort(out)
	return out, nil
}

func (in *HostInput) clean() error {
	var err error
	if in.Address, err = CleanAddress(in.Address); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.Address
	}
	if in.Name, err = line(in.Name, 200, false, "err.host_name"); err != nil {
		return err
	}
	if in.Description, err = text(in.Description, 2000, true, "err.description"); err != nil {
		return err
	}
	in.Tags, err = CleanTags(in.Tags)
	return err
}

// Filter narrows the hosts. Empty fields do not filter.
type Filter struct {
	Search      string // part of the name, address, description or a tag
	Network     int64  // inside this network; -1: in none of the known networks
	List        int64  // member of this list; -1: in no list
	Tag         string
	State       string // how the last check ended; "trouble": everything but ok, partial, new and off
	OS          string // "none": not known
	Support     string // of the operating system
	Expires     string // day on which the support of the operating system ends
	Update      string // lacks this package
	Updates     string // any, security, normal (only others), none, unknown
	Flaws       string // known ones in its packages: fixed (with a correction), none, unknown
	Backup      string // what is known about its backup: bad, unread, ok, stated (nobody checks it), none
	Flaw        string // this one is on it, in its packages, a container or a WordPress
	App         string // has this application, AppVersion: in this version or a series of it ("10" is also 10.6)
	AppVersion  string
	Site        string // has a website of this kind
	Level       string // ok, soft, hard, critical, unknown; "warning": any of the three
	Contact     int64  // this contact is responsible; -1: nobody is
	Test        string // yes, no
	Trash       bool
	Sort        string // name (default), address, created, updated; with a leading "-" descending
	Page, Limit int
}

// Page of hosts.
type Page struct {
	Hosts []Host `json:"hosts"`
	Total int    `json:"total"`
	Page  int    `json:"page"`
	Limit int    `json:"limit"`
}

// permWarnings: declared by package warn.
const permWarnings = "warnings.view"

var levels = map[string]string{"ok": `level=0 AND unknown='{}'`, "soft": `level=1`, "hard": `level=2`, "critical": `level=3`, "warning": `level > 0`, "unknown": `level=0 AND unknown<>'{}'`}

// Limits a page may have.
var Limits = []int{25, 50, 100, 250}

var sorts = map[string]string{
	"name": "h.name", "address": "h.ip %s NULLS LAST, h.address", "created": "h.created_at", "updated": "h.updated_at",
	"updates": "(SELECT updates FROM host_checks WHERE host_id=h.id) %s NULLS LAST, h.id", "security": "(SELECT security FROM host_checks WHERE host_id=h.id) %s NULLS LAST, h.id",
	"flaws":   "(SELECT flaws_fixed FROM host_packages WHERE host_id=h.id AND compared_at IS NOT NULL) %s NULLS LAST, h.id",
	"support": "(SELECT r.ends_on FROM host_checks k, release_of(k.os_product, k.os_version) r WHERE k.host_id=h.id) %s NULLS LAST, h.id",
	"os":      "(SELECT os FROM host_checks WHERE host_id=h.id)", "level": "", "checked": "(SELECT finished_at FROM host_checks WHERE host_id=h.id) %s NULLS LAST, h.id",
}

func (f Filter) order(p *auth.Principal) (string, error) {
	key, desc := strings.CutPrefix(f.Sort, "-")
	if key == "" {
		key = "name"
	}
	col, ok := sorts[key]
	if !ok {
		return "", apperr.BadRequest("err.sort")
	}
	if key == "level" { // the order must not tell what a person may not see
		col = `(SELECT CASE WHEN ` + hostsWith(p, permWarnings) + ` THEN level * 10 + least(cardinality(unknown), 1) ELSE -1 END FROM host_health WHERE host_id=h.id)`
	}
	dir := "ASC"
	if desc {
		dir = "DESC"
	}
	return strings.ReplaceAll(col, "%s", dir) + " " + dir + ", h.id " + dir, nil
}

// withDuty selects the hosts somebody is responsible for, directly or through a list or network; and narrows it.
// The set is found once and not again for every host: that would take minutes with thousands of them.
func withDuty(and string) string {
	return `SELECT d.host_id FROM duties d WHERE d.host_id IS NOT NULL` + and + `
		UNION ALL SELECT m.host_id FROM duties d JOIN host_list_members m ON m.list_id=d.list_id WHERE true` + and + `
		UNION ALL SELECT dh.id FROM duties d JOIN networks dn ON dn.id=d.network_id JOIN hosts dh ON dh.ip <<= dn.cidr WHERE true` + and
}

// noDuty: nobody is responsible for host h.
func noDuty() string {
	return `NOT EXISTS (SELECT 1 FROM (` + withDuty("") + `) du WHERE du.host_id=h.id)`
}

// hasDuty: the same for a page of hosts, each looked up on its own.
const hasDuty = `(EXISTS (SELECT 1 FROM duties d WHERE d.host_id=h.id)
	OR EXISTS (SELECT 1 FROM host_list_members m JOIN duties d ON d.list_id=m.list_id WHERE m.host_id=h.id)
	OR EXISTS (SELECT 1 FROM networks dn JOIN duties d ON d.network_id=dn.id WHERE h.ip <<= dn.cidr))`

// where builds the condition for the hosts a person sees with this filter.
func (f Filter) where(p *auth.Principal) (string, pgx.NamedArgs, error) {
	c := []string{hostsWith(p, PermView), `h.deleted_at IS NULL`}
	a := pgx.NamedArgs{}
	if f.Trash {
		c[1] = `h.deleted_at IS NOT NULL AND ` + hostsWith(p, PermEdit)
	}
	if len(f.Search) > 200 {
		return "", nil, apperr.BadRequest("err.search")
	}
	for i, w := range strings.Fields(strings.ToLower(f.Search)) { // every word somewhere
		k := "q" + strconv.Itoa(i)
		a[k] = "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(w) + "%"
		if flawID.MatchString(w) { // the number of a flaw: where it is
			a[k] = strings.ToUpper(w)
			c = append(c, withFlaw("@"+k))
			continue
		}
		c = append(c, `lower(concat_ws(' ', h.name::text, h.address, host(h.ip), h.description, array_to_string(h.tags, ' ')) COLLATE "default") LIKE @`+k)
	}
	switch {
	case f.Network > 0:
		a["network"] = f.Network
		c = append(c, `h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id=@network AND `+networksWith(p, PermView)+`)`)
	case f.Network < 0:
		c = append(c, `NOT EXISTS (SELECT 1 FROM networks n WHERE h.ip <<= n.cidr)`)
	}
	switch {
	case f.List > 0:
		a["list"] = f.List
		c = append(c, `h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id WHERE l.id=@list AND `+listsWith(p, PermView)+`)`)
	case f.List < 0:
		c = append(c, `NOT EXISTS (SELECT 1 FROM host_list_members lm WHERE lm.host_id=h.id)`)
	}
	if f.Tag != "" {
		a["tag"] = strings.ToLower(f.Tag)
		c = append(c, `h.tags @> ARRAY[@tag::text]`)
	}
	if cond, err := testWhere(f.Test, "hosts", "h"); err != nil {
		return "", nil, err
	} else if cond != "" {
		c = append(c, cond)
	}
	if f.State == "trouble" {
		c = append(c, `h.id IN (SELECT host_id FROM host_checks WHERE state NOT IN ('ok', 'partial', 'new', 'off'))`)
	} else if f.State != "" {
		a["state"] = f.State
		c = append(c, `h.id IN (SELECT host_id FROM host_checks WHERE state=@state)`)
	}
	if f.OS == "none" {
		c = append(c, `h.id IN (SELECT host_id FROM host_checks WHERE os='')`)
	} else if f.OS != "" {
		a["os"] = f.OS
		c = append(c, `h.id IN (SELECT host_id FROM host_checks WHERE os=@os)`)
	}
	if f.Support != "" {
		a["support"] = f.Support
		c = append(c, `h.id IN (SELECT k.host_id FROM host_checks k LEFT JOIN LATERAL release_of(k.os_product, k.os_version) r ON true WHERE `+support("''")+` = @support)`)
	}
	if f.Expires != "" {
		day, err := time.Parse(time.DateOnly, f.Expires)
		if err != nil {
			return "", nil, apperr.BadRequest("err.filter")
		}
		a["expires"] = day
		c = append(c, `h.id IN (SELECT k.host_id FROM host_checks k, release_of(k.os_product, k.os_version) r WHERE r.ends_on = @expires::date)`)
	}
	if f.Update != "" {
		a["update"] = f.Update
		c = append(c, `h.id IN (SELECT host_id FROM host_updates WHERE name=@update)`)
	}
	if f.Updates != "" {
		cond, ok := map[string]string{"any": `updates > 0`, "security": `security > 0`, "normal": `updates > 0 AND coalesce(security, 0) = 0`, "none": `updates = 0`, "unknown": `updates IS NULL`}[f.Updates]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, `h.id IN (SELECT host_id FROM host_checks WHERE `+cond+`)`)
	}
	if f.Flaws != "" {
		cond, ok := map[string]string{"fixed": `h.id IN (SELECT host_id FROM host_packages WHERE compared_at IS NOT NULL AND flaws_fixed > 0)`,
			"none": `h.id IN (SELECT host_id FROM host_packages WHERE compared_at IS NOT NULL AND flaws_fixed = 0)`, "unknown": `h.id NOT IN (SELECT host_id FROM host_packages WHERE compared_at IS NOT NULL)`}[f.Flaws]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, cond)
	}
	if f.Backup != "" {
		const bad, open = `(SELECT covers_id FROM host_backups WHERE state IN ('failed', 'missing', 'none', 'late', 'gone'))`, `(SELECT b.covers_id FROM host_backups b WHERE backup_state(b) IN ('new', 'unread'))`
		cond, ok := map[string]string{"bad": `h.id IN ` + bad, "unread": `h.id IN ` + open + ` AND h.id NOT IN ` + bad, "stated": `h.id IN (SELECT covers_id FROM host_backups GROUP BY 1 HAVING bool_and(state='stated'))`,
			"ok": `h.id IN (SELECT covers_id FROM host_backups WHERE state='ok') AND h.id NOT IN ` + bad + ` AND h.id NOT IN ` + open, "none": `h.id NOT IN (SELECT covers_id FROM host_backups)`}[f.Backup]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, cond, HostsWith(p, PermBackups))
	}
	if f.Flaw != "" {
		a["flaw"] = f.Flaw
		c = append(c, withFlaw("@flaw"))
	}
	if f.App != "" {
		a["app"], a["app_version"] = f.App, f.AppVersion
		c = append(c, `h.id IN (SELECT host_id FROM apps WHERE gone_at IS NULL AND name=@app AND `+inSeries("version", "@app_version")+`)`)
	}
	if f.Site != "" {
		a["site"] = f.Site
		c = append(c, `h.id IN (SELECT host_id FROM sites WHERE gone_at IS NULL AND kind=@site)`)
	}
	if f.Level != "" {
		cond, ok := levels[f.Level]
		if !ok {
			return "", nil, apperr.BadRequest("err.filter")
		}
		c = append(c, hostsWith(p, permWarnings), `h.id IN (SELECT host_id FROM host_health WHERE `+cond+`)`)
	}
	switch {
	case f.Contact > 0: // who is responsible is personal data
		a["contact"] = f.Contact
		c = append(c, hostsWith(p, PermContactsRead), `h.id IN (`+withDuty(` AND d.contact_id=@contact`)+`)`)
	case f.Contact < 0:
		c = append(c, noDuty())
	}
	return strings.Join(c, "\n\t\tAND "), args(p, a), nil
}

// hostCols: the columns of Host for the alias h.
func hostCols(p *auth.Principal) string {
	return `h.id, h.name::text, h.address, coalesce(host(h.ip), ''), h.description, h.tags, h.created_at, h.updated_at, h.deleted_at,
		coalesce((SELECT json_agg(json_build_object('id', l.id, 'name', l.name) ORDER BY lower(l.name)) FROM host_list_members lm JOIN host_lists l ON l.id=lm.list_id
			WHERE lm.host_id=h.id AND ` + listsWith(p, PermView) + `), '[]'),
		(SELECT json_build_object('id', n.id, 'name', n.name, 'cidr', n.cidr::text) FROM networks n
			WHERE h.ip <<= n.cidr AND ` + networksWith(p, PermView) + ` ORDER BY masklen(n.cidr) DESC LIMIT 1),
		(SELECT count(*) FROM comments c WHERE c.host_id=h.id),
		` + hasDuty + `, (SELECT state FROM host_checks WHERE host_id=h.id), (SELECT finished_at FROM host_checks WHERE host_id=h.id), (SELECT os FROM host_checks WHERE host_id=h.id),
		(SELECT ` + support("''") + ` FROM host_checks k LEFT JOIN LATERAL release_of(k.os_product, k.os_version) r ON true WHERE k.host_id=h.id),
		(SELECT r.ends_on::text FROM host_checks k, release_of(k.os_product, k.os_version) r WHERE k.host_id=h.id),
		(SELECT updates FROM host_checks WHERE host_id=h.id), (SELECT security FROM host_checks WHERE host_id=h.id),
		(SELECT flaws_fixed FROM host_packages WHERE host_id=h.id AND compared_at IS NOT NULL), (SELECT flaws_open FROM host_packages WHERE host_id=h.id AND compared_at IS NOT NULL),
		CASE WHEN ` + hostsWith(p, permWarnings) + ` THEN (SELECT level FROM host_health WHERE host_id=h.id) END,
		CASE WHEN ` + hostsWith(p, permWarnings) + ` THEN (SELECT unknown FROM host_health WHERE host_id=h.id) ELSE '{}' END,
		` + hostsWith(p, PermEdit) + `, ` + hostsWith(p, PermComment) + `, h.test`
}

func scanHost(r pgx.CollectableRow) (Host, error) {
	var h Host
	err := r.Scan(&h.ID, &h.Name, &h.Address, &h.IP, &h.Description, &h.Tags, &h.Created, &h.Updated, &h.Deleted, &h.Lists, &h.Network,
		&h.Comments, &h.Responsible, &h.State, &h.Checked, &h.OS, &h.Support, &h.SupportEnds, &h.Updates, &h.Security, &h.Flaws, &h.FlawsOpen, &h.Level, &h.Unknown, &h.CanEdit, &h.CanComment, &h.Test)
	return h, err
}

// Hosts lists the hosts the person may see.
func (s *Service) Hosts(ctx context.Context, p *auth.Principal, f Filter) (*Page, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Page < 1 || f.Page > 1_000_000 {
		f.Page = 1
	}
	if !slices.Contains(Limits, f.Limit) {
		return nil, apperr.BadRequest("err.limit")
	}
	order, err := f.order(p)
	if err != nil {
		return nil, err
	}
	where, a, err := f.where(p)
	if err != nil {
		return nil, err
	}
	out := &Page{Page: f.Page, Limit: f.Limit}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM hosts h WHERE `+where, a).Scan(&out.Total); err != nil {
		return nil, err
	}
	a["limit"], a["offset"] = f.Limit, (f.Page-1)*f.Limit
	// first the page, then what is shown for its rows
	rows, err := s.Pool.Query(ctx, `SELECT `+hostCols(p)+` FROM hosts h WHERE h.id IN (
		SELECT h.id FROM hosts h WHERE `+where+` ORDER BY `+order+` LIMIT @limit OFFSET @offset) ORDER BY `+order, a)
	if err != nil {
		return nil, err
	}
	if out.Hosts, err = pgx.CollectRows(rows, scanHost); err != nil {
		return nil, err
	}
	if out.Hosts == nil {
		out.Hosts = []Host{}
	}
	return out, nil
}

func (s *Service) host(ctx context.Context, q db.Querier, p *auth.Principal, id int64) (*Host, error) {
	rows, err := q.Query(ctx, `SELECT `+hostCols(p)+` FROM hosts h WHERE h.id=@id AND `+hostsWith(p, PermView), args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	h, err := pgx.CollectExactlyOneRow(rows, scanHost)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && h.Deleted != nil && !h.CanEdit {
		return nil, apperr.NotFound("err.not_found")
	}
	if err != nil {
		return nil, err
	}
	return &h, nil
}

// Host returns one host.
func (s *Service) Host(ctx context.Context, p *auth.Principal, id int64) (*Host, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	return s.host(ctx, s.Pool, p, id)
}

// setLists makes the host a member of exactly these lists. Lists the person
// may not change stay as they are; adding one of them is refused: a list can
// give access to its hosts.
func setLists(ctx context.Context, tx pgx.Tx, p *auth.Principal, host int64, lists []int64) error {
	a := args(p, pgx.NamedArgs{"host": host, "lists": lists})
	var bad bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest(@lists::bigint[]) x WHERE x NOT IN (SELECT l.id FROM host_lists l WHERE `+listsWith(p, PermEdit)+`)
		AND x NOT IN (SELECT list_id FROM host_list_members WHERE host_id=@host))`, a).Scan(&bad); err != nil {
		return err
	}
	if bad {
		return apperr.Forbidden("err.list_edit")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM host_list_members WHERE host_id=@host AND list_id <> ALL(@lists)
		AND list_id IN (SELECT l.id FROM host_lists l WHERE `+listsWith(p, PermEdit)+`)`, a); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO host_list_members (list_id, host_id) SELECT DISTINCT x, @host::bigint FROM unnest(@lists::bigint[]) x ON CONFLICT DO NOTHING`, a)
	return err
}

// audited is what the change log keeps of a host.
func (h *Host) audited() map[string]any {
	lists := []string{}
	for _, l := range h.Lists {
		lists = append(lists, l.Name)
	}
	return map[string]any{"name": h.Name, "address": h.Address, "description": h.Description, "tags": h.Tags, "lists": lists}
}

// SaveHost creates (id 0) or changes a host.
func (s *Service) SaveHost(ctx context.Context, p *auth.Principal, id int64, in HostInput) (int64, error) {
	if err := needSomewhere(p, PermEdit); err != nil {
		return 0, err
	}
	if err := in.clean(); err != nil {
		return 0, err
	}
	if in.Lists == nil {
		in.Lists = []int64{}
	}
	ip, _ := s.resolve(ctx, in.Address)
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before map[string]any
		if id == 0 {
			err := tx.QueryRow(ctx, `INSERT INTO hosts (name, address, ip, ip_at, description, tags) VALUES ($1,$2,$3,now(),$4,$5) RETURNING id`,
				in.Name, in.Address, ip, in.Description, in.Tags).Scan(&id)
			if db.IsUniqueViolation(err) {
				return apperr.Conflict("err.host_exists")
			}
			if err != nil {
				return err
			}
		} else {
			h, err := s.host(ctx, tx, p, id)
			if err != nil {
				return err
			}
			if !h.CanEdit {
				return apperr.Forbidden("err.forbidden")
			}
			if h.Deleted != nil {
				return apperr.Conflict("err.host_deleted")
			}
			before = h.audited()
			// a name that cannot be resolved right now keeps its last address
			_, err = tx.Exec(ctx, `UPDATE hosts SET name=$2, ip=CASE WHEN address=$3 THEN coalesce($4, ip) ELSE $4 END, address=$3, ip_at=now(), description=$5, tags=$6, updated_at=now() WHERE id=$1`,
				id, in.Name, in.Address, ip, in.Description, in.Tags)
			if db.IsUniqueViolation(err) {
				return apperr.Conflict("err.host_exists")
			}
			if err != nil {
				return err
			}
		}
		if err := setLists(ctx, tx, p, id, in.Lists); err != nil {
			return err
		}
		// with a role for a part only: the host must be (and stay) in that part
		h, err := s.host(ctx, tx, p, id)
		if err != nil || !h.CanEdit {
			if err != nil && apperr.As(err).Code != "not_found" {
				return err
			}
			return apperr.Forbidden("err.host_scope")
		}
		return audit.Log(ctx, tx, p.UserID, "host.save", "host", id, before, h.audited())
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Change is a change of several hosts at once.
type Change struct {
	IDs         []int64  `json:"ids"`
	AddLists    []int64  `json:"add_lists"`
	RemoveLists []int64  `json:"remove_lists"`
	AddTags     []string `json:"add_tags"`
	RemoveTags  []string `json:"remove_tags"`
	Trash       bool     `json:"trash"`   // move to the trash
	Restore     bool     `json:"restore"` // take back from the trash
}

// ChangeHosts changes several hosts: all or none.
func (s *Service) ChangeHosts(ctx context.Context, p *auth.Principal, in Change) error {
	if err := needSomewhere(p, PermEdit); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 || in.Trash && in.Restore {
		return apperr.BadRequest("err.bulk")
	}
	add, err := CleanTags(in.AddTags)
	if err != nil {
		return err
	}
	remove, err := CleanTags(in.RemoveTags)
	if err != nil {
		return err
	}
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs))) // always in the same order: no deadlocks
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range ids {
			h, err := s.host(ctx, tx, p, id)
			if err != nil {
				return err
			}
			if !h.CanEdit {
				return apperr.Forbidden("err.forbidden")
			}
			if (h.Deleted != nil) != in.Restore {
				return apperr.Conflict("err.host_deleted")
			}
			before := h.audited()
			lists := append([]int64{}, in.AddLists...)
			for _, l := range h.Lists {
				if !slices.Contains(in.RemoveLists, l.ID) {
					lists = append(lists, l.ID)
				}
			}
			tags := slices.DeleteFunc(append(slices.Clone(h.Tags), add...), func(t string) bool { return slices.Contains(remove, t) })
			if tags, err = CleanTags(tags); err != nil {
				return err
			}
			if len(in.AddLists)+len(in.RemoveLists) > 0 {
				if err := setLists(ctx, tx, p, id, lists); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE hosts SET tags=$2, updated_at=now(), deleted_at=CASE WHEN $3 THEN now() END WHERE id=$1`, id, tags, in.Trash)
			if db.IsUniqueViolation(err) { // meanwhile there is another host with this address
				return apperr.Conflict("err.host_exists")
			}
			if err != nil {
				return err
			}
			action := "host.save"
			if in.Trash {
				action = "host.trash"
			} else if in.Restore {
				action = "host.restore"
			}
			after, err := s.host(ctx, tx, p, id)
			if err != nil || !after.CanEdit {
				if err != nil && apperr.As(err).Code != "not_found" {
					return err
				}
				return apperr.Forbidden("err.host_scope")
			}
			if err := audit.Log(ctx, tx, p.UserID, action, "host", id, before, after.audited()); err != nil {
				return err
			}
		}
		return nil
	})
}

// PurgeTrash deletes hosts for good that are longer in the trash than set.
func (s *Service) PurgeTrash(ctx context.Context) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM hosts WHERE deleted_at < now() - make_interval(days => (SELECT trash_days FROM settings)) RETURNING id, name::text, address`)
		if err != nil {
			return err
		}
		gone, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
			ID            int64
			Name, Address string
		}])
		if err != nil {
			return err
		}
		for _, h := range gone {
			if err := audit.Log(ctx, tx, 0, "host.purge", "host", h.ID, map[string]any{"name": h.Name, "address": h.Address}, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

// Systems lists the operating systems found, with how many hosts have each.
func (s *Service) Systems(ctx context.Context, p *auth.Principal) ([]SystemCount, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT k.os, count(*) FROM hosts h JOIN host_checks k ON k.host_id=h.id WHERE h.deleted_at IS NULL AND k.os <> '' AND `+hostsWith(p, PermView)+` GROUP BY 1 ORDER BY 1`, args(p, nil))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[SystemCount])
	if out == nil {
		out = []SystemCount{}
	}
	return out, err
}

// SystemCount is an operating system and its number of hosts.
type SystemCount struct {
	OS    string `json:"os"`
	Hosts int    `json:"hosts"`
}

// Tags lists the tags of the hosts the person may see, with how many hosts have each.
func (s *Service) Tags(ctx context.Context, p *auth.Principal) ([]TagCount, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT t, count(*) FROM hosts h, unnest(h.tags) t WHERE h.deleted_at IS NULL AND `+hostsWith(p, PermView)+` GROUP BY t ORDER BY t`, args(p, nil))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TagCount])
	if out == nil {
		out = []TagCount{}
	}
	return out, err
}

// TagCount is a tag and its number of hosts.
type TagCount struct {
	Tag   string `json:"tag"`
	Hosts int    `json:"hosts"`
}

// csvCell neutralises spreadsheet formulas (CSV injection, OWASP).
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteCSV writes a table, the first row has the names of the columns.
func WriteCSV(w io.Writer, sep rune, table [][]string) error {
	if _, err := io.WriteString(w, "\ufeff"); err != nil { // spreadsheets then know that it is UTF-8
		return err
	}
	cw := csv.NewWriter(w)
	cw.Comma = sep
	for _, rec := range table {
		cells := make([]string, len(rec))
		for i := range rec {
			cells[i] = csvCell(rec[i])
		}
		if err := cw.Write(cells); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ExportHosts writes all hosts of a filter as CSV, with who is responsible
// where the person may see that.
func (s *Service) ExportHosts(ctx context.Context, p *auth.Principal, f Filter, sep rune, w io.Writer) error {
	if err := needSomewhere(p, PermView); err != nil {
		return err
	}
	order, err := f.order(p)
	if err != nil {
		return err
	}
	where, a, err := f.where(p)
	if err != nil {
		return err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+hostCols(p)+` FROM hosts h WHERE `+where+` ORDER BY `+order+` LIMIT 100000`, a)
	if err != nil {
		return err
	}
	hosts, err := pgx.CollectRows(rows, scanHost)
	if err != nil {
		return err
	}
	duties, err := s.duties(ctx, p, where, "", a)
	if err != nil {
		return err
	}
	if err := audit.Log(ctx, s.Pool, p.UserID, "host.export", "host", 0, nil, map[string]any{"hosts": len(hosts)}); err != nil {
		return err
	}
	head := map[string][]string{
		"de": {"Name", "Adresse", "IP", "Netz", "Listen", "Schlagworte", "Beschreibung", "Betriebssystem", "Support bis", "Fehlende Updates", "Davon für die Sicherheit", "Sicherheitslücken mit Korrektur", "Sicherheitslücken ohne Korrektur", "Zuletzt geprüft", "Technisch zuständig", "Fachlich zuständig", "Datenschutz", "Test"},
		"en": {"Name", "Address", "IP", "Network", "Lists", "Tags", "Description", "Operating system", "Supported until", "Missing updates", "Of these for security", "Security flaws with a correction", "Security flaws without a correction", "Last checked", "Technically responsible", "Business owner", "Privacy", "Test"},
	}[p.Lang]
	table := [][]string{head}
	for _, h := range hosts {
		network := ""
		if h.Network != nil {
			network = h.Network.Name + " (" + h.Network.CIDR + ")"
		}
		lists := []string{}
		for _, l := range h.Lists {
			lists = append(lists, l.Name)
		}
		rec := []string{h.Name, h.Address, h.IP, network, strings.Join(lists, ", "), strings.Join(h.Tags, ", "), h.Description, h.OS, deref(h.SupportEnds), count(h.Updates), count(h.Security), count(h.Flaws), count(h.FlawsOpen), Stamp(p, h.Checked)}
		for _, d := range Duties {
			who := []string{}
			for _, x := range duties[h.ID] {
				if x.Duty != d {
					continue
				}
				if x.Contact == nil { // without the permission: only that there is somebody
					who = append(who, map[string]string{"de": "(eingetragen)", "en": "(entered)"}[p.Lang])
					break
				}
				who = append(who, strings.TrimSpace(x.Contact.Name+" "+x.Contact.Email))
			}
			rec = append(rec, strings.Join(who, ", "))
		}
		table = append(table, append(rec, yesNo(words.For(p.Lang, p.TimeZone), &h.Test)))
	}
	return WriteCSV(w, sep, table)
}
