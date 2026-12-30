package inventory

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/words"
)

// exportLimit is the most a table has. It is no limit a request can ask for.
const exportLimit = 100_000

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// count is empty when it is not known, so that nobody takes it for none.
func count(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

// Stamp writes a point in time as spreadsheets read it, in the time zone of the person.
func Stamp(p *auth.Principal, t *time.Time) string {
	if t == nil {
		return ""
	}
	l, err := time.LoadLocation(Zone(p))
	if err != nil {
		l = time.UTC
	}
	return t.In(l).Format("2006-01-02 15:04")
}

// Exported notes in the log that somebody has taken a table along.
func (s *Service) Exported(ctx context.Context, p *auth.Principal, kind string, rows int) error {
	return audit.Log(ctx, s.Pool, p.UserID, "export.list", kind, 0, nil, map[string]any{"rows": rows})
}

// either: a state newer than the texts is written as it came.
func either(text, raw string) string {
	if text == "" {
		return raw
	}
	return text
}

func yesNo(l words.Speaker, b *bool) string {
	switch {
	case b == nil:
		return ""
	case *b:
		return l.T("yes")
	}
	return l.T("no")
}

// ExportItems writes the websites, applications or containers of a filter as CSV.
func (s *Service) ExportItems(ctx context.Context, p *auth.Principal, kind string, f ItemFilter, sep rune, w io.Writer) error {
	l := words.For(p.Lang, p.TimeZone)
	f.Limit, f.Page = exportLimit, 1
	supported := func(i Item) (string, string) {
		if i.Support == "" {
			return "", ""
		}
		return l.T("apps.support_" + i.Support), deref(i.SupportEnds)
	}
	first := func(i Item) string { return Stamp(p, &i.First) }
	var table [][]string
	switch kind {
	case "sites":
		d, err := s.Sites(ctx, p, f)
		if err != nil {
			return err
		}
		table = append(table, []string{l.T("web.name"), l.T("web.aliases"), l.T("web.kind"), l.T("apps.version"), l.T("apps.support"), l.T("apps.support_until"), l.T("nav.host"), l.T("container.in"), l.T("apps.running"),
			l.T("web.folder"), l.T("web.target"), l.T("web.ports"), l.T("web.cert_day"), l.T("web.issuer"), l.T("web.core"), l.T("suspect.title"), l.T("web.flaws"), l.T("apps.first_seen"), l.T("apps.last_seen"), l.T("apps.gone_col"), l.T("test.title")})
		for _, x := range d.Items {
			support, ends := supported(x.Item)
			core, suspects := "", ""
			if x.Core != "" {
				core, suspects = l.T("web.core_"+x.Core), strconv.Itoa(x.Suspects)
			}
			table = append(table, []string{x.Name, x.Aliases, either(l.T("web.kind_"+x.Kind), x.Kind), x.Version, support, ends, x.Host.Name, x.Container.name(), yesNo(l, x.Running), x.Directory, x.Target, x.Ports, Stamp(p, x.CertUntil), x.CertIssuer, core, suspects, count(x.Flaws), first(x.Item), Stamp(p, &x.Last), Stamp(p, x.Gone), yesNo(l, &x.Test)})
		}
	case "apps":
		d, err := s.Apps(ctx, p, f)
		if err != nil {
			return err
		}
		table = append(table, []string{l.T("apps.name"), l.T("apps.version"), l.T("apps.support"), l.T("apps.support_until"), l.T("nav.host"), l.T("container.in"), l.T("apps.running"), l.T("apps.source"), l.T("apps.account"), l.T("apps.place"),
			l.T("apps.first_seen"), l.T("apps.last_seen"), l.T("apps.gone_col"), l.T("test.title")})
		for _, x := range d.Items {
			support, ends := supported(x.Item)
			source := ""
			if x.Source != "" {
				source = l.T("apps.source_" + x.Source)
			}
			table = append(table, []string{x.Name, x.Version, support, ends, x.Host.Name, x.Container.name(), yesNo(l, x.Running), source, x.Account, x.Place, first(x.Item), Stamp(p, &x.Last), Stamp(p, x.Gone), yesNo(l, &x.Test)})
		}
	default:
		d, err := s.Containers(ctx, p, f)
		if err != nil {
			return err
		}
		table = append(table, []string{l.T("container.name"), l.T("container.state"), l.T("container.health"), l.T("container.image"), l.T("container.version"), l.T("container.image_age"), l.T("container.os"), l.T("apps.support"), l.T("apps.support_until"),
			l.T("container.flaws"), l.T("container.risks"), l.T("container.project"), l.T("nav.host"), l.T("container.ports"), l.T("container.mounts"), l.T("apps.first_seen"), l.T("apps.last_seen"), l.T("apps.gone_col"), l.T("test.title")})
		for _, x := range d.Items {
			support, ends := supported(x.Item)
			health, risks := "", []string{}
			if x.Health != "" {
				health = l.T("container.health_" + x.Health)
			}
			for _, r := range strings.Split(x.Risks, ", ") {
				if r != "" {
					risks = append(risks, either(l.T("container.risk_"+r), r))
				}
			}
			table = append(table, []string{x.Name, either(l.T("container.state_"+x.State), x.State), health, x.Image, x.Version, l.T("container.image_" + x.ImageState), x.OS, support, ends, count(x.Flaws), strings.Join(risks, ", "), x.Project,
				x.Host.Name, x.Ports, x.Mounts, first(x.Item), Stamp(p, &x.Last), Stamp(p, x.Gone), yesNo(l, &x.Test)})
		}
	}
	if err := s.Exported(ctx, p, kind, len(table)-1); err != nil {
		return err
	}
	return WriteCSV(w, sep, table)
}

func (r *Ref) name() string {
	if r == nil {
		return ""
	}
	return r.Name
}

// ExportUpdates writes the missing updates as CSV.
func (s *Service) ExportUpdates(ctx context.Context, p *auth.Principal, f UpdateFilter, sep rune, w io.Writer) error {
	l := words.For(p.Lang, p.TimeZone)
	f.Limit, f.Page = exportLimit, 1
	d, err := s.Updates(ctx, p, f)
	if err != nil {
		return err
	}
	table := [][]string{{l.T("updates.package"), l.T("updates.hosts"), l.T("updates.security"), l.T("updates.held"), l.T("updates.available"), l.T("updates.since")}}
	for _, x := range d.Items {
		table = append(table, []string{x.Name, strconv.Itoa(x.Hosts), strconv.Itoa(x.Security), strconv.Itoa(x.Held), strings.Join(x.Available, ", "), Stamp(p, &x.Since)})
	}
	if err := s.Exported(ctx, p, "updates", len(d.Items)); err != nil {
		return err
	}
	return WriteCSV(w, sep, table)
}

// ExportChanges writes what has changed as CSV; label names a field.
func (s *Service) ExportChanges(ctx context.Context, p *auth.Principal, f ChangeFilter, label func(module, field string) string, sep rune, w io.Writer) error {
	l := words.For(p.Lang, p.TimeZone)
	f.Limit, f.Before = exportLimit, 0
	d, err := s.Changes(ctx, p, f)
	if err != nil {
		return err
	}
	value := func(b json.RawMessage) string {
		var s string
		if json.Unmarshal(b, &s) == nil {
			return s
		}
		return string(b)
	}
	table := [][]string{{l.T("history.at"), l.T("nav.host"), l.T("history.field"), l.T("history.old"), l.T("history.new")}}
	for _, x := range d {
		table = append(table, []string{Stamp(p, &x.At), x.Host.Name, label(x.Module, x.Field), value(x.Old), value(x.New)})
	}
	if err := s.Exported(ctx, p, "changes", len(d)); err != nil {
		return err
	}
	return WriteCSV(w, sep, table)
}
