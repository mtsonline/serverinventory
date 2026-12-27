package probe

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	haproxyMain = []string{"/etc/haproxy/haproxy.cfg", "/usr/local/etc/haproxy/haproxy.cfg", "/usr/local/etc/haproxy.conf"}

	haproxySections = []string{"global", "defaults", "frontend", "backend", "listen", "userlist", "peers", "mailers", "resolvers", "program", "ring", "cache", "http-errors", "crt-store", "crt-list", "log-forward", "log-profile", "fcgi-app", "traces", "acme"}
	haproxyAddress  = regexp.MustCompile(`^(ipv[46]|unix|abns|fd|quic[46]|udp|sockpair|rhttp)@`)
	// what a rule looks at: the name of the website, and how it compares
	haproxyHost = regexp.MustCompile(`(?i)^(?:req\.)?(?:hdr(_beg|_end|_dom|_reg|_sub|_str)?\(host[^)]*\)|(?:ssl_fc_sni|req_ssl_sni|req\.ssl_sni|ssl_sni)(_beg|_end|_dom|_reg|_sub|_str)?)(?:,.*)?$`)
	haproxyMap  = regexp.MustCompile(`(?i)(?:hdr\(host|sni).*,map(_beg|_end|_dom|_reg|_sub|_str)?\((/[^,)]+)(?:,([^,)]+))?\)`)
)

type haproxyRoute struct {
	names    []string
	part     bool // only some addresses or some visitors
	sni      bool
	backend  string
	redirect string
}

type haproxySection struct {
	kind, name, file string
	listens          []listen
	tls              bool
	certificate      string
	mode             string
	acls             map[string]haproxyRoute // names and part of an acl
	routes           []haproxyRoute
	fallback         string
	redirect         string
	servers          []string
}

type haproxy struct {
	lists    map[string][]string // lines of the files with names
	loose    []string            // such lines of which nobody knows the file
	sections []*haproxySection
	wanted   []string // files with names
}

func (h *haproxy) list(file string) []string {
	h.wanted = append(h.wanted, file)
	if l, ok := h.lists[file]; ok {
		return l
	}
	return h.loose
}

// hosts reads "hdr(host) -i a.example.com b.example.com".
func (h *haproxy) hosts(w []string) haproxyRoute {
	r := haproxyRoute{part: true}
	if len(w) == 0 {
		return r
	}
	f := haproxyHost.FindStringSubmatch(w[0])
	if f == nil {
		return r
	}
	how, values := strings.TrimPrefix(strings.ToLower(f[1]+f[2]), "_"), []string{}
	r.sni = strings.Contains(strings.ToLower(w[0]), "sni")
	for i := 1; i < len(w); i++ {
		switch {
		case w[i] == "-m" && i+1 < len(w):
			i++
			how = w[i]
		case w[i] == "-f" && i+1 < len(w):
			i++
			for _, l := range h.list(w[i]) {
				if x := strings.Fields(l); len(x) > 0 {
					values = append(values, x[0])
				}
			}
		case w[i] == "--":
			values = append(values, w[i+1:]...)
			i = len(w)
		case strings.HasPrefix(w[i], "-"):
		default:
			values = append(values, w[i])
		}
	}
	for _, v := range values {
		r.names = append(r.names, hostNames(how, v)...)
	}
	r.part = len(r.names) == 0
	return r
}

// hostNames are the names a comparison stands for.
func hostNames(how, v string) []string {
	switch how {
	case "", "str":
		if i := strings.LastIndex(v, ":"); i > 0 && portNumber.MatchString(v[i+1:]) {
			v = v[:i]
		}
		return []string{v}
	case "end":
		return []string{"*" + v}
	case "beg":
		return []string{v + "*"}
	case "sub":
		return []string{"*" + v + "*"}
	case "dom":
		return []string{v, "*." + v}
	case "reg":
		return fromPattern(v)
	}
	return nil
}

