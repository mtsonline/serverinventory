package probe

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Who may do everything on a server, who gets in with a key, and what runs at
// set times: the three places where somebody who has broken in stays.

//go:embed modules/access.json
var accessManifest []byte

type account struct{ name, uid, gid, home, shell string }

func accounts(out map[string]string) []account {
	list := []account{}
	for l := range strings.Lines(out["passwd"]) {
		if f := strings.Split(strings.TrimSpace(l), ":"); len(f) >= 7 && f[0] != "" && f[0][0] != '#' && f[0][0] != '+' && f[0][0] != '-' {
			list = append(list, account{f[0], f[2], f[3], path.Clean(first(f[5], "/")), path.Base(first(f[6], "sh"))})
		}
	}
	return list
}

// whichever joins the answers of a command without and with the rights of root.
// Either there is only one of them, or the second one has everything.
func whichever(out map[string]string, id string) string {
	if s, ok := out[id+"_root"]; ok {
		return s
	}
	return out[id]
}

var accessLists = Lists{
	"homes": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, a := range accounts(out) {
			if a.home != "/" && !strings.HasPrefix(a.home, "/proc") && !strings.HasPrefix(a.home, "/dev") {
				list = append(list, a.home)
			}
		}
		return list
	},
	"key_files": func(out map[string]string, _ Env) []string {
		found := map[string]bool{}
		for _, id := range []string{"key_files", "key_files_root"} { // the rights may differ from home to home
			for l := range strings.Lines(out[id]) {
				found[strings.TrimSpace(l)] = true
			}
		}
		list := []string{}
		for _, f := range keyFiles(out) {
			// at the usual place only what is there, elsewhere it has to be tried
			if found[f.file] || !strings.HasPrefix(path.Base(f.file), "authorized_keys") || path.Base(path.Dir(f.file)) != ".ssh" {
				list = append(list, f.file)
			}
		}
		return list
	},
	"job_files": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, r := range jobs(out) {
			f := r["file"].(string)
			if list = append(list, f); otherName(f) != "" {
				list = append(list, otherName(f))
			}
		}
		return list
	},
}

// noLogin: whoever logs in with this account gets no shell.
func (a account) noLogin() bool { return a.shell == "nologin" || a.shell == "false" }

type keyFile struct{ file, account string }

var sshdWord = regexp.MustCompile(`"([^"]*)"|[^\s"]+`)

// sshdValues are what a line of sshd_config sets, "" for another option.
func sshdValues(line, option string) []string {
	line = strings.TrimSpace(line)
	name, rest, ok := strings.Cut(strings.Replace(line, "=", " ", 1), " ")
	if !ok || !strings.EqualFold(name, option) {
		return nil
	}
	list := []string{}
	for _, m := range sshdWord.FindAllStringSubmatch(rest, -1) {
		if strings.HasPrefix(m[0], "#") {
			break
		}
		list = append(list, first(m[1], strings.Trim(m[0], `"`)))
	}
	return list
}

// keyFiles are the files in which the SSH server looks for the keys of each account.
func keyFiles(out map[string]string) []keyFile {
	names := []string{}
	for l := range strings.Lines(strings.ReplaceAll(whichever(out, "sshd"), "\t", " ")) {
		// several lines may count, for some accounts only: rather one file too many
		names = append(names, sshdValues(l, "AuthorizedKeysFile")...)
	}
	if len(names) == 0 {
		names = []string{".ssh/authorized_keys", ".ssh/authorized_keys2"}
	}
	list := []keyFile{}
	for _, a := range accounts(out) {
		for _, n := range names {
			if strings.EqualFold(n, "none") {
				continue
			}
			f := strings.NewReplacer("%%", "%", "%h", a.home, "%u", a.name, "%U", a.uid).Replace(n)
			if !strings.HasPrefix(f, "/") {
				f = a.home + "/" + f
			}
			if x := (keyFile{path.Clean(f), a.name}); !slices.Contains(list, x) {
				list = append(list, x)
			}
		}
	}
	return list
}

// equal to root: who may use them can start a container or a machine with all files of the server.
var mightyGroups = []string{"docker", "lxd", "incus", "incus-admin", "libvirt", "disk"}

// whole: the server has answered all of these, and what it did not name is not there.
func (e Env) whole(ids ...string) bool {
	good := func(id string) bool {
		why, ran := e.Why[id]
		return ran && (why == "" || why == "missing")
	}
	for _, id := range ids { // what is not there for everybody is not there for root either
		if !good(id) && !good(id+"_root") {
			return false
		}
	}
	return true
}

