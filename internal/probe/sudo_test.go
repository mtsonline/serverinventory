package probe

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestSudoRules(t *testing.T) {
	for _, x := range []struct {
		c    Command
		want string
	}{
		{Command{Run: "id"}, ""},
		{Command{Root: true, Run: "docker ps -a"}, "/usr/bin/docker ps -a; /bin/docker ps -a"},
		{Command{Root: true, Run: `lsof -iTCP -sTCP:LISTEN a=b,c\d`}, `/usr/bin/lsof -iTCP -sTCP\:LISTEN a\=b\,c\\d; /bin/lsof -iTCP -sTCP\:LISTEN a\=b\,c\\d`},
		{Command{Root: true, Each: "docker", Single: true, Run: "docker cp -L {each}:/etc/os-release -"},
			`/usr/bin/docker ^cp -L [0-9a-f]{64}:/etc/os-release -$; /bin/docker ^cp -L [0-9a-f]{64}:/etc/os-release -$`},
		{Command{Root: true, Each: "x", Single: true, Run: "cat {each}/a.b"}, `/usr/bin/cat ^/[A-Za-z0-9._/@+-]+/a\.b$; /bin/cat ^/[A-Za-z0-9._/@+-]+/a\.b$`},
		{Command{Root: true, Each: "x", Run: `grep "a (b|c),#" {each}/x -s`}, `/usr/bin/grep ^a \(b\|c\)\,\#( /[A-Za-z0-9._/@+-]+/x)+ -s$; /bin/grep ^a \(b\|c\)\,\#( /[A-Za-z0-9._/@+-]+/x)+ -s$`},
		{Command{Root: true, Each: "x", Single: true, Run: "cat {each}/x | grep -o '^a|b'"}, `/usr/bin/cat ^/[A-Za-z0-9._/@+-]+/x$; /bin/cat ^/[A-Za-z0-9._/@+-]+/x$`},
	} {
		if got := strings.Join(sudoRules(x.c), "; "); got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", x.c.Run, got, x.want)
		}
	}
}

// rootWords is the part of a command that sudo starts: what filters the answer does not need it.
func rootWords(line string) []string {
	words := shellWords(line)
	if i := slices.Index(words, "|"); i > 0 {
		return words[:i]
	}
	return words
}

