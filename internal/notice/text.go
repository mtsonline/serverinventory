package notice

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/warn"
	"github.com/mtsonline/serverinventory/internal/words"
)

// speaker writes in the language and time zone of a person.
type speaker struct{ words.Speaker }

func speak(p *auth.Principal) speaker { return speaker{words.For(p.Lang, p.TimeZone)} }

func (s speaker) days(n float64) string {
	switch {
	case n < 1:
		return s.T("warn.today")
	case n == 1:
		return s.T("warn.day")
	}
	return s.T("warn.days", "n", s.Num(n, 0))
}

// clean is words.Clean for what comes out of JSON.
func clean(v any) string {
	return words.Clean(fmt.Sprint(v))
}

// describe says what a warning says, as describe() in web/public/js/warn/common.js.
func (s speaker) describe(w *About) string {
	number := func(key string) float64 { n, _ := w.Detail[key].(float64); return n }
	switch w.Rule {
	case "security", "updates":
		return s.T("warn.text_packages", "n", s.Num(number("count"), 0), "time", s.days(w.Value))
	case "reboot":
		if why, _ := w.Detail["for"].(string); why != "" {
			return s.T("warn.text_reboot_for", "what", clean(why), "time", s.days(w.Value))
		}
		return s.T("warn.text_reboot", "time", s.days(w.Value))
	case "disk":
		return s.T("warn.text_disk", "name", clean(w.Subject), "n", s.Num(w.Value, 0), "free", s.Bytes(number("free")))
	case "unreachable", "login":
		times := s.T("warn.once")
		if w.Value != 1 {
			times = s.T("warn.times", "n", s.Num(w.Value, 0))
		}
		return s.T("check.state_"+clean(w.Detail["state"])) + ", " + times
	case "host_key":
		return s.T("warn.text_host_key")
	case "list_age":
		return s.T("warn.text_list_age", "time", s.days(w.Value))
	case "clock":
		return s.T("warn.text_clock", "n", s.Num(math.Round(w.Value), 0))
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
			return s.T("warn.text_support_ended", "name", what)
		}
		return s.T("warn.text_"+w.Rule+over, "name", what, "date", s.Day(time.Unix(int64(until), 0)), "time", s.days(w.Value))
	case "admins", "keys", "jobs":
		names := []string{}
		list, _ := w.Detail["names"].([]any)
		for _, n := range list {
			names = append(names, clean(n))
		}
		return s.T("warn.text_"+w.Rule, "n", s.Num(number("count"), 0), "names", strings.Join(names, ", "))
	case "wordpress", "wordpress_files":
		files := []string{}
		list, _ := w.Detail["files"].([]any)
		for _, f := range list {
			files = append(files, clean(f))
		}
		return s.T("warn.text_"+w.Rule, "name", clean(w.Subject), "n", s.Num(number("count"), 0), "files", strings.Join(files, ", "))
	case "folders":
		files := []string{}
		list, _ := w.Detail["files"].([]any)
		for _, f := range list {
			files = append(files, clean(f))
		}
		return s.T("warn.text_folders", "name", clean(w.Subject), "n", s.Num(number("count"), 0), "files", strings.Join(files, ", "))
	case "backup":
		state, last := clean(w.Detail["state"]), ""
		if at, ok := w.Detail["last"].(float64); ok && state == "late" {
			state, last = "last", mailtpl.FmtTime(time.Unix(int64(at), 0), s.Lang, s.Zone)
		}
		return s.T("warn.text_backup_"+state, "name", clean(w.Subject), "n", s.Num(number("hours"), 0), "last", last)
	case "backup_failed":
		if w.Detail["state"] == "gone" {
			return s.T("warn.text_backup_gone", "name", clean(w.Subject))
		}
		return s.T("warn.text_backup_failed", "name", clean(w.Subject), "reason", clean(w.Detail["reason"]))
	case "backup_unread":
		return s.T("warn.text_backup_unread", "name", clean(w.Subject))
	case "backup_none":
		return s.T("warn.text_backup_nothing")
	case "container_restarts":
		return s.T("warn.text_container_restarts", "name", clean(w.Subject), "n", s.Num(w.Value, 0))
	case "container_health":
		return s.T("warn.text_container_health", "name", clean(w.Subject))
	case "container_stopped":
		key := "warn.text_container_stopped"
		if memory, _ := w.Detail["memory"].(bool); memory {
			key = "warn.text_container_memory"
		}
		return s.T(key, "name", clean(w.Subject), "n", s.Num(number("exit"), 0))
	case "flaws", "wordpress_flaws", "container_flaws":
		flaws := []string{}
		list, _ := w.Detail["flaws"].([]any)
		for _, f := range list {
			flaws = append(flaws, clean(f))
		}
		return s.T("warn.text_"+w.Rule, "name", clean(w.Subject), "n", s.Num(number("count"), 0), "flaws", strings.Join(flaws, ", "), "time", s.days(w.Value))
	case "container_image":
		return s.T("warn.text_container_image", "name", clean(w.Subject), "image", clean(w.Detail["image"]), "time", s.days(w.Value))
	}
	return s.Num(w.Value, 0)
}

