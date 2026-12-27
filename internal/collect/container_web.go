package collect

import (
	"archive/tar"
	_ "embed"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

//go:embed modules/container_web.json
var containerWebManifest []byte

// Which containers are asked for what follows from the programs inside, so
// that nothing is searched where there is no web server.
func boxesWith(engine string, programs ...string) func(map[string]string, Env) []string {
	return func(_ map[string]string, env Env) []string {
		boxes, _ := env.Found["containers"]["containers"].([]Row)
		inside, _ := env.Found["containers"]["programs"].([]Row)
		ids := []string{}
		for _, b := range boxes {
			id, _ := b["id"].(string)
			if b["engine"] == engine && containerValue.MatchString(id) && slices.ContainsFunc(inside, func(p Row) bool {
				name, _ := p["name"].(string)
				return p["container"] == boxLabel(b) && slices.Contains(programs, name)
			}) {
				ids = append(ids, id)
			}
		}
		return ids
	}
}

// boxLabel is the name of a container that is unique on its server, like
// containers.label in the database.
func boxLabel(r Row) string {
	name, _ := r["name"].(string)
	if r["engine"] == "podman" {
		return name + " (Podman)"
	}
	return name
}

var containerWebLists = Lists{
	"docker_nginx": boxesWith("docker", "nginx"), "docker_apache": boxesWith("docker", "Apache HTTP Server"), "docker_php": boxesWith("docker", "Apache HTTP Server", "PHP", "PHP-FPM"),
	"podman_nginx": boxesWith("podman", "nginx"), "podman_apache": boxesWith("podman", "Apache HTTP Server"), "podman_php": boxesWith("podman", "Apache HTTP Server", "PHP", "PHP-FPM"),
}

// The files of the web servers and where they are. Only the lines the
// modules for websites also look for on a server are kept.
var (
	nginxLine    = regexp.MustCompile(`[{}]|^\s*(listen|server_name|root|return|rewrite|proxy_pass|fastcgi_pass|uwsgi_pass|scgi_pass|grpc_pass|ssl_certificate|include)\s|^\s+[a-z0-9*_-]+[.][a-z0-9.*_-]+`)
	apacheLine   = regexp.MustCompile(`(?i)^\s*(<?/?(VirtualHost|Location|Directory|Files|Proxy|If|Macro)|ServerRoot|ServerName|ServerAlias|DocumentRoot|Listen|SSLEngine|SSLCertificateFile|Redirect|RewriteRule|ProxyPass|ScriptAlias|Define|Include)`)
	boxWordPress = regexp.MustCompile(`(?m)^\s*\$wp_version\s*=\s*['"]([0-9][^'"]{0,50})['"]`)

	boxFiles = map[string]struct {
		folder string // where the archive begins
		line   *regexp.Regexp
	}{
		"nginx_main": {"/etc/nginx", nginxLine}, "nginx_parts": {"/etc/nginx", nginxLine}, "nginx_enabled": {"/etc/nginx", nginxLine}, "nginx_available": {"/etc/nginx", nginxLine},
		"apache_own": {"/usr/local/apache2/conf", apacheLine}, "apache_main": {"/etc/apache2", apacheLine}, "apache_ports": {"/etc/apache2", apacheLine}, "apache_enabled": {"/etc/apache2", apacheLine}, "apache_available": {"/etc/apache2", apacheLine},
	}
)

// ownConfig: the configuration of a web server is mounted.
var ownConfig = regexp.MustCompile(`→ (/etc/nginx|/etc/apache2|/usr/local/apache2)(/|,| |$)`)

// linked marks a file that only points to another one.
const linked = "\x01-> "

func containerWebDigests() map[string]digest {
	list := map[string]digest{}
	add := func(id string, short func(string) string) {
		for _, name := range []string{id, id + "_root", "podman_" + id + "_root"} {
			list[name] = func(_ map[string]string, _ Env, _, text string, _ bool) string { return short(text) }
		}
	}
	for id, f := range boxFiles {
		add(id, func(archive string) string { return configLines(archive, f.folder, f.line) })
	}
	add("wordpress", func(archive string) string {
		if f := boxWordPress.FindStringSubmatch(untar(archive)); f != nil {
			return f[1]
		}
		return ""
	})
	return list
}

// configLines turns an archive into what grep -H would answer for its files.
func configLines(archive, folder string, line *regexp.Regexp) string {
	b := strings.Builder{}
	r := tar.NewReader(strings.NewReader(archive))
	for {
		h, err := r.Next()
		if err != nil {
			return b.String()
		}
		name := path.Join(folder, h.Name) // #nosec G305 -- only compared, no file is written
		if !strings.HasPrefix(name, folder+"/") || strings.ContainsAny(name, "\r\n:") {
			continue
		}
		switch h.Typeflag {
		case tar.TypeSymlink:
			to := h.Linkname
			if !path.IsAbs(to) {
				to = path.Join(path.Dir(name), to) // #nosec G305 -- only compared, no file is written
			}
			b.WriteString(name + ":" + linked + clean(to, maxText) + "\n")
		case tar.TypeReg:
			text, err := io.ReadAll(io.LimitReader(r, 1<<20))
			if err != nil {
				return b.String()
			}
			for l := range strings.Lines(string(text)) {
				if l = strings.TrimRight(l, "\r\n"); line.MatchString(l) && !strings.HasPrefix(strings.TrimSpace(l), "#") {
					b.WriteString(name + ":" + l + "\n")
				}
			}
		}
	}
}

// followed puts the lines of the file a link points to in its place.
func followed(text string) string {
	_, lines := files(text)
	b := strings.Builder{}
	for l := range strings.Lines(text) {
		name, rest, _ := strings.Cut(l, ":")
		to, ok := strings.CutPrefix(strings.TrimSpace(rest), linked)
		if !ok {
			b.WriteString(l)
			continue
		}
		for _, x := range lines[to] {
			if !strings.HasPrefix(x, linked) {
				b.WriteString(name + ":" + x + "\n")
			}
		}
	}
	return b.String()
}

func parseContainerWeb(out map[string]string, env Env) Values {
	boxes, ok := env.Found["containers"]["containers"].([]Row)
	if !ok { // not readable is not none
		return Values{}
	}
	parts := map[string]map[string]string{}
	for id := range out {
		parts[id] = blocks(out[id])
	}
	rows := []Row{}
	for _, b := range boxes {
		id, _ := b["id"].(string)
		if mounts, _ := b["mounts"].(string); b["engine"] == "podman" && b["state"] != "running" && ownConfig.MatchString(mounts) {
			continue // Podman then shows the file of the image and not the mounted one
		}
		read := func(name string) string {
			if b["engine"] == "podman" {
				return parts["podman_"+name+"_root"][id]
			}
			return parts[name][id] + parts[name+"_root"][id]
		}
		join := func(names ...string) string {
			s := strings.Builder{}
			for _, n := range names {
				s.WriteString(read(n))
			}
			return followed(s.String())
		}
		one := map[string]string{"nginx": join("nginx_main", "nginx_parts", "nginx_enabled", "nginx_available"), "apache": join("apache_own", "apache_main", "apache_ports", "apache_enabled", "apache_available")}
		wordpress := strings.TrimSpace(read("wordpress"))
		sites := allSites(one)
		if wordpress != "" && len(sites) == 0 { // PHP-FPM: the web server is in another container
			sites = append(sites, &site{server: "php", names: []string{"WordPress"}, dir: "/var/www/html"})
		}
		for _, s := range sites {
			kind, version := "unknown", ""
			switch {
			case s.redirect:
				kind, s.dir = "redirect", ""
			case wordpress != "" && s.dir == "/var/www/html":
				kind, version = "wordpress", wordpress
			case s.target != "":
				kind = "proxy"
			case s.php:
				kind = "php"
			}
			r := s.row(kind, version)
			r["container"] = boxLabel(b)
			rows = append(rows, r)
		}
	}
	return Values{"sites": rows}
}
