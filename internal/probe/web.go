package probe

import (
	"crypto/x509"
	_ "embed"
	"encoding/pem"
	"fmt"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

//go:embed modules/web.json
var webManifest []byte

// Where the web servers keep their configuration: the main file and what a
// relative path in it starts from.
var (
	nginxMain = map[string]string{
		"/etc/nginx/nginx.conf": "/etc/nginx", "/usr/local/nginx/conf/nginx.conf": "/usr/local/nginx/conf",
		"/opt/nginx/conf/nginx.conf": "/opt/nginx/conf", "/usr/local/etc/nginx/nginx.conf": "/usr/local/etc/nginx",
	}
	nginxDirs  = []string{"/etc/nginx", "/usr/local/nginx/conf", "/opt/nginx/conf", "/usr/local/etc/nginx"}
	apacheMain = map[string]string{
		"/etc/apache2/apache2.conf": "/etc/apache2", "/etc/apache2/httpd.conf": "/etc/apache2",
		"/etc/httpd/conf/httpd.conf": "/etc/httpd", "/usr/local/apache2/conf/httpd.conf": "/usr/local/apache2",
	}
	// not /etc/httpd as a whole: it has links to the logs
	apacheDirs = []string{"/etc/apache2", "/etc/httpd/conf", "/etc/httpd/conf.d", "/etc/httpd/conf.modules.d", "/usr/local/apache2/conf"}
)

// site is a website as a web server is set up for it.
type site struct {
	server      string
	names       []string
	listens     []listen
	dir         string
	target      string
	redirect    bool
	php, tls    bool
	certificate string
	config      string
	nested      string // folder below the directory
	stopped     bool   // this instance does not run, even if another one does
}

type listen struct {
	address string // "" = every one
	port    int
}

func (s *site) name() string {
	if len(s.names) > 0 {
		return s.names[0] + s.nested
	}
	port := 80
	if len(s.listens) > 0 {
		port = s.listens[0].port
	}
	return "*:" + strconv.Itoa(port) + s.nested
}

func (s *site) listen(l listen) {
	if !slices.Contains(s.listens, l) {
		s.listens = append(s.listens, l)
	}
}

// files splits the answer of grep -H into the lines of each file.
func files(answers ...string) (order []string, lines map[string][]string) {
	lines = map[string][]string{}
	for _, a := range answers {
		for l := range strings.Lines(a) {
			name, text, ok := strings.Cut(strings.TrimRight(l, "\r\n"), ":")
			if !ok || !strings.HasPrefix(name, "/") {
				continue
			}
			if _, known := lines[name]; !known {
				order = append(order, name)
			}
			lines[name] = append(lines[name], text)
		}
	}
	return order, lines
}

// configuration is what was read of nginx or Apache. The way with the rights
// of root shows fewer lines (no servers of a group), so a file that also the
// login itself could read counts as that one saw it.
func configuration(out map[string]string, id string) (order []string, lines map[string][]string) {
	order, lines = files(out[id+"_root"])
	for _, answer := range []string{out[id], out[id+firstWay]} {
		more, own := files(answer)
		for _, name := range more {
			root, known := lines[name]
			if !known {
				order = append(order, name)
			}
			if !known || partOf(root, own[name]) {
				lines[name] = own[name]
			}
		}
	}
	more, rest := files(out[id+"_more"])
	for _, name := range more {
		if _, known := lines[name]; !known {
			order, lines[name] = append(order, name), rest[name]
		}
	}
	return order, lines
}

// partOf: all lines of part are in all, in this order. Not so when an answer
// broke off or somebody changed the file in between.
func partOf(part, all []string) bool {
	for _, l := range all {
		if len(part) > 0 && part[0] == l {
			part = part[1:]
		}
	}
	return len(part) == 0
}

// reader follows the includes of a configuration.
type reader struct {
	lines   map[string][]string
	order   []string
	base    string
	missing []string // included files that were not read
	depth   int
}

// included lists the files an include stands for.
func (r *reader) included(pattern string) []string {
	pattern = strings.Trim(pattern, `"'`)
	if !strings.HasPrefix(pattern, "/") {
		pattern = path.Join(r.base, pattern)
	}
	pattern = path.Clean(pattern)
	hits := []string{}
	for _, f := range r.order {
		if ok, _ := path.Match(pattern, f); ok || strings.HasPrefix(f, pattern+"/") {
			hits = append(hits, f)
		}
	}
	slices.Sort(hits)
	if len(hits) == 0 {
		r.missing = append(r.missing, pattern)
	}
	return hits
}

// elsewhere are the places of includes that are still to be read: below a
// folder of its own, never a whole branch of the system.
func elsewhere(missing, read []string) []string {
	out := []string{}
	for _, p := range missing {
		if slices.ContainsFunc(read, func(d string) bool { return strings.HasPrefix(p, d+"/") }) {
			continue
		}
		for strings.ContainsAny(p, "*?[") {
			p = path.Dir(p)
		}
		if strings.Count(p, "/") >= 2 && !strings.HasPrefix(p, "/proc/") && !strings.HasPrefix(p, "/sys/") && !strings.HasPrefix(p, "/dev/") {
			out = append(out, p)
		}
	}
	return out
}

var portNumber = regexp.MustCompile(`^\d{1,5}$`)

// address reads "80", "*:80", "[::]:443", "127.0.0.1:8080", "192.0.2.1", "_default_:443".
func address(s string, port int) (listen, bool) {
	l := listen{port: port}
	if portNumber.MatchString(s) {
		l.port, _ = strconv.Atoi(s)
		return l, l.port > 0 && l.port < 65536
	}
	host := s
	if i := strings.LastIndex(s, ":"); i >= 0 && (strings.HasSuffix(s[:i], "]") || strings.Count(s, ":") == 1) {
		if host = s[:i]; s[i+1:] != "*" {
			n, err := strconv.Atoi(s[i+1:])
			if err != nil || n < 1 || n > 65535 {
				return l, false
			}
			l.port = n
		}
	}
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil && !a.IsUnspecified() {
		l.address = a.String()
	}
	return l, l.port > 0
}

// ---- nginx ----

type block struct {
	word string
	args []string
	site *site
	root string
}

var nginxWords = regexp.MustCompile(`^\s*(listen|server|server_name|root|return|rewrite|proxy_pass|fastcgi_pass|uwsgi_pass|scgi_pass|grpc_pass|ssl_certificate|include)\s`)

type nginx struct {
	reader
	stack []block
	words []string
	sites []*site
	// hidden: a server that only sends visitors on from inside an "if"
	maybe map[*site]string
	pools map[string][]string // servers by the name of their upstream
	found map[string]string   // the file of each upstream
}

// tokens splits a line of nginx: words, "{", "}" and ";".
func tokens(s string) []string {
	out, word, quote, some := []string{}, strings.Builder{}, rune(0), false
	end := func() {
		if some {
			out = append(out, word.String())
			word.Reset()
			some = false
		}
	}
	prev := rune(0)
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, some = r, true
		case r == '#' && !some:
			end()
			return out
		case r == '{' && prev == '$', r == '}' && strings.Contains(word.String(), "${") && !strings.Contains(word.String(), "}"):
			word.WriteRune(r)
		case r == '{' || r == '}' || r == ';':
			end()
			out = append(out, string(r))
		case r == ' ' || r == '\t':
			end()
		default:
			word.WriteRune(r)
			some = true
		}
		prev = r
	}
	end()
	return out
}

