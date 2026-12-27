package probe

import (
	_ "embed"
	"encoding/xml"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed modules/updates.json
var updatesManifest []byte

// newest reads lines "1700000000 /path" and returns the latest time and the paths.
func newest(s string) (at int64, paths []string) {
	for line := range strings.Lines(s) {
		when, path, _ := strings.Cut(strings.TrimSpace(line), " ")
		if n, ok := number(when); ok {
			at, paths = max(at, n), append(paths, path)
		}
	}
	return at, paths
}

// parseUpdates never says "nothing is missing" without a package list: an
// empty answer means that only when the package manager had something to
// compare with.
func parseUpdates(out map[string]string, env Env) Values {
	if onWindows(out) {
		return updatesWindows(out)
	}
	v := Values{}
	kv := keyValues(out["os_release"])
	var packages, notices []Row // notices: whole patches, which are not counted as packages
	var done, known bool        // the packages could be read; security updates are marked
	security := int64(-1)
	var at int64
	var paths []string
	has := func(id string) bool { _, ok := out[id]; return ok }
	rpm := func(name string, lists ...string) {
		v["manager"] = name
		for _, l := range lists {
			n, p := newest(out[l])
			at, paths = max(at, n), append(paths, p...)
		}
		known = kv["ID"] != "centos" // its package sources have no notices
		if s, ok := out[name]; ok && len(paths) > 0 {
			important, marked := out[name+"_security"]
			packages, done, known = parseRPM(s, important), true, known && marked
		}
	}
	switch {
	case has("apt_lists"):
		v["manager"] = "apt"
		at, paths = newest(out["apt_lists"])
		if n, ok := number(out["apt_stamp"]); ok {
			at = max(at, n)
		}
		known = slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, "-security") })
		if s, ok := out["apt"]; ok && len(paths) > 0 {
			list, listed := out["apt_list"]
			packages, done, known = parseApt(s, list), true, known && listed
		}
	case has("dnf_version"):
		rpm("dnf", "dnf_lists", "dnf5_lists")
	case has("yum_version"):
		rpm("yum", "yum_lists")
	case has("zypper_lists"):
		v["manager"] = "zypper"
		at, paths = newest(out["zypper_lists"])
		known = kv["ID"] != "opensuse-tumbleweed"
		if list, ok := parseZypper(out["zypper"], "package"); ok && len(paths) > 0 {
			packages, done = list, true
			patches, ok := parseZypper(out["zypper_patches"], "patch")
			if known = known && ok; known {
				security = int64(len(patches))
				notices = patches
			}
		}
	case has("apk_lists"):
		v["manager"] = "apk"
		at, paths = newest(out["apk_lists"])
		if s, ok := out["apk"]; ok && len(paths) > 0 {
			packages, done = parseApk(s), true
		}
	case has("pacman_lists"):
		v["manager"] = "pacman"
		at, paths = newest(out["pacman_lists"])
		if s, ok := out["pacman"]; ok && len(paths) > 0 {
			packages, done = parsePacman(s), true
		}
	case has("pkg_lists"):
		v["manager"] = "pkg"
		at, paths = newest(out["pkg_lists"])
		if s, ok := out["pkg"]; ok && len(paths) > 0 {
			packages, done = parsePkg(s), true
		}
	case strings.HasPrefix(out["uname"], "Darwin "):
		v["manager"] = "softwareupdate"
		if t, err := time.Parse("2006-01-02 15:04:05 -0700", strings.TrimSpace(out["mac_searched"])); err == nil {
			at, paths = t.Unix(), []string{"/Library/Preferences"}
			if s, ok := out["mac"]; ok {
				packages, done = parseSoftwareUpdate(s), true
			}
		}
	default:
		v["lists"] = "unsupported"
		return v
	}
	v["lists"] = "missing"
	if len(paths) > 0 {
		v["lists"], v["lists_at"], v["security_known"] = "ok", at, "no"
		if known {
			v["security_known"] = "yes"
		}
	}
	if done {
		slices.SortStableFunc(packages, func(a, b Row) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
		v["updates"], v["packages"] = int64(len(packages)), append(notices, packages...)
		if known {
			if security < 0 {
				security = 0
				for _, p := range packages {
					if k := p["kind"]; k == "security" || k == "held_security" {
						security++
					}
				}
			}
			v["security"] = security
		}
	}
	parseReboot(out, v)
	return v
}

