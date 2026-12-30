package probe

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"math"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// This file looks for files that somebody may have smuggled into a WordPress,
// and for what the server still knows about how they came there. All of it is
// a reason to look, no proof: who has taken over a server can tell anything.

// Plugin is a version of a plugin at wordpress.org.
type Plugin struct {
	Slug    string `json:"slug"`
	Version string `json:"version"`
}

// PluginFiles are the official checksums (SHA-256) by the name of the file.
// There can be several when a version was published more than once.
type PluginFiles map[string][]string

var (
	pluginSlug    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,99}$`)
	pluginVersion = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,49}$`)
)

// Released: there may be official checksums for it.
func (p Plugin) Released() bool {
	return pluginSlug.MatchString(p.Slug) && pluginVersion.MatchString(p.Version) && !strings.Contains(p.Version, "..")
}

const (
	maxSuspects = 200              // files of one installation
	maxNear     = 20               // files named for one of them
	maxTraces   = 20               // traces of one kind for one of them
	nearTime    = 10 * time.Minute // files that were changed so shortly before or after
	loginTime   = time.Hour        // logins so long before
	traceTime   = 35 * 24 * time.Hour
)

// quietFiles are what WordPress and many plugins put into folders so that
// nobody sees what is in them.
var quietFiles = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range []string{"", "<?php", "<?php\n", "<?php // Silence is golden.", "<?php\n// Silence is golden.", "<?php\n// Silence is golden", "<?php\n//Silence is golden.", "<?php\n\n// Silence is golden.", "<?php\n// silence is golden",
		"<?php\n// Silence is golden.\n?>", "<?php //silence is golden", "<?php // Silence is golden", "<?php\n// Nothing to see here.", "<?php\n/* Silence is golden. */", "<?php\nexit;", "<?php exit;", "<?php\nexit; // Silence is golden."} {
		for _, end := range []string{"", "\n", "\n\n"} {
			for _, x := range []string{s + end, strings.ReplaceAll(s+end, "\n", "\r\n")} {
				h := sha256.Sum256([]byte(x))
				out[hex.EncodeToString(h[:])] = true
			}
		}
	}
	return out
}()

// signs are what the command for suspicious code finds, in the order they are tried.
var signs = []struct {
	reason string
	form   *regexp.Regexp
}{
	{"handler", regexp.MustCompile(`(?i)^(AddHandler|AddType|SetHandler|ForceType)`)},
	{"shell", regexp.MustCompile(`(?i)^(FilesMan|c99shell|r57shell|b374k|weevely|WSOsetcookie)$`)},
	{"include", regexp.MustCompile(`(?i)^@include[\s(]*"`)},
	{"hidden", regexp.MustCompile(`(?i)^(eval|assert)\s*\([\s@]*[a-z0-9_]+\s*\($`)},
	{"remote", regexp.MustCompile(`(?i)\$_(GET|POST|REQUEST|COOKIE)`)},
}

var codeLine = regexp.MustCompile(`^(/.+?):(\d+):(.*)$`)

func phpFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return strings.HasPrefix(ext, ".ph")
}

func settingsFile(name string) bool { return path.Base(name) == ".htaccess" }

// digests of the commands that read whole installations.
func init() {
	for id, d := range map[string]func(map[string]string, Env, string, string, bool) string{
		"plugins": comparePlugins, "uploads": digestUploads, "patterns": digestPatterns, "recent": digestRecent, "requests": digestRequests, "logins": digestLogins, "transfers": digestTransfers,
	} {
		wordpressDigest[id], wordpressDigest[id+"_root"] = d, d
	}
}

// both joins what a command found with and without the rights of root: what
// root has read of an installation counts.
func both(out map[string]string, id string) map[string]string {
	all := blocks(out[id])
	for dir, text := range blocks(out[id+"_root"]) {
		all[dir] = text
	}
	return all
}

// pluginsOf are the plugins of an installation, by their folder.
func pluginsOf(out map[string]string, dir string) map[string]Plugin {
	list := map[string]Plugin{}
	for _, r := range extensionsOf(dir, both(out, "extensions")[dir]) {
		slug, _ := r["slug"].(string)
		version, _ := r["version"].(string)
		if p := (Plugin{slug, version}); r["kind"] == "plugin" && p.Released() {
			list[slug] = p
		}
	}
	return list
}

