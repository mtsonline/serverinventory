package probe

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// realFiles runs the commands of the manifest on this machine, with its own
// folders in the place of those under /etc and /var/log.
type realFiles struct {
	t     *testing.T
	root  string
	moved map[string]string
	ran   []string
}

func (r *realFiles) Run(ctx context.Context, o Order) (Answer, error) {
	c := o.Command()
	if c.Root {
		return Answer{Reason: "needs_root"}, nil
	}
	r.ran = append(r.ran, c.ID)
	line := c.Run
	for from, to := range r.moved {
		line = strings.ReplaceAll(line, from, to)
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", line) // #nosec G204 -- commands of the manifest
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	_ = cmd.Run()
	text := out.String()
	for from, to := range r.moved {
		text = strings.ReplaceAll(text, to, from)
	}
	return Judge(c, text, errs.String(), cmd.ProcessState.ExitCode()), nil
}

func sorted(s string) string {
	l := strings.Split(s, "\n")
	slices.Sort(l)
	return strings.Join(l, "\n")
}

func write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestSuspects lets the real commands look at a WordPress somebody has broken into.
func TestSuspects(t *testing.T) {
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("no sha256sum")
	}
	base := t.TempDir()
	dir, logs := filepath.Join(base, "shop"), filepath.Join(base, "log")
	put := func(name, text string) { t.Helper(); write(t, filepath.Join(dir, name), text) }
	const version = "<?php\n$wp_version = '6.8.1';\n"
	core := map[string]string{"wp-includes/version.php": version, "wp-includes/a.php": "<?php eval(base64_decode('b2s='));", "index.php": "<?php // index"}
	for name, text := range core {
		put(name, text)
	}
	plugin := map[string]string{"akismet.php": "<?php\n/*\nPlugin Name: Akismet\nVersion: 5.4\n*/", "a.php": "<?php eval ( gzinflate( 'x' ));", "b.php": "<?php b();", "readme.txt": "old"}
	for name, text := range plugin {
		put("wp-content/plugins/akismet/"+name, text)
	}
	put("wp-content/plugins/akismet/readme.txt", "new")
	put("wp-content/plugins/own/own.php", "<?php\n/* Plugin Name: Own\nVersion: 1.0\n*/ isset($_GET['a']) && $x = $_POST['b'];")
	put("wp-content/uploads/2026/12/index.php", "<?php\n// Silence is golden.\n")
	put("wp-content/uploads/2026/12/photo.jpg", "x")
	put("wp-content/uploads/.htaccess", "<FilesMatch x>\nAddHandler application/x-httpd-php .jpg\n</FilesMatch>\n")
	put(".htaccess", "AddHandler application/x-httpd-php83 .php\n") // a web host does this
	sums := func(files map[string]string) PluginFiles {
		out := PluginFiles{}
		for name, text := range files {
			write(t, filepath.Join(base, "one"), text)
			b, err := exec.CommandContext(t.Context(), "sha256sum", filepath.Join(base, "one")).Output()
			if err != nil {
				t.Fatal(err)
			}
			out[name] = []string{strings.Repeat("0", 64), string(b[:64])}
		}
		return out
	}
	official, md5s := sums(plugin), map[string]string{}
	for name, text := range core {
		write(t, filepath.Join(base, "one"), text)
		b, err := exec.CommandContext(t.Context(), "md5sum", filepath.Join(base, "one")).Output()
		if err != nil {
			t.Fatal(err)
		}
		md5s[name] = string(b[:32])
	}
	r := &realFiles{t: t, moved: map[string]string{"/srv/shop": dir, "/var/log/nginx": logs, "/etc/nginx": filepath.Join(base, "etc")}}
	sites := []Row{{"kind": "wordpress", "directory": "/srv/shop", "name": "shop.example.com", "aliases": "www.shop.example.com"}, {"kind": "php", "directory": "/srv/other", "name": "other.example.com"}}
	now := time.Now()
	m := Find("wordpress")
	look := func() (Values, map[string]string) {
		t.Helper()
		r.ran = nil
		answers, env, err := m.ask(t.Context(), r, func() time.Time { return now }, Env{Found: map[string]Values{"web": {"sites": sites}}, Sums: func(string, string) map[string]string { return md5s },
			Plugins: func(list []Plugin) map[Plugin]PluginFiles {
				if len(list) != 2 {
					t.Errorf("asked for %v", list)
				}
				return map[Plugin]PluginFiles{{"akismet", "5.4"}: official, {"own", "1.0"}: nil}
			}})
		if err != nil {
			t.Fatal(err)
		}
		v := m.check(m.parse(worked(answers), env))
		return v, m.unread(v, answers)
	}

	v, unread := look()
	expect(t, "clean", lines(v["suspects"], "file", "reasons"), "wp-content/uploads/.htaccess handler")
	expect(t, "scans", lines(v["scans"], "directory", "whole"), "/srv/shop yes")
	expect(t, "not compared", lines(v["open"], "part"), "plugins/own")
	expect(t, "plugins", lines(v["extensions"], "slug", "files"), "akismet ok\nown unknown")
	if len(unread) != 0 {
		t.Errorf("unread: %v", unread)
	}
	if err := os.Remove(filepath.Join(dir, "wp-content/uploads/.htaccess")); err != nil {
		t.Fatal(err)
	}
	v, _ = look()
	if len(v["suspects"].([]Row)) != 0 || slices.Contains(r.ran, "requests") || slices.Contains(r.ran, "logins") {
		t.Fatalf("logs are read without a reason: %v %v", v["suspects"], r.ran)
	}

	// somebody breaks in
	put("wp-content/uploads/2026/12/x.php", "<?php @eval($_POST['c']);")
	put("wp-content/uploads/2026/12/plain.php", "<?php phpinfo();")
	put("wp-content/plugins/akismet/b.php", "<?php b(); $_REQUEST['f']($_REQUEST['p']);")
	put("wp-content/plugins/akismet/new.php", "<?php")
	put("wp-content/themes/twenty/footer.php", "<?php\nfooter();\n@include \"\\x2fsrv/fav.ico\";\n`$_GET[1]`;")
	put("wp-includes/evil.php", "<?php eval(str_rot13('x'));")
	put("wp-content/languages/de.mo", "x")
	stamp := func(d time.Duration) string { return now.Add(d).UTC().Format("02/Jan/2006:15:04:05 -0700") }
	write(t, filepath.Join(logs, "shop.example.com.access.log"), strings.Join([]string{
		`198.51.100.7 - - [` + stamp(-2*time.Minute) + `] "POST /wp-admin/admin-ajax.php?token=geheim HTTP/2.0" 200 5 "-" "curl"`,
		`198.51.100.7 - - [` + stamp(-time.Minute) + `] "POST /wp-admin/admin-ajax.php HTTP/2.0" 200 5 "-" "curl"`,
		`198.51.100.8 - - [` + stamp(-2*time.Hour) + `] "POST /wp-login.php HTTP/2.0" 200 5 "-" "Firefox"`,
		`198.51.100.9 - - [` + stamp(-time.Minute) + `] "GET /wp-login.php HTTP/2.0" 200 5 "-" "Firefox"`,
		`2001:db8::7 - bob [` + stamp(3*time.Minute) + `] "GET /wp-content/uploads/2026/12/x.php?c=1 HTTP/2.0" 200 5 "-" "curl"`,
		`evil"POST / - - [` + stamp(0) + `] "POST /x HTTP/2.0" 200`, ""}, "\n"))
	write(t, filepath.Join(logs, "other.example.com-access.log"), `198.51.100.99 - - [`+stamp(-time.Minute)+`] "POST /private HTTP/2.0" 200 5`+"\n")
	now = time.Now().Add(time.Second)
	v, unread = look()
	expect(t, "suspects", sorted(lines(v["suspects"], "file", "reasons")), strings.Join([]string{"wp-content/plugins/akismet/b.php remote plugin_changed", "wp-content/plugins/akismet/new.php plugin_extra",
		"wp-content/themes/twenty/footer.php include remote", "wp-content/uploads/2026/12/plain.php uploads", "wp-content/uploads/2026/12/x.php remote uploads", "wp-includes/evil.php hidden core_extra"}, "\n"))
	expect(t, "plugins", lines(v["extensions"], "slug", "files"), "akismet changed\nown unknown")
	if len(unread) != 0 {
		t.Errorf("unread: %v", unread)
	}
	for _, s := range v["suspects"].([]Row) {
		if sum, _ := s["sum"].(string); len(sum) != 64 || s["placed"] == nil || s["written"] == nil || s["near"].(int64) < 6 {
			t.Errorf("not all is known: %v", s)
		}
	}
	x := slices.DeleteFunc(slices.Clone(v["traces"].([]Row)), func(r Row) bool { return r["file"] != "wp-content/uploads/2026/12/x.php" })
	expect(t, "traces", lines(x, "kind", "count", "address", "what"), "call 1 2001:db8::7 GET /wp-content/uploads/2026/12/x.php\nrequest 2 198.51.100.7 POST /wp-admin/admin-ajax.php")
	for _, r := range v["traces"].([]Row) {
		if r["address"] == "198.51.100.99" || r["address"] == "198.51.100.8" || strings.Contains(r["what"].(string), "geheim") {
			t.Errorf("a trace that is none, or a secret: %v", r)
		}
	}
	found := false
	for _, r := range v["near"].([]Row) {
		found = found || r["file"] == "wp-includes/evil.php" && r["name"] == "wp-content/languages/de.mo"
	}
	if !found {
		t.Error("what was changed at the same time is missing")
	}
	for _, f := range m.Fields {
		if slices.Contains([]string{"traces", "near", "suspects", "scans", "open"}, f.ID) && !f.Quiet {
			t.Errorf("%s would stay in the history for ever", f.ID)
		}
	}
}