var (
	// "Inst libc6 [2.36-9] (2.36-9+deb12u4 Debian:12.5/stable [amd64])"; without [old] it is a new package
	aptInst = regexp.MustCompile(`^Inst (\S+) \[([^\]]+)\] \((\S+) `)
	// "libssl3/jammy-updates,jammy-security 3.0.2-0ubuntu1.15 amd64 [upgradable from: 3.0.2-0ubuntu1.10]"
	aptLine = regexp.MustCompile(`^([^/\s]+)/(\S+) (\S+) (\S+)(?: \[(.+)\])?$`)
)

// parseApt takes from the simulation what an upgrade would do now (without
// what Ubuntu still holds back for a gradual rollout), and from the list the
// versions in between: a fix for the security counts, too, when an even newer
// normal version is there.
func parseApt(sim, list string) []Row {
	type version struct{ installed, available, security string }
	all := map[string]*version{}
	for block := range strings.SplitSeq(list, "\n\n") {
		var x *version
		for line := range strings.Lines(block) { // newest version first
			f := aptLine.FindStringSubmatch(strings.TrimSpace(line))
			if f == nil {
				continue
			}
			if x == nil {
				x = &version{available: f[3], installed: strings.TrimPrefix(f[5], "upgradable from: ")}
				all[f[1]+":"+f[4]] = x
				if all[f[1]] == nil {
					all[f[1]] = x
				}
			}
			if f[3] == x.installed || strings.HasPrefix(f[5], "installed") {
				break
			}
			if slices.ContainsFunc(strings.Split(f[2], ","), func(s string) bool { return strings.HasSuffix(s, "-security") }) {
				x.security = f[3]
			}
		}
	}
	rows := []Row{}
	kept := false
	for line := range strings.Lines(sim) {
		line = strings.TrimRight(line, "\r\n")
		if f := aptInst.FindStringSubmatch(line); f != nil {
			kind := "normal"
			if x := all[f[1]]; x != nil && x.security != "" {
				kind = "security"
			}
			rows = append(rows, Row{"name": f[1], "kind": kind, "installed": f[2], "available": f[3]})
			continue
		}
		if !strings.HasPrefix(line, " ") {
			kept = strings.Contains(line, "kept back")
			continue
		}
		if !kept {
			continue
		}
		for _, name := range strings.Fields(line) {
			row := Row{"name": name, "kind": "held"}
			if x := all[name]; x != nil {
				row["installed"], row["available"] = x.installed, x.available
				if x.security != "" {
					row["kind"] = "held_security"
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// rpmLines reads "name.arch  version  repository". Long lines are wrapped,
// so it goes by words. It ends where the replaced packages are listed.
func rpmLines(s string) [][3]string {
	s, _, _ = strings.Cut(s, "\nObsoleting")
	out := [][3]string{}
	f := strings.Fields(s)
	for i := 0; i+2 < len(f); {
		dot := strings.LastIndex(f[i], ".")
		if dot > 0 && strings.Contains(f[i+1], "-") && f[i+1][0] >= '0' && f[i+1][0] <= '9' {
			out = append(out, [3]string{f[i], f[i+1], f[i+2]})
			i += 3
			continue
		}
		i++ // a remark in between
	}
	return out
}

func parseRPM(all, security string) []Row {
	important := map[string]bool{}
	for _, p := range rpmLines(security) {
		important[p[0]] = true
	}
	rows := []Row{}
	seen := map[string]bool{}
	for _, p := range rpmLines(all) {
		if seen[p[0]] {
			continue
		}
		seen[p[0]] = true
		kind := "normal"
		if important[p[0]] {
			kind = "security"
		}
		rows = append(rows, Row{"name": p[0], "kind": kind, "available": p[1]})
	}
	return rows
}

// parseZypper reads the XML of list-updates (packages) or list-patches.
func parseZypper(s, kind string) ([]Row, bool) {
	var doc struct {
		Status struct {
			Lists []struct {
				Updates []struct {
					Kind     string `xml:"kind,attr"`
					Name     string `xml:"name,attr"`
					Edition  string `xml:"edition,attr"`
					Old      string `xml:"edition-old,attr"`
					Category string `xml:"category,attr"`
					Status   string `xml:"status,attr"`
				} `xml:"update"`
			} `xml:"update-list"`
		} `xml:"update-status"`
	}
	if s == "" || xml.Unmarshal([]byte(s), &doc) != nil {
		return nil, false
	}
	rows := []Row{}
	for _, l := range doc.Status.Lists {
		for _, u := range l.Updates {
			switch {
			case u.Kind != kind, u.Name == "":
			case kind == "patch":
				if u.Category == "security" && (u.Status == "" || u.Status == "needed") {
					rows = append(rows, Row{"name": u.Name, "kind": "security", "available": u.Edition})
				}
			default:
				rows = append(rows, Row{"name": u.Name, "kind": "normal", "installed": u.Old, "available": u.Edition})
			}
		}
	}
	return rows, len(doc.Status.Lists) > 0
}

// "musl-1.2.5-r1 x86_64 {musl} (MIT) [upgradable from: musl-1.2.5-r0]"
var apkLine = regexp.MustCompile(`^(\S+)-(\d\S*-r\d+) .*\[upgradable from: (\S+)-(\d\S*-r\d+)\]`)

func parseApk(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		if f := apkLine.FindStringSubmatch(line); f != nil {
			rows = append(rows, Row{"name": f[1], "kind": "normal", "installed": f[4], "available": f[2]})
		}
	}
	return rows
}

// "linux 6.12.1-1 -> 6.12.4-1 [ignored]"
func parsePacman(s string) []Row {
	rows := []Row{}
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 4 || f[2] != "->" {
			continue
		}
		kind := "normal"
		if len(f) > 4 {
			kind = "held"
		}
		rows = append(rows, Row{"name": f[0], "kind": kind, "installed": f[1], "available": f[3]})
	}
	return rows
}

// parseReboot: "yes" needs a sign for it, "no" as well. Without any, as in a
// container, the field stays away.
func parseReboot(out map[string]string, v Values) {
	if _, ok := out["reboot_file"]; ok {
		names := strings.Fields(out["reboot_packages"])
		slices.Sort(names)
		v["reboot"], v["reboot_for"] = "yes", strings.Join(slices.Compact(names), ", ")
		return
	}
	if f := strings.Fields(out["kernel_bsd"]); len(f) == 2 { // installed and running
		if v["reboot"] = "no"; f[0] != f[1] {
			v["reboot"], v["reboot_for"] = "yes", f[0]
		}
		return
	}
	for _, id := range []string{"rpm_restart", "zypper_restart"} {
		s := strings.ToLower(out[id])
		switch {
		case strings.Contains(s, "not necessary"), strings.Contains(s, "should not be"):
			v["reboot"] = "no"
		case strings.Contains(s, "reboot is required"), strings.Contains(s, "reboot is suggested"):
			v["reboot"] = "yes"
			return
		}
	}
	f := strings.Fields(out["uname"])
	kernels := strings.Fields(out["kernels"])
	// a container runs on the kernel of its host
	if c := strings.TrimSpace(out["container"]); len(f) < 2 || len(kernels) == 0 || c != "" && c != "none" {
		return
	}
	if !slices.Contains(kernels, f[1]) {
		if k := newestKernel(kernels, f[1]); k != "" { // replaced by an update
			v["reboot"], v["reboot_for"] = "yes", k
		}
		return
	}
	if k := newestKernel(kernels, f[1]); k != f[1] {
		v["reboot"], v["reboot_for"] = "yes", k
	} else if v["reboot"] == nil {
		v["reboot"] = "no"
	}
}

var digits = regexp.MustCompile(`\d+`)

// flavour of a kernel: "6.12.48+deb13-amd64" -> "amd64", "6.12.1-200.fc43.x86_64" -> "..fc.x_".
func flavour(k string) string {
	last := k[strings.LastIndex(k, "-")+1:]
	if last != "" && (last[0] < '0' || last[0] > '9') {
		return last // "rpi-v7" and "rpi-v8" are two flavours
	}
	return digits.ReplaceAllString(last, "")
}

// newestKernel of the same flavour as the running one.
func newestKernel(kernels []string, running string) string {
	best := ""
	for _, k := range kernels {
		if flavour(k) == flavour(running) && (best == "" || compareNumbers(k, best) > 0) {
			best = k
		}
	}
	return best
}

// compareNumbers compares the numbers in two versions one after the other.
func compareNumbers(a, b string) int {
	x, y := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	for i := range min(len(x), len(y)) {
		m, err1 := strconv.ParseUint(x[i], 10, 64)
		n, err2 := strconv.ParseUint(y[i], 10, 64)
		if err1 != nil || err2 != nil {
			return strings.Compare(x[i], y[i])
		}
		if m != n {
			if m < n {
				return -1
			}
			return 1
		}
	}
	return len(x) - len(y)
}