// whole is the first line about an installation that could be read completely.
const whole = "complete\n"

// waiting is the state of a plugin whose checksums may come until the next
// check: until then nothing is said about its files.
const waiting = "waiting"

// comparePlugins says for every plugin with official checksums what is
// different: "plugin akismet ok 0", "changed akismet/a.php <sum>", "extra akismet/b.php <sum>".
func comparePlugins(out map[string]string, env Env, dir, text string, complete bool) string {
	b := strings.Builder{}
	if complete {
		b.WriteString(whole)
	}
	have := pluginsOf(out, dir)
	ask := []Plugin{}
	for _, p := range have {
		ask = append(ask, p)
	}
	if len(ask) == 0 || env.Plugins == nil {
		return b.String()
	}
	slices.SortFunc(ask, func(a, b Plugin) int { return cmp.Compare(a.Slug, b.Slug) })
	official := env.Plugins(ask)
	seen := map[string]map[string]string{}
	for l := range strings.Lines(text) {
		sum, file, ok := sumOf(l)
		rest, inside := strings.CutPrefix(file, dir+"/wp-content/plugins/")
		slug, name, deep := strings.Cut(rest, "/")
		if !ok || !inside || !deep || name == "" {
			continue
		}
		if seen[slug] == nil {
			seen[slug] = map[string]string{}
		}
		seen[slug][name] = sum
	}
	for _, p := range ask {
		want, answered := official[p]
		is := seen[p.Slug]
		if !answered {
			b.WriteString("plugin " + waiting + " " + p.Slug + "\n")
			continue
		}
		if len(want) == 0 || len(is) == 0 {
			continue
		}
		found, compared, changed, missing := []string{}, 0, 0, 0
		for name, sum := range is {
			if softFile(name) {
				continue
			}
			w, known := want[name]
			switch {
			case known && slices.Contains(w, sum):
				compared++
			case known:
				compared++
				changed++
				found = append(found, "changed "+sum+" "+p.Slug+"/"+name)
			case phpFile(name) || settingsFile(name) || strings.HasSuffix(name, ".js"):
				found = append(found, "extra "+sum+" "+p.Slug+"/"+name)
			}
		}
		for name := range want {
			if _, there := is[name]; !there && !softFile(name) {
				missing++
			}
		}
		slices.Sort(found)
		state := "ok"
		switch {
		case changed > 4 && changed*2 > compared: // another edition under the same name, not a changed file
			state, found = "other", nil
		case len(found) > 0:
			state = "changed"
		case !complete: // the rest proves nothing
			state = "unknown"
		case missing > 0:
			state = "missing"
		}
		b.WriteString("plugin " + state + " " + p.Slug + "\n")
		for _, f := range found[:min(len(found), maxFindings)] {
			b.WriteString(f + "\n")
		}
	}
	return b.String()
}

// softFile: a description is changed at wordpress.org without a new version.
func softFile(name string) bool {
	name = strings.ToLower(name)
	return name == "readme.txt" || name == "readme.md"
}

// sumOf reads a line of sha256sum.
func sumOf(l string) (sum, file string, ok bool) {
	f := hashLine.FindStringSubmatch(strings.TrimRight(l, "\n"))
	if f == nil {
		return "", "", false
	}
	if f[1] != "" {
		f[3] = unescape.Replace(f[3])
	}
	return f[2], f[3], true
}

// digestUploads keeps the programs in the folder for pictures and documents.
func digestUploads(_ map[string]string, _ Env, dir, text string, complete bool) string {
	b, n := strings.Builder{}, 0
	if complete {
		b.WriteString(whole)
	}
	for l := range strings.Lines(text) {
		sum, file, ok := sumOf(l)
		name, inside := strings.CutPrefix(file, dir+"/")
		if !ok || !inside || !strings.HasPrefix(name, "wp-content/uploads/") || quietFiles[sum] || !phpFile(name) {
			continue
		}
		if n++; n > maxSuspects {
			break
		}
		b.WriteString(sum + " " + visible(name) + "\n")
	}
	return b.String()
}

