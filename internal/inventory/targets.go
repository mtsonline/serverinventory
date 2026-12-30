package inventory

import (
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// permCheck belongs to the connections (package connect).
const permCheck = "connect.check"

// Behind is something of the inventory that answers at a target.
type Behind struct {
	Kind    string `json:"kind"` // sites, containers
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	What    string `json:"what"` // kind of the website
	Version string `json:"version"`
}

// SiteTarget is a place a website leads to, with what is known about it.
type SiteTarget struct {
	Address  string      `json:"address"` // name or address with port; ":3000" is the server or container itself
	TLS      bool        `json:"tls"`
	State    string      `json:"state"` // targets.States
	IP       *netip.Addr `json:"ip"`
	Status   *int        `json:"status"` // the answer over HTTP, with read_at
	Server   string      `json:"server"`
	Product  string      `json:"product"`
	Title    string      `json:"title"`
	Location string      `json:"location"`
	Tried    *time.Time  `json:"tried_at"`
	Read     *time.Time  `json:"read_at"`
	Host     *Ref        `json:"host"`    // the server in the inventory, as far as the person may see it
	Behind   []Behind    `json:"behind"`  // what is known there at this port
	Process  string      `json:"process"` // the program that listens there
	port     int
	name     string
}

// SiteTargets are the places of one website.
type SiteTargets struct {
	Targets []SiteTarget `json:"targets"`
	Limited bool         `json:"limited"` // an own network is set; without one nothing is asked
	Waiting bool         `json:"waiting"`
	Can     bool         `json:"can_ask"`
}

// Leading is a website that leads to a server.
type Leading struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // redirect: sends visitors there; others: gets its pages there
	Host Ref    `json:"host"`
	Port int    `json:"port"`
}

// meant is the condition that target t names host h by its address or name.
const meant = `(h.ip=t.ip OR host(h.ip)=t.host OR lower(h.address)=t.host OR lower(h.name::text)=t.host)`

// further is the same for another address its last check found.
const further = `(EXISTS (SELECT 1 FROM host_results r, jsonb_array_elements(CASE WHEN jsonb_typeof(r.data->'addresses')='array' THEN r.data->'addresses' ELSE '[]' END) a
		WHERE r.host_id=h.id AND r.module='system' AND split_part(a->>'address', '/', 1) IN (host(t.ip), t.host)))`

