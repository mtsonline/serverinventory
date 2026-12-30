package warn

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
)

// Levels of a warning. None: it is there, but below every threshold.
const (
	None = iota
	Soft
	Hard
	Critical
)

// Thresholds of a rule: the level counts from this value on; nil: never.
type Thresholds struct {
	Enabled  bool     `json:"enabled"`
	Soft     *float64 `json:"soft"`
	Hard     *float64 `json:"hard"`
	Critical *float64 `json:"critical"`
}

func (t Thresholds) steps() [4]*float64 { return [4]*float64{nil, t.Soft, t.Hard, t.Critical} }

// Rule is something that can be a warning.
type Rule struct {
	ID   string  `json:"id"`
	Unit string  `json:"unit"` // days, left (days that are left), percent, times, seconds, yes, own (the level comes with it)
	Max  float64 `json:"max"`
	Thresholds
}

func at(v float64) *float64 { return &v }

// Rules with the thresholds that count until somebody changes them.
var Rules = []Rule{
	{"security", "days", 3650, Thresholds{true, at(0), at(7), nil}},
	{"updates", "days", 3650, Thresholds{true, at(0), nil, nil}},
	{"flaws", "days", 3650, Thresholds{true, at(7), at(30), nil}}, // only those the server has no update for in its list
	{"reboot", "days", 3650, Thresholds{true, at(0), nil, nil}},
	{"disk", "percent", 100, Thresholds{true, at(80), at(90), at(95)}},
	{"host_key", "yes", 1, Thresholds{true, nil, nil, at(1)}},
	{"unreachable", "times", 1000, Thresholds{true, at(2), at(3), nil}},
	{"login", "times", 1000, Thresholds{true, at(1), at(3), nil}},
	{"list_age", "days", 3650, Thresholds{true, at(7), at(30), nil}},
	{"clock", "seconds", 1e9, Thresholds{true, at(60), at(300), nil}},
	{"certificate", "left", 3650, Thresholds{true, at(30), at(7), at(0)}},
	{"support", "left", 3650, Thresholds{true, at(90), at(0), nil}},
	{"wordpress", "yes", 1, Thresholds{true, nil, nil, at(1)}},
	{"wordpress_files", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"wordpress_flaws", "days", 3650, Thresholds{true, nil, at(0), at(14)}},
	{"admins", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"keys", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"jobs", "yes", 1, Thresholds{true, at(1), nil, nil}},
	{"backup", "days", 3650, Thresholds{true, at(0), at(2), nil}},
	{"backup_failed", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"backup_unread", "days", 3650, Thresholds{true, at(1), at(7), nil}},
	{"backup_none", "yes", 1, Thresholds{false, at(1), nil, nil}},             // for those who want it so
	{"folders", "own", 3, Thresholds{true, at(Soft), at(Hard), at(Critical)}}, // the level is set with each folder
	{"container_restarts", "times", 100_000, Thresholds{true, at(3), at(10), nil}},
	{"container_health", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"container_stopped", "yes", 1, Thresholds{true, nil, at(1), nil}},
	{"container_flaws", "days", 3650, Thresholds{true, at(7), at(30), nil}},
	{"container_image", "days", 3650, Thresholds{true, at(7), nil, nil}},
}

func rule(id string) (Rule, bool) {
	i := slices.IndexFunc(Rules, func(r Rule) bool { return r.ID == id })
	if i < 0 {
		return Rule{}, false
	}
	return Rules[i], true
}

// slack: a disk that swings around a threshold must not warn again and
// again, so a level ends only this far below it.
const slack = 2

// level of a value; was is the level until now.
func (t Thresholds) level(unit string, value float64, was int) int {
	if !t.Enabled {
		return None
	}
	steps := t.steps()
	for l := Critical; l > None; l-- {
		if steps[l] == nil {
			continue
		}
		limit := *steps[l]
		if unit == "percent" && l <= was {
			limit -= slack
		}
		if value >= limit && unit != "left" || value <= limit && unit == "left" {
			return l
		}
	}
	return None
}

