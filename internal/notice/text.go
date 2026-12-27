package notice

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/web"
)

// texts are the texts of the interface, so that a mail and the app say the same.
var texts = map[string]map[string]string{}

func init() {
	for _, l := range mailtpl.Langs {
		b, err := fs.ReadFile(web.Public(), "i18n/"+l+".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			panic(err)
		}
		texts[l] = m
	}
}

type speaker struct{ lang, zone string }

func speak(p *auth.Principal) speaker {
	l := p.Lang
	if _, ok := texts[l]; !ok {
		l = mailtpl.Langs[0]
	}
	return speaker{l, p.TimeZone}
}

// t is a text; vars are pairs of name and value.
func (s speaker) t(key string, vars ...string) string {
	pairs := make([]string, len(vars))
	for i := range vars {
		if pairs[i] = vars[i]; i%2 == 0 {
			pairs[i] = "{" + vars[i] + "}"
		}
	}
	return strings.NewReplacer(pairs...).Replace(texts[s.lang][key])
}

// num writes a number with the separators of the language.
func (s speaker) num(n float64, digits int) string {
	out := strconv.FormatFloat(n, 'f', digits, 64)
	whole, part, _ := strings.Cut(out, ".")
	if digits > 0 {
		part = strings.TrimRight(part, "0")
	}
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	thousand, point := ".", ","
	if s.lang == "en" {
		thousand, point = ",", "."
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousand + whole[i:]
	}
	if part != "" {
		part = point + part
	}
	return sign + whole + part
}

func (s speaker) bytes(n float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for ; n >= 1024 && i < len(units)-1; i++ {
		n /= 1024
	}
	digits := 0
	if n < 10 {
		digits = 1
	}
	return s.num(n, digits) + " " + units[i]
}

func (s speaker) day(t time.Time) string {
	if zone, err := time.LoadLocation(s.zone); err == nil {
		t = t.In(zone)
	}
	if s.lang == "de" {
		return t.Format("02.01.2006")
	}
	return t.Format("2 Jan 2006")
}

func (s speaker) days(n float64) string {
	switch {
	case n < 1:
		return s.t("warn.today")
	case n == 1:
		return s.t("warn.day")
	}
	return s.t("warn.days", "n", s.num(n, 0))
}

// clean makes one short line of what a server told: it must not be able to
// write its own paragraphs into a mail.
func clean(v any) string {
	r := []rune(strings.Join(strings.FieldsFunc(fmt.Sprint(v), func(r rune) bool {
		return r <= ' ' || r == 0x7f || r >= 0x80 && r <= 0xa0 || r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069
	}), " "))
	if len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return string(r)
}

// describe says what a warning says, as describe() in web/public/js/warn/common.js.
func (s speaker) describe(w *About) string {
	number := func(key string) float64 { n, _ := w.Detail[key].(float64); return n }
	switch w.Rule {
	case "security", "updates":
		return s.t("warn.text_packages", "n", s.num(number("count"), 0), "time", s.days(w.Value))
	case "reboot":
		if why, _ := w.Detail["for"].(string); why != "" {
			return s.t("warn.text_reboot_for", "what", clean(why), "time", s.days(w.Value))
		}
		return s.t("warn.text_reboot", "time", s.days(w.Value))
	case "disk":
		return s.t("warn.text_disk", "name", clean(w.Subject), "n", s.num(w.Value, 0), "free", s.bytes(number("free")))
	case "unreachable", "login":
		times := s.t("warn.once")
		if w.Value != 1 {
			times = s.t("warn.times", "n", s.num(w.Value, 0))
		}
		return s.t("check.state_"+clean(w.Detail["state"])) + ", " + times
	case "host_key":
		return s.t("warn.text_host_key")
	case "list_age":
		return s.t("warn.text_list_age", "time", s.days(w.Value))
	case "clock":
		return s.t("warn.text_clock", "n", s.num(math.Round(w.Value), 0))
	case "certificate", "support":
		what, over := clean(w.Subject), ""
		if w.Rule == "support" {
			what = strings.TrimSpace(clean(w.Detail["name"]) + " " + clean(w.Detail["version"]))
			if place, _ := w.Detail["place"].(string); place != "" {
				what += " (" + clean(place) + ")"
			}
		}
		if w.Value <= 0 {
			over = "_over"
		}
		until, ok := w.Detail["until"].(float64)
		if !ok {
			return s.t("warn.text_support_ended", "name", what)
		}
		return s.t("warn.text_"+w.Rule+over, "name", what, "date", s.day(time.Unix(int64(until), 0)), "time", s.days(w.Value))
	case "wordpress":
		files := []string{}
		list, _ := w.Detail["files"].([]any)
		for _, f := range list {
			files = append(files, clean(f))
		}
		return s.t("warn.text_wordpress", "name", clean(w.Subject), "n", s.num(number("count"), 0), "files", strings.Join(files, ", "))
	case "container_restarts":
		return s.t("warn.text_container_restarts", "name", clean(w.Subject), "n", s.num(w.Value, 0))
	case "container_health":
		return s.t("warn.text_container_health", "name", clean(w.Subject))
	case "container_stopped":
		key := "warn.text_container_stopped"
		if memory, _ := w.Detail["memory"].(bool); memory {
			key = "warn.text_container_memory"
		}
		return s.t(key, "name", clean(w.Subject), "n", s.num(number("exit"), 0))
	case "container_flaws":
		flaws := []string{}
		list, _ := w.Detail["flaws"].([]any)
		for _, f := range list {
			flaws = append(flaws, clean(f))
		}
		return s.t("warn.text_container_flaws", "name", clean(w.Subject), "n", s.num(number("count"), 0), "flaws", strings.Join(flaws, ", "), "time", s.days(w.Value))
	case "container_image":
		return s.t("warn.text_container_image", "name", clean(w.Subject), "image", clean(w.Detail["image"]), "time", s.days(w.Value))
	}
	return s.num(w.Value, 0)
}

