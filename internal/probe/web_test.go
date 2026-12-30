package probe

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// named puts the file name in front of every line, as grep -H does.
func named(file, text string) string {
	b := strings.Builder{}
	for l := range strings.Lines(text) {
		b.WriteString(file + ":" + l)
	}
	return b.String() + "\n"
}

func certificate(t *testing.T, names ...string) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test CA", Organization: []string{"Example"}}, NotAfter: time.Unix(1800000000, 0), DNSNames: names}
	der, err := x509.CreateCertificate(rand.Reader, c, c, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func web(t *testing.T, out map[string]string) (Values, string) {
	t.Helper()
	m := modules[slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "web" })]
	v := m.check(m.parse(out, Env{}))
	return v, lines(v["sites"], "server", "name", "kind", "version", "ports", "directory", "target", "tls")
}

func expect(t *testing.T, what, got, want string) {
	t.Helper()
	if got = strings.TrimSpace(got); got != strings.TrimSpace(want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, got, want)
	}
}

func TestNginx(t *testing.T) {
	out := map[string]string{
		"processes": "  1 init\n 20 nginx\n",
		"nginx": named("/etc/nginx/nginx.conf", `events {
http {
    upstream app { server 127.0.0.1:3000 weight=2; }
    upstream other {
      server 10.0.0.5:8080;
      server 10.0.0.6:8080 backup;
    }
    include /etc/nginx/mime.types;
    include /etc/nginx/conf.d/*.conf;
    include sites-enabled/*;
    include /srv/extra/*.conf;
}
`) + named("/etc/nginx/sites-available/off", "server { listen 80; server_name off.example.com; }\n") + named("/etc/nginx/sites-enabled/shop", `server {
    listen 80;
    server_name shop.example.com www.shop.example.com;
    return 301 https://$host$request_uri;
}
server {
    listen 443 ssl; listen [::]:443 ssl;
    server_name shop.example.com
        www.shop.example.com;
    root "/var/www/shop";
    ssl_certificate /etc/ssl/shop.pem; # with the chain
    location / {
    location ~ \.php$ {
        fastcgi_pass unix:/run/php.sock;
    }
    }
}
server {
    listen 8080 default_server;
    server_name _;
    location / { proxy_pass http://app; }
    location /static { root /srv/static; }
}
server { listen 8081; location / { proxy_pass http://other/; } }
server {
    if ($host = old.example.com) {
        return 301 https://$host$request_uri;
    }
    server_name old.example.com;
    listen 80;
}
`),
		"nginx_more":   named("/srv/extra/a.conf", "server { listen 192.0.2.7:80; server_name files.example.com; root /srv/files; }\n"),
		"files":        "/dev/null\n\n/srv/files:\n./\n../\nindex.html\nstyle.css\n\n/var/www/shop:\n./\n../\nindex.php\nwp-admin/\nwp-content/\nwp-includes/\n",
		"versions":     named("/var/www/shop/wp-includes/version.php", "wp_version = '6.8.1';\nwp_local_package = 'de_DE';\n"),
		"nested":       "/srv/files/blog/wp-includes\n/elsewhere/x/wp-includes\n",
		"certificates": mark + "/etc/ssl/shop.pem\n" + certificate(t, "shop.example.com", "www.shop.example.com"),
	}
	v, got := web(t, out)
	expect(t, "sites", got, `nginx *:8080 proxy 8080 http://127.0.0.1:3000 no
nginx *:8081 proxy 8081 http://10.0.0.5:8080, http://10.0.0.6:8080 no
nginx files.example.com html 80 /srv/files no
nginx files.example.com/blog wordpress 80 /srv/files/blog no
nginx old.example.com redirect 80 https://$host$request_uri no
nginx shop.example.com wordpress 6.8.1 80, 443 /var/www/shop yes`)
	shop := v["sites"].([]Row)[5]
	if shop["certificate_until"] != int64(1800000000) || shop["certificate_issuer"] != "Example Test CA" || shop["aliases"] != "www.shop.example.com" || shop["running"] != "yes" || shop["config"] != "/etc/nginx/sites-enabled/shop" {
		t.Errorf("%v", shop)
	}
	expect(t, "folders", strings.Join(webLists["directories"](out, Env{}), " "), "/var/www/shop /srv/files")
	expect(t, "elsewhere", strings.Join(webLists["nginx_more"](map[string]string{"nginx": out["nginx"]}, Env{}), " "), "/srv/extra")
	delete(out, "certificates")
	expect(t, "ask for the certificate", strings.Join(webLists["served"](out, Env{}), " "), "127.0.0.1:443 -servername shop.example.com")
	out["served"] = mark + "127.0.0.1:443 -servername shop.example.com\nCONNECTED(00000003)\n" + certificate(t, "x.example.com") + "---\n"
	if v, _ = web(t, out); v["sites"].([]Row)[5]["certificate_names"] != "x.example.com" {
		t.Errorf("%v", v["sites"].([]Row)[5])
	}
}

