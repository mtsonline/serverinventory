package probe

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	caddyDirs = []string{"/etc/caddy", "/usr/local/etc/caddy", "/usr/local/etc/Caddyfile", "/opt/homebrew/etc/Caddyfile"}
	caddyMain = []string{"/etc/caddy/Caddyfile", "/usr/local/etc/caddy/Caddyfile", "/usr/local/etc/Caddyfile", "/opt/homebrew/etc/Caddyfile"}
	// what Caddy keeps of a configuration it got while running
	caddySaved = []string{"/var/lib/caddy/.config/caddy/autosave.json", "/root/.config/caddy/autosave.json"}

	caddyAddress  = regexp.MustCompile(`^(https?://)?(\[[^\]]*\]|[^:/{}]*(?:\{[^}]*\}[^:/{}]*)*)(?::(\d+|\{\$?[^}]*\}))?(/.*)?$`)
	caddyLone     = regexp.MustCompile(`^(https?://.+|:\d+|localhost(:\d+)?|[A-Za-z0-9*-]+([.][A-Za-z0-9*-]+)+(:\d+)?|\{\$[^}]*\})$`)
	caddyVariable = regexp.MustCompile(`\{\$[^:}]*:([^}]*)\}`)
	caddyArgument = regexp.MustCompile(`\{args[.\[](\d+)\]?\}`)
)

// node is a line of a Caddyfile with what is in its block.
type node struct {
	words []string
	body  []*node
	block bool
	file  string
}

type caddy struct {
	reader
	snippets map[string][]*node
	http     int
	https    int
	off      bool // no certificates of its own
	plain    bool // no redirects from http
	sites    []*site
}

// caddyWords splits a line: words, "quoted" and `quoted` ones, no comment.
func caddyWords(s string) []string {
	out, word, quote, some := []string{}, strings.Builder{}, rune(0), false
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case (r == '"' || r == '`') && !some:
			quote, some = r, true
		case r == '#' && !some:
			return out
		case r == ' ' || r == '\t':
			if some {
				out = append(out, word.String())
				word.Reset()
				some = false
			}
		default:
			word.WriteRune(r)
			some = true
		}
	}
	if some {
		out = append(out, word.String())
	}
	return out
}