// allKeys: every file with keys was read. ssh-keygen may be missing, and names
// with unusual characters are never put into a command.
func allKeys(out map[string]string, env Env) bool {
	if !env.whole("sshd", "key_files", "keys") {
		return false
	}
	for _, h := range accessLists["homes"](out, env) {
		if !goodValue(h) {
			return false
		}
	}
	got := map[string]bool{}
	for _, id := range []string{"keys", "keys_root"} {
		for f, s := range blocks(out[id]) {
			got[f] = got[f] || strings.TrimSpace(s) != ""
		}
	}
	have := map[string]bool{}
	for _, id := range []string{"key_files", "key_files_root"} {
		for l := range strings.Lines(out[id]) {
			have[strings.TrimSpace(l)] = true
		}
	}
	for _, f := range keyFiles(out) {
		if !goodValue(f.file) || have[f.file] && !got[f.file] {
			return false
		}
	}
	return true
}

func parseAccess(out map[string]string, env Env) Values {
	v, whole := Values{}, []string{}
	if _, ok := out["passwd"]; ok {
		rows := admins(out, env.whole("sudoers"))
		v["admins"], v["admin_count"] = rows, int64(len(rows))
		if env.whole("passwd", "group", "sudoers", "doas") {
			whole = append(whole, "admin")
		}
		all := allKeys(out, env)
		if rows := keys(out); all || len(rows) > 0 {
			v["keys"], v["key_count"] = rows, int64(len(rows))
		}
		if all {
			whole = append(whole, "key")
		}
	}
	for l := range strings.Lines(strings.ReplaceAll(whichever(out, "sshd"), "\t", " ")) {
		if w := sshdValues(l, "AuthorizedKeysCommand"); len(w) > 0 && !strings.EqualFold(w[0], "none") {
			v["key_command"] = w[0]
		}
	}
	all := env.whole("cron", "crontabs", "scripts", "timers", "unit_links")
	if rows := jobs(out); all || len(rows) > 0 {
		packages := owners(out)
		for _, r := range rows {
			f := r["file"].(string)
			r["package"] = first(packages[f], packages[otherName(f)])
		}
		v["jobs"], v["job_count"] = rows, int64(len(rows))
	}
	if all {
		whole = append(whole, "job")
	}
	if len(whole) > 0 {
		v["whole"] = strings.Join(whole, " ")
	}
	return v
}

func admins(out map[string]string, none bool) []Row {
	list := accounts(out)
	why := map[string][]string{}
	add := func(name, reason string) {
		if !slices.Contains(why[name], reason) {
			why[name] = append(why[name], reason)
		}
	}
	for _, a := range list {
		if a.uid == "0" {
			add(a.name, "uid0")
		}
	}
	members := map[string][]string{} // by name and by "#number"
	for l := range strings.Lines(out["group"]) {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) < 4 || f[0] == "" {
			continue
		}
		in := []string{}
		for m := range strings.SplitSeq(f[3], ",") {
			if m != "" {
				in = append(in, m)
			}
		}
		for _, a := range list {
			if a.gid == f[2] && !slices.Contains(in, a.name) {
				in = append(in, a.name)
			}
		}
		members[f[0]], members["#"+f[2]] = in, in
	}
	group := func(name, reason string) {
		in := members[name]
		for _, m := range in {
			add(m, reason+":"+name)
		}
		if len(in) == 0 && strings.HasPrefix(reason, "sudo") { // perhaps its members come from a directory
			add("%"+name, reason)
		}
	}
	for _, g := range mightyGroups {
		for _, m := range members[g] {
			add(m, "group:"+g)
		}
	}
	_, plain := out["sudoers"]
	_, root := out["sudoers_root"]
	if plain || root || none { // none: there is no sudo
		sudoers(whichever(out, "sudoers"), list, add, group)
	} else { // not readable: what these groups are for on nearly every system
		for _, g := range []string{"sudo", "wheel", "admin"} {
			for _, m := range members[g] {
				add(m, "group:"+g)
			}
		}
	}
	for l := range strings.Lines(whichever(out, "doas")) {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != "permit" {
			continue
		}
		f = f[1:]
		for len(f) > 1 && slices.Contains([]string{"nopass", "nolog", "persist", "keepenv"}, f[0]) {
			f = f[1:]
		}
		if f[0] == "setenv" {
			if i := slices.IndexFunc(f, func(w string) bool { return strings.HasSuffix(w, "}") }); i > 0 && i+1 < len(f) {
				f = f[i+1:]
			}
		}
		reason := "sudo"
		if slices.Contains(f, "cmd") {
			reason = "sudo_some"
		}
		if g, ok := strings.CutPrefix(f[0], ":"); ok {
			group(g, reason)
		} else {
			add(f[0], reason)
		}
	}
	rows := []Row{}
	for _, name := range slices.Sorted(maps.Keys(why)) {
		rows = append(rows, Row{"account": name, "reasons": strings.Join(why[name], " ")})
	}
	return rows
}