func TestApache(t *testing.T) {
	out := map[string]string{
		"apache": named("/etc/apache2/apache2.conf", "Include ports.conf\nIncludeOptional sites-enabled/*.conf\n") + named("/etc/apache2/ports.conf", "Listen 80\n<IfModule ssl_module>\n\tListen 443\n</IfModule>\n") +
			named("/etc/apache2/sites-available/x.conf", "<VirtualHost *:80>\nServerName off.example.com\n</VirtualHost>\n") +
			named("/etc/apache2/sites-enabled/a.conf", `Define root /srv/www
<VirtualHost *:80>
	ServerName Cloud.example.com
	Redirect permanent / https://cloud.example.com/
</VirtualHost>
<VirtualHost *:443>
	ServerName cloud.example.com:443
	ServerAlias c.example.com
	DocumentRoot ${root}/cloud
	SSLEngine on
	SSLCertificateFile /etc/ssl/cloud.pem
	<Directory /srv/www/cloud>
		Redirect / https://wrong.example.com/
	</Directory>
</VirtualHost>
<VirtualHost *:80>
	ServerName app.example.com
	ProxyPass /.well-known !
	ProxyPass / http://127.0.0.1:9000/
</VirtualHost>
<Proxy balancer://app>
	BalancerMember http://10.0.0.5:8080 loadfactor=1
	BalancerMember http://10.0.0.6:8080
</Proxy>
<VirtualHost *:80>
	ServerName balanced.example.com
	ProxyPass / balancer://app/
</VirtualHost>
<VirtualHost *>
	ServerName cgi.example.com
	DocumentRoot /srv/www/cgi
</VirtualHost>
<VirtualHost *:80>
	ServerName hidden.example.com
	DocumentRoot /srv/www/hidden
</VirtualHost>
`),
		"files":    "/dev/null\n\n/srv/www/cgi:\n./\n../\nrun.cgi\n",
		"versions": "",
	}
	_, got := web(t, out)
	expect(t, "sites", got, `apache app.example.com proxy 80 http://127.0.0.1:9000/ no
apache balanced.example.com proxy 80 http://10.0.0.5:8080, http://10.0.0.6:8080 no
apache cgi.example.com cgi 80, 443 /srv/www/cgi no
apache cloud.example.com unknown 80, 443 /srv/www/cloud yes
apache hidden.example.com unknown 80 /srv/www/hidden no`)
	out["files_root"] = "/dev/null\n\n/srv/www/cloud:\n./\n../\nindex.php\nocc\nversion.php\n\n/srv/www/hidden:\n./\n../\n"
	out["files"] += "\n/srv/www/locked:\n" // BusyBox names a locked folder, too
	if l := contents(map[string]string{"apache": named("/etc/apache2/sites-enabled/x", "<VirtualHost *:80>\nDocumentRoot /srv/www/locked\n</VirtualHost>\n"), "files": out["files"]}); l["/srv/www/locked"] != nil {
		t.Errorf("a locked folder looks empty: %v", l)
	}
	out["versions_root"] = named("/srv/www/cloud/version.php", "OC_VersionString = '32.0.1';\nvendor = 'nextcloud\n")
	_, got = web(t, out)
	if !strings.Contains(got, "cloud.example.com nextcloud 32.0.1 ") || !strings.Contains(got, "hidden.example.com empty ") {
		t.Errorf("%s", got)
	}

	// Red Hat: the main server answers on port 80, the VirtualHost of ssl.conf on 443
	_, got = web(t, map[string]string{
		"apache": named("/etc/httpd/conf/httpd.conf", "ServerRoot \"/etc/httpd\"\nListen 80\nInclude conf.modules.d/*.conf\nDocumentRoot \"/var/www/html\"\nScriptAlias /cgi-bin/ \"/var/www/cgi-bin/\"\nIncludeOptional conf.d/*.conf\n") +
			named("/etc/httpd/conf.d/ssl.conf", "Listen 443 https\n<VirtualHost _default_:443>\nSSLEngine on\nSSLCertificateFile /etc/pki/tls/certs/localhost.crt\n</VirtualHost>\n"),
		"files": "/dev/null\n\n/var/www/html:\n./\n../\nindex.html\n",
	})
	expect(t, "Red Hat", got, "apache *:443 html 443 /var/www/html yes\napache *:80 html 80 /var/www/html no")
}