func (n *nginx) read(file string) {
	if n.depth++; n.depth > 10 {
		n.depth--
		return
	}
	for _, line := range n.lines[file] {
		if len(n.words) > 0 && nginxWords.MatchString(line) { // the end of the last one was left out
			n.words = nil
		}
		for _, t := range tokens(line) {
			switch t {
			case "{":
				b := block{}
				if len(n.words) > 0 {
					b.word, b.args = n.words[0], n.words[1:]
				}
				if len(n.stack) > 0 {
					top := n.stack[len(n.stack)-1]
					b.site, b.root = top.site, top.root
				}
				if b.word == "upstream" && len(b.args) > 0 {
					n.found[b.args[0]] = file
				}
				if b.word == "server" && b.site == nil && !slices.ContainsFunc(n.stack, func(o block) bool { return o.word == "stream" || o.word == "mail" }) {
					b.site = &site{server: "nginx", dir: b.root, config: file}
					n.sites = append(n.sites, b.site)
				}
				n.stack, n.words = append(n.stack, b), nil
			case "}":
				if len(n.stack) > 0 {
					n.stack = n.stack[:len(n.stack)-1]
				}
				n.words = nil
			case ";":
				if len(n.words) > 1 {
					n.statement(n.words[0], n.words[1:])
				}
				n.words = nil
			default:
				n.words = append(n.words, t)
			}
		}
	}
	n.depth--
}

func (n *nginx) statement(word string, args []string) {
	if word == "include" {
		keep := n.words
		n.words = nil
		for _, f := range n.included(args[0]) {
			n.read(f)
		}
		n.words = keep
		return
	}
	var top *block
	if len(n.stack) > 0 {
		top = &n.stack[len(n.stack)-1]
	}
	if top == nil {
		return
	}
	if word == "root" && top.site == nil {
		top.root = args[0]
		return
	}
	if top.word == "upstream" && word == "server" && len(top.args) > 0 {
		n.pools[top.args[0]] = append(n.pools[top.args[0]], args[0])
		return
	}
	s := top.site
	if s == nil {
		return
	}
	here := top.word == "server"
	everything := here || top.word == "location" && len(top.args) > 0 && slices.Contains([]string{"/", "^/", "^/(.*)", "^/(.*)$"}, top.args[len(top.args)-1])
	switch word {
	case "listen":
		if strings.HasPrefix(args[0], "unix:") {
			return
		}
		if l, ok := address(args[0], 80); ok {
			s.listen(l)
		}
		if slices.Contains(args[1:], "ssl") {
			s.tls = true
		}
	case "server_name":
		for _, a := range args {
			if a != "_" && a != "" && !strings.HasPrefix(a, "~") && !slices.Contains(s.names, strings.ToLower(a)) {
				s.names = append(s.names, strings.ToLower(a))
			}
		}
	case "root":
		if here || everything && s.dir == "" {
			s.dir = args[0]
			for i := range n.stack {
				if n.stack[i].site == s {
					n.stack[i].root = args[0]
				}
			}
		}
	case "ssl_certificate":
		s.certificate = args[0]
	case "fastcgi_pass", "uwsgi_pass", "scgi_pass", "grpc_pass", "proxy_pass":
		if word == "fastcgi_pass" {
			s.php = true
		} else if everything {
			s.target = args[0]
		}
	case "return":
		if len(args) == 1 && strings.HasPrefix(args[0], "http") {
			args = []string{"302", args[0]}
		}
		if len(args) < 2 || !strings.HasPrefix(args[0], "30") {
			return
		}
		if everything {
			s.redirect, s.target = true, args[1]
		} else if top.word == "if" {
			n.maybe[s] = args[1]
		}
	case "rewrite":
		if everything && slices.Contains([]string{"^", "^/", "^/(.*)$", "^(.*)$", "^(.*)", ".*"}, args[0]) && len(args) > 1 && strings.HasPrefix(args[1], "http") {
			s.redirect, s.target = true, args[1]
		}
	}
}