var levels = []string{"ok", "soft", "hard", "critical"}

// headline is one notice in one line: "Hard: Security updates are missing on web1".
func (s speaker) headline(n Notice) string {
	if n.Warning == nil {
		return s.T("notice." + n.Kind)
	}
	level := s.T("warn.level_" + levels[n.Level])
	return s.T("notice.head_"+n.Kind, "level", level, "what", s.T("warn.rule_"+n.Warning.Rule), "host", clean(n.Warning.HostName))
}

func title(lang string, b *batch) string {
	s := speak(&auth.Principal{Lang: lang})
	switch {
	case b.total == 1:
		return s.headline(b.list[0])
	case b.open == 0:
		return s.T("notice.many_over", "n", s.Num(float64(b.total), 0))
	}
	return s.T("notice.many", "n", s.Num(float64(b.total), 0), "level", s.T("warn.level_"+levels[b.level]))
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

// lines are the notices of a mail, and how many more there are.
func (l speaker) lines(b *batch) string {
	var lines []string
	for _, n := range b.list {
		line := "- " + l.headline(n)
		if n.Warning != nil && n.Kind != "resolved" {
			line += "\n  " + l.describe(n.Warning)
			if n.Warning.Resolved != nil {
				line += "\n  " + l.T("warn.resolved_at", "time", mailtpl.FmtTime(*n.Warning.Resolved, l.Lang, l.Zone))
			}
		}
		lines = append(lines, line+"\n  "+mailtpl.FmtTime(n.At.Truncate(time.Minute), l.Lang, l.Zone))
	}
	if more := b.total - len(b.list); more > 0 {
		lines = append(lines, "- "+l.T("import.more", "n", l.Num(float64(more), 0)))
	}
	return strings.Join(lines, "\n")
}

func (s *Service) render(ctx context.Context, tx pgx.Tx, p *auth.Principal, key string, b *batch) (subject, body string, err error) {
	l := speak(p)
	open, err := warn.OpenByLevel(ctx, tx, p)
	if err != nil {
		return "", "", err
	}
	var parts []string
	for n := warn.Critical; n >= warn.Soft; n-- {
		parts = append(parts, l.T("warn.level_"+levels[n])+" "+l.Num(float64(open[n]), 0))
	}
	return mailtpl.Render(ctx, tx, key, l.Lang, p.Email, map[string]string{"title": title(l.Lang, b), "list": l.lines(b), "open": strings.Join(parts, ", "), "link": s.link(b)})
}

// Describe says what a warning of the list is about, like in a mail.
func Describe(p *auth.Principal, w *warn.Warning) string {
	a := About{HostID: w.HostID, HostName: w.HostName, Rule: w.Rule, Subject: w.Subject, Value: w.Value}
	if json.Unmarshal(w.Detail, &a.Detail) != nil {
		a.Detail = nil
	}
	return speak(p).describe(&a)
}