// strictest joins what two lists say about the same rule.
func strictest(unit string, a, b Thresholds) Thresholds {
	if !a.Enabled {
		return b
	}
	if !b.Enabled {
		return a
	}
	low := func(x, y *float64) *float64 {
		if x == nil || y != nil && (*y < *x) != (unit == "left") {
			return y
		}
		return x
	}
	return Thresholds{true, low(a.Soft, b.Soft), low(a.Hard, b.Hard), low(a.Critical, b.Critical)}
}

// host is what is known about a server.
type host struct {
	now      time.Time
	ID       int64
	State    string
	Detail   string
	Failures int
	Finished *time.Time
	HasKey   bool // a host key was confirmed once
	System   facts
	Updates  facts
	Web      facts
	Sites    []website
	Support  []supported
	// WordPress installations, and whether their files can be compared at all.
	WordPress facts
	Compare   bool
	// Containers as they were read with the module of the same name.
	ContainersRead facts
	Containers     []container
	Flaws, Images  bool // the known flaws and the registries are asked
	Folders        []folder
	Suspects       []suspects
	Doors          []doors
	Backups        []backup
	BackupsOn      bool // otherwise they are not looked at, and nothing is said about them
	// Packages is what is known about flaws in the packages of the server; nil: they were never read.
	Packages *flawed
	Plugins  []flawed // of WordPress, one for each folder
}

// backup is one way the server is backed up.
type backup struct {
	Kind, Path, Pattern, State, Reason string
	Hours                              int
	Since                              time.Time
	Last                               *time.Time
}

// doors are new accounts, keys or jobs nobody has looked at yet.
type doors struct {
	Rule  string
	Count int
	Since time.Time
	Seq   int64
	Names []string
}

// suspects are the suspicious files of a WordPress nobody has looked at yet.
type suspects struct {
	Directory string
	Count     int
	Since     time.Time
	Seq       int64
	Files     []string // the first
}

// folder is a watched folder.
type folder struct {
	Automatic bool // nobody has set it: that it cannot be read is no gap
	Path      string
	Level     int
	State     string
	Open      int // changes nobody has accepted
	Since     *time.Time
	Seq       int64    // goes up with every new change
	Files     []string // the first of them
}

// flawed is something with known flaws.
type flawed struct {
	Subject  string
	Covered  bool // there is a list for it
	Compared bool
	Flaws    []string
}

// container is what counts for the warnings about one.
type container struct {
	Label, State, Health, Policy string
	Restarts                     int64 // in the last 24 hours
	Exit                         *int64
	Memory                       bool
	Compared                     bool     // its packages with the known flaws
	Covered                      bool     // there is a list of them for its system
	Flaws                        []string // for which there is a correction
	Image, ImageState            string
}

// website with encryption.
type website struct {
	Name   string
	Until  *time.Time // of the certificate; nil: not readable
	Issuer string
}

// supported is something with a version whose support has an end.
type supported struct {
	Name, Place, Version string
	Ended                bool
	Ends                 *time.Time
}

type install struct {
	Directory string `json:"directory"`
	Version   string `json:"version"`
	Core      string `json:"core"`
}

type coreFile struct {
	Directory string `json:"directory"`
	File      string `json:"file"`
}

// facts of one check module.
type facts struct {
	Data    map[string]json.RawMessage
	Unread  map[string]string
	Checked *time.Time
}

func read[T any](f facts, field string) (T, bool) {
	var v T
	raw, ok := f.Data[field]
	return v, ok && json.Unmarshal(raw, &v) == nil
}

// finding is something that is so at a server right now.
type finding struct {
	Subject string
	Value   float64
	Days    bool           // the value is how long it has been so
	Names   []string       // each with a time of its own: the oldest counts
	Detail  map[string]any // for the text
	Unsure  bool           // not known right now: an open warning stays as it is
	Since   *time.Time     // nil: since it was seen for the first time
	Seq     int64          // when it goes up, something has been added
}

func good(state string) bool { return state == "ok" || state == "partial" }

type filesystem struct {
	Mount string  `json:"mount"`
	Type  string  `json:"type"`
	Size  float64 `json:"size"`
	Used  float64 `json:"used"`
	Free  float64 `json:"free"`
}

type pack struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// always full, because nobody can write there
var readOnly = []string{"iso9660", "udf", "squashfs", "erofs", "cramfs"}

