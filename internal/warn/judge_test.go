package warn

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func after(days float64) time.Time { return t0.Add(time.Duration(days * 24 * float64(time.Hour))) }

func with(state, system, updates string) *host {
	h := &host{ID: 1, State: state, Failures: 1, HasKey: true, Finished: &t0}
	for f, raw := range map[*facts]string{&h.System: system, &h.Updates: updates} {
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &f.Data); err != nil {
				panic(err)
			}
			f.Checked = &t0
		}
	}
	return h
}

func packages(n int, security ...string) string {
	rows := []string{}
	for _, s := range security {
		rows = append(rows, `{"name":"`+s+`","kind":"security"}`)
	}
	for i := len(rows); i < n; i++ {
		rows = append(rows, fmt.Sprintf(`{"name":"p%d","kind":"normal"}`, i))
	}
	return fmt.Sprintf(`{"updates":%d,"security":%d,"security_known":"yes","reboot":"no","packages":[%s]}`, n, len(security), strings.Join(rows, ","))
}

const disk = `{"clock_offset":0,"filesystems":[{"mount":"/","type":"ext4","used":%d,"free":%d},{"mount":"/cd","type":"iso9660","used":100,"free":0}]}`

// world plays the database for one host.
type world struct {
	t     *testing.T
	open  []*open
	rules map[string]Thresholds
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, rules: map[string]Thresholds{}}
	for _, r := range Rules {
		w.rules[r.ID] = r.Thresholds
	}
	return w
}

func (w *world) step(h *host, now time.Time, want ...string) {
	w.t.Helper()
	got := []string{}
	for _, n := range judge(h, w.rules, w.open, now) {
		if n.event != "" {
			level := n.level
			if n.over {
				level = n.old.Level
			}
			got = append(got, fmt.Sprintf("%s %s%s %d", n.event, n.rule, n.subject, level))
		}
		if n.over {
			for i, o := range w.open {
				if o == n.old {
					w.open = append(w.open[:i:i], w.open[i+1:]...)
				}
			}
			continue
		}
		if n.old != nil {
			n.old.Since, n.old.Seen, n.old.Level = n.since, n.seen, n.level
			continue
		}
		w.open = append(w.open, &open{Rule: n.rule, Subject: n.subject, Since: n.since, Seen: n.seen, Level: n.level})
	}
	slices.Sort(got)
	if g, x := strings.Join(got, ", "), strings.Join(want, ", "); g != x {
		w.t.Errorf("%s after %.1f days: %q, want %q", h.State, now.Sub(t0).Hours()/24, g, x)
	}
}

func TestUpdatesOverTime(t *testing.T) {
	w := newWorld(t)
	w.step(with("ok", "", packages(0)), t0)
	w.step(with("ok", "", packages(3, "openssl")), t0, "raised security 1", "raised updates 1")
	w.step(with("ok", "", packages(3, "openssl")), after(6.9))
	w.step(with("ok", "", packages(3, "openssl")), after(7), "higher security 2")
	// openssl was installed, another one is missing only since today
	w.step(with("ok", "", packages(2, "curl")), after(7.1), "lower security 1")
	w.step(with("unreachable", "", packages(2, "curl")), after(7.2))
	w.step(with("ok", "", `{}`), after(8)) // the list is missing: nobody knows
	w.step(with("ok", "", packages(0)), after(9), "resolved security 1", "resolved updates 1")
	if len(w.open) != 0 {
		t.Errorf("left: %+v", w.open[0])
	}
}

func TestDisk(t *testing.T) {
	w := newWorld(t)
	full := func(n int) *host { return with("ok", fmt.Sprintf(disk, n, 100-n), "") }
	w.step(full(79), t0)
	w.step(full(80), t0, "raised disk/ 1")
	w.step(full(79), t0)
	w.step(full(96), t0, "higher disk/ 3")
	w.step(full(94), t0)
	w.step(full(92), t0, "lower disk/ 2")
	w.step(full(77), t0, "resolved disk/ 2")
}

func TestReach(t *testing.T) {
	w := newWorld(t)
	down := func(n int) *host { h := with("unreachable", "", ""); h.Failures = n; return h }
	w.step(down(1), t0)
	w.step(down(2), t0, "raised unreachable 1")
	w.step(down(3), t0, "higher unreachable 2")
	w.step(with("login_failed", "", ""), t0, "raised login 1", "resolved unreachable 2")
	w.step(with("key_changed", "", ""), t0, "raised host_key 3")
	w.step(with("key_rejected", "", ""), t0)
	w.step(down(1), t0) // says nothing about the key
	w.step(with("off", "", ""), t0, "resolved host_key 3", "resolved login 1")
	first := with("key_new", "", "")
	first.HasKey = false
	w.step(first, t0)
}

func TestRules(t *testing.T) {
	w := newWorld(t)
	w.step(with("ok", "", packages(1, "openssl")), t0, "raised security 1", "raised updates 1")
	w.rules["security"] = Thresholds{Enabled: true, Hard: at(10)}
	w.rules["updates"] = Thresholds{}
	w.step(with("ok", "", packages(1, "openssl")), after(8), "resolved security 1", "resolved updates 1")
	w.step(with("ok", "", packages(1, "openssl")), after(10), "raised security 2") // since when is still known
	a := Thresholds{Enabled: true, Soft: at(80), Critical: at(95)}
	b := Thresholds{Enabled: true, Soft: at(85), Hard: at(90)}
	if s := strictest("days", a, b); *s.Soft != 80 || *s.Hard != 90 || *s.Critical != 95 {
		t.Errorf("%v", s)
	}
	if s := strictest("days", Thresholds{}, b); !s.Enabled || *s.Soft != 85 {
		t.Errorf("%v", s)
	}
}