// group is the name between "://" and the next "/": of a group, or of a server.
func group(target string) string {
	_, rest, _ := strings.Cut(target, "://")
	name, _, _ := strings.Cut(rest, "/")
	return name
}

// complete adds the servers of the groups that only root could read. What is
// known already stays as it is.
func complete(pools, more map[string][]string) {
	for name, list := range more {
		if len(pools[name]) == 0 {
			pools[name] = list
		}
	}
}

// nginxGroups reads "upstream app" and the lines "server 10.0.0.5:8080" after it.
func nginxGroups(answer string) map[string][]string {
	out := map[string][]string{}
	order, lines := files(answer)
	for _, file := range order {
		name := ""
		for _, l := range lines[file] {
			w := tokens(l)
			switch {
			case len(w) < 2:
			case w[0] == "upstream":
				name = w[1]
			case w[1] == "{": // a website
				name = ""
			case name != "":
				out[name] = append(out[name], w[1])
			}
		}
	}
	return out
}

// members puts the servers of a group in the place of its name: "http://app" -> "http://10.0.0.5:3000, http://10.0.0.6:3000".
func members(target string, pools map[string][]string) string {
	scheme, rest, ok := strings.Cut(target, "://")
	if !ok {
		return target
	}
	name, _, _ := strings.Cut(rest, "/")
	list := pools[name]
	if len(list) == 0 {
		return target
	}
	out := []string{}
	for _, m := range list {
		if !strings.Contains(m, "://") {
			m = scheme + "://" + m
		}
		out = append(out, m)
	}
	return strings.Join(out, ", ")
}

// nginxSites reads the configuration of nginx. locked are the files with a
// group whose servers are not known.
func nginxSites(out map[string]string) (sites []*site, missing, locked []string) {
	order, lines := configuration(out, "nginx")
	for main, base := range nginxMain {
		if lines[main] == nil {
			continue
		}
		n := &nginx{reader: reader{lines: lines, order: order, base: base}, maybe: map[*site]string{}, pools: map[string][]string{}, found: map[string]string{}}
		n.read(main)
		complete(n.pools, nginxGroups(out["nginx_groups"]))
		for _, s := range n.sites {
			if s.dir == "" && s.target == "" && n.maybe[s] != "" {
				s.redirect, s.target = true, n.maybe[s]
			}
			if !s.redirect {
				if g := group(s.target); n.found[g] != "" && len(n.pools[g]) == 0 {
					locked = append(locked, n.found[g])
				}
				s.target = members(s.target, n.pools)
			}
			if len(s.listens) == 0 {
				s.listen(listen{port: 80})
			}
			if s.dir != "" && !strings.HasPrefix(s.dir, "/") {
				s.dir = path.Join(path.Dir(base), s.dir)
			}
		}
		sites, missing = append(sites, n.sites...), append(missing, n.missing...)
	}
	return sites, missing, locked
}

// ---- Apache ----

type apache struct {
	reader
	defined map[string]string
	main    *site
	now     *site // nil: outside of a VirtualHost
	blocks  []string
	sites   []*site
	pool    string              // the group of the <Proxy> block
	pools   map[string][]string // servers by the name of their group
	found   map[string]string   // the file with the <Proxy> block of each group
}

var defined = regexp.MustCompile(`\$\{([A-Za-z0-9_]+)\}`)

func words(s string) []string {
	out := []string{}
	for _, t := range regexp.MustCompile(`"[^"]*"|'[^']*'|[^\s"']+`).FindAllString(s, -1) {
		out = append(out, strings.Trim(t, `"'`))
	}
	return out
}

func (a *apache) read(file string) {
	if a.depth++; a.depth > 10 {
		a.depth--
		return
	}
	for _, line := range a.lines[file] {
		line = defined.ReplaceAllStringFunc(strings.TrimSpace(line), func(s string) string {
			if v, ok := a.defined[s[2:len(s)-1]]; ok {
				return v
			}
			return s
		})
		if name, ok := strings.CutPrefix(line, "</"); ok {
			a.leave(strings.ToLower(strings.TrimSpace(strings.TrimSuffix(name, ">"))))
		} else if inside, ok := strings.CutPrefix(line, "<"); ok {
			if w := words(strings.TrimSuffix(inside, ">")); len(w) > 0 {
				a.enter(file, w)
			}
		} else if w := words(line); len(w) > 1 {
			a.directive(w)
		}
	}
	a.depth--
}