// when reads the condition after "if": one route for every "or".
func (h *haproxy) when(s *haproxySection, w []string) []haproxyRoute {
	i := slices.IndexFunc(w, func(x string) bool { return x == "if" || x == "unless" })
	if i < 0 {
		return []haproxyRoute{{}}
	}
	if w[i] == "unless" {
		return []haproxyRoute{{part: true}}
	}
	out, now := []haproxyRoute{}, haproxyRoute{}
	for i++; i < len(w); i++ {
		if w[i] == "or" || w[i] == "||" {
			out, now = append(out, now), haproxyRoute{}
			continue
		}
		var one haproxyRoute
		switch {
		case w[i] == "{":
			end := slices.Index(w[i:], "}")
			if end < 0 {
				end = len(w) - i
			}
			one = h.hosts(w[i+1 : i+end])
			i += end
		case strings.HasPrefix(w[i], "!"):
			one = haproxyRoute{part: true}
			if w[i] == "!" { // "! { … }"
				if end := slices.Index(w[i:], "}"); end > 0 {
					i += end
				}
			}
		default:
			known := false
			if one, known = s.acls[w[i]]; !known {
				one = haproxyRoute{part: true}
			}
		}
		if len(one.names) == 0 || len(now.names) > 0 {
			now.part = true
			continue
		}
		now.names, now.sni = one.names, one.sni
	}
	return append(out, now)
}

func (h *haproxy) read(file string, lines []string) {
	var s *haproxySection
	mode := "tcp"
	if i := slices.IndexFunc(h.sections, func(o *haproxySection) bool { return o.kind == "defaults" }); i >= 0 && h.sections[i].mode != "" {
		mode = h.sections[i].mode // of the file before
	}
	for _, l := range lines {
		w := words(l)
		if len(w) == 0 {
			continue
		}
		if slices.Contains(haproxySections, w[0]) {
			s = &haproxySection{kind: w[0], file: file, mode: mode, acls: map[string]haproxyRoute{}}
			if len(w) > 1 {
				s.name = w[1]
			}
			h.sections = append(h.sections, s)
			continue
		}
		if s == nil {
			continue
		}
		if w[0] == "http-request" || w[0] == "tcp-request" {
			w = w[1:]
		}
		if len(w) < 2 {
			continue
		}
		switch w[0] {
		case "mode":
			if s.mode = w[1]; s.kind == "defaults" {
				mode = w[1]
			}
		case "bind":
			for _, a := range strings.Split(w[1], ",") {
				if strings.HasPrefix(a, "/") || strings.HasPrefix(a, "unix@") || strings.HasPrefix(a, "abns@") {
					continue
				}
				a = haproxyAddress.ReplaceAllString(a, "")
				if p, ok := strings.CutPrefix(a, ":::"); ok {
					a = "[::]:" + p
				}
				if i := strings.LastIndex(a, ":"); i >= 0 {
					if first, _, some := strings.Cut(a[i:], "-"); some { // a range
						a = a[:i] + first
					}
				}
				if x, ok := address(a, 0); ok {
					s.listens = append(s.listens, x)
				}
			}
			s.tls = s.tls || slices.Contains(w[2:], "ssl")
			if i := slices.Index(w, "crt"); i > 0 && i+1 < len(w) && s.certificate == "" && path.Ext(w[i+1]) != "" {
				s.certificate = w[i+1]
			}
		case "acl":
			r, before := h.hosts(w[2:]), s.acls[w[1]]
			r.names = append(slices.Clone(before.names), r.names...) // several lines: one of them
			r.part = r.part || before.part
			s.acls[w[1]] = r
		case "server":
			if len(w) > 2 {
				s.servers = append(s.servers, w[2])
			}
		case "default_backend":
			s.fallback = w[1]
		case "redirect":
			if len(w) < 3 || w[1] == "scheme" {
				continue
			}
			for _, r := range h.when(s, w) {
				if r.redirect = w[2]; len(r.names) == 0 && !r.part {
					s.redirect = w[2]
				} else if len(r.names) > 0 {
					s.routes = append(s.routes, r)
				}
			}
		case "use_backend":
			if f := haproxyMap.FindStringSubmatch(w[1]); f != nil {
				for _, l := range h.list(f[2]) {
					if x := strings.Fields(l); len(x) == 2 {
						name, _, some := strings.Cut(x[0], "/")
						s.routes = append(s.routes, haproxyRoute{names: hostNames(strings.TrimPrefix(strings.ToLower(f[1]), "_"), name), part: some, backend: x[1]})
					}
				}
				if f[3] != "" && s.fallback == "" {
					s.fallback = f[3]
				}
				continue
			}
			for _, r := range h.when(s, w) {
				r.backend = w[1]
				s.routes = append(s.routes, r)
			}
		}
	}
}

