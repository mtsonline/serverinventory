// Package inventory keeps what the app knows about hosts: the hosts
// themselves, lists and networks they belong to, comments and who is
// responsible. Who may see or change what comes from roles, given
// everywhere or for one network, list or host.
package inventory

import (
	"context"
	_ "embed"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/plugin"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// Permissions of plugin.json.
const (
	PermView         = "inventory.view"
	PermBackups      = "backups.view" // of package backups, for a filter of the hosts
	PermEdit         = "inventory.edit"
	PermComment      = "inventory.comment"
	PermContactsRead = "inventory.contacts.read"
	PermContactsEdit = "inventory.contacts.edit"
	PermContactMail  = "warnings.duty" // of package warn: warnings by mail to contacts
)

// Service reads and changes the inventory.
type Service struct {
	Pool *pgxpool.Pool
	// Lookup resolves a DNS name (nil: the resolver of the system).
	Lookup func(ctx context.Context, name string) ([]netip.Addr, error)
	wake   chan struct{}
}

// New returns the service.
func New(pool *pgxpool.Pool) *Service {
	return &Service{Pool: pool, wake: make(chan struct{}, 1)}
}

// args are the arguments every query with a scope needs.
func args(p *auth.Principal, more pgx.NamedArgs) pgx.NamedArgs {
	a := pgx.NamedArgs{"uid": p.UserID, "groups": p.Groups}
	for k, v := range more {
		a[k] = v
	}
	return a
}

// scope selects the networks, lists and hosts for which the person has a
// permission through a role limited to them (@uid, @groups). perm is one of
// the constants above, never input.
func scope(perm string) string {
	return `(SELECT m.network_id, m.list_id, m.host_id FROM role_members m JOIN roles r ON r.id=m.role_id
		WHERE '` + perm + `' = ANY(r.perms) AND (m.user_id=@uid OR m.group_id = ANY(@groups))
		AND num_nonnulls(m.network_id, m.list_id, m.host_id) = 1)`
}

// ranges are the address ranges of the networks in the scope. As an array
// PostgreSQL reads them once per query and not once per host.
func ranges(perm string) string {
	return `ARRAY(SELECT sn.cidr::inet FROM ` + scope(perm) + ` s JOIN networks sn ON sn.id=s.network_id)`
}

// hostsWith is the condition that the person has the permission for the
// host with the table alias h.
func hostsWith(p *auth.Principal, perm string) string {
	switch {
	case p.Has(perm):
		return `true`
	case !p.HasSomewhere(perm):
		return `false`
	}
	return `(h.id IN (SELECT s.host_id FROM ` + scope(perm) + ` s WHERE s.host_id IS NOT NULL)
		OR h.id IN (SELECT lm.host_id FROM host_list_members lm JOIN ` + scope(perm) + ` s ON s.list_id=lm.list_id)
		OR coalesce(h.ip <<= ANY (` + ranges(perm) + `), false))`
}

// listsWith is the same for lists (alias l).
func listsWith(p *auth.Principal, perm string) string {
	switch {
	case p.Has(perm):
		return `true`
	case !p.HasSomewhere(perm):
		return `false`
	}
	return `l.id IN (SELECT s.list_id FROM ` + scope(perm) + ` s WHERE s.list_id IS NOT NULL)`
}

// networksWith is the same for networks (alias n): a role for a network
// also covers the smaller ones inside it.
func networksWith(p *auth.Principal, perm string) string {
	switch {
	case p.Has(perm):
		return `true`
	case !p.HasSomewhere(perm):
		return `false`
	}
	return `n.cidr <<= ANY (` + ranges(perm) + `)`
}

// Kind is what a comment, a responsibility or a limited role belongs to.
type Kind struct {
	table, alias, column, entity string
	with                         func(p *auth.Principal, perm string) string
}

// Kinds by their name in the API paths.
var Kinds = map[string]Kind{
	"hosts":      {"hosts", "h", "host_id", "host", hostsWith},
	"lists":      {"host_lists", "l", "list_id", "host_list", listsWith},
	"networks":   {"networks", "n", "network_id", "network", networksWith},
	"sites":      {"sites", "w", "site_id", "site", onHosts("w")},
	"apps":       {"apps", "a", "app_id", "app", onHosts("a")},
	"containers": {"containers", "ct", "container_id", "container", onHosts("ct")},
}

// Table is the table with its alias, Alias that alone, Column what refers to it.
func (k Kind) Table() string  { return k.table + " " + k.alias }
func (k Kind) Alias() string  { return k.alias }
func (k Kind) Column() string { return k.column }

// With is the condition that the person has the permission for a row.
func (k Kind) With(p *auth.Principal, perm string) string { return k.with(p, perm) }

// Areas are the kinds a role can be limited to.
var Areas = []string{"hosts", "lists", "networks"}

// onHosts: what a person may do with something on a host follows from the host.
func onHosts(alias string) func(p *auth.Principal, perm string) string {
	return func(p *auth.Principal, perm string) string {
		return alias + `.host_id IN (SELECT h.id FROM hosts h WHERE h.deleted_at IS NULL AND ` + hostsWith(p, perm) + `)`
	}
}

// may checks that the object exists, is visible and the person has perm for
// it. What a person may not see is "not found", so nobody learns that it exists.
func (k Kind) may(ctx context.Context, q db.Querier, p *auth.Principal, id int64, perm string) error {
	var ok bool
	seen := k.with(p, PermView)
	if k.table == "hosts" { // the trash is only for those who can empty it
		seen += ` AND (h.deleted_at IS NULL OR ` + hostsWith(p, PermEdit) + `)`
	}
	err := q.QueryRow(ctx, `SELECT `+k.with(p, perm)+` FROM `+k.table+` `+k.alias+` WHERE `+k.alias+`.id=@id AND `+seen,
		args(p, pgx.NamedArgs{"id": id})).Scan(&ok)
	switch {
	case err == pgx.ErrNoRows:
		return apperr.NotFound("err.not_found")
	case err != nil:
		return err
	case !ok:
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

func needSomewhere(p *auth.Principal, perm string) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	if !p.HasSomewhere(perm) {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

func need(p *auth.Principal, perm string) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	if !p.Has(perm) {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// line cleans a one-line text: 1 to limit characters, or empty if allowed.
func line(s string, limit int, empty bool, msg string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && !empty || utf8.RuneCountInString(s) > limit || strings.ContainsAny(s, "\r\n\t\x00") || !utf8.ValidString(s) {
		return "", apperr.BadRequest(msg)
	}
	return s, nil
}

// text cleans a text with several lines.
func text(s string, limit int, empty bool, msg string) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" && !empty || utf8.RuneCountInString(s) > limit || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", apperr.BadRequest(msg)
	}
	return s, nil
}

// Ref names a list or a network next to a host.
type Ref struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	CIDR string `json:"cidr,omitempty"`
}

// Args are the arguments that queries with HostsWith need.
func Args(p *auth.Principal, more pgx.NamedArgs) pgx.NamedArgs { return args(p, more) }

// HostsWith is the condition that the person has the permission for the
// host with the table alias h. perm is a constant, never input.
func HostsWith(p *auth.Principal, perm string) string { return hostsWith(p, perm) }

// ListsWith is the same for lists (alias l).
func ListsWith(p *auth.Principal, perm string) string { return listsWith(p, perm) }

// NetworksWith is the same for the network with the table alias n.
func NetworksWith(p *auth.Principal, perm string) string { return networksWith(p, perm) }

// nearest are the contacts responsible for the host h: per duty the most
// precise entry (host, then list, then the smallest network, as shown).
const nearest = `(SELECT d.contact_id, rank() OVER (PARTITION BY d.duty ORDER BY CASE WHEN d.host_id IS NOT NULL THEN 1000 WHEN d.list_id IS NOT NULL THEN 500 ELSE masklen(dn.cidr) END DESC) AS r
	FROM duties d LEFT JOIN networks dn ON dn.id=d.network_id
	WHERE d.host_id=h.id OR d.list_id IN (SELECT list_id FROM host_list_members WHERE host_id=h.id) OR h.ip <<= dn.cidr) o`

// aboutItem is the condition that the warning w of the host h is about the
// website, application or container of the duty d.
const aboutItem = `coalesce(s.host_id, a.host_id, ct.host_id)=h.id AND CASE
		WHEN starts_with(w.rule, 'container_') THEN ct.label=w.subject
		WHEN w.rule='certificate' THEN s.name=w.subject
		WHEN w.rule IN ('wordpress', 'wordpress_files', 'wordpress_flaws') THEN coalesce(s.directory, a.place)=w.subject
		WHEN w.rule='support' THEN ct.label=w.detail->>'place' OR w.subject IN (rtrim(a.name || ' ' || a.place), a.name || ' ' || a.place) OR (s.kind IN ('wordpress', 'joomla', 'drupal', 'typo3', 'nextcloud', 'mediawiki', 'moodle') AND s.directory=w.detail->>'place') END`

const itemsOf = ` LEFT JOIN sites s ON s.id=d.site_id LEFT JOIN apps a ON a.id=d.app_id LEFT JOIN containers ct ON ct.id=d.container_id WHERE `

// Responsible is the condition that the person @person is responsible for the
// host h or for what the warning w of it is about: a contact with the same
// mail address is entered there.
const Responsible = `(EXISTS (SELECT 1 FROM ` + nearest + ` JOIN contacts oc ON oc.id=o.contact_id JOIN users ou ON lower(oc.email)=lower(ou.email) WHERE o.r=1 AND ou.id=@person)
	OR EXISTS (SELECT 1 FROM duties d JOIN contacts oc ON oc.id=d.contact_id JOIN users ou ON lower(oc.email)=lower(ou.email)` + itemsOf + `ou.id=@person AND ` + aboutItem + `))`

// ContactResponsible is the same for the contact c.
const ContactResponsible = `(EXISTS (SELECT 1 FROM ` + nearest + ` WHERE o.r=1 AND o.contact_id=c.id) OR EXISTS (SELECT 1 FROM duties d` + itemsOf + `d.contact_id=c.id AND ` + aboutItem + `))`

// May checks that the object ("hosts", "lists", "networks") exists, is
// visible and the person has the permission for it.
func May(ctx context.Context, q db.Querier, p *auth.Principal, kind string, id int64, perm string) error {
	return Kinds[kind].may(ctx, q, p, id, perm)
}

// Entity is the name of a kind in the change log.
func Entity(kind string) string { return Kinds[kind].entity }

// Line and Text clean what a person typed.
func Line(s string, limit int, empty bool, msg string) (string, error) {
	return line(s, limit, empty, msg)
}

// Text is the same for a text with several lines.
func Text(s string, limit int, empty bool, msg string) (string, error) {
	return text(s, limit, empty, msg)
}
