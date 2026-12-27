package probe

import (
	"cmp"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	traefikMain = []string{"/etc/traefik/traefik.toml", "/etc/traefik/traefik.yaml", "/etc/traefik/traefik.yml"}

	traefikLine    = regexp.MustCompile(`^(\s*)((?:-\s+)*)(?:["']?([^"'\s:=]+)["']?\s*([:=])\s*)?(.*)$`)
	traefikSection = regexp.MustCompile(`^\s*\[{1,2}\s*([^\]]+?)\s*\]{1,2}`)
	traefikKey     = regexp.MustCompile("\"[^\"]*\"|'[^']*'|[^.\"']+")
	traefikHosts   = regexp.MustCompile(`(?i)(!\s*)?\b(Host|HostRegexp|HostSNI)\(([^)]*(?:\([^)]*\)[^)]*)*)\)`)
	traefikString  = regexp.MustCompile("`([^`]*)`|\\\\?[\"']([^\"'\\\\]*)\\\\?[\"']")
	traefikPart    = regexp.MustCompile(`(?i)\b(Path|PathPrefix|PathRegexp|Method|ClientIP|Query|QueryRegexp|Header|HeaderRegexp|Headers|HeadersRegexp|ALPN)\(|&&\W*$`)
	traefikAll     = regexp.MustCompile("(?i)\\bPathPrefix\\(\\s*\\\\?[`\"']/\\\\?[`\"']\\s*\\)")
	traefikOld     = regexp.MustCompile(`\{[^}]*\}`) // "{sub:[a-z]+}.example.com" of version 2
)

type traefikRouter struct {
	rule, service string
	points        []string
	named         bool // it says at which entry points, even if they could not be read
	tls           bool
}

type traefikPoint struct {
	at  listen
	tls bool
	all bool // for routers that name none
}

// traefik is what files, options and labels say together.
type traefik struct {
	points   map[string]*traefikPoint
	routers  map[string]*traefikRouter
	targets  map[string][]string // of a service
	ports    map[string]string
	folder   string
	file     string
	explicit bool // containers have to ask for it
	enable   string
}

func newTraefik() *traefik {
	return &traefik{points: map[string]*traefikPoint{}, routers: map[string]*traefikRouter{}, targets: map[string][]string{}, ports: map[string]string{}}
}