func (h *haproxy) sites() []*site {
	out := []*site{}
	to := func(name string) (string, bool) {
		for _, s := range h.sections {
			if (s.kind == "backend" || s.kind == "listen") && s.name == name {
				if s.redirect != "" {
					return s.redirect, true
				}
				if len(s.servers) > 0 {
					return strings.Join(s.servers, ", "), false
				}
			}
		}
		return name, false
	}
	for _, s := range h.sections {
		if s.kind != "frontend" && s.kind != "listen" || len(s.listens) == 0 {
			continue
		}
		add := func(r haproxyRoute) {
			x := &site{server: "haproxy", config: s.file, tls: s.tls || r.sni, certificate: s.certificate, target: r.redirect, redirect: r.redirect != ""}
			for _, l := range s.listens {
				x.listen(l)
			}
			if x.addName(r.names...); !x.redirect {
				x.target, x.redirect = to(r.backend)
			}
			out = append(out, x)
		}
		slices.SortStableFunc(s.routes, func(a, b haproxyRoute) int { // the whole website before a part of it
			switch {
			case a.part == b.part:
				return 0
			case b.part:
				return -1
			}
			return 1
		})
		for _, r := range s.routes {
			if len(r.names) > 0 {
				add(r)
			} else if !r.part && s.fallback == "" {
				s.fallback = r.backend
			}
		}
		switch {
		case s.mode != "http": // without a name it is no website
		case s.redirect != "":
			add(haproxyRoute{redirect: s.redirect})
		case s.fallback != "":
			add(haproxyRoute{backend: s.fallback})
		case len(s.servers) > 0:
			add(haproxyRoute{backend: s.name})
		}
	}
	return out
}

// haproxyFiles are the ones HAProxy was started with, in their order.
func haproxyFiles(out map[string]string) []string {
	if list := given(options(out["web_options"])["haproxy"], "-f", "--"); len(list) > 0 {
		return list
	}
	return haproxyMain
}

func haproxyRead(out map[string]string) *haproxy {
	order, lines := files(out["haproxy_root"], out["haproxy"])
	_, lists := files(out["haproxy_lists_root"], out["haproxy_lists"])
	h := &haproxy{lists: lists}
	for _, l := range lines[haproxyMain[1]] { // from a container all files come as one
		if x := strings.Fields(l); len(x) == 2 && strings.Contains(x[0], ".") {
			h.loose = append(h.loose, l)
		}
	}
	read := haproxyFiles(out)
	if !slices.ContainsFunc(order, func(f string) bool { return below(f, read) }) {
		read = haproxyMain
	}
	for _, p := range read {
		hits := slices.DeleteFunc(slices.Clone(order), func(f string) bool {
			return !below(f, []string{p}) || f != path.Clean(p) && (path.Dir(f) != path.Clean(p) || path.Ext(f) != ".cfg")
		})
		slices.Sort(hits)
		for _, f := range hits {
			h.read(f, lines[f])
		}
	}
	return h
}

func haproxySites(out map[string]string) (sites []*site, missing []string) {
	h := haproxyRead(out)
	return h.sites(), h.wanted
}