// observe returns what stands out, by rule. A rule that is missing in the
// result could not be judged: its warnings stay as they are.
func (h *host) observe() map[string][]finding {
	out := map[string][]finding{}
	if h.State == "off" || h.State == "outside" { // somebody decided that this server is not checked
		for _, r := range Rules {
			out[r.ID] = nil
		}
		return out
	}
	broken := func(rule string) {
		out[rule] = []finding{{Value: float64(max(h.Failures, 1)), Detail: map[string]any{"state": h.State}}}
	}
	switch h.State {
	case "ok", "partial":
		out["unreachable"], out["login"], out["host_key"] = nil, nil, nil
	case "unreachable", "jump", "outpost", "error":
		broken("unreachable")
	case "login_failed", "refused":
		out["unreachable"], out["host_key"] = nil, nil
		broken("login")
	case "no_access", "no_helper", "conflict":
		broken("login")
	case "key_changed", "key_rejected", "key_new":
		out["unreachable"], out["host_key"] = nil, nil
		if h.State != "key_new" && h.HasKey {
			out["host_key"] = []finding{{Value: 1}}
		}
	}
	h.system(out)
	h.updates(out)
	h.websites(out)
	h.support(out)
	h.containers(out)
	h.flaws(out)
	h.folders(out)
	h.backups(out)
	out["admins"], out["keys"], out["jobs"] = nil, nil, nil
	for _, d := range h.Doors {
		out[d.Rule] = []finding{{Value: 1, Since: &d.Since, Seq: d.Seq, Detail: map[string]any{"count": d.Count, "names": d.Names}}}
	}
	out["wordpress_files"] = nil
	for _, s := range h.Suspects {
		out["wordpress_files"] = append(out["wordpress_files"], finding{Subject: s.Directory, Value: 1, Since: &s.Since, Seq: s.Seq, Detail: map[string]any{"count": s.Count, "files": s.Files}})
	}
	return out
}

// backups: what is late or gone, and what nobody could look into.
func (h *host) backups(out map[string][]finding) {
	out["backup"], out["backup_failed"], out["backup_unread"] = nil, nil, nil
	if !h.BackupsOn {
		out["backup_none"] = nil
		return
	}
	add := func(rule string, f finding) {
		// the same name on another server: the one that is so for longer
		if i := slices.IndexFunc(out[rule], func(o finding) bool { return o.Subject == f.Subject }); i < 0 {
			out[rule] = append(out[rule], f)
		} else if o := out[rule][i]; o.Unsure || !f.Unsure && f.Since.Before(*o.Since) {
			out[rule][i] = f
		}
	}
	for _, b := range h.Backups {
		f := finding{Subject: b.Path, Since: &b.Since, Detail: map[string]any{"state": b.State, "hours": b.Hours}}
		if b.Pattern != "" {
			f.Subject += " (" + b.Pattern + ")"
		}
		if b.Last != nil {
			f.Detail["last"] = b.Last.Unix()
		}
		switch b.State {
		case "late", "none", "missing":
			f.Days = true
			add("backup", f)
		case "failed", "gone":
			f.Value, f.Detail["reason"] = 1, b.Reason
			add("backup_failed", f)
		case "new", "unread":
			if b.Kind == "job" && b.State == "new" { // it has not run yet
				continue
			}
			rule := "backup"
			if b.Kind == "job" {
				rule = "backup_failed"
			}
			add(rule, finding{Subject: f.Subject, Unsure: true})
			f.Days, f.Detail["reason"] = true, b.Reason
			add("backup_unread", f)
		}
	}
	if h.System.Checked != nil {
		out["backup_none"] = nil
		if len(h.Backups) == 0 {
			out["backup_none"] = []finding{{Value: 1}}
		}
	}
}

func (h *host) folders(out map[string][]finding) {
	out["folders"] = nil
	for _, f := range h.Folders {
		if f.Open > 0 && f.Level > None {
			out["folders"] = append(out["folders"], finding{Subject: f.Path, Value: float64(f.Level), Since: f.Since, Seq: f.Seq, Detail: map[string]any{"count": f.Open, "files": f.Files}})
		}
	}
}

// left are the days until t, 0 or less when it is over.
func left(now, t time.Time) float64 { return math.Ceil(t.Sub(now).Hours() / 24) }