// SiteTargets returns where a website leads to and what is there.
func (s *Service) SiteTargets(ctx context.Context, p *auth.Principal, site int64) (*SiteTargets, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if err := Kinds["sites"].may(ctx, s.Pool, p, site, PermView); err != nil {
		return nil, err
	}
	out := &SiteTargets{Targets: []SiteTarget{}}
	var on Ref
	var box *int64
	var name string
	a := args(p, pgx.NamedArgs{"id": site})
	if err := s.Pool.QueryRow(ctx, `SELECT h.id, h.name::text, s.container_id, s.name, (SELECT own_net <> '{}' FROM settings), `+hostsWith(p, permCheck)+` AND s.gone_at IS NULL AND h.deleted_at IS NULL,
			s.target <> s.target_read OR EXISTS (SELECT 1 FROM site_targets t WHERE t.site_id=s.id AND (t.lease_until > now() OR t.next_at <= now())) FROM sites s JOIN hosts h ON h.id=s.host_id WHERE s.id=@id`, a).
		Scan(&on.ID, &on.Name, &box, &name, &out.Limited, &out.Can, &out.Waiting); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT t.host, t.port, t.tls, t.state, t.ip, t.status, t.server, t.product, t.title, t.location, t.tried_at, t.read_at, coalesce(w.id, f.id), coalesce(w.name, f.name)
		FROM site_targets t LEFT JOIN LATERAL (SELECT h.id, h.name::text AS name FROM hosts h WHERE t.host <> '' AND h.deleted_at IS NULL AND `+hostsWith(p, PermView)+` AND `+meant+`
			ORDER BY h.ip=t.ip DESC NULLS LAST, h.id LIMIT 1) w ON true
		LEFT JOIN LATERAL (SELECT h.id, h.name::text AS name FROM hosts h WHERE w.id IS NULL AND t.ip IS NOT NULL AND h.deleted_at IS NULL AND `+hostsWith(p, PermView)+` AND `+further+` ORDER BY h.id LIMIT 1) f ON true WHERE t.site_id=@id ORDER BY t.position`, a)
	if err != nil {
		return nil, err
	}
	out.Targets, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (SiteTarget, error) {
		t := SiteTarget{Behind: []Behind{}}
		var host *int64
		var called *string
		err := r.Scan(&t.name, &t.port, &t.TLS, &t.State, &t.IP, &t.Status, &t.Server, &t.Product, &t.Title, &t.Location, &t.Tried, &t.Read, &host, &called)
		t.Address = t.name
		if strings.Contains(t.name, ":") {
			t.Address = "[" + t.name + "]"
		}
		t.Address += ":" + strconv.Itoa(t.port)
		if host != nil {
			t.Host = &Ref{ID: *host, Name: *called}
		}
		return t, err
	})
	if err != nil {
		return nil, err
	}
	for i := range out.Targets {
		if err := s.behind(ctx, &out.Targets[i], on, box, site, name); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// behind looks up what listens at a target. The person may see the server,
// so also what is on it.
func (s *Service) behind(ctx context.Context, t *SiteTarget, on Ref, box *int64, site int64, name string) error {
	inside := box != nil && !strings.ContainsAny(t.name, ".:")
	switch {
	case inside && t.name == "": // the container itself
		return nil
	case inside || t.name == "":
		t.Host = &on
	case t.Host == nil:
		return nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT 'sites', s.id, s.name, s.kind, s.version, s.ports, '' FROM sites s WHERE s.host_id=$1 AND s.gone_at IS NULL AND s.container_id IS NULL AND s.id <> $2
		UNION ALL SELECT 'containers', c.id, c.name, '', c.image_version, c.ports, c.service FROM containers c WHERE c.host_id=$1 AND c.gone_at IS NULL ORDER BY 1, 3`, t.Host.ID, site)
	if err != nil {
		return err
	}
	var b Behind
	var ports, service string
	if _, err := pgx.ForEachRow(rows, []any{&b.Kind, &b.ID, &b.Name, &b.What, &b.Version, &ports, &service}, func() error {
		if inside && b.Kind == "containers" && (b.Name == t.name || service == t.name) || !inside && listens(ports, t.port) {
			t.Behind = append(t.Behind, b)
		}
		return nil
	}); err != nil {
		return err
	}
	// a server with many websites at this port: the one of the same name is meant
	same := func(b Behind) bool { return b.Kind == "sites" && (b.Name == name || b.Name == t.name) }
	if slices.ContainsFunc(t.Behind, same) {
		t.Behind = slices.DeleteFunc(t.Behind, func(b Behind) bool { return b.Kind == "sites" && !same(b) })
	}
	t.Behind = t.Behind[:min(len(t.Behind), 10)]
	if inside {
		return nil
	}
	var raw []byte
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce((SELECT r.data->'owners' FROM host_results r WHERE r.host_id=$1 AND r.module='services'), 'null')`, t.Host.ID).Scan(&raw); err != nil {
		return err
	}
	var owners []struct{ Process, Ports string }
	if json.Unmarshal(raw, &owners) != nil { // unreadable data is no data
		return nil
	}
	for _, o := range owners {
		if slices.Contains(strings.Split(o.Ports, ", "), strconv.Itoa(t.port)) {
			t.Process = o.Process
		}
	}
	return nil
}

// listens: "80, 127.0.0.1:8080, 8443 → 443/tcp" has this port open to the outside.
func listens(ports string, port int) bool {
	for p := range strings.SplitSeq(ports, ", ") {
		p, _, _ = strings.Cut(p, " → ")
		if p[strings.LastIndex(p, ":")+1:] == strconv.Itoa(port) {
			return true
		}
	}
	return false
}

// AskTargets has the places of a website asked again as soon as the collector has time.
func (s *Service) AskTargets(ctx context.Context, p *auth.Principal, site int64) error {
	t, err := s.SiteTargets(ctx, p, site)
	if err != nil {
		return err
	}
	if !t.Can {
		return apperr.Forbidden("err.forbidden")
	}
	_, err = s.Pool.Exec(ctx, `UPDATE site_targets SET next_at=now() WHERE site_id=$1`, site)
	return err
}

// Leading returns the websites on other servers that lead to a server, as far as the person may see them.
func (s *Service) Leading(ctx context.Context, p *auth.Principal, host int64) ([]Leading, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if err := Kinds["hosts"].may(ctx, s.Pool, p, host, PermView); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `WITH t AS (SELECT t.* FROM site_targets t JOIN hosts h ON h.id=@id WHERE t.host <> '' AND (`+meant+` OR `+further+`))
		SELECT s.id, s.name, s.kind, h.id, h.name::text, t.port FROM t JOIN sites s ON s.id=t.site_id JOIN hosts h ON h.id=s.host_id
		WHERE s.gone_at IS NULL AND h.deleted_at IS NULL AND h.id <> @id AND `+hostsWith(p, PermView)+` ORDER BY lower(s.name), s.id, t.port LIMIT 200`, args(p, pgx.NamedArgs{"id": host}))
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Leading, error) {
		var l Leading
		err := r.Scan(&l.ID, &l.Name, &l.Kind, &l.Host.ID, &l.Host.Name, &l.Port)
		return l, err
	})
	if out == nil {
		out = []Leading{}
	}
	return out, err
}