func TestTomcat(t *testing.T) {
	out := map[string]string{
		"processes": "    1 systemd\n  300 java\n",
		"java":      "catalina.base=/opt/base\ncatalina.home=/opt/apache-tomcat-11\n",
		"tomcats":   "/var/lib/tomcat10/conf\n",
		"tomcat": named("/opt/base/conf/server.xml", `!--
port="8009"
--
<Connector
port="8080"
<Connector
port="8443"
SSLEnabled="true"
<Engine
name="Catalina"
<Host
name="localhost"
appBase="webapps"
/Host
<Host
name="shop.example.com"
appBase="/srv/shop"
`),
		"tomcat_version": "/opt/apache-tomcat-11/RELEASE-NOTES:Apache Tomcat Version 11.0.12\n",
		"webapps":        mark + "/opt/base/webapps\nROOT/\napi.war\napi/\nteam#wiki/\nreadme.txt\n" + mark + "/srv/shop\nROOT/\n",
	}
	v, got := web(t, out)
	expect(t, "sites", got, `tomcat *:8080 java 8080, 8443 /opt/base/webapps/ROOT yes
tomcat *:8080/api java 8080, 8443 /opt/base/webapps/api yes
tomcat *:8080/team/wiki java 8080, 8443 /opt/base/webapps/team#wiki yes
tomcat shop.example.com java 8080, 8443 /srv/shop/ROOT yes`)
	expect(t, "tomcats", lines(v["tomcats"], "directory", "version", "ports", "running"), "/opt/base 11.0.12 8080, 8443 yes")
	out["java"] = strings.ReplaceAll(out["java"], "/opt/base", "/opt/other")
	out["tomcats"] = "/opt/base/conf\n"
	v, _ = web(t, out)
	expect(t, "another instance runs", fmt.Sprint(v["sites"].([]Row)[0]["running"]), "no")
	out["java"] = strings.ReplaceAll(out["java"], "/opt/other", "/opt/base")
	out["tomcats"] = "/var/lib/tomcat10/conf\n"
	expect(t, "homes", strings.Join(webLists["tomcat_homes"](out, Env{}), " "), "/opt/apache-tomcat-11 /var/lib/tomcat10")
	expect(t, "ask", strings.Join(slices.Compact(webLists["served"](out, Env{})), " "), "127.0.0.1:8080 127.0.0.1:8080 -servername shop.example.com")
}

func TestKinds(t *testing.T) {
	for _, x := range []struct{ names, line, want string }{
		{"core/ sites/ index.php vendor/", "/core/lib/Drupal.php:const VERSION = '11.3.2';", "drupal 11.3.2"},
		{"misc/ sites/ includes/ index.php", "/includes/bootstrap.inc:define('VERSION', '7.103');", "drupal 7.103"},
		{"administrator/ components/ libraries/ index.php", "/libraries/src/Version.php:MAJOR_VERSION = 6\n/w/libraries/src/Version.php:MINOR_VERSION = 0\n/w/libraries/src/Version.php:PATCH_VERSION = 2", "joomla 6.0.2"},
		{"api.php load.php includes/", "/includes/Defines.php:MW_VERSION', '1.45.0'", "mediawiki 1.45.0"},
		{"version.php course/ mod/", "/version.php:release  = '5.1.1", "moodle 5.1.1"},
		{"occ version.php", "/version.php:OC_VersionString = '10.15.0';\n/w/version.php:vendor = 'owncloud", "owncloud 10.15.0"},
		{"typo3/ index.php", "/typo3/sysext/core/Classes/Information/Typo3Version.php:const VERSION = '14.1.0';", "typo3 14.1.0"},
		{"a.txt", "", "other "}, {"", "", "empty "}, {"index.HTM", "", "html "}, {"x.php", "", "php "},
	} {
		kind, from := kindOf("/w", strings.Fields(x.names))
		_, l := files("/w" + x.line + "\n")
		if got := versionOf(&kind, from, l); kind+" "+got != x.want {
			t.Errorf("%s: %s %s, want %s", x.names, kind, got, x.want)
		}
	}
}