func (h *host) websites(out map[string][]finding) {
	if h.Web.Checked != nil {
		list := []finding{}
		for _, s := range h.Sites {
			f := finding{Subject: s.Name, Unsure: s.Until == nil}
			if s.Until != nil {
				f.Value, f.Detail = left(h.now, *s.Until), map[string]any{"until": s.Until.Unix(), "issuer": s.Issuer}
			}
			// the same name at two web servers: the one that ends first
			if i := slices.IndexFunc(list, func(o finding) bool { return o.Subject == f.Subject }); i < 0 {
				list = append(list, f)
			} else if !f.Unsure && (list[i].Unsure || f.Value < list[i].Value) {
				list[i] = f
			}
		}
		out["certificate"] = list
	}
	if h.WordPress.Checked == nil {
		return
	}
	installs, ok := read[[]install](h.WordPress, "installs")
	if !ok {
		return
	}
	files, _ := read[[]coreFile](h.WordPress, "files")
	out["wordpress"] = nil
	for _, i := range installs {
		names := []string{}
		for _, f := range files {
			if f.Directory == i.Directory {
				names = append(names, f.File)
			}
		}
		if i.Core != "ok" {
			out["wordpress"] = append(out["wordpress"], finding{Subject: i.Directory, Value: 1, Unsure: i.Core != "changed",
				Detail: map[string]any{"count": len(names), "files": names[:min(len(names), 3)]}})
		}
	}
}

// stopped by somebody and not by a failure
var signals = []int64{0, 130, 137, 143}

func (h *host) containers(out map[string][]finding) {
	if h.ContainersRead.Checked == nil {
		return
	}
	for _, r := range []string{"container_restarts", "container_health", "container_stopped", "container_flaws", "container_image"} {
		out[r] = nil
	}
	add := func(rule string, f finding) { out[rule] = append(out[rule], f) }
	for _, c := range h.Containers {
		if c.State == "restarting" {
			c.Restarts = max(c.Restarts, 1)
		}
		if c.Restarts > 0 {
			d := map[string]any{"state": c.State}
			if c.Exit != nil {
				d["exit"] = *c.Exit
			}
			add("container_restarts", finding{Subject: c.Label, Value: float64(c.Restarts), Detail: d})
		}
		switch c.Health {
		case "unhealthy":
			add("container_health", finding{Subject: c.Label, Value: 1})
		case "starting": // not decided yet
			add("container_health", finding{Subject: c.Label, Unsure: true})
		}
		if (c.State == "exited" || c.State == "dead") && c.Policy != "" && c.Policy != "no" && c.Exit != nil && (c.Memory || !slices.Contains(signals, *c.Exit)) {
			add("container_stopped", finding{Subject: c.Label, Value: 1, Detail: map[string]any{"exit": *c.Exit, "memory": c.Memory}})
		}
		if h.Flaws && c.Covered {
			switch {
			case !c.Compared:
				add("container_flaws", finding{Subject: c.Label, Unsure: true})
			case len(c.Flaws) > 0:
				add("container_flaws", finding{Subject: c.Label, Days: true, Names: c.Flaws, Detail: map[string]any{"count": len(c.Flaws), "flaws": c.Flaws[:min(len(c.Flaws), 3)]}})
			}
		}
		if h.Images {
			switch c.ImageState {
			case "newer":
				add("container_image", finding{Subject: c.Label, Days: true, Detail: map[string]any{"image": c.Image}})
			case "unknown":
				add("container_image", finding{Subject: c.Label, Unsure: true})
			}
		}
	}
}

// flaws of the packages and of the plugins and themes of WordPress.
func (h *host) flaws(out map[string][]finding) {
	if !h.Flaws {
		return
	}
	add := func(rule string, f flawed) {
		switch {
		case !f.Covered:
		case !f.Compared:
			out[rule] = append(out[rule], finding{Subject: f.Subject, Unsure: true})
		case len(f.Flaws) > 0:
			out[rule] = append(out[rule], finding{Subject: f.Subject, Days: true, Names: f.Flaws, Detail: map[string]any{"count": len(f.Flaws), "flaws": f.Flaws[:min(len(f.Flaws), 3)]}})
		}
	}
	if h.Packages != nil {
		out["flaws"] = nil
		add("flaws", *h.Packages)
	}
	if h.WordPress.Checked != nil {
		out["wordpress_flaws"] = nil
		for _, p := range h.Plugins {
			add("wordpress_flaws", p)
		}
	}
}