// enter begins a block, e.g. <VirtualHost *:80>.
func (a *apache) enter(file string, w []string) {
	word := strings.ToLower(w[0])
	switch {
	case word == "virtualhost":
		a.now, a.blocks = &site{server: "apache", config: file}, nil
		for _, x := range w[1:] {
			if l, ok := address(x, 0); ok || l.port == 0 && !strings.Contains(x, ":") {
				a.now.listen(l)
			}
		}
		a.sites = append(a.sites, a.now)
	case strings.HasPrefix(word, "if"), word == "location" && len(w) == 2 && w[1] == "/":
		a.blocks = append(a.blocks, "")
	default:
		if a.blocks = append(a.blocks, word); word == "proxy" && len(w) > 1 {
			a.pool = strings.TrimPrefix(w[1], "balancer://")
			a.found[a.pool] = file
		}
	}
}

func (a *apache) leave(name string) {
	if name == "virtualhost" {
		a.now, a.blocks = nil, nil
	} else if len(a.blocks) > 0 {
		a.blocks = a.blocks[:len(a.blocks)-1]
	}
}

// directive reads one line with a word and at least one value.
func (a *apache) directive(w []string) {
	word := strings.ToLower(w[0])
	switch word {
	case "define":
		if len(w) > 2 {
			a.defined[w[1]] = w[2]
		}
	case "include", "includeoptional":
		for _, f := range a.included(w[1]) {
			a.read(f)
		}
	case "serverroot":
		if strings.HasPrefix(w[1], "/") && a.now == nil {
			a.base = w[1]
		}
	case "balancermember": // BalancerMember [balancer://name] address [key=value ...]
		name := a.pool
		if x, ok := strings.CutPrefix(w[1], "balancer://"); ok && len(w) > 2 {
			name, w = x, w[1:]
		}
		a.pools[name] = append(a.pools[name], w[1])
	default:
		if slices.ContainsFunc(a.blocks, func(b string) bool { return b != "" }) {
			return // it holds for a part of the website only
		}
		if a.now != nil {
			a.now.apache(word, w, a.base, true)
		} else {
			a.main.apache(word, w, a.base, false)
		}
	}
}

// apache takes over what a directive of Apache says about the website;
// inside: it stands in a <VirtualHost>.
func (s *site) apache(word string, w []string, base string, inside bool) {
	all := func(p string) bool {
		return p == "/" || p == "^/" || p == "^/?(.*)" || p == "^(.*)$" || p == "^/(.*)$" || p == "^"
	}
	switch word {
	case "listen":
		if l, ok := address(w[1], 80); ok && !inside {
			s.listen(l)
		}
	case "servername", "serveralias":
		for _, n := range w[1:] {
			if _, x, ok := strings.Cut(n, "://"); ok {
				n = x
			}
			n, _, _ = strings.Cut(strings.ToLower(n), ":")
			if word == "servername" {
				s.names = slices.Insert(slices.DeleteFunc(s.names, func(o string) bool { return o == n }), 0, n)
				break
			}
			if !slices.Contains(s.names, n) {
				s.names = append(s.names, n)
			}
		}
	case "documentroot":
		s.dir = w[1]
		if !strings.HasPrefix(s.dir, "/") && !strings.HasPrefix(s.dir, "$") {
			s.dir = path.Join(base, s.dir)
		}
		s.dir = path.Clean(s.dir)
	case "sslengine":
		s.tls = strings.EqualFold(w[1], "on")
	case "sslcertificatefile":
		s.certificate = w[1]
	case "redirect", "redirectpermanent", "redirecttemp", "redirectmatch":
		w = w[1:]
		if len(w) == 3 {
			w = w[1:]
		}
		if len(w) == 2 && all(w[0]) {
			s.redirect, s.target = true, w[1]
		} else if len(w) == 1 { // inside <Location />
			s.redirect, s.target = true, w[0]
		}
	case "rewriterule":
		// one with conditions counts only where there is nothing else to show
		if len(w) > 2 && (all(w[1]) || w[1] == ".*" || w[1] == "(.*)" || w[1] == "^.*$") && strings.HasPrefix(w[2], "http") && s.target == "" {
			s.target = w[2]
			s.redirect = !strings.Contains(strings.Join(w[3:], ""), "P]")
		}
	case "proxypass", "proxypassmatch":
		if len(w) > 2 && all(w[1]) && w[2] != "!" {
			s.redirect, s.target = false, w[2]
		} else if len(w) == 2 {
			s.redirect, s.target = false, w[1]
		}
	}
}

// groups reads the same lines of Apache with the rights of root.
func (a *apache) groups(answer string) map[string][]string {
	order, lines := files(answer)
	g := &apache{reader: reader{lines: lines}, defined: a.defined, pools: map[string][]string{}, found: map[string]string{}, main: &site{}}
	for _, file := range order {
		g.pool, g.blocks = "", nil
		g.read(file)
	}
	return g.pools
}

