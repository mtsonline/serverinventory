package probe

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	lighttpdDirs = []string{"/etc/lighttpd", "/usr/local/etc/lighttpd"}
	lighttpdMain = []string{"/etc/lighttpd/lighttpd.conf", "/usr/local/etc/lighttpd/lighttpd.conf"}

	lighttpdIf     = regexp.MustCompile(`^\s*\}?\s*(else\s*)?(if\s*)?\$([A-Z]+)\s*\[\s*"([^"]+)"\s*\]\s*(==|!=|=~|!~|=\^|=\$)\s*"([^"]*)"`)
	lighttpdSet    = regexp.MustCompile(`^\s*([a-z][A-Za-z0-9._-]*)\s*(?:\+=|:=|=)?\s*(.*)$`)
	lighttpdPart   = regexp.MustCompile(`"[^"]*"|[A-Za-z][A-Za-z0-9._-]*|\+`)
	lighttpdTo     = regexp.MustCompile(`"([^"]*)"\s*=>\s*"([^"]*)"`)
	lighttpdHost   = regexp.MustCompile(`"host"\s*=>\s*"([^"]+)"`)
	lighttpdPort   = regexp.MustCompile(`"port"\s*=>\s*"?(\d+)`)
	lighttpdSource = regexp.MustCompile(`/[A-Za-z0-9._/-]+/\*?[A-Za-z0-9._-]*\.conf`)
)

// lighttpdScope is a block: what is set in it belongs to a website, to a
// port, or (part) only to some addresses of a website.
type lighttpdScope struct {
	site   *site
	socket *listen
	part   bool
}

type lighttpd struct {
	reader
	vars    map[string]string
	main    *site
	port    int
	bind    string
	sites   []*site
	sockets []listen
	tls     bool     // on every port
	secure  []listen // or only on these
	stack   []lighttpdScope
	pending string // the setting whose list goes on in the next lines
	host    string
}

func (c *lighttpd) text(s string) string {
	b := strings.Builder{}
	for _, w := range lighttpdPart.FindAllString(s, -1) {
		switch {
		case strings.HasPrefix(w, `"`):
			b.WriteString(strings.Trim(w, `"`))
		case w != "+":
			b.WriteString(c.vars[strings.TrimPrefix(w, "var.")])
		}
	}
	return b.String()
}

func (c *lighttpd) at() lighttpdScope {
	if len(c.stack) == 0 {
		return lighttpdScope{site: c.main}
	}
	return c.stack[len(c.stack)-1]
}

func (c *lighttpd) read(file string) {
	if c.depth++; c.depth > 10 {
		c.depth--
		return
	}
	for _, line := range c.lines[file] {
		c.line(file, line)
	}
	c.depth--
}

func (c *lighttpd) line(file, line string) {
	if m := lighttpdIf.FindStringSubmatchIndex(line); m != nil {
		if strings.HasPrefix(strings.TrimSpace(line), "}") {
			c.close()
		}
		f := lighttpdIf.FindStringSubmatch(line)
		c.open(file, f[3]+"."+strings.ToLower(f[4]), f[5], f[6])
		_, line, _ = strings.Cut(line[m[1]:], "{")
	} else if s := strings.TrimSpace(line); strings.HasPrefix(s, "}") || strings.HasPrefix(s, "else") {
		if strings.HasPrefix(s, "}") {
			c.close()
		}
		if !strings.Contains(s, "{") {
			return
		}
		c.stack = append(c.stack, lighttpdScope{site: c.at().site, part: true}) // what is left over
		_, line, _ = strings.Cut(s, "{")
	} else if s == "{" {
		c.stack = append(c.stack, c.at())
		return
	}
	line, ends := strings.CutSuffix(strings.TrimSpace(line), "}")
	if line = strings.TrimSpace(line); line != "" {
		c.set(line)
	}
	if ends {
		c.close()
	}
}

func (c *lighttpd) close() {
	c.pending = ""
	if len(c.stack) > 0 {
		c.stack = c.stack[:len(c.stack)-1]
	}
}

func (c *lighttpd) open(file, what, how, value string) {
	now := c.at()
	c.pending = ""
	switch {
	case what == "HTTP.host" && how != "!=" && how != "!~":
		s := &site{server: "lighttpd", config: file}
		switch how {
		case "==":
			value, _, _ = strings.Cut(value, ":")
			s.addName(value)
		case "=~":
			value = strings.NewReplacer(`(:\d+)?`, "", `(:[0-9]+)?`, "").Replace(value)
			if value != "" && value != ".*" && value != "^.*$" && value != "^(.*)$" && value != "(.*)" {
				s.addName(fromPattern(value)...)
			}
		case "=$":
			s.addName("*" + value)
		case "=^":
			s.addName(value + "*")
		}
		if len(s.names) == 0 { // every name
			s = now.site
		} else {
			if now.socket != nil {
				s.listen(*now.socket)
			}
			c.sites = append(c.sites, s)
		}
		now = lighttpdScope{site: s, socket: now.socket, part: now.part}
	case what == "SERVER.socket" && how == "==":
		if l, ok := address(value, 80); ok {
			c.sockets = append(c.sockets, l)
			now.socket = &l
		}
	default:
		now.part = true
	}
	c.stack = append(c.stack, now)
}