// verified are the files of an installation that are as WordPress or
// wordpress.org published them.
func verified(out map[string]string, dir string) func(name string) bool {
	compared := []string{"ok", "missing", "changed", waiting}
	all, different, plugins := false, map[string]bool{}, map[string]string{}
	for l := range strings.Lines(both(out, "core")[dir]) {
		what, name, _ := strings.Cut(strings.TrimSpace(l), " ")
		all = all || what == "compared"
		different[name] = true
	}
	for l := range strings.Lines(both(out, "plugins")[dir]) {
		f := strings.SplitN(strings.TrimRight(l, "\n"), " ", 3)
		if len(f) != 3 {
			continue
		}
		if f[0] == "plugin" {
			plugins[f[2]] = f[1]
		} else {
			different["wp-content/plugins/"+f[2]] = true
		}
	}
	return func(name string) bool {
		if different[name] {
			return false
		}
		if rest, ok := strings.CutPrefix(name, "wp-content/plugins/"); ok {
			slug, _, _ := strings.Cut(rest, "/")
			return slices.Contains(compared, plugins[slug])
		}
		return all && coreFile(name)
	}
}

// digestPatterns keeps which file has which kind of suspicious code. What is
// as published is left out: some official files have such code for a reason.
func digestPatterns(out map[string]string, _ Env, dir, text string, complete bool) string {
	fine := verified(out, dir)
	b, seen := strings.Builder{}, map[string]bool{}
	if complete {
		b.WriteString(whole)
	}
	for l := range strings.Lines(text) {
		f := codeLine.FindStringSubmatch(strings.TrimRight(l, "\r\n"))
		if f == nil {
			continue
		}
		name, inside := strings.CutPrefix(f[1], dir+"/")
		if !inside || fine(name) {
			continue
		}
		reason := "remote"
		for _, s := range signs {
			if s.form.MatchString(f[3]) {
				reason = s.reason
				break
			}
		}
		// everywhere else web hosts choose the version of PHP like this
		if (reason == "handler") != settingsFile(name) || reason == "handler" && !strings.HasPrefix(name, "wp-content/uploads/") {
			continue
		}
		if key := reason + " " + visible(name); !seen[key] && len(seen) < 2*maxSuspects {
			seen[key] = true
			b.WriteString(key + "\n")
		}
	}
	return b.String()
}

type suspect struct {
	dir, name string
	reasons   []string
	sum       string
	owner     string
	size      int64
	written   int64 // the time programs see and can set
	placed    int64 // when the file system last touched it
	near      []nearby
	nears     int64
}

type nearby struct {
	name string
	at   int64
}

func (s *suspect) path() string { return s.dir + "/" + s.name }

// suspectsOf collects everything that is suspicious in an installation, the
// most important first.
func suspectsOf(out map[string]string, dir string) []*suspect {
	list, by := []*suspect{}, map[string]*suspect{}
	add := func(name, reason, sum string) {
		s := by[name]
		if s == nil {
			s = &suspect{dir: dir, name: name}
			by[name] = s
			list = append(list, s)
		}
		if !slices.Contains(s.reasons, reason) {
			s.reasons = append(s.reasons, reason)
		}
		s.sum = cmp.Or(s.sum, sum)
	}
	lines := func(id string, n int, take func(f []string)) {
		for l := range strings.Lines(both(out, id)[dir]) {
			if f := strings.SplitN(strings.TrimRight(l, "\n"), " ", n); len(f) == n {
				take(f)
			}
		}
	}
	lines("patterns", 2, func(f []string) { add(f[1], f[0], "") })
	lines("uploads", 2, func(f []string) { add(f[1], "uploads", f[0]) })
	lines("plugins", 3, func(f []string) {
		if f[0] == "changed" || f[0] == "extra" {
			add("wp-content/plugins/"+visible(f[2]), "plugin_"+f[0], f[1])
		}
	})
	lines("core", 2, func(f []string) {
		if f[0] == "changed" || f[0] == "extra" {
			add(visible(f[1]), "core_"+f[0], "")
		}
	})
	return list[:min(len(list), maxSuspects)]
}