// Nothing a host answers may get into a command except in the strict form.
func TestValues(t *testing.T) {
	for _, s := range []string{"/var/www/a", "/srv/www/x-1.2_b@c+d", "127.0.0.1:443 -servername a.example.com", "[2001:db8::1]:8443", "192.0.2.1:443"} {
		if !goodValue(s) {
			t.Errorf("refused: %s", s)
		}
	}
	for _, s := range []string{"", "/", "-rf", "etc", "/a b", "/a;b", "/a$b", "/a`b", "/a'b", "/a\"b", "/a\nb", "/a/../b", "/..", "/a*", "/a?", "/ä", "/a|b", "/a&b", "/a>b", "/a(b", "/a\\b", "/a~{b}",
		"127.0.0.1:443 -servername -a", "127.0.0.1:443 -servername a b", "127.0.0.1:443 -servername a;b", "example.com:443", "127.0.0.1:443\n", "/" + strings.Repeat("a", 300)} {
		if goodValue(s) {
			t.Errorf("accepted: %q", s)
		}
	}
	if got := fill(`grep -H "a b" {each}/x /y`, []string{"/1", "/2"}); got != `grep -H "a b" /1/x /2/x /y` {
		t.Error(got)
	}
	if elsewhere([]string{"/*", "/srv/*/x", "/proc/1/x", "/etc/nginx/a", "/srv/a/*.conf"}, nginxDirs)[0] != "/srv/a" {
		t.Error("elsewhere")
	}
}

func TestWordPress(t *testing.T) {
	m := modules[slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "wordpress" })]
	for _, c := range m.Commands {
		if strings.HasPrefix(c.ID, "core") {
			for _, f := range rootFiles {
				if !strings.Contains(c.Run, "{each}/"+f+" ") {
					t.Errorf("%s does not read %s", c.ID, f)
				}
			}
			if strings.Contains(c.Run, "wp-config") {
				t.Error("wp-config.php has passwords")
			}
		}
	}
	sum := func(s string) string { return strings.Repeat(s, 32) }
	sums := map[string]string{"wp-login.php": sum("a"), "wp-includes/version.php": sum("b"), "wp-admin/x.php": sum("c"), "wp-content/plugins/hello.php": sum("d"), "new-in-root.php": sum("e"), "readme.html": sum("f")}
	env := Env{Found: map[string]Values{"web": {"sites": []Row{{"kind": "wordpress", "directory": "/w"}, {"kind": "wordpress", "directory": "/w"}, {"kind": "wordpress", "directory": "/n"}, {"kind": "php", "directory": "/p"}}}},
		Sums: func(v, l string) map[string]string {
			if v == "6.8.1" && l == "de_DE" {
				return sums
			}
			return nil
		}}
	out := map[string]string{"versions": named("/w/wp-includes/version.php", "wp_version = '6.8.1';\nwp_local_package = 'de_DE';\n") + named("/n/wp-includes/version.php", "wp_version = '7.0-beta1';\n")}
	md5s := func(login string) string {
		return login + "  /w/wp-login.php\n" + sum("b") + "  /w/wp-includes/version.php\n" + sum("9") + "  /w/wp-includes/evil.php\n"
	}
	out["core"] = mark + "/w\n" + compareCore(out, env, "/w", md5s(sum("0")), true) + mark + "/n\n" + compareCore(out, env, "/n", "", true)
	out["extensions"] = mark + "/w\n" + named("/w/wp-content/plugins/akismet/akismet.php", " * Plugin Name: Akismet: Anti-spam\n * Version: 5.4\n * Version: 1\n") + named("/w/wp-content/plugins/akismet/other.php", " * Version: 9\n") +
		named("/w/wp-content/plugins/hello.php", "<?php /* Plugin Name: Hello Dolly */\n") + named("/w/wp-content/themes/twenty/style.css", "Theme Name: Twenty\nVersion: 1.2\n")
	v := m.check(m.parse(out, env))
	expect(t, "installs", lines(v["installs"], "directory", "version", "locale", "core", "compared"), "/n unknown\n/w 6.8.1 de_DE changed 3")
	expect(t, "files", lines(v["files"], "file", "change"), "wp-admin/x.php missing\nwp-includes/evil.php extra\nwp-login.php changed")
	expect(t, "extensions", lines(v["extensions"], "kind", "slug", "name", "version"), "plugin akismet Akismet: Anti-spam 5.4\nplugin hello Hello Dolly\ntheme twenty Twenty 1.2")

	delete(sums, "wp-admin/x.php")
	fine := strings.Replace(md5s(sum("a")), "evil.php", "../wp-content/uploads/x.php", 1)
	fine = strings.Join(strings.Split(fine, "\n")[:2], "\n") + "\n"
	for complete, want := range map[bool]string{true: "ok", false: "unknown"} { // a part of the files proves nothing
		out["core"] = mark + "/w\n" + compareCore(out, env, "/w", fine, complete)
		if v = m.check(m.parse(out, env)); fmt.Sprint(v["installs"].([]Row)[1]["core"]) != want || len(v["files"].([]Row)) != 0 {
			t.Errorf("complete %v: %v %v", complete, v["installs"], v["files"])
		}
	}
}