func apacheSites(out map[string]string) (sites []*site, missing, locked []string) {
	order, lines := configuration(out, "apache")
	for main, base := range apacheMain {
		if lines[main] == nil {
			continue
		}
		a := &apache{reader: reader{lines: lines, order: order, base: base}, defined: map[string]string{}, pools: map[string][]string{}, found: map[string]string{}, main: &site{server: "apache", config: main}}
		a.read(main)
		complete(a.pools, a.groups(out["apache_groups"]))
		covered := map[int]bool{}
		for _, s := range a.sites {
			for i, l := range s.listens {
				if l.port == 0 { // "*": every port of the server
					s.listens = slices.Delete(slices.Clone(s.listens), i, i+1)
					for _, m := range a.main.listens {
						s.listen(m)
					}
					break
				}
			}
			for _, l := range s.listens {
				covered[l.port] = true
			}
			if s.dir == "" && s.target == "" {
				s.dir = a.main.dir
			}
			if !s.redirect && strings.HasPrefix(s.target, "balancer://") {
				if g := group(s.target); len(a.pools[g]) == 0 {
					if locked = append(locked, s.config); a.found[g] != "" {
						locked = append(locked, a.found[g])
					}
				}
				s.target = members(s.target, a.pools)
			}
			// "to https" with a condition next to files of its own
			if s.redirect && s.dir != "" && s.tls {
				s.redirect, s.target = false, ""
			}
		}
		// the server itself answers where no VirtualHost does
		left := slices.DeleteFunc(slices.Clone(a.main.listens), func(l listen) bool { return covered[l.port] })
		if a.main.dir != "" && len(left) > 0 {
			a.main.listens = left
			a.sites = append(a.sites, a.main)
		}
		sites, missing = append(sites, a.sites...), append(missing, a.missing...)
	}
	return sites, missing, locked
}

// ---- Tomcat ----

type tomcat struct {
	base, home string
	up         bool // it runs
	version    string
	listens    []listen
	tls        []int
	hosts      map[string]string // name, folder of the applications
}

var catalina = regexp.MustCompile(`^catalina\.(base|home)=(/.+)$`)

// tomcats finds where Tomcat runs or is installed.
func tomcats(out map[string]string) []*tomcat {
	list := []*tomcat{}
	add := func(base string) *tomcat {
		if i := slices.IndexFunc(list, func(t *tomcat) bool { return t.base == base }); i >= 0 {
			return list[i]
		}
		t := &tomcat{base: base, home: base}
		list = append(list, t)
		return t
	}
	base := ""
	for l := range strings.Lines(out["java"]) { // for every program first the base, then the home
		if f := catalina.FindStringSubmatch(strings.TrimSpace(l)); f != nil && f[1] == "base" {
			base = path.Clean(f[2])
			add(base).up = true
		} else if f != nil && base != "" {
			add(base).home = path.Clean(f[2])
		}
	}
	for l := range strings.Lines(out["tomcats"]) {
		add(path.Dir(strings.TrimSpace(l)))
	}
	order, lines := files(out["tomcat_root"], out["tomcat"])
	for _, f := range order {
		i := slices.IndexFunc(list, func(t *tomcat) bool { return t.base+"/conf/server.xml" == f })
		if i < 0 {
			continue
		}
		t := list[i]
		t.hosts = map[string]string{}
		element, comment, port, name, app := "", false, 0, "", "webapps"
		host := func() {
			if element == "Host" && name != "" {
				t.hosts[name] = app
			}
			name, app = "", "webapps"
		}
		for _, w := range lines[f] {
			switch {
			case w == "!--":
				comment = true
			case w == "--":
				comment = false
			case comment:
			case strings.HasPrefix(w, "<"):
				host()
				element, port = w[1:], 0
			case strings.HasPrefix(w, "/"):
				host()
				element = ""
			default:
				k, v, _ := strings.Cut(w, "=")
				if len(v) < 2 {
					continue
				}
				v, _, _ = strings.Cut(v[1:], v[:1])
				switch {
				case element == "Host" && k == "name":
					name = strings.ToLower(v)
				case element == "Host" && k == "appBase":
					app = v
				case element == "Connector" && k == "port":
					if l, ok := address(v, 0); ok {
						port = l.port
						t.listens = append(t.listens, l)
					}
				case element == "Connector" && k == "SSLEnabled" && v == "true" && port > 0:
					t.tls = append(t.tls, port)
				}
			}
		}
		host()
	}
	for l := range strings.Lines(out["tomcat_version"]) {
		file, text, _ := strings.Cut(strings.TrimSpace(l), ":")
		for _, t := range list {
			if t.home+"/RELEASE-NOTES" == file && t.version == "" {
				t.version = strings.TrimPrefix(text, "Apache Tomcat Version ")
			}
		}
	}
	return list
}

func (t *tomcat) apps(host string) string {
	if app := t.hosts[host]; strings.HasPrefix(app, "/") {
		return path.Clean(app)
	}
	return path.Join(t.base, t.hosts[host])
}

// ---- what is in the folders ----

// listings reads "ls -1pa" of several folders. Every folder that is readable
// has an entry "./"; some systems name the others as well, as if they were
// empty. Hidden files do not count.
func listings(asked []string, answers ...string) map[string][]string {
	known := map[string]bool{}
	for _, a := range asked {
		known[a] = true
	}
	out := map[string][]string{}
	for _, answer := range answers {
		at, blank, take := "", true, false
		for l := range strings.Lines(answer) {
			l = strings.TrimRight(l, "\r\n")
			if d, ok := strings.CutSuffix(l, ":"); ok && blank && known[d] {
				at = d
				_, have := out[at]
				take = !have
			} else if l == "./" && at != "" && take {
				out[at] = []string{}
			} else if l != "" && out[at] != nil && take && l[0] != '.' {
				out[at] = append(out[at], l)
			}
			blank = l == ""
		}
	}
	return out
}