func TestUnknown(t *testing.T) {
	full := func() *host { return with("ok", fmt.Sprintf(disk, 1, 99), packages(0)) }
	for name, x := range map[string]struct {
		change func(h *host)
		want   string
	}{
		"in order":         {func(*host) {}, ""},
		"not reached":      {func(h *host) { h.State = "unreachable" }, "check"},
		"off":              {func(h *host) { h.State = "off" }, "off"},
		"new":              {func(h *host) { h.State = "new" }, "new"},
		"old":              {func(h *host) { x := t0.Add(-49 * time.Hour); h.Finished = &x }, "old"},
		"updates unknown":  {func(h *host) { delete(h.Updates.Data, "updates") }, "updates"},
		"updates unread":   {func(h *host) { h.Updates.Unread = map[string]string{"updates": "needs_root"} }, "updates"},
		"no result at all": {func(h *host) { h.Updates, h.System = facts{}, facts{} }, "updates disk"},
	} {
		h := full()
		x.change(h)
		if got := strings.Join(h.unknown(t0, 48*time.Hour), " "); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestFound(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	in := func(d float64) *time.Time { x := now.Add(time.Duration(d*24) * time.Hour); return &x }
	h := &host{State: "ok", System: facts{Checked: &now}, Web: facts{Checked: &now},
		Sites:   []website{{Name: "a", Until: in(40)}, {Name: "b", Until: in(29.5)}, {Name: "c", Until: in(0.2)}, {Name: "d", Until: in(-1)}, {Name: "e"}, {Name: "two", Until: in(60)}, {Name: "two", Until: in(5)}},
		Support: []supported{{Name: "OS 1", Ends: in(400)}, {Name: "OS 2", Ends: in(90)}, {Name: "OS 3", Ended: true, Ends: in(-9)}, {Name: "App", Place: "/x", Ended: true}, {Name: "Open"}},
		WordPress: facts{Checked: &now, Data: map[string]json.RawMessage{"installs": json.RawMessage(`[{"directory":"/ok","core":"ok"},{"directory":"/bad","core":"changed"},{"directory":"/dark","core":"unknown"}]`),
			"files": json.RawMessage(`[{"directory":"/bad","file":"wp-login.php"}]`)}}}
	rules := map[string]Thresholds{}
	for _, r := range Rules {
		rules[r.ID] = r.Thresholds
	}
	open1 := &open{ID: 1, Rule: "certificate", Subject: "e", Level: Hard}
	open2 := &open{ID: 2, Rule: "wordpress", Subject: "/dark", Level: Critical}
	open3 := &open{ID: 3, Rule: "wordpress", Subject: "/ok", Level: Critical}
	got := map[string]int{}
	for _, n := range judge(h, rules, []*open{open1, open2, open3}, now) {
		if n.old == open1 || n.old == open2 {
			t.Errorf("not known now, so it must stay: %+v", n)
		}
		if n.old == open3 && !n.over {
			t.Error("not resolved")
		}
		if n.old == nil {
			got[n.rule+" "+n.subject] = n.level
		}
	}
	want := map[string]int{"certificate b": Soft, "certificate c": Hard, "certificate d": Critical, "certificate two": Hard, "support OS 2": Soft, "support OS 3": Hard, "support App /x": Hard, "wordpress /bad": Critical}
	if !maps.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
	// of two lists the one that warns earlier counts
	if s := strictest("left", Thresholds{true, at(30), at(7), nil}, Thresholds{true, at(14), at(10), at(0)}); *s.Soft != 30 || *s.Hard != 10 || *s.Critical != 0 {
		t.Errorf("%v %v %v", *s.Soft, *s.Hard, *s.Critical)
	}
	h.Compare = true
	if why := h.unknown(now, time.Hour); !slices.Contains(why, "certificate") || !slices.Contains(why, "wordpress") {
		t.Error(why)
	}
}

func TestFolderWarnings(t *testing.T) {
	w := newWorld(t)
	at := func(level, open int, seq int64, state string) *host {
		h := with("ok", "", "")
		h.Folders = []folder{{Path: "/srv", Level: level, State: state, Open: open, Since: &t0, Seq: seq, Files: []string{"a"}}}
		return h
	}
	w.step(at(Hard, 0, 0, "ok"), t0)
	w.step(at(Hard, 1, 5, "ok"), after(1), "raised folders/srv 2")
	w.step(at(Hard, 1, 5, "unread"), after(2)) // still there, although it cannot be read now
	w.step(at(Hard, 2, 6, "ok"), after(2), "more folders/srv 2")
	w.step(at(Critical, 3, 7, "ok"), after(2), "higher folders/srv 3")
	w.step(at(None, 3, 7, "ok"), after(2), "resolved folders/srv 3")
	w.step(at(Soft, 3, 7, "ok"), after(2), "raised folders/srv 1")
	w.step(at(Soft, 0, 7, "ok"), after(2), "resolved folders/srv 1")
	w.rules["folders"] = Thresholds{}
	w.step(at(Critical, 3, 8, "ok"), after(2))
	for state, want := range map[string]bool{"ok": false, "missing": false, "partly": true, "unread": true, "new": true} {
		if got := slices.Contains(at(Soft, 0, 0, state).unknown(t0, time.Hour), "folders"); got != want {
			t.Errorf("%s: %v", state, got)
		}
	}
}