func allSuspects(out map[string]string, env Env) []*suspect {
	list := []*suspect{}
	for _, dir := range installs(env) {
		list = append(list, suspectsOf(out, dir)...)
	}
	sums := map[string]string{}
	for l := range strings.Lines(out["suspect_sums"] + "\n" + out["suspect_sums_root"]) {
		if sum, file, ok := sumOf(l); ok {
			sums[file] = sum
		}
	}
	times := map[string][]string{}
	for l := range strings.Lines(out["suspect_times"] + "\n" + out["suspect_times_root"]) {
		if f := strings.SplitN(strings.TrimRight(l, "\n"), " ", 5); len(f) == 5 {
			times[f[4]] = f
		}
	}
	for _, s := range list {
		s.sum = cmp.Or(sums[s.path()], s.sum)
		if f := times[s.path()]; f != nil {
			s.written, s.placed, s.size, s.owner = seconds(f[0]), seconds(f[1]), seconds(f[2]), f[3]
		}
	}
	return list
}

// seconds is 0 for what is no number.
func seconds(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// recentSuspects are those the logs may still tell about.
func recentSuspects(out map[string]string, env Env) []*suspect {
	return slices.DeleteFunc(allSuspects(out, env), func(s *suspect) bool {
		return s.placed == 0 || env.Now.Sub(time.Unix(s.placed, 0)) > traceTime
	})
}

// within says whether a time is close to when the file came there.
func (s *suspect) within(at int64, before, after time.Duration) bool {
	return s.placed > 0 && at >= s.placed-int64(before.Seconds()) && at <= s.placed+int64(after.Seconds())
}

// digestRecent keeps the files that were changed at the same time as a suspicious one.
func digestRecent(out map[string]string, env Env, dir, text string, _ bool) string {
	list := slices.DeleteFunc(recentSuspects(out, env), func(s *suspect) bool { return s.dir != dir })
	names, count := map[*suspect][]nearby{}, map[*suspect]int{}
	for l := range strings.Lines(text) {
		when, file, ok := strings.Cut(strings.TrimRight(l, "\n"), " ")
		name, inside := strings.CutPrefix(file, dir+"/")
		at := seconds(when)
		if !ok || !inside || at == 0 {
			continue
		}
		name = visible(name)
		for _, s := range list {
			if name != s.name && s.within(at, nearTime, nearTime) {
				count[s]++
				names[s] = append(names[s], nearby{name, at})
			}
		}
	}
	b := strings.Builder{}
	for _, s := range list {
		if count[s] == 0 {
			continue
		}
		b.WriteString("count\t" + strconv.Itoa(count[s]) + "\t" + s.name + "\n")
		slices.SortStableFunc(names[s], func(a, b nearby) int { return cmp.Compare(gap(a.at, s.placed), gap(b.at, s.placed)) })
		for _, x := range names[s][:min(len(names[s]), maxNear)] {
			b.WriteString("near\t" + strconv.FormatInt(x.at, 10) + "\t" + s.name + "\t" + x.name + "\n")
		}
	}
	return b.String()
}

func gap(a, b int64) int64 { return max(a-b, b-a) }

// ---- logs ----

var (
	logFolders = []string{"/var/log/nginx", "/var/log/apache2", "/var/log/httpd", "/var/log/lighttpd"}
	journals   = []string{"/var/log/journal", "/run/log/journal"}
	transfers  = []string{"/var/log/xferlog", "/var/log/vsftpd.log", "/var/log/proftpd/xferlog"}
	logSetting = regexp.MustCompile(`(?i)^\s*(access_log|CustomLog|TransferLog)\s+"?([^"\s;]+)`)
)

// ifRecent gives a list only when there is something to look for.
func ifRecent(list ...string) func(map[string]string, Env) []string {
	return func(out map[string]string, env Env) []string {
		if len(recentSuspects(out, env)) == 0 {
			return nil
		}
		return list
	}
}

// packed logs cannot be searched with grep.
var packed = []string{".gz", ".xz", ".bz2", ".zst"}

func accessLogs(out map[string]string, env Env) []string {
	if len(recentSuspects(out, env)) == 0 {
		return nil
	}
	list := []string{}
	add := func(s string) {
		if goodValue(s) && !slices.Contains(list, s) && !slices.Contains(packed, path.Ext(s)) {
			list = append(list, s)
		}
	}
	for l := range strings.Lines(out["log_config"] + "\n" + out["log_config_root"]) {
		f := logSetting.FindStringSubmatch(l)
		if f == nil {
			continue
		}
		file := strings.NewReplacer("${APACHE_LOG_DIR}", "/var/log/apache2", "$APACHE_LOG_DIR", "/var/log/apache2").Replace(f[2])
		if rest, ok := strings.CutPrefix(file, "logs/"); ok { // Rocky and others: relative to /etc/httpd
			file = "/var/log/httpd/" + rest
		}
		if strings.HasPrefix(file, "/") && !strings.HasPrefix(file, "/dev/") {
			add(path.Clean(file))
			add(path.Clean(file) + ".1")
		}
	}
	for l := range strings.Lines(out["log_names"] + "\n" + out["log_names_root"]) {
		add(strings.TrimSpace(l))
	}
	return list
}

var logLine = regexp.MustCompile(`^(?:[^ ]+ )?([0-9a-fA-F.:]+) [^ ]+ [^ ]+ \[([^\]]+)\] "(GET|POST|PUT) ([^ ?"]+)$`)

// own are the logs that belong to the websites of an installation by their
// name. When there are none it could be any of them.
func ownLog(env Env, dir, file string) bool {
	rows, _ := env.Found["web"]["sites"].([]Row)
	names := []string{}
	for _, r := range rows {
		if d, _ := r["directory"].(string); d == dir {
			name, _ := r["name"].(string)
			aliases, _ := r["aliases"].(string)
			names = append(names, strings.FieldsFunc(name+" "+aliases, func(r rune) bool { return r == ' ' || r == ',' })...)
		}
	}
	base := path.Base(file)
	for _, n := range names {
		n, _, _ = strings.Cut(n, "/")
		if strings.Contains(n, ".") && strings.Contains(base, strings.TrimPrefix(n, "www.")) {
			return true
		}
	}
	return false
}

// foreignLog: the name of the log says that it belongs to another website.
func foreignLog(env Env, dir, file string) bool {
	if ownLog(env, dir, file) {
		return false
	}
	rows, _ := env.Found["web"]["sites"].([]Row)
	for _, r := range rows {
		if d, _ := r["directory"].(string); d != dir && ownLog(env, d, file) {
			return true
		}
	}
	return false
}

// trace is something in a log that may have to do with a suspicious file.
type trace struct {
	file              string // of the suspect
	kind              string // call, request, login, transfer
	first, last       int64
	count             int64
	address, what, at string // at: the log
}

type traces map[string]*trace

func (t traces) add(x trace) {
	key := strings.Join([]string{x.file, x.kind, x.address, x.what}, "\t")
	if was := t[key]; was != nil {
		was.first, was.last, was.count = min(was.first, x.first), max(was.last, x.last), was.count+x.count
		return
	}
	t[key] = &x
}

// text writes them for one log, the closest to the time of the file first.
func (t traces) text(list []*suspect) string {
	b := strings.Builder{}
	for _, s := range list {
		for _, kind := range []string{"call", "request", "login", "transfer"} {
			mine := []*trace{}
			for _, x := range t {
				if x.file == s.path() && x.kind == kind {
					mine = append(mine, x)
				}
			}
			slices.SortFunc(mine, func(a, b *trace) int {
				return cmp.Or(cmp.Compare(gap(a.last, s.placed), gap(b.last, s.placed)), cmp.Compare(a.address+a.what, b.address+b.what))
			})
			for _, x := range mine[:min(len(mine), maxTraces)] {
				b.WriteString(strings.Join([]string{s.path(), kind, strconv.FormatInt(x.first, 10), strconv.FormatInt(x.last, 10), strconv.FormatInt(x.count, 10), x.address, visible(x.what)}, "\t") + "\n")
			}
		}
	}
	return b.String()
}

func goodAddress(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

// digestRequests keeps who called a suspicious file, and who sent something
// to the website shortly before the file came there. Nothing else of the log is kept.
func digestRequests(out map[string]string, env Env, file, text string, _ bool) string {
	list, t := recentSuspects(out, env), traces{}
	foreign := map[string]bool{}
	for _, s := range list {
		if _, ok := foreign[s.dir]; !ok {
			foreign[s.dir] = foreignLog(env, s.dir, file)
		}
	}
	for l := range strings.Lines(text) {
		f := logLine.FindStringSubmatch(strings.TrimRight(l, "\r\n"))
		if f == nil || !goodAddress(f[1]) {
			continue
		}
		when, err := time.Parse("02/Jan/2006:15:04:05 -0700", f[2])
		if err != nil {
			continue
		}
		at := when.Unix()
		for _, s := range list {
			if foreign[s.dir] {
				continue
			}
			x := trace{file: s.path(), first: at, last: at, count: 1, address: f[1], what: f[3] + " " + f[4]}
			switch {
			case calls(f[4], s.name):
				x.kind = "call"
			case f[3] != "GET" && s.within(at, nearTime, time.Minute):
				x.kind = "request"
			default:
				continue
			}
			t.add(x)
		}
	}
	return t.text(list)
}

// calls: the address of a request leads to this file. WordPress may be in a
// folder of the website, so only the end counts; a name like index.php alone says nothing.
func calls(address, name string) bool {
	if !strings.Contains(name, "/") {
		return address == "/"+name
	}
	return strings.HasSuffix(address, "/"+name)
}

var loginLine = regexp.MustCompile(`^(\d+)(?:\.\d+)? \S+ sshd(?:-session)?\[\d+\]: Accepted (\S+) for (\S+) from (\S+) port \d+`)

// digestLogins keeps the logins over SSH in the hour before a suspicious file came there.
func digestLogins(out map[string]string, env Env, _, text string, _ bool) string {
	list, t := recentSuspects(out, env), traces{}
	for l := range strings.Lines(text) {
		f := loginLine.FindStringSubmatch(strings.TrimRight(l, "\r\n"))
		if f == nil || !goodAddress(f[4]) {
			continue
		}
		at := seconds(f[1])
		for _, s := range list {
			if s.within(at, loginTime, 0) {
				t.add(trace{file: s.path(), kind: "login", first: at, last: at, count: 1, address: f[4], what: f[3] + " (" + f[2] + ")"})
			}
		}
	}
	return t.text(list)
}

var transferLine = regexp.MustCompile(`^(\w{3} \w{3} +\d+ \d\d:\d\d:\d\d \d{4}) \d+ (\S+) \d+ (.+) [ab] \S+ i [arg] (\S+) `)

// digestTransfers finds who sent a suspicious file over FTP. The log has the
// time without its zone: it is the one that fits the time of the file.
func digestTransfers(out map[string]string, env Env, _, text string, _ bool) string {
	list, t := recentSuspects(out, env), traces{}
	for l := range strings.Lines(text) {
		f := transferLine.FindStringSubmatch(l)
		if f == nil || !goodAddress(f[2]) {
			continue
		}
		when, err := time.Parse("Mon Jan _2 15:04:05 2006", f[1])
		if err != nil {
			continue
		}
		for _, s := range list {
			if f[3] != s.path() && !strings.HasSuffix(s.path(), "/"+strings.TrimPrefix(f[3], "/")) {
				continue
			}
			const quarter = 15 * 60
			zone := int64(math.Round(float64(when.Unix()-s.placed)/quarter)) * quarter
			at := when.Unix() - zone
			if gap(zone, 0) > 14*3600 || !s.within(at, nearTime, time.Minute) {
				continue
			}
			t.add(trace{file: s.path(), kind: "transfer", first: at, last: at, count: 1, address: f[2], what: f[4]})
		}
	}
	return t.text(list)
}

// openParts are what could not be compared (completely): "core" and
// "plugins/<slug>". That a file there is no longer different says nothing.
func openParts(out map[string]string, dir string) []string {
	open := []string{}
	core := both(out, "core")[dir]
	if !strings.Contains("\n"+core, "\ncompared ") || strings.Count(core, "\n") > maxFindings {
		open = append(open, "core")
	}
	states, lines := map[string]string{}, map[string]int{}
	for l := range strings.Lines(both(out, "plugins")[dir]) {
		if f := strings.SplitN(strings.TrimRight(l, "\n"), " ", 3); len(f) == 3 && f[0] == "plugin" {
			states[f[2]] = f[1]
		} else if len(f) == 3 {
			slug, _, _ := strings.Cut(f[2], "/")
			lines[slug]++
		}
	}
	slugs := map[string]bool{}
	for _, r := range extensionsOf(dir, both(out, "extensions")[dir]) {
		if slug, _ := r["slug"].(string); r["kind"] == "plugin" {
			slugs[slug] = true
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(slugs)) {
		if s := states[slug]; s != "ok" && s != "missing" && s != "changed" || lines[slug] >= maxFindings {
			open = append(open, "plugins/"+slug)
		}
	}
	return open
}

// parseTraces fills the tables with what is suspicious.
func parseTraces(v Values, out map[string]string, env Env) {
	scans, open, suspects, near, found := []Row{}, []Row{}, []Row{}, []Row{}, []Row{}
	looked, uploads, plugins := both(out, "patterns"), both(out, "uploads"), both(out, "plugins")
	for _, dir := range slices.Sorted(slices.Values(installs(env))) {
		text, ok := looked[dir]
		if !ok {
			continue
		}
		all := "no"
		if strings.HasPrefix(text, whole) && strings.HasPrefix(uploads[dir], whole) && (len(pluginsOf(out, dir)) == 0 || strings.HasPrefix(plugins[dir], whole)) &&
			!strings.Contains(plugins[dir], "plugin "+waiting+" ") && len(suspectsOf(out, dir)) < maxSuspects {
			all = "yes"
		}
		scans = append(scans, Row{"directory": dir, "whole": all})
		for _, part := range openParts(out, dir) {
			open = append(open, Row{"directory": dir, "part": part})
		}
	}
	list := allSuspects(out, env)
	dirs := map[string]string{}
	counts, recent := map[string]int64{}, both(out, "recent")
	for _, s := range list {
		dirs[s.path()] = s.dir
	}
	for dir, text := range recent {
		for l := range strings.Lines(text) {
			f := strings.Split(strings.TrimRight(l, "\n"), "\t")
			switch {
			case f[0] == "count" && len(f) == 3:
				counts[dir+"/"+f[2]] = seconds(f[1])
			case f[0] == "near" && len(f) == 4:
				near = append(near, Row{"directory": dir, "file": f[2], "name": f[3], "at": seconds(f[1])})
			}
		}
	}
	for _, s := range list {
		r := Row{"directory": s.dir, "file": s.name, "reasons": strings.Join(s.reasons, " "), "sum": s.sum, "owner": s.owner, "near": counts[s.path()]}
		if s.placed > 0 {
			r["size"], r["written"], r["placed"] = s.size, s.written, s.placed
		}
		suspects = append(suspects, r)
	}
	for _, id := range []string{"requests", "logins", "transfers"} {
		for log, text := range both(out, id) {
			for l := range strings.Lines(text) {
				f := strings.SplitN(strings.TrimRight(l, "\n"), "\t", 7)
				if len(f) != 7 || dirs[f[0]] == "" {
					continue
				}
				dir := dirs[f[0]]
				found = append(found, Row{"directory": dir, "file": strings.TrimPrefix(f[0], dir+"/"), "kind": f[1], "first": seconds(f[2]), "last": seconds(f[3]), "count": seconds(f[4]), "address": f[5], "what": f[6], "log": log})
			}
		}
	}
	v["scans"], v["open"], v["suspects"], v["near"], v["traces"] = scans, open, suspects, near, found
}