// kindOf tells from the names in a folder what it is, and which file has the version.
func kindOf(dir string, names []string) (kind string, versions []string) {
	has := func(all ...string) bool {
		return !slices.ContainsFunc(all, func(n string) bool { return !slices.Contains(names, n) })
	}
	ends := func(suffix ...string) bool {
		return slices.ContainsFunc(names, func(n string) bool {
			return slices.ContainsFunc(suffix, func(s string) bool { return strings.HasSuffix(strings.ToLower(n), s) })
		})
	}
	switch {
	case has("wp-includes/"):
		return "wordpress", []string{dir + "/wp-includes/version.php"}
	case has("occ", "version.php"):
		return "nextcloud", []string{dir + "/version.php"}
	case has("administrator/", "components/", "libraries/"):
		return "joomla", []string{dir + "/libraries/src/Version.php"}
	case has("core/", "sites/", "index.php"):
		return "drupal", []string{dir + "/core/lib/Drupal.php"}
	case has("misc/", "sites/", "includes/", "index.php"):
		return "drupal", []string{dir + "/includes/bootstrap.inc"}
	case has("typo3/", "index.php"), has("typo3conf/"):
		file := "/typo3/sysext/core/Classes/Information/Typo3Version.php"
		return "typo3", []string{dir + file, path.Dir(dir) + "/vendor/typo3/cms-core/Classes/Information/Typo3Version.php"}
	case has("api.php", "load.php", "includes/"):
		return "mediawiki", []string{dir + "/includes/Defines.php"}
	case has("version.php", "course/", "mod/"):
		return "moodle", []string{dir + "/version.php"}
	case ends(".php"):
		return "php", nil
	case has("cgi-bin/"), ends(".cgi", ".pl"):
		return "cgi", nil
	case ends(".html", ".htm"):
		return "html", nil
	case len(names) == 0:
		return "empty", nil
	}
	return "other", nil
}

var (
	quoted        = regexp.MustCompile(`['"]([^'"]*)`)
	quotedVersion = regexp.MustCompile(`['"](\d[^'"\s;)]*)`)
)

// versionOf reads the version from the lines found in the files.
func versionOf(kind *string, versions []string, lines map[string][]string) string {
	parts := map[string]string{}
	for _, f := range versions {
		for _, l := range lines[f] {
			value := ""
			if f := quotedVersion.FindStringSubmatch(l); f != nil {
				value = f[1]
			}
			switch {
			case strings.HasPrefix(l, "vendor"):
				if strings.HasSuffix(l, "owncloud") && *kind == "nextcloud" {
					*kind = "owncloud"
				}
			case strings.HasPrefix(l, "wp_local"), *kind == "wordpress" && !strings.HasPrefix(l, "wp_version"):
			case strings.Contains(l, "_VERSION = "):
				name, n, _ := strings.Cut(l, "_VERSION = ")
				if parts[name] == "" {
					parts[name] = strings.TrimSpace(n)
				}
			case (*kind == "moodle") == strings.HasPrefix(l, "release") && value != "" && parts["all"] == "":
				parts["all"] = value
			}
		}
	}
	if parts["all"] == "" && parts["MAJOR"] != "" {
		return parts["MAJOR"] + "." + parts["MINOR"] + "." + parts["PATCH"]
	}
	return parts["all"]
}

// joined puts together what a web server has for the same name: usually one
// for http, which sends on, and one for https.
func joined(sites []*site) []*site {
	out := []*site{}
	slices.SortStableFunc(sites, func(a, b *site) int { return rank(a) - rank(b) })
	for _, s := range sites {
		i := slices.IndexFunc(out, func(o *site) bool { return o.server == s.server && o.name() == s.name() })
		if i < 0 {
			out = append(out, s)
			continue
		}
		o := out[i]
		for _, l := range s.listens {
			o.listen(l)
		}
		for _, n := range s.names {
			if !slices.Contains(o.names, n) {
				o.names = append(o.names, n)
			}
		}
		o.tls, o.php = o.tls || s.tls, o.php || s.php
		if o.certificate == "" {
			o.certificate = s.certificate
		}
	}
	return out
}

func rank(s *site) int {
	switch {
	case s.redirect:
		return 2
	case !s.tls:
		return 1
	}
	return 0
}

// allSites is what the web servers are set up for.
func allSites(out map[string]string) []*site {
	a, _, _ := nginxSites(out)
	b, _, _ := apacheSites(out)
	list := append(joined(a), joined(b)...)
	for _, g := range gateways {
		sites, _ := g.read(out)
		list = append(list, joined(sites)...)
	}
	return list
}

func directories(out map[string]string) []string {
	list := []string{}
	for _, s := range allSites(out) {
		if s.dir != "" && !s.redirect && !slices.Contains(list, s.dir) {
			list = append(list, s.dir)
		}
	}
	return list
}

// nested finds WordPress one folder below a website.
func nested(out map[string]string) map[string][]string {
	dirs := directories(out)
	list := map[string][]string{}
	for l := range strings.Lines(out["nested"]) {
		dir := path.Dir(strings.TrimSpace(l))
		if root := path.Dir(dir); slices.Contains(dirs, root) && !slices.Contains(dirs, dir) {
			list[root] = append(list[root], dir)
		}
	}
	return list
}

