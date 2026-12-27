package server_test

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/connect"
)

// TestRealServers checks the collector against real OpenSSH servers in
// Docker, started by tests/ssh/run.sh: what it reads must be what the server
// itself says, with every kind of rights.
func TestRealServers(t *testing.T) {
	names := strings.Fields(os.Getenv("SI_REAL_SSH"))
	if len(names) == 0 {
		t.Skip("needs the servers of tests/ssh/run.sh")
	}
	f := newField(t)
	f.real = true
	f.start()
	accounts := []struct {
		name string
		root bool
		more map[string]any
	}{
		{"plain", false, map[string]any{"username": "plain", "privilege": "none"}},
		{"password", false, map[string]any{"username": "plain", "privilege": "none", "kind": "password", "password": "plain-pw"}},
		{"sudo", true, map[string]any{"username": "sudoer", "privilege": "sudo"}},
		{"sudo with password", true, map[string]any{"username": "sudopw", "privilege": "sudo_password", "sudo_password": "sudo-pw"}},
		{"root", true, map[string]any{"username": "root", "privilege": "root"}},
	}
	creds := []connect.Credential{}
	for _, a := range accounts {
		creds = append(creds, f.credential(a.name, a.more["username"].(string), a.more["privilege"].(string), a.more))
	}
	refused := f.credential("sudo without the right", "plain", "sudo", nil)
	f.everywhere(creds[0].ID)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			says := func(line string) string {
				out, _ := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", line).Output() // #nosec G204 -- lines of this test
				return strings.TrimSpace(string(out))
			}
			ip, err := exec.CommandContext(t.Context(), "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name).Output() // #nosec G204 -- names of run.sh
			if err != nil {
				t.Fatal(err)
			}
			address := strings.TrimSpace(string(ip))
			for _, c := range append(slices.Clone(creds), refused) { // the line for authorized_keys as the app shows it
				if c.Kind == "key" {
					says("cd ~" + c.Username + " && mkdir -p .ssh && echo 'restrict " + c.PublicKey + "' >> .ssh/authorized_keys && chown -R " + c.Username + " .ssh && chmod 700 .ssh && chmod 600 .ssh/authorized_keys")
				}
			}
			id := f.a.add("/hosts", host(name, address))
			f.state(id, "key_new")
			f.trust(id)
			serial := says("cat /sys/class/dmi/id/product_serial")
			check := func(what string, cred int64, root bool, reason string) {
				t.Helper()
				f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"credentials": []int64{cred}}, nil, 200)
				f.check(id)
				s := f.settled(id)
				if s.State != "ok" && s.State != "partial" {
					t.Fatalf("%s: %s %s", what, s.State, s.Detail)
				}
				d, unread := data(t, s), s.Results[0].Unread
				t.Logf("%s: %s, not readable: %v", what, s.State, unread)
				for field, want := range map[string]string{
					"os_name": says(". /etc/os-release; echo $PRETTY_NAME"), "os_id": says(". /etc/os-release; echo $ID"),
					"kernel": says("uname -s") + " " + says("uname -r"), "architecture": says("uname -m"), "hostname": says("uname -n"),
				} {
					if got := fmt.Sprint(d[field]); got != want {
						t.Errorf("%s: %s is %q, the server says %q", what, field, got, want)
					}
				}
				if want := says("grep -c ^processor /proc/cpuinfo"); fmt.Sprintf("%.0f", d["cpu_count"]) != want {
					t.Errorf("%s: %v processors, the server says %s", what, d["cpu_count"], want)
				}
				for _, field := range []string{"memory", "boot_time", "clock_offset"} {
					if d[field] == nil {
						t.Errorf("%s: %s is missing", what, field)
					}
				}
				if a := fmt.Sprint(d["addresses"]); !strings.Contains(a, address+"/") {
					t.Errorf("%s: addresses %s without %s", what, a, address)
				}
				if a := fmt.Sprint(d["filesystems"]); !strings.Contains(a, "mount:/ ") {
					t.Errorf("%s: file systems without /: %s", what, a)
				}
				switch {
				case !root && unread["serial"] != reason:
					t.Errorf("%s: serial number: %q, want %q", what, unread["serial"], reason)
				case root && unread["serial"] != "", root && serial != "" && d["serial"] != serial:
					t.Errorf("%s: serial number %v (%s), the server says %q", what, d["serial"], unread["serial"], serial)
				}
				for field, why := range unread {
					if field != "serial" {
						t.Errorf("%s: %s cannot be read: %s", what, field, why)
					}
				}
			}
			for i, a := range accounts {
				check(a.name, creds[i].ID, a.root, "needs_root")
			}
			check("sudo without the right", refused.ID, false, "denied")
		})
	}
}