// byID answers each command by its id.
type byID map[string]Answer

func (b byID) Run(_ context.Context, o Order) (Answer, error) {
	if a, ok := b[o.Command().ID]; ok {
		return a, nil
	}
	return Answer{Reason: "missing"}, nil
}

// watching notes the files the command for groups is asked for.
type watching struct {
	byID
	files *string
}

func (w watching) Run(ctx context.Context, o Order) (Answer, error) {
	if o.cmd.Extra {
		*w.files += strings.Join(o.values, " ")
	}
	return w.byID.Run(ctx, o)
}

// TestGroupLines: what the voluntary commands show, with a real grep. No
// options of a server: a password for it may be among them.
func TestGroupLines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a.conf")
	for id, x := range map[string]struct{ conf, want string }{
		"nginx_groups": {"upstream app {\n  zone a 64k;\n  server 10.0.0.5:8080 weight=2 route=GEHEIM;\n  server b.example.com;\n  # server GEHEIM;\n}\nserver {\n  server_name GEHEIM;\n  auth_basic GEHEIM;\n}\n",
			"upstream app|  server 10.0.0.5:8080|  server b.example.com|server {"},
		"apache_groups": {"<Proxy balancer://app>\n  BalancerMember ajp://10.0.0.5:8009 secret=GEHEIM route=a\n  BalancerMember http://10.0.0.6\n  ProxySet secret=GEHEIM\n  #ProxySet secret=GEHEIM\n</Proxy>\nBalancerMember balancer://b http://10.0.0.7\nBalancerMember balancer://b http://10.0.0.8 secret=GEHEIM\n  ProxyPass / ajp://x secret=GEHEIM\n",
			"<Proxy balancer://app|  BalancerMember ajp://10.0.0.5:8009|  BalancerMember http://10.0.0.6|</Proxy|BalancerMember balancer://b http://10.0.0.7|BalancerMember balancer://b http://10.0.0.8"},
	} {
		if err := os.WriteFile(file, []byte(x.conf), 0o600); err != nil {
			t.Fatal(err)
		}
		o, err := Find("web").order(id, file)
		if err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(t.Context(), "sh", "-c", o.cmd.Run).Output() // #nosec G204 -- a command of the manifest
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		_, lines := files(string(out))
		got := []string{}
		for _, l := range lines[file] {
			got = append(got, strings.TrimRight(l, " "))
		}
		if strings.Join(got, "|") != x.want {
			t.Errorf("%s:\n got %s\nwant %s", id, strings.Join(got, "|"), x.want)
		}
	}
}