func TestPluginChecksums(t *testing.T) {
	sum := func(s string) string { return strings.Repeat(s, 64) }
	env := Env{Found: map[string]Values{"web": {"sites": []Row{{"kind": "wordpress", "directory": "/w"}}}}, Plugins: func([]Plugin) map[Plugin]PluginFiles {
		return map[Plugin]PluginFiles{{"p", "1.0"}: {"p.php": {sum("a")}, "b.php": {sum("b")}, "c.php": {sum("c")}, "d.php": {sum("d")}, "e.php": {sum("e")}, "f.php": {sum("f")}}}
	}}
	out := map[string]string{"extensions": mark + "/w\n/w/wp-content/plugins/p/p.php: * Plugin Name: P\n/w/wp-content/plugins/p/p.php: * Version: 1.0\n"}
	line := func(name, s string) string { return sum(s) + "  /w/wp-content/plugins/p/" + name + "\n" }
	all := line("p.php", "a") + line("b.php", "b") + line("c.php", "c") + line("d.php", "d") + line("e.php", "e") + line("f.php", "f")
	for name, x := range map[string]struct {
		text     string
		complete bool
		want     string
	}{
		"as published":     {all, true, "complete|plugin ok p"},
		"broken off":       {all, false, "plugin unknown p"},
		"one is missing":   {strings.TrimSuffix(all, line("f.php", "f")), true, "complete|plugin missing p"},
		"one is changed":   {strings.Replace(all, sum("b"), sum("0"), 1), true, "complete|plugin changed p|changed " + sum("0") + " p/b.php"},
		"changed, partly":  {line("b.php", "0"), false, "plugin changed p|changed " + sum("0") + " p/b.php"},
		"one more":         {all + line("x/y.php", "1") + line("cache/z.txt", "1"), true, "complete|plugin changed p|extra " + sum("1") + " p/x/y.php"},
		"another edition":  {line("p.php", "0") + line("b.php", "0") + line("c.php", "0") + line("d.php", "0") + line("e.php", "0") + line("f.php", "f"), true, "complete|plugin other p"},
		"nothing was read": {"", true, "complete"},
	} {
		if got := strings.ReplaceAll(strings.TrimSpace(comparePlugins(out, env, "/w", x.text, x.complete)), "\n", "|"); got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, x.want)
		}
	}
	env.Plugins = func([]Plugin) map[Plugin]PluginFiles { return nil }
	if out["plugins"] = mark + "/w\n" + comparePlugins(out, env, "/w", all, true); !strings.Contains(out["plugins"], "plugin waiting p") || strings.Contains(digestPatterns(out, env, "/w", "/w/wp-content/plugins/p/b.php:1:eval(gzinflate(\n", true), "hidden") {
		t.Error("something is said about files whose checksums are still to come")
	}
	out["patterns"] = mark + "/w\ncomplete\n"
	v := Values{}
	parseTraces(v, out, env)
	expect(t, "scans", lines(v["scans"], "whole"), "no")
	expect(t, "not compared", lines(v["open"], "part"), "core\nplugins/p")
	for p, want := range map[Plugin]bool{{"akismet", "5.4"}: true, {"a", "1.0-beta+2"}: true, {"../x", "1"}: false, {"a", "1/2"}: false, {"a", ""}: false, {"a", "1..2"}: false, {"A", "1"}: false, {"a", "?x"}: false} {
		if p.Released() != want {
			t.Errorf("%v", p)
		}
	}
}