var (
	sudoAlias = regexp.MustCompile(`^(User|Runas|Host|Cmnd|Cmd)_Alias\s+(.*)$`)
	sudoNames = regexp.MustCompile(`(?:^|:)\s*([A-Z][A-Z0-9_]*)\s*=`) // several in one line
	sudoAll   = regexp.MustCompile(`(^|[\s,:)])ALL\s*(,|$)`)
)

// sudoers reads who may do something as somebody else. What a rule allows
// matters only in so far as it is everything or not.
func sudoers(text string, list []account, add func(name, reason string), group func(name, reason string)) {
	lines, line := []string{}, ""
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\r\n")
		if s, ok := strings.CutSuffix(l, `\`); ok {
			line += s + " "
			continue
		}
		lines, line = append(lines, strings.TrimSpace(line+l)), ""
	}
	alias := map[string][]string{}
	split := func(s string) []string {
		out := []string{}
		for w := range strings.SplitSeq(s, ",") {
			if w = strings.Trim(strings.TrimSpace(w), `"`); w != "" {
				out = append(out, w)
			}
		}
		return out
	}
	for _, l := range lines {
		if m := sudoAlias.FindStringSubmatch(l); m != nil && m[1] == "User" {
			for i, at := 0, sudoNames.FindAllStringSubmatchIndex(m[2], -1); i < len(at); i++ {
				end := len(m[2])
				if i+1 < len(at) {
					end = at[i+1][0]
				}
				alias[m[2][at[i][2]:at[i][3]]] = split(m[2][at[i][1]:end])
			}
		}
	}
	var who func(w, reason string, depth int)
	who = func(w, reason string, depth int) {
		switch {
		case strings.HasPrefix(w, "!") || depth > 5:
		case alias[w] != nil:
			for _, x := range alias[w] {
				who(x, reason, depth+1)
			}
		case strings.HasPrefix(w, "%:"):
			add("%"+strings.ReplaceAll(w[2:], `\\`, `\`), reason)
		case strings.HasPrefix(w, "%"):
			group(w[1:], reason)
		case strings.HasPrefix(w, "#"):
			for _, a := range list {
				if a.uid == w[1:] {
					add(a.name, reason)
				}
			}
		default:
			add(strings.ReplaceAll(w, `\`, ""), reason)
		}
	}
	for _, l := range lines {
		if l == "" || l[0] == '@' || strings.HasPrefix(l, "Defaults") || sudoAlias.MatchString(l) || l[0] == '#' && (len(l) < 2 || l[1] < '0' || l[1] > '9') {
			continue
		}
		left, right, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		left = strings.TrimSpace(left)
		i := strings.LastIndexAny(left, " \t") // the last word are the hosts, unless there are several
		for i > 0 && strings.HasSuffix(strings.TrimSpace(left[:i]), ",") {
			i = strings.LastIndexAny(strings.TrimSpace(left[:i]), " \t")
		}
		if i <= 0 {
			continue
		}
		reason := "sudo_some"
		if sudoAll.MatchString(regexp.MustCompile(`\([^)]*\)`).ReplaceAllString(right, " ")) {
			reason = "sudo"
		}
		for _, w := range split(left[:i]) {
			who(w, reason, 0)
		}
	}
}

var keyLine = regexp.MustCompile(`^([0-9]+) (SHA256:[A-Za-z0-9+/]{43}) (.*)\(([A-Z0-9-]+)\)$`)

// keys are the keys with access, for each account. An account without a shell
// that only shares the home of another one (operator and root on Red Hat) is
// not a second way in.
func keys(out map[string]string) []Row {
	list, mute := keyFiles(out), map[string]bool{}
	for _, a := range accounts(out) {
		mute[a.name] = a.noLogin()
	}
	found := blocks(out["keys"])
	for f, s := range blocks(out["keys_root"]) {
		found[f] = s
	}
	rows, seen := []Row{}, map[string]bool{}
	for _, f := range list {
		if mute[f.account] && slices.ContainsFunc(list, func(o keyFile) bool { return o.file == f.file && !mute[o.account] }) {
			continue
		}
		for l := range strings.Lines(found[f.file]) {
			m := keyLine.FindStringSubmatch(strings.TrimSpace(l))
			if m == nil || seen[f.account+" "+m[2]] {
				continue
			}
			seen[f.account+" "+m[2]] = true
			comment := strings.TrimSpace(m[3])
			if comment == "no comment" {
				comment = ""
			}
			rows = append(rows, Row{"account": f.account, "fingerprint": m[2], "type": m[4] + " " + m[1], "comment": comment, "file": f.file})
		}
	}
	return rows
}

var (
	cronTimes  = regexp.MustCompile(`^(@[a-z]+|(?:[0-9*,/A-Za-z~-]+[ \t]+){4}[0-9*,/A-Za-z~-]+)[ \t]+(.*)$`)
	cronBackup = regexp.MustCompile(`~$|[.](dpkg-[a-z]+|rpm[a-z]+|swp|bak|placeholder)$`)
	timerUnit  = regexp.MustCompile(`/([^/]+)[.](timer|service)(?:[.]d/[^/]+)?$`)
)

// jobs are what runs at set times: lines of cron, scripts in its folders and
// timers of systemd.
func jobs(out map[string]string) []Row {
	rows, seen := []Row{}, map[string]bool{}
	add := func(file, account, schedule, command string) {
		full := account + "\x00" + schedule + "\x00" + command
		// Alpine has the same folder under two names
		if key := path.Base(file) + "\x00" + full; seen[key] {
			return
		} else {
			seen[key] = true
		}
		sum := sha256.Sum256([]byte(full))
		// enough to see that something hidden has changed, too little to guess what it is
		rows = append(rows, Row{"file": file, "account": account, "schedule": schedule, "command": shown(command), "mark": hex.EncodeToString(sum[:2])[:3], "package": ""})
	}
	for _, id := range []string{"cron", "crontabs"} {
		for l := range strings.Lines(whichever(out, id)) {
			file, line, ok := strings.Cut(strings.TrimSpace(l), ":")
			if !ok || cronBackup.MatchString(file) {
				continue
			}
			m := cronTimes.FindStringSubmatch(strings.TrimSpace(line))
			if m == nil { // a remark or a variable
				continue
			}
			schedule, command, account := strings.Join(strings.Fields(m[1]), " "), m[2], path.Base(file)
			if file == "/etc/crontab" || strings.HasPrefix(file, "/etc/cron.d/") {
				account, command, _ = strings.Cut(strings.Join(strings.Fields(command), " "), " ")
			}
			add(file, account, schedule, command)
		}
	}
	for l := range strings.Lines(whichever(out, "scripts")) {
		file := strings.TrimSpace(l)
		folder := path.Base(path.Dir(file))
		if cronBackup.MatchString(file) || strings.HasPrefix(path.Base(file), ".") || !strings.HasPrefix(folder, "cron.") && !strings.HasPrefix(file, "/etc/periodic/") {
			continue
		}
		add(file, "root", strings.TrimPrefix(folder, "cron."), file)
	}
	timers(out, add)
	return rows
}

// unitLink is a line of find about a link to where the units of packages lie.
var unitLink = regexp.MustCompile(` (/etc/systemd/system/\S+) -> ((?:/usr)?/lib/systemd/system/[^/\s]+)$`)

// otherName: /lib is a link to /usr/lib nearly everywhere, but dpkg only knows a
// file by the name in its package, and links may use the other one.
func otherName(file string) string {
	switch {
	case strings.HasPrefix(file, "/lib/systemd/"):
		return "/usr" + file
	case strings.HasPrefix(file, "/usr/lib/systemd/"):
		return strings.TrimPrefix(file, "/usr")
	}
	return ""
}

// timers adds the timers that are switched on or were written on this server.
// A package that only had its own timer switched on is found by the file the
// link leads to. As soon as anything about the timer or what it starts was
// written here, that file stands for it, and it belongs to no package.
func timers(out map[string]string, add func(file, account, schedule, command string)) {
	links := map[string]string{}
	for l := range strings.Lines(out["unit_links"]) {
		if m := unitLink.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			links[m[1]] = m[2]
		}
	}
	type unit struct {
		file, own, starts, account, command string
		times                               []string
	}
	units := map[string]*unit{}
	for l := range strings.Lines(out["timers"]) {
		file, set, ok := strings.Cut(strings.TrimSpace(l), ":")
		m := timerUnit.FindStringSubmatch(file)
		name, value, _ := strings.Cut(set, "=")
		if !ok || m == nil || value == "" {
			continue
		}
		u := units[m[1]+"."+m[2]]
		if u == nil {
			u = &unit{}
			units[m[1]+"."+m[2]] = u
		}
		shorter := func(old *string, file string) {
			if *old == "" || len(file) < len(*old) { // the file itself and not the link that switches it on
				*old = file
			}
		}
		if to := links[file]; to != "" {
			shorter(&u.file, to)
		} else {
			shorter(&u.own, file)
		}
		switch {
		case name == "User":
			u.account = value
		case name == "ExecStart" && u.command == "":
			u.command = strings.TrimLeft(value, "-@:+!|")
		case name == "Unit":
			u.starts = strings.TrimSuffix(value, ".service")
		case strings.HasPrefix(name, "On") && !slices.Contains(u.times, strings.TrimPrefix(name, "On")+"="+value):
			u.times = append(u.times, strings.TrimPrefix(name, "On")+"="+value)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(units)) {
		name, ok := strings.CutSuffix(id, ".timer")
		if !ok {
			continue
		}
		u, s := units[id], &unit{}
		if x := units[first(u.starts, name)+".service"]; x != nil {
			s = x
		}
		add(first(first(u.own, s.own), u.file), first(s.account, "root"), strings.Join(u.times, ", "), first(s.command, first(u.starts, name)+".service"))
	}
}

var (
	plainWord = regexp.MustCompile(`^(?:[A-Za-z0-9._/+-]+|\[+|\]+)$`)
	plainPath = regexp.MustCompile(`^[~]?/[A-Za-z0-9._/+-]*$`)
	optionOf  = regexp.MustCompile(`^--?[A-Za-z][A-Za-z-]*$`)
	between   = regexp.MustCompile(`^(?:&&|\|\|?|;|&|[0-9&]?>>?|<|[0-9]>&[0-9]|\(|\)|\{|\})$`)
	starters  = []string{"sudo", "nice", "ionice", "env", "nohup", "exec", "time", "timeout", "bash", "sh", "test", "[", "!", "cd", "if", "then", "do", "else"}
)

// shown is a command without what may be secret in it: only programs, paths
// and names of options stay, the rest becomes "…".
func shown(command string) string {
	out, program := []string{}, true
	for _, w := range strings.Fields(command) {
		end := ""
		if s, ok := strings.CutSuffix(w, ";"); ok && s != "" {
			w, end = s, ";"
		}
		keep := "…"
		switch {
		case between.MatchString(w):
			keep, program = w, !strings.ContainsAny(w, "<>")
		case program && plainWord.MatchString(w) && len(w) < 100:
			keep, program = w, slices.Contains(starters, path.Base(w))
		case optionOf.MatchString(w) && len(w) < 40, plainPath.MatchString(w) && len(w) < 200:
			keep = w
		case strings.HasPrefix(w, "http://"), strings.HasPrefix(w, "https://"), strings.HasPrefix(w, "ftp://"):
			if u, err := url.Parse(w); err == nil && u.Host != "" {
				keep = u.Scheme + "://" + u.Host + "/…"
			}
		}
		if end != "" {
			program = true
		}
		if n := len(out); keep == "…" && end == "" && n > 0 && out[n-1] == "…" {
			continue
		}
		out = append(out, keep+end)
	}
	s := strings.Join(out, " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

// owners are the packages the files of jobs come from.
func owners(out map[string]string) map[string]string {
	of := map[string]string{}
	for l := range strings.Lines(out["dpkg"]) {
		if pkg, file, ok := strings.Cut(strings.TrimSpace(l), ": "); ok && !strings.HasPrefix(pkg, "diversion ") {
			of[file] = pkg
		}
	}
	for file, s := range blocks(out["rpm"]) {
		if s = strings.TrimSpace(s); s != "" && !strings.Contains(s, " ") {
			of[file] = s
		}
	}
	for l := range strings.Lines(out["apk"]) {
		if file, pkg, ok := strings.Cut(strings.TrimSpace(l), " is owned by "); ok {
			of[file] = pkg
		}
	}
	return of
}
