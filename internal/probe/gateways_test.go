package probe

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// secrets of the files below; none may leave the server.
const secret = "geheim"

// commandOf is the command of a manifest, for these values.
func commandOf(t *testing.T, module, id string, values ...string) string {
	t.Helper()
	m := moduleOf(module)
	i := slices.IndexFunc(m.Commands, func(c Command) bool { return c.ID == id })
	if i < 0 {
		t.Fatalf("no command %s", id)
	}
	return fill(m.Commands[i].Run, values)
}

// server is a folder that stands for the whole server: the commands of the
// manifest really read the files in it.
type server struct {
	t   *testing.T
	dir string
}

func serverWith(t *testing.T, files map[string]string) server {
	t.Helper()
	s := server{t, t.TempDir()}
	for name, text := range files {
		if err := os.MkdirAll(filepath.Dir(s.dir+name), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(s.dir+name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s server) sh(line string) string {
	s.t.Helper()
	out, _ := exec.CommandContext(s.t.Context(), "sh", "-c", line).Output() // #nosec G204 -- commands of the manifest
	if strings.Contains(string(out), secret) {
		s.t.Errorf("%s\nread something that may be secret:\n%s", line, out)
	}
	return string(out)
}

// read lets the module for websites ask for these commands, with what was
// started as the list of processes.
func (s server) read(started string, ids ...string) map[string]string {
	s.t.Helper()
	out := map[string]string{"processes": "1 init\n"}
	options := strings.TrimPrefix(commandOf(s.t, "web", "web_options"), "ps -eo args= | ")
	if err := os.WriteFile(s.dir+"/started", []byte(started), 0o600); err != nil {
		s.t.Fatal(err)
	}
	out["web_options"] = s.sh(options + " < " + s.dir + "/started")
	for _, id := range ids {
		m := moduleOf("web")
		c := m.Commands[slices.IndexFunc(m.Commands, func(c Command) bool { return c.ID == id })]
		values := []string{}
		for _, v := range m.lists[c.Each](out, Env{}) {
			if !goodValue(v) {
				s.t.Errorf("%s: bad value %s", id, v)
			}
			values = append(values, s.dir+v)
		}
		if len(values) > 0 {
			out[id] = strings.ReplaceAll(s.sh(fill(c.Run, values)), s.dir+"/", "/")
		}
	}
	return out
}

func TestCaddy(t *testing.T) {
	s := serverWith(t, map[string]string{"/etc/caddy/Caddyfile": `# geheim {
{
	email admin@example.com
	acme_dns cloudflare geheim
}
(proxy) {
	header_up Authorization "Basic geheim"
	reverse_proxy {args[0]} {
		header_up X-Token geheim
	}
}
(login) {
	basic_auth {
		admin $2a$14$geheim
	}
}
shop.example.com, www.shop.example.com {
	root * /srv/shop
	php_fastcgi unix//run/php/php-fpm.sock
	file_server
	import login
}
app.example.com { # the application
	import proxy 127.0.0.1:3000
	@api path /api/*
	reverse_proxy @api 127.0.0.1:9999
	handle /files/* {
		root /srv/files
	}
	tls /etc/ssl/app.pem /etc/ssl/app.key
}
old.example.com,
older.example.com {
	redir https://shop.example.com{uri} permanent
}
http://plain.example.com:8080 {
	root /srv/plain
}
:9000 {
	respond "geheim"
}
*.apps.example.com {
	tls {
		dns cloudflare geheim
	}
	@one host one.apps.example.com
	handle @one {
		reverse_proxy one:80 two:80
	}
	@two {
		host two.apps.example.com
	}
	reverse_proxy @two {
		to 10.0.0.2:8080
	}
	handle {
		abort
	}
}
import sites/*.caddy
import /srv/caddy/*.conf
`,
		"/etc/caddy/sites/a.caddy": "{$DOMAIN:blog.example.com} {\n\troot * /srv/blog\n}\n", "/etc/caddy/sites/off": "off.example.com {\n}\n",
		"/srv/caddy/b.conf": "files.example.com:8443 {\n\tbind 192.0.2.7\n\troot * /srv/files\n}\n"})
	out := s.read("/usr/bin/caddy run --environ --config /etc/caddy/Caddyfile\nother --token geheim --config /etc/other.json\n", "caddy", "caddy_more")
	out["processes"] = "1 init\n7 caddy\n"
	_, got := web(t, out)
	expect(t, "caddy", got, `caddy *.apps.example.com unknown 80, 443 yes
caddy *:9000 unknown 9000 no
caddy app.example.com proxy 80, 443 127.0.0.1:3000 yes
caddy blog.example.com unknown 80, 443 /srv/blog yes
caddy files.example.com unknown 8443 /srv/files yes
caddy old.example.com redirect 80, 443 https://shop.example.com{uri} yes
caddy one.apps.example.com proxy 80, 443 one:80, two:80 yes
caddy plain.example.com unknown 8080 /srv/plain no
caddy shop.example.com php 80, 443 /srv/shop yes
caddy two.apps.example.com proxy 80, 443 10.0.0.2:8080 yes`)
	v, _ := web(t, out)
	for _, r := range v["sites"].([]Row) {
		if r["running"] != "yes" {
			t.Errorf("does not run: %v", r)
		}
		if r["name"] == "blog.example.com" && r["config"] != "/etc/caddy/sites/a.caddy" || r["name"] == "old.example.com" && r["aliases"] != "older.example.com" {
			t.Errorf("%v", r)
		}
	}
	expect(t, "certificates", strings.Join(webLists["certificates"](out, Env{}), " "), "/etc/ssl/app.pem")

	// one website without braces, at a place of its own
	s = serverWith(t, map[string]string{"/srv/Caddyfile": "example.com\n\nroot * /srv/www\nfile_server\n"})
	_, got = web(t, s.read("caddy run --config=/srv/Caddyfile\n", "caddy"))
	expect(t, "without braces", got, "caddy example.com unknown 80, 443 /srv/www yes")

	// set up while running
	for _, config := range []string{
		`{"admin":{"config":{"load":{"token":"geheim"}}},"apps":{"http":{"servers":{"srv0":{"listen":[":443"],"routes":[{"match":[{"host":["b.example.com","c.example.com"]}],"handle":[{"handler":"subroute","routes":[{"handle":[{"handler":"vars","root":"/srv/b"}]},{"match":[{"path":["*.php"]}],"handle":[{"handler":"reverse_proxy","transport":{"protocol":"fastcgi","root":"/srv/b"},"upstreams":[{"dial":"php:9000"}]}]},{"handle":[{"handler":"file_server"}]}]}],"terminal":true},{"match":[{"host":["d.example.com"]}],"handle":[{"handler":"subroute","routes":[{"handle":[{"handler":"authentication","providers":{"http_basic":{"accounts":[{"username":"x","password":"geheim"}]}}},{"handler":"reverse_proxy","upstreams":[{"dial":"127.0.0.1:3000"}],"headers":{"request":{"set":{"Authorization":["Bearer geheim"]}}}}]}]}],"terminal":true},{"match":[{"host":["e.example.com"]}],"handle":[{"handler":"static_response","headers":{"Location":["https://d.example.com/"]},"status_code":302}]}]}}}}}`,
	} {
		s = serverWith(t, map[string]string{"/etc/caddy/Caddyfile": ":80 {\n\troot * /usr/share/caddy\n}\n", "/var/lib/caddy/.config/caddy/autosave.json": config})
		out = s.read("/usr/bin/caddy run --environ --resume\n", "caddy", "caddy_saved")
		_, got = web(t, out)
		expect(t, "saved", got, `caddy b.example.com php 443 /srv/b yes
caddy d.example.com proxy 443 127.0.0.1:3000 yes
caddy e.example.com redirect 443 https://d.example.com/ yes`)
	}
}

func TestLighttpd(t *testing.T) {
	s := serverWith(t, map[string]string{"/etc/lighttpd/lighttpd.conf": `var.basedir = "/srv/www"
server.document-root = var.basedir + "/main"
server.port = 80
# $HTTP["host"] == "geheim" {
auth.backend.ldap.bind-pw = "geheim"
include_shell "cat /etc/lighttpd/conf-enabled/*.conf"
include "vhosts.d/*.conf"
$SERVER["socket"] == ":443" {
    ssl.engine = "enable"
    ssl.pemfile = "/etc/ssl/main.pem"
}
$HTTP["scheme"] == "http" {
    url.redirect = ("" => "https://${url.authority}${url.path}${qsa}")
}
`, "/etc/lighttpd/vhosts.d/a.conf": `$HTTP["host"] == "a.example.com" {
    server.document-root = basedir + "/a"
    $HTTP["url"] =~ "^/intern/" {
        server.document-root = "/srv/other"
        auth.require = ( "" => ( "method" => "basic", "realm" => "geheim", "require" => "user=geheim" ) )
    }
}
$HTTP["host"] =~ "^(www\.)?b\.example\.com$" { url.redirect = ( "^/(.*)" => "https://a.example.com/$1" ) }
else $HTTP["host"] =~ "(^|\.)c\.example\.com$" {
    proxy.server = ( "" => ( (
        "host" => "127.0.0.1",
        "port" => 3000
    ) ) )
}
`, "/etc/lighttpd/conf-enabled/15-fastcgi-php.conf": `fastcgi.server += ( ".php" =>
	((
		"bin-path" => "/usr/bin/php-cgi",
		"socket" => "/run/lighttpd/php.socket",
		"bin-environment" => (
			"PASSWORD" => "geheim"
		),
	))
)
`})
	_, got := web(t, s.read("/usr/sbin/lighttpd -D -f /etc/lighttpd/lighttpd.conf\n", "lighttpd"))
	expect(t, "lighttpd", got, `lighttpd *:80 php 80, 443 /srv/www/main yes
lighttpd a.example.com php 80, 443 /srv/www/a yes
lighttpd b.example.com redirect 80, 443 https://a.example.com/$1 yes
lighttpd c.example.com proxy 80, 443 127.0.0.1:3000 yes`)
}

func TestHAProxy(t *testing.T) {
	s := serverWith(t, map[string]string{"/etc/haproxy/haproxy.cfg": `global
    stats socket /run/haproxy/admin.sock mode 660
defaults
    mode http
userlist people
    user admin password geheim
    user other insecure-password geheim
frontend web
    bind :80,[::]:80
    bind 192.0.2.5:443 ssl crt /etc/haproxy/certs/site.pem alpn h2
    http-request redirect scheme https unless { ssl_fc }
    http-request set-header Authorization "Basic geheim"
    acl is_shop hdr(host) -i shop.example.com www.shop.example.com
    acl is_shop hdr(host) -i shop.example.org
    acl is_api path_beg /api
    acl token req.hdr(x-token) -m str geheim
    acl listed req.hdr(host),lower -f /etc/haproxy/names.lst
    acl is_old hdr(host) old.example.com
    http-request redirect location https://shop.example.com/ code 301 if is_old
    use_backend api if is_shop is_api
    use_backend shop if is_shop
    use_backend wiki if { hdr_end(host) -i .wiki.example.com } || { ssl_fc_sni wiki.example.org }
    use_backend listed if listed !token
    use_backend secret if { req.hdr(x-token) geheim }
    use_backend %[req.hdr(host),lower,map(/etc/haproxy/names.map,main)]
frontend passed
    bind *:8443
    mode tcp
    use_backend mail if { req.ssl_sni -i mail.example.com }
    default_backend db
listen stats
    bind 127.0.0.1:8404
    stats enable
    stats auth admin:geheim
listen app
    bind *:8080
    server a 10.0.0.9:8080 check
listen mysql
    bind *:3306
    mode tcp
    server db 10.0.0.8:3306
backend shop
    server a 10.0.0.1:80 check cookie geheim
    server b 10.0.0.2:80 check
backend api
    server a 10.0.0.3:80
backend wiki
    http-request redirect prefix https://docs.example.com
backend listed
    server a 10.0.0.4:80
backend main
    server a 10.0.0.5:80
backend blog
    server a 10.0.0.6:80
backend mail
    server a 10.0.0.7:443
`, "/etc/haproxy/names.lst": "# geheim\nl1.example.com\nl2.example.com\n", "/etc/haproxy/names.map": "blog.example.com blog\n"})
	out := s.read("/usr/sbin/haproxy -Ws -f /etc/haproxy/haproxy.cfg -p /run/haproxy.pid -S /run/haproxy-master.sock\n", "haproxy", "haproxy_lists")
	v, got := web(t, out)
	expect(t, "haproxy", got, `haproxy *.wiki.example.com redirect 80, 443 https://docs.example.com yes
haproxy *:80 proxy 80, 443 10.0.0.5:80 yes
haproxy *:8080 proxy 8080 10.0.0.9:8080 no
haproxy blog.example.com proxy 80, 443 10.0.0.6:80 yes
haproxy l1.example.com proxy 80, 443 10.0.0.4:80 yes
haproxy mail.example.com proxy 8443 10.0.0.7:443 yes
haproxy old.example.com redirect 80, 443 https://shop.example.com/ yes
haproxy shop.example.com proxy 80, 443 10.0.0.1:80, 10.0.0.2:80 yes
haproxy wiki.example.org redirect 80, 443 https://docs.example.com yes`)
	for _, r := range v["sites"].([]Row) {
		if r["name"] == "shop.example.com" && r["aliases"] != "www.shop.example.com, shop.example.org" {
			t.Errorf("%v", r)
		}
	}
	if list := webLists["certificates"](out, Env{}); !slices.Contains(list, "/etc/haproxy/certs/site.pem") {
		t.Errorf("certificates: %v", list)
	}
}

const traefikRules = `http:
  middlewares:
    login:
      basicAuth:
        users:
          - "admin:$apr1$geheim"
        removeHeader: true
    keys:
      plugin:
        apikey:
          keys:
            - geheim
          token: geheim
  routers:
    "shop":
      entryPoints:
        - websecure
      rule: "Host(` + "`shop.example.com`" + `) || Host(` + "`www.shop.example.com`" + `)"
      service: shop
      middlewares:
        - login
      tls:
        certResolver: le
    shop-api:
      rule: Host(` + "`shop.example.com`" + `) && PathPrefix(` + "`/api`" + `)
      service: api
    hidden:
      rule: Host(` + "`hidden.example.com`" + `) && Header(` + "`X-Key`, `geheim`" + `)
      service: api
    moved:
      rule: Host(` + "`moved.example.com`" + `)
      service: noop@internal
      entryPoints: ["web"]
    many:
      rule: HostRegexp(` + "`^.+\\.apps\\.example\\.com$`" + `)
      service: api
      entryPoints: [web, other]
  services:
    shop:
      loadBalancer:
        servers:
          - url: "http://10.0.0.1:80"
          - url: http://10.0.0.2:80 # the second
    api:
      loadBalancer:
        healthCheck:
          headers:
            Authorization: geheim
        servers:
        - url: http://admin:geheim@10.0.0.3:8080
        - url: http://10.0.0.4:8080
`

func TestTraefik(t *testing.T) {
	want := `traefik *.apps.example.com proxy 80 http://10.0.0.4:8080 no
traefik hidden.example.com proxy 80, 443 http://10.0.0.4:8080 yes
traefik moved.example.com redirect 80 https://moved.example.com no
traefik shop.example.com proxy 80, 443 http://10.0.0.1:80, http://10.0.0.2:80 yes`
	yml := "entryPoints:\n  web:\n    address: \":80\"\n  websecure:\n    address: :443\n    http:\n      tls: {}\nproviders:\n  consul:\n    token: geheim\n  file:\n    directory: /srv/traefik\n"
	s := serverWith(t, map[string]string{"/etc/traefik/traefik.yml": yml, "/srv/traefik/a.yml": traefikRules, "/srv/traefik/acme.json": `{"le":{"Account":{"PrivateKey":"geheim"}}}`})
	_, got := web(t, s.read("/usr/local/bin/traefik --configFile=/etc/traefik/traefik.yml\n", "traefik", "traefik_more"))
	expect(t, "yaml", got, want)

	s = serverWith(t, map[string]string{"/srv/t.toml": `[http.routers]
  [http.routers."app"]
    rule = "Host(` + "`app.example.com`" + `)"
    entryPoints = ["web"]
    service = "app"
  [http.routers."app".tls]
[http.middlewares.login.basicAuth]
  users = ["admin:geheim"]
[http.services.app.loadBalancer]
  [[http.services.app.loadBalancer.servers]]
    url = "http://127.0.0.1:3000"
`})
	_, got = web(t, s.read("traefik --entryPoints.web.address=:8443 --providers.file.filename=/srv/t.toml --providers.redis.password=geheim\n", "traefik", "traefik_more"))
	expect(t, "toml", got, "traefik app.example.com proxy 8443 http://127.0.0.1:3000 yes")
}

func TestFromPattern(t *testing.T) {
	for in, want := range map[string]string{`^(www\.)?a\.example\.com$`: "a.example.com www.a.example.com", `(^|\.)a\.example\.com$`: "a.example.com *.a.example.com", `^.+\.example\.com$`: "*.example.com",
		`^[a-z0-9-]+\.example\.com$`: "*.example.com", `^(a|b)\.example\.com$`: `^(a|b)\.example\.com$`, `a[.]example[.]com`: "a.example.com"} {
		if got := strings.Join(fromPattern(in), " "); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// How a container was started and its labels may have passwords in them.
func TestContainerFilters(t *testing.T) {
	s := serverWith(t, nil)
	filter := func(id, text string) string {
		if err := os.WriteFile(s.dir+"/text", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		_, line, _ := strings.Cut(commandOf(t, "container_web", id, strings.Repeat("a", 64)), " | ")
		return s.sh("cat " + s.dir + "/text | " + line)
	}
	expect(t, "options", filter("traefik_args", "traefik\n--entryPoints.web.address=:80\n--entrypoints.websecure.http.tls=true\n--entrypoints.websecure.address=:443\n--providers.docker.exposedByDefault=false\n--providers.redis.password=geheim\n--certificatesresolvers.le.acme.eab.hmacencoded=geheim\n"),
		"--entryPoints.web.address=:80\n--entrypoints.websecure.http.tls=true\n--entrypoints.websecure.address=:443\n--providers.docker.exposedByDefault=false")
	got := filter("traefik_labels", "DB_PASSWORD=geheim\ntraefik.enable=true\ntraefik.http.middlewares.login.basicauth.users=admin:geheim\ntraefik.http.routers.app.rule=Host(`app.example.com`) && Header(`X-Key`, `geheim`)\ntraefik.http.routers.app.tls.certresolver=le\n"+
		"traefik.http.services.app.loadbalancer.healthcheck.headers.x=geheim\ntraefik.http.services.app.loadbalancer.server.port=3000\ntraefik.http.services.app.loadbalancer.server.url=http://a:geheim@x\n")
	expect(t, "labels", got, "traefik.enable=true\ntraefik.http.routers.app.rule=Host(`app.example.com`) && \ntraefik.http.routers.app.tls.\ntraefik.http.services.app.loadbalancer.server.port=3000")

	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	sites := func(programs []Row, args, labels string) string {
		env := Env{Found: map[string]Values{"containers": {"containers": []Row{{"id": a, "engine": "docker", "name": "front", "state": "running"}, {"id": b, "engine": "docker", "name": "app", "state": "running"}}, "programs": programs}}}
		if len(webListsOf("docker_traefik_labels", env)) == 0 {
			return "nobody asks"
		}
		v := parseContainerWeb(map[string]string{"traefik_args": mark + a + "\n" + args, "traefik_labels_root": mark + b + "\n" + labels}, env)
		return lines(v["sites"], "container", "server", "name", "kind", "ports", "target", "config", "tls")
	}
	front := []Row{{"container": "front", "name": "Traefik"}}
	args := "--entrypoints.web.address=:80\n--entrypoints.websecure.address=:443\n"
	rule := "traefik.http.routers.app.rule=Host(`app.example.com`)\ntraefik.http.services.app.loadbalancer.server.port=3000\n"
	expect(t, "all entry points", sites(front, args, rule), "app traefik app.example.com proxy 80, 443 :3000 traefik.http.routers.app no")
	expect(t, "one of them", sites(front, args, rule+"traefik.http.routers.app.entrypoints=websecure\ntraefik.http.routers.app.tls=true\n"), "app traefik app.example.com proxy 443 :3000 traefik.http.routers.app yes")
	expect(t, "not wanted", sites(front, args, "traefik.enable=false\n"+rule), "")
	expect(t, "not asked for", sites(front, args+"--providers.docker.exposedbydefault=false\n", rule), "")
	expect(t, "asked for", sites(front, args+"--providers.docker.exposedbydefault=false\n", "traefik.enable=true\n"+rule), "app traefik app.example.com proxy 80, 443 :3000 traefik.http.routers.app no")
	expect(t, "without Traefik", sites(nil, args, rule), "nobody asks")
}

func webListsOf(id string, env Env) []string { return containerWebLists[id](nil, env) }

// What the shell could execute is allowed only where it is text.
func TestManifestQuotes(t *testing.T) {
	for run, good := range map[string]bool{"grep 'a$|`b`' x": true, "grep a$HOME": false, "grep `id`": false, "grep 'a' $(id) 'b'": false, "grep 'a": false, "grep 'a' 'b;c'": true, "a; b": false, "a > b": false, `grep 'a\'`: false, "cat a | grep 'b'": true} {
		raw := `{"id":"x","name":{"de":"x","en":"x"},"version":"1.0.0","commands":[{"id":"a","run":` + string(must(json.Marshal(run))) + `}],"fields":[{"id":"y","label":{"de":"y","en":"y"},"type":"text","from":["a"]}]}`
		if _, err := parseManifest([]byte(raw)); (err == nil) != good {
			t.Errorf("%s: %v", run, err)
		}
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
