package server_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/versions"
	"github.com/mtsonline/serverinventory/internal/warn"
)

// TestRealWebsites checks what is found about the websites of real servers in
// Docker, started by tests/ssh/web.sh.
func TestRealWebsites(t *testing.T) {
	names := strings.Fields(os.Getenv("SI_REAL_WEB"))
	if len(names) == 0 {
		t.Skip("needs the servers of tests/ssh/web.sh")
	}
	says := func(name, line string) string {
		out, _ := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", line).Output() // #nosec G204 -- lines of this test
		return strings.TrimSpace(string(out))
	}
	f := newField(t)
	f.real, f.plugins = true, 30*time.Second
	patience = 2 * time.Minute
	defer func() { patience = 15 * time.Second }()
	if os.Getenv("SI_ONLINE") != "" {
		real := versions.New(nil)
		f.e.versions.EndOfLife, f.e.versions.WordPress, f.e.versions.Downloads = real.EndOfLife, real.WordPress, real.Downloads
	} else { // the untouched files of the first server stand in for wordpress.org
		sums := map[string]string{}
		for l := range strings.Lines(says(names[0], "cd /srv/www/wordpress && find . -type f -exec md5sum {} +")) {
			sum, file, _ := strings.Cut(strings.TrimSpace(l), "  ./")
			sums[file] = sum
		}
		plugin := map[string]map[string]string{}
		for l := range strings.Lines(says(names[0], "cd /srv/www/wordpress/wp-content/plugins/akismet && find . -type f -exec sha256sum {} +")) {
			sum, file, _ := strings.Cut(strings.TrimSpace(l), "  ./")
			plugin[file] = map[string]string{"sha256": sum}
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/plugin-checksums/") {
				if !strings.HasPrefix(r.URL.Path, "/plugin-checksums/akismet/") {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"files": plugin})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"checksums": sums})
		}))
		defer srv.Close()
		f.e.versions.WordPress, f.e.versions.Downloads = srv.URL, srv.URL
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go f.e.versions.Run(ctx)
	f.start()
	plain := f.credential("plain", "plain", "none", nil)
	root := f.credential("root", "root", "root", nil)
	sudo := f.credential("sudo", "sudopw", "sudo_password", map[string]any{"sudo_password": "sudo-pw"})
	f.everywhere(plain.ID)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			ip, _ := exec.CommandContext(t.Context(), "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name).Output() // #nosec G204 -- names of web.sh
			address := strings.TrimSpace(string(ip))
			if address == "" {
				log, _ := exec.CommandContext(t.Context(), "docker", "logs", name).CombinedOutput() // #nosec G204 -- names of web.sh
				t.Fatalf("does not run: %s", log)
			}
			for user, key := range map[string]string{"plain": plain.PublicKey, "root": root.PublicKey, "sudopw": sudo.PublicKey} {
				says(name, "cd ~"+user+" && mkdir -p .ssh && echo 'restrict "+key+"' >> .ssh/authorized_keys && chown -R "+user+" .ssh && chmod 700 .ssh && chmod 600 .ssh/authorized_keys")
			}
			id := f.a.add("/hosts", host(name, address))
			f.state(id, "key_new")
			f.trust(id)
			check := func(cred int64) map[string]inventory.Site {
				t.Helper()
				f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"credentials": []int64{cred}}, nil, 200)
				f.check(id)
				s := f.settled(id)
				t.Logf("%s %s", s.State, s.Detail)
				for _, m := range []string{"web", "wordpress", "services"} {
					_, unread := result(t, s, m)
					t.Logf("%s, not readable: %v", m, unread)
				}
				var page inventory.ItemPage[inventory.Site]
				f.a.must("GET", fmt.Sprintf("/sites?host=%d&limit=100", id), nil, &page, 200)
				out := map[string]inventory.Site{}
				for _, x := range page.Items {
					t.Logf("%s %s %s %s %q ports %s, core %s, certificate %v", x.Server, x.Name, x.Kind, x.Version, x.Directory+x.Target, x.Ports, x.Core, x.CertUntil)
					out[x.Name] = x
				}
				return out
			}
			version := strings.Trim(says(name, "grep -o \"^.wp_version = '[^']*\" /srv/www/wordpress/wp-includes/version.php | cut -d\"'\" -f2"), "'")
			compare := func(what string, sites map[string]inventory.Site, want map[string]string) {
				t.Helper()
				if got := sites["pool.example.com"].Target; got != "http://127.0.0.1:3000, http://127.0.0.1:3001" {
					t.Errorf("%s: servers of a group: %q", what, got)
				}
				for n, w := range want {
					x := sites[n]
					if got := strings.TrimSpace(x.Server + " " + x.Kind + " " + x.Version); got != w {
						t.Errorf("%s: %s is %q, want %q", what, n, got, w)
					}
				}
			}
			// without rights: what is locked stays unknown; the certificate comes from the server itself
			sites := check(plain.ID)
			compare("plain", sites, map[string]string{"shop.example.com": "nginx wordpress " + version, "app.example.com": "nginx proxy", "static.example.com": "apache html", "static.example.com/blog": "apache wordpress " + version,
				"private.example.com": "apache unknown", "cgi.example.com": "apache cgi", "old.example.com": "apache redirect"})
			if u := sites["shop.example.com"].CertUntil; u == nil || time.Until(*u) < 18*24*time.Hour || time.Until(*u) > 20*24*time.Hour {
				t.Errorf("certificate until %v", u)
			}
			if got := sites["hidden.example.com"].Target; got != "http://hidden" {
				t.Errorf("a group only root may read: %q", got)
			}
			sites = check(sudo.ID)
			compare("sudo", sites, map[string]string{"shop.example.com": "nginx wordpress " + version, "private.example.com": "apache php"})
			if got := sites["hidden.example.com"].Target; got != "http://127.0.0.1:3000, http://127.0.0.1:3002" {
				t.Errorf("a group read with sudo: %q", got)
			}
			sites = check(root.ID)
			compare("root", sites, map[string]string{"shop.example.com": "nginx wordpress " + version, "private.example.com": "apache php", "*:8081": "tomcat java", "*:8081/manager": "tomcat java"})
			if r := sites["*:8081"].Running; r == nil || !*r {
				t.Error("Tomcat does not run")
			}
			for _, n := range []string{"shop.example.com", "static.example.com/blog"} {
				if c := sites[n].Core; c != "ok" {
					t.Errorf("%s: core %s", n, c)
				}
			}
			more := 0
			for _, x := range []struct{ program, site, want, ports string }{{"caddy", "caddy.example.com", "caddy html", "8090"}, {"haproxy", "haproxy.example.com", "haproxy proxy", "8091"}, {"haproxy", "*:8091", "haproxy proxy", "8091"},
				{"lighttpd", "lighttpd.example.com", "lighttpd wordpress " + version, "8092"}, {"lighttpd", "*:8092", "lighttpd html", "8092"}, {"traefik", "traefik.example.com", "traefik proxy", "8093"}} {
				if says(name, "command -v "+x.program) == "" {
					continue
				}
				more++
				compare(x.program, sites, map[string]string{x.site: x.want})
				if y := sites[x.site]; y.Ports != x.ports || y.Running == nil || !*y.Running {
					t.Errorf("%s: ports %s, running %v", x.site, y.Ports, y.Running)
				}
			}
			if more == 0 {
				t.Error("none of Caddy, HAProxy, lighttpd and Traefik is there")
			}
			if got, want := sites["shop.example.com"].Ports, "80, 443"; got != want {
				t.Errorf("ports %s", got)
			}
			var apps inventory.ItemPage[inventory.App]
			f.a.must("GET", fmt.Sprintf("/apps?host=%d&limit=100", id), nil, &apps, 200)
			seen := map[string]int{}
			for _, x := range apps.Items {
				if seen[x.Name]++; x.Name == "Apache Tomcat" && x.Version != says(name, "ls /opt | grep -o '[0-9.]*$'") {
					t.Errorf("Tomcat %q", x.Version)
				}
				if x.Running == nil || !*x.Running {
					t.Logf("%s %s does not run", x.Name, x.Version)
				}
			}
			if seen["WordPress"] != 2 || seen["nginx"] != 1 || seen["Apache HTTP Server"] != 1 || seen["OpenSSH-Server"] != 1 || seen["Apache Tomcat"] != 1 {
				t.Errorf("applications: %v", seen)
			}

			// nothing in an untouched WordPress is suspicious
			for _, n := range []string{"shop.example.com", "static.example.com/blog"} {
				d := f.a.suspects(sites[n].ID)
				if len(d.List) != 0 || d.Folder == nil {
					t.Errorf("%s: %+v", n, d)
				}
			}
			var clean inventory.SiteDetail
			f.a.must("GET", fmt.Sprintf("/sites/%d", sites["shop.example.com"].ID), nil, &clean, 200)
			if len(clean.Extensions) == 0 || clean.Extensions[0].Name == "" || !strings.Contains(fmt.Sprint(clean.Extensions), " akismet ok ") {
				t.Errorf("the plugin is not as published: %v", clean.Extensions)
			}

			// somebody breaks in: a program among the pictures, code in a plugin; then calls it
			says(name, "cd /srv/www/wordpress/wp-content && mkdir -p uploads/2026 && echo '<?php @eval($_POST[1]);' > uploads/2026/x.php && echo '// x' >> plugins/akismet/class.akismet.php && touch -d 2020-01-01 uploads/2026/x.php")
			web := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "shop.example.com"}}} // #nosec G402 -- a server of this test with a certificate of its own
			call, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+net.JoinHostPort(address, "443")+"/wp-content/uploads/2026/x.php?secret=1", nil)
			if err != nil {
				t.Fatal(err)
			}
			call.Host = "shop.example.com"
			answer, err := web.Do(call)
			if err != nil {
				t.Fatal(err)
			}
			_ = answer.Body.Close()

			// somebody changes a file of WordPress, adds one and removes one
			says(name, "cd /srv/www/wordpress && echo '// x' >> wp-login.php && echo '<?php' > wp-includes/evil.php && rm wp-admin/about.php")
			sites = check(root.ID)
			if sites["shop.example.com"].Core != "changed" || sites["static.example.com/blog"].Core != "ok" {
				t.Errorf("core: %s, %s", sites["shop.example.com"].Core, sites["static.example.com/blog"].Core)
			}
			var one inventory.SiteDetail
			f.a.must("GET", fmt.Sprintf("/sites/%d", sites["shop.example.com"].ID), nil, &one, 200)
			if got := fmt.Sprint(one.Files); got != "[{wp-admin/about.php missing} {wp-includes/evil.php extra} {wp-login.php changed}]" {
				t.Errorf("files: %s", got)
			}
			if !strings.Contains(fmt.Sprint(one.Extensions), "Hello Dolly") {
				t.Errorf("extensions: %v", one.Extensions)
			}
			t.Logf("extensions: %v", one.Extensions)
			bad := map[string]string{}
			for _, s := range f.a.suspects(one.ID).List {
				bad[s.File] = strings.Join(s.Reasons, " ")
				t.Logf("suspicious: %s %v, placed %v, near %d, traces %s", s.File, s.Reasons, s.Placed, s.Near, traced(s))
				if len(s.Sum) != 64 || s.Placed == nil || time.Since(*s.Placed) > time.Hour || s.Near == 0 {
					t.Errorf("not all is known: %+v", s)
				}
				if s.File == "wp-content/uploads/2026/x.php" && (s.Written.Year() > 2020 || !strings.Contains(traced(s), " GET /wp-content/uploads/2026/x.php") || strings.Contains(traced(s), "secret")) {
					t.Errorf("traces: %s, written %v", traced(s), s.Written)
				}
			}
			if len(bad) != 4 || bad["wp-content/uploads/2026/x.php"] != "remote uploads" || bad["wp-content/plugins/akismet/class.akismet.php"] != "plugin_changed" || bad["wp-includes/evil.php"] != "core_extra" || bad["wp-login.php"] != "core_changed" {
				t.Errorf("suspicious: %v", bad)
			}
			f.e.judge()
			levels := map[string]int{}
			var list warn.Page
			f.a.must("GET", fmt.Sprintf("/warnings?host=%d", id), nil, &list, 200)
			for _, w := range list.Warnings {
				levels[w.Rule] = w.Level
			}
			if levels["wordpress"] != 3 || levels["wordpress_files"] != 2 || levels["certificate"] != 1 {
				t.Errorf("warnings: %v", levels)
			}
		})
	}
}