func (c *caddy) parse(file string) []*node {
	top := &node{}
	stack := []*node{top}
	var open *node // a line of addresses that goes on in the next one
	for _, l := range c.lines[file] {
		w := caddyWords(caddyVariable.ReplaceAllString(l, "$1"))
		if len(w) == 0 {
			continue
		}
		at := stack[len(stack)-1]
		if w[0] == "}" {
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		block := w[len(w)-1] == "{"
		if block {
			w = w[:len(w)-1]
		}
		n := open
		if n == nil {
			n = &node{file: file}
			at.body = append(at.body, n)
		}
		n.words, n.block, open = append(n.words, w...), block, nil
		if block {
			stack = append(stack, n)
		} else if len(stack) == 1 && strings.HasSuffix(w[len(w)-1], ",") {
			open = n
		}
	}
	return top.body
}

// expand puts in what is imported: snippets and files.
func (c *caddy) expand(list []*node, depth int) []*node {
	out := []*node{}
	for _, n := range list {
		if len(n.words) == 1 && strings.HasPrefix(n.words[0], "(") && strings.HasSuffix(n.words[0], ")") {
			c.snippets[strings.Trim(n.words[0], "()")] = n.body
			continue
		}
		if len(n.words) < 2 || n.words[0] != "import" {
			copied := *n
			copied.body = c.expand(n.body, depth)
			out = append(out, &copied)
			continue
		}
		if depth >= 10 {
			continue
		}
		found, known := c.snippets[n.words[1]]
		if !known {
			c.base = path.Dir(n.file)
			for _, f := range c.included(n.words[1]) {
				found = append(found, c.parse(f)...)
			}
		}
		out = append(out, c.expand(filled(found, n.words[2:]), depth+1)...)
	}
	return out
}

// filled puts the arguments of an import in their places.
func filled(list []*node, args []string) []*node {
	out := []*node{}
	for _, n := range list {
		x := *n
		x.words = []string{}
		for _, w := range n.words {
			if w == "{args[:]}" || w == "{args.*}" {
				x.words = append(x.words, args...)
				continue
			}
			x.words = append(x.words, caddyArgument.ReplaceAllStringFunc(w, func(s string) string {
				if i, err := strconv.Atoi(caddyArgument.FindStringSubmatch(s)[1]); err == nil && i < len(args) {
					return args[i]
				}
				return s
			}))
		}
		x.body = filled(n.body, args)
		out = append(out, &x)
	}
	return out
}

func (c *caddy) read(file string) {
	top := c.expand(c.parse(file), 0)
	for i, n := range top {
		switch {
		case len(n.words) == 0 && i == 0: // global options
			for _, o := range n.body {
				if len(o.words) < 2 {
					continue
				}
				p, _ := strconv.Atoi(o.words[1])
				switch o.words[0] {
				case "http_port":
					c.http = max(p, 1)
				case "https_port":
					c.https = max(p, 1)
				case "auto_https":
					c.off = slices.Contains(o.words, "off")
					c.plain = c.off || slices.Contains(o.words, "disable_redirects")
				}
			}
		case len(n.words) == 0 || strings.HasPrefix(n.words[0], "&("):
		case n.block:
			c.site(n.words, n.body, n.file)
		case i <= 1 && !slices.ContainsFunc(n.words, func(w string) bool { return !caddyLone.MatchString(strings.TrimSuffix(w, ",")) }):
			c.site(n.words, top[i+1:], n.file) // the only website needs no braces
			return
		}
	}
}

func (c *caddy) site(addresses []string, body []*node, file string) {
	s := &site{server: "caddy", config: file}
	for _, a := range strings.FieldsFunc(strings.Join(addresses, " "), func(r rune) bool { return r == ' ' || r == ',' }) {
		f := caddyAddress.FindStringSubmatch(a)
		if f == nil {
			continue
		}
		scheme, host := f[1], f[2]
		port, _ := strconv.Atoi(f[3])
		if host != "*" {
			s.addName(host)
		}
		switch {
		case scheme == "http://" || port == c.http:
			s.listen(listen{port: cmp.Or(port, c.http)})
		case host == "" && port != 0:
			s.listen(listen{port: port})
			s.tls = s.tls || port == c.https
		case port != 0:
			s.listen(listen{port: port})
			s.tls = s.tls || !c.off || port == c.https
		default:
			s.listen(listen{port: c.https})
			if s.tls = true; !c.plain {
				s.listen(listen{port: c.http})
			}
		}
	}
	parts := []*site{s}
	c.walk(s, body, &parts)
	for _, p := range parts[1:] {
		p.listens, p.tls, p.certificate = s.listens, s.tls, s.certificate
		if p.dir == "" && p.target == "" {
			p.dir = s.dir
		}
	}
	c.sites = append(c.sites, parts...)
}

// walk reads the directives of a website. The ones for a name of their own
// (a wildcard with matchers) are a website each.
func (c *caddy) walk(s *site, body []*node, parts *[]*site) {
	matchers := map[string][]string{}
	for _, n := range body {
		if len(n.words) == 0 || !strings.HasPrefix(n.words[0], "@") {
			continue
		}
		if len(n.words) > 2 && n.words[1] == "host" {
			matchers[n.words[0]] = n.words[2:]
		}
		for _, m := range n.body {
			if len(m.words) > 1 && m.words[0] == "host" {
				matchers[n.words[0]] = append(matchers[n.words[0]], m.words[1:]...)
			}
		}
	}
	// scope is what a directive applies to (nil: only a part of a website) and its other words
	scope := func(w []string) (*site, []string) {
		switch {
		case len(w) == 0 || !strings.HasPrefix(w[0], "@") && !strings.HasPrefix(w[0], "/") && w[0] != "*":
			return s, w
		case w[0] == "*" || w[0] == "/*":
			return s, w[1:]
		case len(matchers[w[0]]) == 0:
			return nil, nil
		}
		names := matchers[w[0]]
		if i := slices.IndexFunc(*parts, func(p *site) bool { return slices.Contains(p.names, strings.ToLower(names[0])) && p != (*parts)[0] }); i >= 0 {
			return (*parts)[i], w[1:]
		}
		p := &site{server: "caddy", config: s.config}
		p.addName(names...)
		*parts = append(*parts, p)
		return p, w[1:]
	}
	for _, n := range body {
		if len(n.words) == 0 {
			continue
		}
		word, args := n.words[0], n.words[1:]
		if word == "tls" {
			s.tls = true
			if len(args) > 1 && strings.HasPrefix(args[0], "/") {
				s.certificate = args[0]
			}
			continue
		}
		if word == "bind" {
			for _, a := range args {
				if x, ok := address(a, 1); ok && x.address != "" {
					for i := range s.listens {
						s.listens[i].address = x.address
					}
					break
				}
			}
			continue
		}
		if word == "root" && len(args) == 1 || word == "redir" && len(args) > 0 && strings.HasPrefix(args[0], "/") && (len(args) == 1 || len(args) == 2 && !strings.HasPrefix(args[1], "/") && !strings.Contains(args[1], "://")) {
			args = append([]string{"*"}, args...)
		}
		if !slices.Contains([]string{"handle", "route", "root", "redir", "reverse_proxy", "php_fastcgi"}, word) {
			continue
		}
		at, args := scope(args)
		if at == nil {
			continue
		}
		switch word {
		case "handle", "route":
			c.walk(at, n.body, parts)
		case "root":
			if len(args) > 0 {
				at.dir = path.Clean(args[0])
			}
		case "redir":
			if len(args) > 0 && !strings.HasPrefix(args[0], "/") && at.target == "" {
				at.redirect, at.target = true, args[0]
			}
		case "php_fastcgi":
			at.php = true
		case "reverse_proxy":
			for _, m := range n.body {
				if len(m.words) > 1 && m.words[0] == "to" {
					args = append(args, m.words[1:]...)
				}
			}
			if at.target == "" {
				at.target = strings.Join(args, ", ")
			}
		}
	}
}

// caddySites reads the configuration of Caddy.
func caddySites(out map[string]string) (sites []*site, missing []string) {
	started := options(out["web_options"])["caddy"]
	if slices.Contains(started, "--resume") || slices.ContainsFunc(given(started, "--config"), isJSON) || out["caddy"]+out["caddy_root"] == "" {
		if sites = caddyRunning(out["caddy_saved_root"], out["caddy_saved"]); len(sites) > 0 {
			return sites, nil
		}
	}
	order, lines := files(out["caddy_root"], out["caddy"], out["caddy_more"])
	main := slices.DeleteFunc(given(started, "--config"), func(f string) bool { return lines[f] == nil })
	if len(main) == 0 {
		main = caddyMain
	}
	for _, f := range main {
		if lines[f] == nil {
			continue
		}
		c := &caddy{reader: reader{lines: lines, order: order}, snippets: map[string][]*node{}, http: 80, https: 443}
		c.read(f)
		sites, missing = append(sites, c.sites...), append(missing, c.missing...)
	}
	return sites, missing
}

func isJSON(f string) bool { return strings.HasSuffix(f, ".json") }

// tree builds the lists and objects of JSON again, of which only the braces,
// the names and a few values are there.
func tree(tokens []string) any {
	type level struct {
		object map[string]any
		list   []any
		key    string
	}
	stack := []*level{{list: []any{}}}
	put := func(v any) {
		if top := stack[len(stack)-1]; top.object != nil {
			if top.key != "" {
				top.object[top.key] = v
			}
			top.key = ""
		} else {
			top.list = append(top.list, v)
		}
	}
	for _, t := range tokens {
		switch t {
		case "{":
			stack = append(stack, &level{object: map[string]any{}})
		case "[":
			stack = append(stack, &level{list: []any{}})
		case "}", "]":
			if len(stack) > 1 {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if top.object != nil {
					put(top.object)
				} else {
					put(top.list)
				}
			}
		default:
			text := quoted.FindStringSubmatch(t)
			if text == nil {
				continue
			}
			if rest := strings.TrimSpace(t[len(text[0])+1:]); strings.HasPrefix(rest, ":") {
				if top := stack[len(stack)-1]; top.object != nil {
					top.key = text[1]
				}
				if value := quoted.FindStringSubmatch(rest); value != nil {
					put(value[1])
				}
			} else {
				put(text[1])
			}
		}
	}
	return stack[0].list
}

// inside looks up a value below several names.
func inside(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// texts are the texts of a list.
func texts(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, x := range list {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// caddyRunning reads the configuration as Caddy itself keeps it.
func caddyRunning(answers ...string) []*site {
	order, lines := files(answers...)
	out := []*site{}
	for _, file := range order {
		all, _ := tree(lines[file]).([]any)
		for _, config := range all {
			servers, _ := inside(config, "apps", "http", "servers").(map[string]any)
			for _, server := range servers {
				listens, tls := []listen{}, false
				for _, a := range texts(inside(server, "listen")) {
					if l, ok := address(strings.TrimPrefix(a, "tcp/"), 0); ok {
						listens, tls = append(listens, l), tls || l.port == 443
					}
				}
				_, policies := inside(server, "tls_connection_policies").([]any)
				routes, _ := inside(server, "routes").([]any)
				for _, r := range routes {
					s := &site{server: "caddy", config: file, listens: listens, tls: tls || policies}
					part := false
					matches, _ := inside(r, "match").([]any)
					for _, m := range matches {
						s.addName(texts(inside(m, "host"))...)
						fields, _ := m.(map[string]any)
						part = part || len(fields) > 1 || len(fields) == 1 && fields["host"] == nil
					}
					if part {
						continue
					}
					parts := []*site{s}
					caddyHandlers(s, r, &parts)
					for _, p := range parts {
						if p == s || len(p.names) > 0 {
							out = append(out, p)
						}
					}
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b *site) int { return strings.Compare(a.name(), b.name()) })
	return out
}

func caddyHandlers(s *site, route any, parts *[]*site) {
	list, _ := inside(route, "handle").([]any)
	for _, h := range list {
		kind, _ := inside(h, "handler").(string)
		dir, _ := inside(h, "root").(string)
		switch kind {
		case "vars", "file_server":
			if dir != "" && s.dir == "" {
				s.dir = path.Clean(dir)
			}
		case "static_response":
			if to := texts(inside(h, "headers", "Location")); len(to) > 0 && s.target == "" {
				s.redirect, s.target = true, to[0]
			}
		case "reverse_proxy":
			if inside(h, "transport", "protocol") == "fastcgi" {
				s.php = true
				continue
			}
			to := []string{}
			ups, _ := inside(h, "upstreams").([]any)
			for _, u := range ups {
				if d, _ := inside(u, "dial").(string); d != "" {
					to = append(to, d)
				}
			}
			if s.target == "" {
				s.target = strings.Join(to, ", ")
			}
		case "subroute":
			routes, _ := inside(h, "routes").([]any)
			for _, r := range routes {
				matches, _ := inside(r, "match").([]any)
				at := s
				if len(matches) > 0 {
					hosts, fields := []string{}, 0
					for _, m := range matches {
						x, _ := m.(map[string]any)
						hosts, fields = append(hosts, texts(x["host"])...), max(fields, len(x))
					}
					if len(hosts) == 0 { // only a part, but PHP is worth to know
						probe := &site{}
						caddyHandlers(probe, r, &[]*site{})
						s.php = s.php || probe.php
						continue
					}
					if fields > 1 {
						continue
					}
					at = &site{server: "caddy", config: s.config, listens: s.listens, tls: s.tls}
					at.addName(hosts...)
					*parts = append(*parts, at)
				}
				caddyHandlers(at, r, parts)
			}
		}
	}
}