func contents(out map[string]string) map[string][]string {
	return listings(directories(out), out["files_root"], out["files"])
}

func certificates(out map[string]string) map[string]*x509.Certificate {
	list := map[string]*x509.Certificate{}
	for _, id := range []string{"certificates", "certificates_root", "served"} {
		for value, text := range blocks(out[id]) {
			i := strings.Index(text, "-----BEGIN CERTIFICATE-----")
			if i < 0 {
				continue
			}
			p, _ := pem.Decode([]byte(text[i:])) // the first one is that of the website
			if p == nil {
				continue
			}
			if c, err := x509.ParseCertificate(p.Bytes); err == nil {
				list[value] = c
			}
		}
	}
	return list
}

// question is how to ask the server itself for the certificate of a website.
func (s *site) question() string {
	name := ""
	if len(s.names) > 0 && !strings.ContainsAny(s.names[0], "*_") {
		name = " -servername " + s.names[0]
	}
	for _, port := range []int{443, 0} {
		for _, l := range s.listens {
			if port == 0 && l.port != 80 || l.port == port {
				host := l.address
				if host == "" {
					host = "127.0.0.1"
				} else if strings.Contains(host, ":") {
					host = "[" + host + "]"
				}
				return fmt.Sprintf("%s:%d%s", host, l.port, name)
			}
		}
	}
	return ""
}

// tomcatSites are the applications of a Tomcat.
func tomcatSites(out map[string]string) []*site {
	list := []*site{}
	apps := blocks(out["webapps"])
	for dir, text := range blocks(out["webapps_root"]) {
		apps[dir] = text
	}
	for _, t := range tomcats(out) {
		for name := range t.hosts {
			dir := t.apps(name)
			seen := []string{}
			for l := range strings.Lines(apps[dir]) {
				app := strings.TrimSpace(l)
				if app = strings.TrimSuffix(strings.TrimSuffix(app, "/"), ".war"); app == "" || strings.Contains(app, ".") && !strings.HasSuffix(strings.TrimSpace(l), "/") && !strings.HasSuffix(strings.TrimSpace(l), ".war") || slices.Contains(seen, app) {
					continue
				}
				seen = append(seen, app)
				s := &site{server: "tomcat", stopped: !t.up, dir: dir + "/" + app, listens: t.listens, tls: len(t.tls) > 0, config: t.base + "/conf/server.xml"}
				if name != "localhost" {
					s.names = []string{name}
				}
				if app != "ROOT" {
					s.nested = "/" + strings.ReplaceAll(app, "#", "/")
				}
				list = append(list, s)
			}
		}
	}
	slices.SortFunc(list, func(a, b *site) int { return strings.Compare(a.dir, b.dir) })
	return list
}

var webLists = Lists{
	"nginx":  func(map[string]string, Env) []string { return nginxDirs },
	"apache": func(map[string]string, Env) []string { return apacheDirs },
	"nginx_more": func(out map[string]string, _ Env) []string {
		_, missing, _ := nginxSites(out)
		return elsewhere(missing, nginxDirs)
	},
	"nginx_groups": func(out map[string]string, _ Env) []string {
		_, _, locked := nginxSites(out)
		return locked
	},
	"apache_more": func(out map[string]string, _ Env) []string {
		_, missing, _ := apacheSites(out)
		return elsewhere(missing, apacheDirs)
	},
	"apache_groups": func(out map[string]string, _ Env) []string {
		_, _, locked := apacheSites(out)
		return locked
	},
	"caddy": func(out map[string]string, _ Env) []string {
		return append(slices.DeleteFunc(given(options(out["web_options"])["caddy"], "--config"), isJSON), caddyDirs...)
	},
	"caddy_more": func(out map[string]string, _ Env) []string {
		_, missing := caddySites(out)
		return elsewhere(missing, caddyDirs)
	},
	"caddy_saved": func(out map[string]string, _ Env) []string {
		started := options(out["web_options"])["caddy"]
		list := slices.DeleteFunc(given(started, "--config"), func(f string) bool { return !isJSON(f) })
		if slices.Contains(started, "--resume") {
			list = append(list, caddySaved...)
		}
		return list
	},
	"lighttpd": func(out map[string]string, _ Env) []string {
		return append(given(options(out["web_options"])["lighttpd"], "-f"), lighttpdDirs...)
	},
	"lighttpd_more": func(out map[string]string, _ Env) []string {
		_, missing := lighttpdSites(out)
		return elsewhere(missing, lighttpdDirs)
	},
	"haproxy": func(out map[string]string, _ Env) []string { return haproxyFiles(out) },
	"haproxy_lists": func(out map[string]string, _ Env) []string {
		_, wanted := haproxySites(out)
		return wanted
	},
	"traefik": func(out map[string]string, _ Env) []string {
		return append(given(options(out["web_options"])["traefik"], "--configfile"), traefikMain...)
	},
	"traefik_more": func(out map[string]string, _ Env) []string { return traefikPlaces(out) },
	"tomcat": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, t := range tomcats(out) {
			list = append(list, t.base)
		}
		return list
	},
	"tomcat_homes": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, t := range tomcats(out) {
			list = append(list, t.home)
		}
		return list
	},
	"webapps": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, t := range tomcats(out) {
			for name := range t.hosts {
				list = append(list, t.apps(name))
			}
		}
		return list
	},
	"directories": func(out map[string]string, _ Env) []string { return directories(out) },
	"version_files": func(out map[string]string, _ Env) []string {
		list := []string{}
		for dir, names := range contents(out) {
			_, files := kindOf(dir, names)
			list = append(list, files...)
		}
		for _, dirs := range nested(out) {
			for _, d := range dirs {
				list = append(list, d+"/wp-includes/version.php")
			}
		}
		return list
	},
	"certificates": func(out map[string]string, _ Env) []string {
		list := []string{}
		for _, s := range allSites(out) {
			if s.tls {
				list = append(list, s.certificate)
			}
		}
		return list
	},
	"served": func(out map[string]string, _ Env) []string {
		have, list := certificates(out), []string{}
		for _, s := range append(allSites(out), tomcatSites(out)...) {
			if s.tls && have[s.certificate] == nil {
				list = append(list, s.question())
			}
		}
		return list
	},
}

