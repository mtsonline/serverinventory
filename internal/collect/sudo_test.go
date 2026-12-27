package collect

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
		{Command{Root: true, Each: "docker", Single: true, Run: "docker cp -L {each}:/etc/os-release -"},
			`/usr/bin/docker ^cp -L [0-9a-f]{64}:/etc/os-release -$; /bin/docker ^cp -L [0-9a-f]{64}:/etc/os-release -$`},
		{Command{Root: true, Each: "x", Single: true, Run: "cat {each}/a.b"}, `/usr/bin/cat ^/[A-Za-z0-9._/@+-]+/a\.b$; /bin/cat ^/[A-Za-z0-9._/@+-]+/a\.b$`},
		{Command{Root: true, Each: "x", Run: `grep "a (b|c),#" {each}/x -s`}, `/usr/bin/grep ^a \(b\|c\)\,\#( /[A-Za-z0-9._/@+-]+/x)+ -s$; /bin/grep ^a \(b\|c\)\,\#( /[A-Za-z0-9._/@+-]+/x)+ -s$`},
	} {
		if got := strings.Join(sudoRules(x.c), "; "); got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", x.c.Run, got, x.want)
		}
	}
}

// TestRealSudo asks a real sudo whether the rules allow every command of the
// modules and nothing near it. SI_REAL_SUDO is a user without other rights.
func TestRealSudo(t *testing.T) {
	user := os.Getenv("SI_REAL_SUDO")
	if user == "" {
		t.Skip("needs root, sudo from version 1.9.10 and a user in SI_REAL_SUDO")
	}
	rules, commands := []string{}, []Command{}
	for _, m := range modules {
		for _, c := range m.Commands {
			if c.Root {
				rules, commands = append(rules, sudoRules(c)...), append(commands, c)
			}
		}
	}
	const file = "/etc/sudoers.d/serverinventory-test"
	if err := os.WriteFile(file, []byte(user+" ALL=(root) NOPASSWD: \\\n  "+strings.Join(rules, ", \\\n  ")+"\n"), 0o440); err != nil { // #nosec G306 -- as sudo wants it
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(file) })
	if out, err := exec.CommandContext(t.Context(), "visudo", "-cf", file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	allowed := func(args []string) bool {
		return exec.CommandContext(t.Context(), "sudo", append([]string{"-n", "-l", "-U", user, "--"}, args...)...).Run() == nil // #nosec G204 -- commands of the manifests
	}
	for _, c := range commands {
		if _, err := exec.LookPath(shellWords(c.Run)[0]); err != nil {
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
		args := shellWords(fill(c.Run, values))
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
			if allowed(shellWords(strings.ReplaceAll(c.Run, "{each}", `"`+bad+`"`))) {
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