func TestLogins(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	env := Env{Now: now, Found: map[string]Values{"web": {"sites": []Row{{"kind": "wordpress", "directory": "/w"}}}}}
	out := map[string]string{"uploads": mark + "/w\n" + strings.Repeat("a", 64) + " wp-content/uploads/x.php\n", "suspect_times": "1700000000 1799999000 7 www /w/wp-content/uploads/x.php\n"}
	digested := func(d func(map[string]string, Env, string, string, bool) string, text string) string {
		return strings.TrimSpace(d(out, env, "log", text, true))
	}
	const file = "/w/wp-content/uploads/x.php"
	expect(t, "logins", digested(digestLogins, "1799998000.123456 web sshd-session[77]: Accepted publickey for deploy from 192.0.2.7 port 50022 ssh2: ED25519 SHA256:x\n"+
		"1799990000.1 web sshd[7]: Accepted password for root from 192.0.2.8 port 1 ssh2\n1799998500.1 web other[7]: Accepted password for x from 192.0.2.9 port 1 ssh2\n"+
		"1799999001.1 web sshd[7]: Accepted password for late from 192.0.2.8 port 1 ssh2\n"), file+"\tlogin\t1799998000\t1799998000\t1\t192.0.2.7\tdeploy (publickey)")
	placed := now.Add(-1000 * time.Second)
	local := func(d time.Duration) string { return placed.UTC().Add(d).Format("Mon Jan _2 15:04:05 2006") }
	expect(t, "transfers", digested(digestTransfers, local(time.Hour-2*time.Second)+" 1 192.0.2.5 99 /wp-content/uploads/x.php b _ i r ftpuser ftp 0 * c\n"+
		local(time.Hour+7*time.Minute)+" 1 192.0.2.6 99 /wp-content/uploads/x.php b _ i r other ftp 0 * c\n"+local(0)+" 1 192.0.2.7 99 /else.php b _ i r other ftp 0 * c\n"),
		file+"\ttransfer\t1799998998\t1799998998\t1\t192.0.2.5\tftpuser")
}