// TestGroups: the rules for sudo do not let the command for root show the servers
// of a group. What the login itself could read of them is kept.
func TestGroups(t *testing.T) {
	i := slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "web" })
	const main, site, group = "/etc/nginx/nginx.conf", "/etc/nginx/conf.d/shop.conf", "/etc/nginx/conf.d/app.conf"
	mainText := "http {\n    include /etc/nginx/conf.d/*.conf;\n}\n"
	siteText := "server {\n    listen 80;\n    server_name shop.example.com;\n    location / { proxy_pass http://app; }\n}\n"
	full, less := "upstream app {\n    server 10.0.0.5:8080;\n    server 10.0.0.6:8080;\n}\n", "upstream app {\n}\n"
	part := func(s string) Answer { return Answer{Out: s, Reason: "incomplete"} }
	root := named(main, mainText) + named(group, less) + named(site, siteText)
	const known, unknown = "http://10.0.0.5:8080, http://10.0.0.6:8080", "http://app"
	balancer := "<VirtualHost *:80>\nServerName shop.example.com\nProxyPass / balancer://app/\n</VirtualHost>\n<Proxy balancer://app>\n"
	const conf = "/etc/apache2/apache2.conf"
	for name, x := range map[string]struct {
		answers byID
		want    string
	}{
		"only a key is locked":           {byID{"nginx": part(named(main, mainText) + named(group, full) + named(site, siteText)), "nginx_root": {Out: root}}, known},
		"the main file is locked":        {byID{"nginx": part(named(group, full)), "nginx_root": {Out: root}}, known},
		"the group is locked":            {byID{"nginx": part(named(main, mainText) + named(site, siteText)), "nginx_root": {Out: root}}, unknown},
		"root could not read everything": {byID{"nginx": part(named(main, mainText) + named(group, full) + named(site, siteText)), "nginx_root": part(root)}, known},
		"the answer broke off":           {byID{"nginx": part(named(main, mainText) + named(group, full) + named(site, "server {\n")), "nginx_root": {Out: root}}, known},
		"no rights of root":              {byID{"nginx": part(named(main, mainText) + named(group, full) + named(site, siteText)), "nginx_root": {Reason: "needs_root"}}, known},
		"the login reads everything":     {byID{"nginx": {Out: named(main, mainText) + named(group, full) + named(site, siteText)}}, known},
		"Apache": {byID{"apache": part(named(conf, balancer+"BalancerMember http://10.0.0.5:8080\nBalancerMember http://10.0.0.6:8080\n</Proxy>\n")),
			"apache_root": {Out: named(conf, balancer+"</Proxy>\n")}}, known},
		// the voluntary way: only the files with a group that is not known
		"root reads the group": {byID{"nginx": part(named(main, mainText) + named(site, siteText)), "nginx_root": {Out: root},
			"nginx_groups": {Out: named(group, "upstream app\n    server 10.0.0.5:8080\n    server 10.0.0.6:8080\nserver {\nupstream other\n server 10.0.0.9\n")}}, known},
		"without the rule for it": {byID{"nginx": part(named(main, mainText) + named(site, siteText)), "nginx_root": {Out: root}, "nginx_groups": {Reason: "denied"}}, unknown},
		"Apache, root reads the group": {byID{"apache": {Reason: "denied"}, "apache_root": {Out: named(conf, balancer+"</Proxy>\n")},
			"apache_groups": {Out: named(conf, "<Proxy balancer://app\n    BalancerMember http://10.0.0.5:8080\n    BalancerMember http://10.0.0.6:8080 \n</Proxy\nBalancerMember balancer://b http://10.0.0.9:80 \n")}}, known},
	} {
		asked := ""
		got, env, err := modules[i].ask(t.Context(), watching{x.answers, &asked}, time.Now, Env{Found: map[string]Values{}})
		if want := map[string]string{"root reads the group": group, "the group is locked": group, "without the rule for it": group, "Apache, root reads the group": conf}[name]; asked != want {
			t.Errorf("%s: asked for the group in %q", name, asked)
		}
		if got["nginx_groups"].Reason == "denied" && len(modules[i].unread(Values{}, map[string]Answer{"nginx_groups": got["nginx_groups"]})) > 0 {
			t.Error("a voluntary command is reported as not readable")
		}
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := modules[i].parse(worked(got), env)["sites"].([]Row)
		if len(rows) != 1 || rows[0]["name"] != "shop.example.com" || rows[0]["target"] != x.want {
			t.Errorf("%s: %v", name, rows)
		}
	}
}