func (c *lighttpd) set(line string) {
	word, value := c.pending, line
	if f := lighttpdSet.FindStringSubmatch(line); f != nil {
		word, value = f[1], f[2]
		c.pending = ""
	}
	now := c.at()
	switch word {
	case "include":
		for _, f := range c.included(c.text(value)) {
			c.read(f)
		}
		return
	case "include_shell": // the way of Debian to read a folder
		if f := lighttpdSource.FindString(value); f != "" {
			for _, f := range c.included(f) {
				c.read(f)
			}
		} else if strings.Contains(value, "include-conf-enabled") {
			for _, f := range c.included(path.Join(c.base, "conf-enabled/*.conf")) {
				c.read(f)
			}
		}
		return
	case "server.port":
		if n, err := strconv.Atoi(strings.Trim(value, `" `)); err == nil && n > 0 && n < 65536 {
			c.port = n
		}
		return
	case "server.bind":
		c.bind = c.text(value)
		return
	case "ssl.engine":
		if strings.Contains(value, "enable") {
			if now.socket == nil {
				c.tls = true
			} else {
				c.secure = append(c.secure, *now.socket)
			}
		}
		return
	case "ssl.pemfile":
		if f := c.text(value); f != "" && now.site.certificate == "" {
			now.site.certificate = f
		}
		return
	case "server.document-root":
		if f := c.text(value); f != "" && !now.part {
			now.site.dir = path.Clean(f)
		}
		return
	}
	if name, ok := strings.CutPrefix(word, "var."); ok || !strings.Contains(word, ".") {
		c.vars[name] = c.text(value)
		return
	}
	c.pending = word
	switch word {
	case "fastcgi.server":
		now.site.php = now.site.php || strings.Contains(value, "php")
	case "url.redirect":
		if f := lighttpdTo.FindStringSubmatch(value); f != nil && !now.part && strings.HasPrefix(f[2], "http") && slices.Contains([]string{"", ".*", "^.*$", "(.*)", "^(.*)$", "^/", "^/(.*)", "^/(.*)$", "/(.*)"}, f[1]) {
			now.site.redirect, now.site.target = true, f[2]
		}
	case "proxy.server":
		if now.part {
			return
		}
		if f := lighttpdHost.FindStringSubmatch(value); f != nil {
			c.host = f[1]
		}
		if f := lighttpdPort.FindStringSubmatch(value); (f != nil || strings.HasPrefix(c.host, "/")) && c.host != "" && now.site.target == "" {
			now.site.target = c.host
			if f != nil {
				now.site.target += ":" + f[1]
			}
			c.host = ""
		}
	}
}

// lighttpdSites reads the configuration of lighttpd.
func lighttpdSites(out map[string]string) (sites []*site, missing []string) {
	order, lines := files(out["lighttpd_root"], out["lighttpd"], out["lighttpd_more"])
	main := slices.DeleteFunc(given(options(out["web_options"])["lighttpd"], "-f"), func(f string) bool { return lines[f] == nil })
	if len(main) == 0 {
		main = lighttpdMain
	}
	for _, f := range main {
		if lines[f] == nil {
			continue
		}
		c := &lighttpd{reader: reader{lines: lines, order: order, base: path.Dir(f)}, vars: map[string]string{}, main: &site{server: "lighttpd", config: f}, port: 80}
		c.read(f)
		own, _ := address(":"+strconv.Itoa(c.port), 0)
		if x, ok := address(c.bind, c.port); ok && c.bind != "" {
			own = x
		}
		every := append([]listen{own}, c.sockets...)
		for _, l := range every {
			c.main.listen(l)
		}
		for _, s := range c.sites {
			if len(s.listens) == 0 {
				s.listens = c.main.listens
			}
			if s.dir == "" && s.target == "" {
				s.dir = c.main.dir
			}
			if s.certificate == "" {
				s.certificate = c.main.certificate
			}
			s.php = s.php || c.main.php
		}
		if c.main.dir != "" || c.main.target != "" {
			c.sites = append(c.sites, c.main)
		}
		for _, s := range c.sites {
			s.tls = c.tls || slices.ContainsFunc(s.listens, func(l listen) bool { return slices.Contains(c.secure, l) })
		}
		sites, missing = append(sites, c.sites...), append(missing, c.missing...)
	}
	return sites, missing
}