func (h *host) support(out map[string][]finding) {
	if h.System.Checked == nil {
		return
	}
	out["support"] = nil
	for _, s := range h.Support {
		f := finding{Subject: strings.TrimSpace(s.Name + " " + s.Place), Detail: map[string]any{"name": s.Name, "version": s.Version, "place": s.Place}}
		switch {
		case s.Ends != nil:
			f.Value, f.Detail["until"] = left(h.now, *s.Ends), s.Ends.Unix()
		case !s.Ended:
			continue
		}
		if s.Ended {
			f.Value = min(f.Value, 0)
		}
		out["support"] = append(out["support"], f)
	}
}

func (h *host) system(out map[string][]finding) {
	if h.System.Checked == nil {
		return
	}
	if rows, ok := read[[]filesystem](h.System, "filesystems"); ok {
		out["disk"] = nil
		for _, f := range rows {
			if f.Used+f.Free <= 0 || slices.Contains(readOnly, f.Type) {
				continue
			}
			out["disk"] = append(out["disk"], finding{Subject: f.Mount, Value: math.Floor(f.Used / (f.Used + f.Free) * 100), Detail: map[string]any{"free": f.Free}})
		}
	}
	if n, ok := read[float64](h.System, "clock_offset"); ok {
		out["clock"] = nil
		if n != 0 {
			out["clock"] = []finding{{Value: math.Abs(n)}}
		}
	}
}

func (h *host) updates(out map[string][]finding) {
	u := h.Updates
	if u.Checked == nil {
		return
	}
	packages, _ := read[[]pack](u, "packages")
	names := func(kinds ...string) []string {
		l := []string{}
		for _, p := range packages {
			if len(kinds) == 0 || slices.Contains(kinds, p.Kind) {
				l = append(l, p.Name)
			}
		}
		return l
	}
	missing := func(rule, field string, names []string) {
		n, ok := read[int](u, field)
		if !ok {
			return
		}
		out[rule] = nil
		if n > 0 {
			out[rule] = []finding{{Days: true, Names: names, Detail: map[string]any{"count": n}}}
		}
	}
	missing("updates", "updates", names())
	missing("security", "security", names("security", "held_security"))
	if known, _ := read[string](u, "security_known"); known == "no" {
		out["security"] = nil
	}
	if s, ok := read[string](u, "reboot"); ok || u.Unread["reboot"] == "" {
		out["reboot"] = nil
		if s == "yes" {
			why, _ := read[string](u, "reboot_for")
			out["reboot"] = []finding{{Days: true, Detail: map[string]any{"for": why}}}
		}
	}
	if t, ok := read[int64](u, "lists_at"); ok {
		out["list_age"] = []finding{{Value: math.Floor(max(0, u.Checked.Sub(time.Unix(t, 0)).Hours()/24))}}
	}
}

// unknown says why a server without warnings may still not count as in
// order. stale: older results are no longer worth anything.
func (h *host) unknown(now time.Time, stale time.Duration) []string {
	switch {
	case h.State == "off", h.State == "outside", h.State == "new":
		return []string{h.State}
	case !good(h.State):
		return []string{"check"}
	}
	why := []string{}
	if h.Finished == nil || now.Sub(*h.Finished) > stale {
		why = append(why, "old")
	}
	if _, ok := read[int](h.Updates, "updates"); !ok || h.Updates.Unread["updates"] != "" {
		why = append(why, "updates")
	}
	if _, ok := read[[]filesystem](h.System, "filesystems"); !ok || h.System.Unread["filesystems"] != "" {
		why = append(why, "disk")
	}
	if slices.ContainsFunc(h.Sites, func(s website) bool { return s.Until == nil }) {
		why = append(why, "certificate")
	}
	if installs, _ := read[[]install](h.WordPress, "installs"); h.Compare && slices.ContainsFunc(installs, func(i install) bool { return i.Core == "unknown" }) {
		why = append(why, "wordpress")
	}
	if h.ContainersRead.Unread["containers"] != "" {
		why = append(why, "containers")
	}
	if slices.ContainsFunc(h.Folders, func(f folder) bool { return !f.Automatic && f.State != "ok" && f.State != "missing" }) {
		why = append(why, "folders")
	}
	return why
}