// row is what the configuration says about a website.
func (s *site) row(kind, version string) Row {
	row := Row{"name": s.name(), "kind": kind, "version": version, "server": s.server, "directory": s.dir, "target": s.target, "config": s.config, "tls": "no"}
	if len(s.names) > 1 && s.nested == "" {
		row["aliases"] = strings.Join(s.names[1:], ", ")
	}
	if s.tls {
		row["tls"] = "yes"
	}
	ports := []int{}
	for _, l := range s.listens {
		ports = append(ports, l.port)
	}
	slices.Sort(ports)
	text := []string{}
	for _, p := range slices.Compact(ports) {
		text = append(text, strconv.Itoa(p))
	}
	row["ports"] = strings.Join(text, ", ")
	return row
}

func parseWeb(out map[string]string, _ Env) Values {
	if onWindows(out) {
		return webWindows(out)
	}
	v := Values{}
	running, known := map[string]bool{}, false // known: all processes are visible, not only the own ones as with hidepid
	for _, id := range []string{"processes", "processes_old", "processes_proc"} {
		for l := range strings.Lines(out[id]) {
			pid, name, ok := strings.Cut(strings.TrimSpace(l), " ")
			if id == "processes_proc" {
				pid, name, ok = strings.Cut(strings.TrimSpace(l), "/comm:")
			}
			if ok {
				running[strings.TrimSpace(name)] = true
				known = known || pid == "1" || pid == "/proc/1"
			}
		}
	}
	// without ps nobody knows which Tomcat a java belongs to
	java := known && (!running["java"] || out["processes_proc"] == "")
	up := map[string]bool{"nginx": running["nginx"], "apache": running["apache2"] || running["httpd"] || running["httpd-prefork"], "tomcat": strings.Contains(out["java"], "catalina.")}
	for _, g := range gateways {
		up[g.name] = running[g.name]
	}
	content, inside, certs := contents(out), nested(out), certificates(out)
	_, versions := files(out["versions_root"], out["versions"])
	rows := []Row{}
	add := func(s *site, kind, version string) {
		row := s.row(kind, version)
		switch {
		case up[s.server] && !s.stopped:
			row["running"] = "yes"
		case known && (s.server != "tomcat" || java):
			row["running"] = "no"
		}
		if s.tls {
			c := certs[s.certificate]
			if c == nil {
				c = certs[s.question()]
			}
			if c != nil {
				row["certificate_until"], row["certificate_names"] = c.NotAfter.Unix(), strings.Join(c.DNSNames, ", ")
				if row["certificate_issuer"] = c.Issuer.CommonName; len(c.Issuer.Organization) > 0 {
					row["certificate_issuer"] = strings.TrimSpace(c.Issuer.Organization[0] + " " + c.Issuer.CommonName)
				}
			}
		}
		rows = append(rows, row)
	}
	for _, s := range allSites(out) {
		names, read := content[s.dir]
		kind, version := "unknown", ""
		switch {
		case s.redirect:
			kind, s.dir = "redirect", ""
		case read && (s.target == "" || slices.Contains(names, "wp-includes/")):
			var from []string
			kind, from = kindOf(s.dir, names)
			version = versionOf(&kind, from, versions)
		case s.target != "":
			kind = "proxy"
		case s.php:
			kind = "php"
		}
		add(s, kind, version)
		if s.redirect {
			continue
		}
		for _, dir := range inside[s.dir] {
			sub := *s
			sub.dir, sub.nested, sub.target = dir, "/"+path.Base(dir), ""
			kind := "wordpress"
			add(&sub, kind, versionOf(&kind, []string{dir + "/wp-includes/version.php"}, versions))
		}
	}
	for _, s := range tomcatSites(out) {
		add(s, "java", "")
	}
	slices.SortStableFunc(rows, func(a, b Row) int {
		return strings.Compare(fmt.Sprint(a["name"], " ", a["server"]), fmt.Sprint(b["name"], " ", b["server"]))
	})
	v["sites"] = rows
	list := []Row{}
	for _, t := range tomcats(out) {
		ports := []string{}
		for _, l := range t.listens {
			ports = append(ports, strconv.Itoa(l.port))
		}
		if t.hosts != nil || t.version != "" {
			row := Row{"directory": t.base, "version": t.version, "ports": strings.Join(ports, ", ")}
			if t.up {
				row["running"] = "yes"
			} else if java {
				row["running"] = "no"
			}
			list = append(list, row)
		}
	}
	v["tomcats"] = list
	return v
}