// TestRealSudo asks a real sudo whether the rules allow every command of the
// modules and nothing near it. SI_REAL_SUDO is a user without other rights.
// Where sudo-rs is there as well (Ubuntu since 25.10), it must understand the
// rules without values; it knows no regular expressions.
func TestRealSudo(t *testing.T) {
	user := os.Getenv("SI_REAL_SUDO")
	if user == "" {
		t.Skip("needs root, sudo from version 1.9.10 and a user in SI_REAL_SUDO")
	}
	rules, simple, commands := []string{}, []string{}, []Command{}
	for _, m := range modules {
		for _, c := range m.Commands {
			if c.Root {
				rules, commands = append(rules, sudoRules(c)...), append(commands, c)
				if c.Each == "" {
					simple = append(simple, sudoRules(c)...)
				}
			}
		}
	}
	const file = "/etc/sudoers.d/serverinventory-test"
	t.Cleanup(func() { _ = os.Remove(file) })
	use := func(check string, rules []string) {
		if err := os.WriteFile(file, []byte(user+" ALL=(root) NOPASSWD: \\\n  "+strings.Join(rules, ", \\\n  ")+"\n"), 0o440); err != nil { // #nosec G306 -- as sudo wants it
			t.Fatal(err)
		}
		if out, err := exec.CommandContext(t.Context(), check, "-cf", file).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", check, err, out)
		}
	}
	program := "sudo"
	allowed := func(args []string) bool {
		return exec.CommandContext(t.Context(), program, append([]string{"-n", "-l", "-U", user, "--"}, args...)...).Run() == nil // #nosec G204 -- commands of the manifests
	}
	if _, err := exec.LookPath("sudo-rs"); err == nil {
		program = "sudo-rs"
		use("visudo-rs", simple)
		for _, c := range commands {
			args := rootWords(c.Run)
			if _, err := exec.LookPath(args[0]); err != nil || c.Each != "" {
				continue
			}
			if !allowed(args) || allowed(append(slices.Clone(args), "--more")) {
				t.Errorf("sudo-rs: %s", c.Run)
			}
		}
		t.Log("sudo-rs understands the rules without values")
		program = "sudo.ws"
		use("visudo.ws", rules)
	} else {
		use("visudo", rules)
	}
	for _, c := range commands {
		if _, err := exec.LookPath(rootWords(c.Run)[0]); err != nil {
			t.Logf("not on this machine: %s", c.Run)
			continue
		}
		values := []string{"/srv/www/a-b_c.example.com", "/etc/x@1+2"}
		if strings.HasPrefix(c.Run, "docker") || strings.HasPrefix(c.Run, "podman") {
			values = []string{strings.Repeat("0f", 32), strings.Repeat("a1", 32)}
		}
		if c.Single {
			values = values[:1]
		}
		if strings.Contains(c.Run, "{name}") { // a place with backups
			for _, l := range []backupLook{{Backup{c.Each, values[0], "", 26, 1}, false}, {Backup{c.Each, values[0], "db-*.sql.gz", 9000, 1_000_000}, true}, {Backup{c.Each, values[0], "x@y+z", 1, 1}, c.Each == "files"}} {
				o, err := Find("backup_files").orderBackup(c, l)
				if err != nil || !allowed(rootWords(o.cmd.Run)) {
					t.Errorf("not allowed: %v, %s", err, o.cmd.Run)
				}
			}
			for _, bad := range []string{"-delete", "-name x -delete", "-name 'a b'", "-exec id ;", "-name -delete -delete"} {
				if allowed(rootWords(strings.NewReplacer("{each}", values[0], "{name}", bad, "{newer} ", "", "{bytes}", "1").Replace(c.Run))) {
					t.Errorf("allowed with %s: %s", bad, c.Run)
				}
			}
			c.Run = strings.NewReplacer("{name} ", "", "{newer} ", "", "{bytes}", "5").Replace(c.Run)
		}
		args := rootWords(fill(c.Run, values))
		if strings.Contains(c.Run, "{skip}") { // a watched folder, with and without exclusions
			for _, x := range [][]string{nil, {"/cache"}, {"*.log", "/a/*/b", "x@y"}} {
				o, err := Find("files").orderFolder(c, Watch{Path: values[0], Excludes: x})
				if args = rootWords(o.cmd.Run); err != nil || !allowed(args) {
					t.Errorf("not allowed with %v: %v, %s", x, err, o.cmd.Run)
				}
			}
			for _, bad := range []string{"-delete", "-path /x -exec sh {} +", "-name x -o", "-path /x -prune -o -exec id ;", "-name 'a b' -prune -o"} {
				if allowed(rootWords(strings.NewReplacer("{each}", values[0], "{skip}", bad).Replace(c.Run))) {
					t.Errorf("allowed with %s: %s", bad, c.Run)
				}
			}
			c.Run = strings.Replace(c.Run, "{skip} ", "", 1)
		}
		if !allowed(args) {
			t.Errorf("not allowed: %s", c.Run)
		}
		if allowed(append(slices.Clone(args), "--more")) {
			t.Errorf("allowed with something more: %s", c.Run)
		}
		if c.Each == "" {
			continue
		}
		for _, bad := range []string{"-x", "web", "/a b", "/a,b", ""} {
			if allowed(rootWords(strings.ReplaceAll(c.Run, "{each}", `"`+bad+`"`))) {
				t.Errorf("allowed with %q: %s", bad, c.Run)
			}
		}
	}
	for _, line := range []string{"docker cp -L " + strings.Repeat("0f", 32) + ":/etc/shadow -", "docker cp -L " + strings.Repeat("0f", 32) + ":/var/lib/dpkg/statusxd -", "docker run alpine", "docker exec " + strings.Repeat("0f", 32) + " sh", "cat /etc/shadow", "podman rm " + strings.Repeat("0f", 32)} {
		if allowed(strings.Fields(line)) {
			t.Errorf("allowed: %s", line)
		}
	}
}