// open is a warning as it is in the database.
type open struct {
	ID       int64
	Rule     string
	Subject  string
	Since    time.Time
	Seen     map[string]int64
	Level    int
	Muted    *time.Time
	Forever  bool // muted without an end
	muteOver bool
}

func (o *open) muted(now time.Time) bool { return o.Forever || o.Muted != nil && o.Muted.After(now) }

// next is what a warning becomes.
type next struct {
	old     *open // nil: new
	rule    string
	subject string
	since   time.Time
	value   float64
	detail  map[string]any
	seen    map[string]int64
	level   int
	event   string // "" none
	over    bool   // resolved
}

// before is the level the warning had until now.
func (n *next) before() int {
	if n.old == nil {
		return None
	}
	return n.old.Level
}

// remember takes over since when it is so, and what was seen of it. True:
// something has been added since the last time.
func (n *next) remember(f finding, now time.Time) (added bool) {
	if len(f.Names) > 0 { // since the oldest of them
		n.seen = map[string]int64{}
		oldest := now.Unix()
		for _, name := range f.Names {
			first := now.Unix()
			if n.old != nil {
				if s, ok := n.old.Seen[name]; ok {
					first = s
				}
			}
			n.seen[name], oldest = first, min(oldest, first)
		}
		n.since = time.Unix(oldest, 0)
	}
	if f.Since != nil {
		n.since = *f.Since
	}
	if f.Seq > 0 {
		n.seen = map[string]int64{"seq": f.Seq}
		added = n.old != nil && f.Seq > n.old.Seen["seq"]
	}
	return added
}

// compare sets the level and says what has happened with the warning.
func (n *next) compare(level int, added bool) {
	before := n.before()
	n.level = level
	switch {
	case before == None && n.level > None:
		n.event = "raised"
	case n.level > before:
		n.event = "higher"
	case n.level == None && before > None:
		n.event, n.over = "resolved", true
	case n.level < before:
		n.event = "lower"
	case n.level > None && n.old.muteOver:
		n.event = "unmuted"
	case n.level > None && added:
		n.event = "more"
	}
}

// judge compares what is so now with the open warnings.
func judge(h *host, rules map[string]Thresholds, was []*open, now time.Time) []next {
	h.now = now
	seenNow := h.observe()
	out := []next{}
	for _, r := range Rules {
		found, known := seenNow[r.ID]
		t := rules[r.ID]
		if !known && t.Enabled {
			continue
		}
		left := []*open{}
		for _, o := range was {
			if o.Rule == r.ID {
				left = append(left, o)
			}
		}
		for _, f := range found {
			if f.Unsure && t.Enabled {
				left = slices.DeleteFunc(left, func(o *open) bool { return o.Subject == f.Subject })
				continue
			}
			n := next{rule: r.ID, subject: f.Subject, since: now, value: f.Value, detail: f.Detail}
			if i := slices.IndexFunc(left, func(o *open) bool { return o.Subject == f.Subject }); i >= 0 {
				n.old, n.since = left[i], left[i].Since
				left = slices.Delete(left, i, i+1)
			}
			added := n.remember(f, now)
			if f.Days {
				n.value = math.Floor(max(0, now.Sub(n.since).Hours()/24))
			}
			n.compare(t.level(r.Unit, n.value, n.before()), added)
			if n.level == None && n.old == nil && !f.Days {
				continue // nothing to remember
			}
			out = append(out, n)
			if n.over && f.Days { // the thresholds changed: it is still so, and since when must not get lost
				out = append(out, next{rule: n.rule, subject: n.subject, since: n.since, value: n.value, detail: n.detail, seen: n.seen})
			}
		}
		for _, o := range left {
			n := next{old: o, rule: o.Rule, subject: o.Subject, since: o.Since, level: o.Level, over: true}
			if o.Level > None {
				n.event = "resolved"
			}
			out = append(out, n)
		}
	}
	return out
}
