package warn

import (
	"encoding/json"
	"fmt"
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
	if s := strictest(a, b); *s.Soft != 80 || *s.Hard != 90 || *s.Critical != 95 {
		t.Errorf("%v", s)
	}
	if s := strictest(Thresholds{}, b); !s.Enabled || *s.Soft != 85 {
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