func plainText(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && (s[0] == '"' || s[0] == '\'') {
		if i := strings.LastIndexByte(s, s[0]); i > 0 {
			return strings.NewReplacer(`\"`, `"`).Replace(s[1:i])
		}
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

// settings reads YAML or TOML, of which only some lines are there: the
// names above a value and the value.
func settings(lines []string, set func(at []string, value string)) {
	type level struct {
		indent int
		name   string
		item   bool
	}
	stack, section := []level{}, []string(nil)
	for _, l := range lines {
		if f := traefikSection.FindStringSubmatch(l); f != nil {
			section, stack = []string{}, nil
			for _, k := range traefikKey.FindAllString(f[1], -1) {
				section = append(section, strings.Trim(strings.TrimSpace(k), `"'`))
			}
			set(section, "")
			continue
		}
		f := traefikLine.FindStringSubmatch(l)
		if f == nil {
			continue
		}
		indent, dash, key, sign, value := len(f[1]), len(f[2]), f[3], f[4], f[5]
		if sign == "=" {
			set(append(slices.Clone(section), strings.Split(key, ".")...), value)
			continue
		}
		for len(stack) > 0 {
			top := stack[len(stack)-1]
			if top.indent < indent || dash > 0 && top.indent == indent && !top.item {
				break
			}
			stack = stack[:len(stack)-1]
		}
		if key == "" && dash == 0 {
			continue
		}
		at := []string{}
		if dash > 0 {
			stack = append(stack, level{indent, "-", true})
			indent += dash
		}
		if key != "" {
			stack = append(stack, level{indent, key, false})
		}
		for _, x := range stack {
			at = append(at, x.name)
		}
		set(at, value)
	}
}

func (t *traefik) router(name string) *traefikRouter {
	if t.routers[name] == nil {
		t.routers[name] = &traefikRouter{}
	}
	return t.routers[name]
}

func (t *traefik) point(name string) *traefikPoint {
	name = strings.ToLower(name)
	if t.points[name] == nil {
		t.points[name] = &traefikPoint{}
	}
	return t.points[name]
}

// set takes one setting, as in a file, an option or a label.
func (t *traefik) set(at []string, value string) {
	is := func(i int, name string) bool { return i < len(at) && strings.EqualFold(at[i], name) }
	value = strings.TrimSpace(value)
	switch {
	case is(0, "entrypoints") && len(at) > 2:
		p := t.point(at[1])
		switch {
		case is(2, "address"):
			where, _, _ := strings.Cut(plainText(value), "/") // ":443/tcp"
			if x, ok := address(where, 0); ok {
				p.at = x
			}
		case is(2, "asdefault"):
			p.all = plainText(value) != "false"
		case is(2, "http") && is(3, "tls"):
			p.tls = plainText(value) != "false"
		}
	case is(0, "providers") && is(1, "file") && is(2, "directory"):
		t.folder = path.Clean(plainText(value))
	case is(0, "providers") && is(1, "file") && is(2, "filename"):
		t.file = path.Clean(plainText(value))
	case is(0, "providers") && is(1, "docker") && is(2, "exposedbydefault"):
		t.explicit = plainText(value) == "false"
	case is(0, "enable") && len(at) == 1:
		t.enable = plainText(value)
	case is(0, "http") && is(1, "routers") && len(at) > 3:
		r := t.router(at[2])
		switch {
		case is(3, "rule"):
			if r.rule = value; !strings.HasPrefix(value, "`") {
				r.rule = plainText(value)
			}
		case is(3, "service"):
			r.service = plainText(value)
		case is(3, "tls"):
			r.tls = plainText(value) != "false"
		case is(3, "entrypoints"):
			r.named = true
			for _, n := range strings.FieldsFunc(value, func(c rune) bool { return strings.ContainsRune(`[], "'`, c) }) {
				r.points = append(r.points, strings.ToLower(n))
			}
		}
	case is(0, "http") && is(1, "services") && len(at) > 3 && is(3, "loadbalancer"):
		switch {
		case strings.EqualFold(at[len(at)-1], "url") && plainText(value) != "":
			t.targets[at[2]] = append(t.targets[at[2]], plainText(value))
		case strings.EqualFold(at[len(at)-1], "port"):
			t.ports[at[2]] = plainText(value)
		}
	}
}

// names reads the names out of a rule. part: only some addresses of them.
func (r *traefikRouter) names() (names []string, part bool) {
	for _, f := range traefikHosts.FindAllStringSubmatch(r.rule, -1) {
		if f[1] != "" {
			continue
		}
		for _, x := range traefikString.FindAllStringSubmatch(f[3], -1) {
			name := cmp.Or(x[1], x[2])
			if !strings.EqualFold(f[2], "HostRegexp") {
				names = append(names, name)
			} else if traefikOld.MatchString(name) && !strings.ContainsAny(name, `\^$`) {
				names = append(names, traefikOld.ReplaceAllString(name, "*"))
			} else {
				names = append(names, fromPattern(name)...)
			}
		}
	}
	return names, traefikPart.MatchString(traefikAll.ReplaceAllString(r.rule, ""))
}

// sites are the websites of the routers; points are the entry points.
func (t *traefik) sites(points map[string]*traefikPoint, config func(router string) string) []*site {
	whole, parts := []*site{}, []*site{}
	some := false
	for _, p := range points {
		some = some || p.all
	}
	for _, id := range slices.Sorted(maps.Keys(t.routers)) {
		r := t.routers[id]
		names, part := r.names()
		if r.rule == "" {
			continue
		}
		s := &site{server: "traefik", config: config(id), tls: r.tls}
		s.addName(names...)
		use := r.points
		if !r.named {
			for name, p := range points {
				if p.all || !some && name != "traefik" {
					use = append(use, name)
				}
			}
			slices.Sort(use)
		}
		for _, name := range use {
			if p := points[name]; p != nil && p.at.port != 0 {
				s.listen(p.at)
				s.tls = s.tls || p.tls
			}
		}
		service, _, _ := strings.Cut(r.service, "@")
		if service == "" && len(t.targets)+len(t.ports) == 1 { // with labels the only one is meant
			for name := range t.targets {
				service = name
			}
			for name := range t.ports {
				service = name
			}
		}
		switch to := t.targets[service]; {
		case r.service == "noop@internal":
			s.redirect, s.target = true, "https://"+s.name()
		case len(to) > 0:
			s.target = strings.Join(to, ", ")
		case t.ports[service] != "":
			s.target = ":" + t.ports[service]
		default:
			s.target = cmp.Or(r.service, id)
		}
		if part {
			parts = append(parts, s)
		} else {
			whole = append(whole, s)
		}
	}
	return append(whole, parts...)
}

// started takes the settings of the command line: "--entrypoints.web.address=:80".
func (t *traefik) started(options []string) {
	for _, o := range options {
		if name, ok := strings.CutPrefix(strings.TrimSpace(o), "--"); ok {
			name, value, _ := strings.Cut(name, "=")
			t.set(strings.Split(name, "."), value)
		}
	}
}

// labels takes the settings on a container: "traefik.http.routers.shop.rule=…".
func (t *traefik) labels(text string) {
	for l := range strings.Lines(text) {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(l), "traefik."); ok {
			name, value, _ := strings.Cut(rest, "=")
			t.set(strings.Split(name, "."), value)
		}
	}
}

// traefikStatic is how Traefik itself is set up, and the files it reads for that.
func traefikStatic(out map[string]string) *traefik {
	order, lines := files(out["traefik_root"], out["traefik"])
	started := options(out["web_options"])["traefik"]
	t := newTraefik()
	main := given(started, "--configfile")
	if !slices.ContainsFunc(main, func(f string) bool { return lines[f] != nil }) {
		main = traefikMain
	}
	read := false
	for _, f := range order {
		if slices.Contains(main, f) {
			settings(lines[f], t.set)
			read = true
			break
		}
	}
	if t.started(started); read && len(t.points) == 0 {
		t.points["http"] = &traefikPoint{at: listen{port: 80}} // what it does on its own
	}
	return t
}

func traefikPlaces(out map[string]string) []string {
	t := traefikStatic(out)
	return slices.DeleteFunc([]string{t.folder, t.file}, func(p string) bool { return !strings.HasPrefix(p, "/") })
}

// traefikSites reads the configuration of Traefik in files.
func traefikSites(out map[string]string) (sites []*site, missing []string) {
	places := traefikPlaces(out)
	static := traefikStatic(out)
	order, lines := files(out["traefik_root"], out["traefik"], out["traefik_more"])
	t := newTraefik()
	from := map[string]string{}
	for _, f := range order {
		if !below(f, places) || !slices.Contains([]string{".yml", ".yaml", ".toml"}, path.Ext(f)) {
			continue
		}
		settings(lines[f], func(at []string, value string) {
			t.set(at, value)
			if len(at) > 2 && strings.EqualFold(at[1], "routers") && from[at[2]] == "" {
				from[at[2]] = f
			}
		})
	}
	return t.sites(static.points, func(router string) string { return from[router] }), places
}