var levels = []string{"ok", "soft", "hard", "critical"}

// headline is one notice in one line: "Hard: Security updates are missing on web1".
func (s speaker) headline(n Notice) string {
	if n.Warning == nil {
		return s.t("notice." + n.Kind)
	}
	level := s.t("warn.level_" + levels[n.Level])
	return s.t("notice.head_"+n.Kind, "level", level, "what", s.t("warn.rule_"+n.Warning.Rule), "host", clean(n.Warning.HostName))
}

func title(lang string, b *batch) string {
	s := speak(&auth.Principal{Lang: lang})
	switch {
	case b.total == 1:
		return s.headline(b.list[0])
	case b.open == 0:
		return s.t("notice.many_over", "n", s.num(float64(b.total), 0))
	}
	return s.t("notice.many", "n", s.num(float64(b.total), 0), "level", s.t("warn.level_"+levels[b.level]))
}

// link leads to the server when there is only one, else to the list.
func (s *Service) link(b *batch) string {
	if len(b.list) > 0 && b.list[0].Warning != nil {
		host := b.list[0].Warning.HostID
		same := len(b.list) == b.total
		for _, n := range b.list {
			same = same && n.Warning != nil && n.Warning.HostID == host
		}
		if same {
			return fmt.Sprintf("%s/#/hosts/%d", s.BaseURL, host)
		}
	}
	return s.BaseURL + "/#/notices"
}

func (s *Service) render(ctx context.Context, tx pgx.Tx, p *auth.Principal, key string, b *batch) (subject, body string, err error) {
	l := speak(p)
	var lines []string
	for _, n := range b.list {
		line := "- " + l.headline(n)
		if n.Warning != nil && n.Kind != "resolved" {
			line += "\n  " + l.describe(n.Warning)
			if n.Warning.Resolved != nil {
				line += "\n  " + l.t("warn.resolved_at", "time", mailtpl.FmtTime(*n.Warning.Resolved, l.lang, l.zone))
			}
		}
		lines = append(lines, line+"\n  "+mailtpl.FmtTime(n.At.Truncate(time.Minute), l.lang, l.zone))
	}
	if more := b.total - len(b.list); more > 0 {
		lines = append(lines, "- "+l.t("import.more", "n", l.num(float64(more), 0)))
	}
	open, err := warn.OpenByLevel(ctx, tx, p)
	if err != nil {
		return "", "", err
	}
	var parts []string
	for n := warn.Critical; n >= warn.Soft; n-- {
		parts = append(parts, l.t("warn.level_"+levels[n])+" "+l.num(float64(open[n]), 0))
	}
	return mailtpl.Render(ctx, tx, key, l.lang, p.Email, map[string]string{"title": title(l.lang, b), "list": strings.Join(lines, "\n"), "open": strings.Join(parts, ", "), "link": s.link(b)})
}
