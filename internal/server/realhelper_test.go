package server_test

import (
	"encoding/pem"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/remote"
	"github.com/mtsonline/serverinventory/internal/server"
)

// overTLS serves the app once more with TLS, at an address the containers reach.
func (f *field) overTLS() (address, ca string) {
	t := f.e.t
	t.Helper()
	srv := httptest.NewUnstartedServer(f.e.srv.Config.Handler)
	l, err := net.Listen("tcp", "0.0.0.0:0") // #nosec G102 -- only while the test runs
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.StartTLS()
	t.Cleanup(srv.CloseClientConnections) // before Close, which would wait for them
	_, port, _ := net.SplitHostPort(l.Addr().String())
	ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	return "https://example.com:" + port, ca
}

func inside(t *testing.T, name, script string) (string, error) {
	b, err := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", script).CombinedOutput() // #nosec G204 -- a test
	return strings.TrimSpace(string(b)), err
}

func bring(t *testing.T, name, file, to string) {
	t.Helper()
	if out, err := exec.CommandContext(t.Context(), "docker", "cp", file, name+":"+to).CombinedOutput(); err != nil { // #nosec G204 -- a test
		t.Fatalf("%v: %s", err, out)
	}
}

// sudoRules puts the rules on the server that the app shows for its modules.
func (f *field) sudoRules(t *testing.T, name, account string) {
	t.Helper()
	var mods []struct {
		Commands []struct {
			Root bool
			Sudo []string
		}
	}
	f.a.must("PUT", "/backups/settings", map[string]any{"on": true}, nil, 200) // their commands, too
	f.a.must("GET", "/modules", nil, &mods, 200)
	lines := []string{"Defaults:" + account + ` secure_path="/usr/sbin:/usr/bin:/sbin:/bin"`}
	for _, m := range mods {
		for _, c := range m.Commands {
			if len(c.Sudo) > 0 {
				lines = append(lines, account+" ALL=(root) NOPASSWD: "+strings.Join(c.Sudo, ", "))
			}
		}
	}
	file := filepath.Join(t.TempDir(), "rules")
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	bring(t, name, file, "/etc/sudoers.d/app")
	if out, err := inside(t, name, "chown root:root /etc/sudoers.d/app && chmod 440 /etc/sudoers.d/app && visudo -cf /etc/sudoers.d/app"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// TestRealHelper sets the helper up on real systems in Docker, started by
// tests/helper/run.sh, in the way the app describes it: download, setup with
// a code, service. No port is open there.
func TestRealHelper(t *testing.T) {
	names := strings.Fields(os.Getenv("SI_REAL_HELPER"))
	if len(names) == 0 {
		t.Skip("needs the systems of tests/helper/run.sh")
	}
	f := newField(t)
	patience = 2 * time.Minute
	t.Cleanup(func() { patience = 15 * time.Second }) // after the parallel ones, too
	address, ca := f.overTLS()
	f.start()
	var programs []server.Program
	f.a.must("GET", "/helper-programs", nil, &programs, 200)
	if len(programs) != 1 || programs[0].Arch != runtime.GOARCH {
		t.Fatalf("programs: %+v", programs)
	}

	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			at := func(script string) (string, error) { return inside(t, name, script) }
			must := func(script string) string {
				t.Helper()
				out, err := at(script)
				if err != nil {
					log, _ := at("journalctl -n 30 --no-pager 2>/dev/null; tail -n 20 /var/log/serverinventory-helper.log 2>/dev/null")
					t.Fatalf("%s: %v: %s\n%s", script, err, out, log)
				}
				return out
			}
			wait := func(script, want string) {
				t.Helper()
				out := ""
				for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
					if out, _ = at(script); strings.Contains(out, want) {
						return
					}
					if strings.Contains(out, "is not running") {
						break
					}
				}
				t.Fatalf("%s: %q, want %q", script, out, want)
			}
			wait("if [ -d /run/systemd/system ]; then timeout 60 systemctl is-system-running --wait; echo up; else rc-status -r; fi; echo", map[bool]string{true: "default", false: "up"}[strings.Contains(name, "alpine")])
			// curl is not everywhere, so the program comes from here; the way the app shows is part of the browser test
			bring(t, name, ca, "/root/ca.pem")
			bring(t, name, filepath.Join(os.Getenv("SI_HELPER_DIR"), programs[0].Name), "/root/helper")
			id := f.a.add("/hosts", host(name, fmt.Sprintf("10.9.9.%d", i+1)))
			path := fmt.Sprintf("/hosts/%d", id)
			setup := func(options string) {
				t.Helper()
				must(fmt.Sprintf("echo %s | /root/helper setup --server %s --ca /root/ca.pem %s", f.code(map[string]any{"host_id": id}), address, options))
			}
			if out, err := at("echo sic_wrong | /root/helper setup --server " + address + " --ca /root/ca.pem"); err == nil || !strings.Contains(out, "err.helper_code_used") {
				t.Fatalf("wrong code: %s", out)
			}
			if out, err := at("echo x | /root/helper setup --server http://example.com"); err == nil || !strings.Contains(out, "https") {
				t.Fatalf("without encryption: %s", out)
			}
			setup("")
			s := f.state(id, "ok")
			system := data(t, s)
			if want := must("cat /etc/hostname"); system["hostname"] != want || system["os_name"] != must(". /etc/os-release; echo $PRETTY_NAME") {
				t.Errorf("system: %v", system)
			}
			for _, r := range s.Results {
				if len(r.Unread) > 2 { // "{}"
					t.Errorf("%s not readable: %s", r.Module, r.Unread)
				}
			}
			if out := must("stat -c %a:%U /var/lib/serverinventory-helper /var/lib/serverinventory-helper/state.json"); out != "700:root\n600:root" {
				t.Errorf("rights: %s", out)
			}
			if out := must("ss -Hltn"); out != "" && !strings.Contains(out, "127.0.0") {
				t.Errorf("open ports: %s", out)
			}
			if _, err := at("echo x | /root/helper setup --server " + address); err == nil {
				t.Error("set up over an older setup without --replace")
			}

			// a new version, and a start of the service of its own
			before := f.e.count(`SELECT count(*) FROM helpers WHERE host_id=$1`, id)
			must("/root/helper update")
			f.check(id)
			f.state(id, "ok")
			if before != 1 || f.e.count(`SELECT count(*) FROM helpers WHERE host_id=$1`, id) != 1 {
				t.Error("the update made a second helper")
			}

			// blocked: the token is worth nothing any more
			var of struct{ Helper *remote.Helper }
			f.a.must("GET", path+"/helper", nil, &of, 200)
			f.a.must("DELETE", fmt.Sprintf("/helpers/%d", of.Helper.ID), nil, nil, 200)
			wait("journalctl -u serverinventory-helper --no-pager 2>/dev/null; cat /var/log/serverinventory-helper.log 2>/dev/null", "does not know this helper")

			// as an account without rights: what it may not read is said, nothing is guessed
			setup("--replace --user monitor")
			f.state(id, "ok")
			if out := must("stat -c %U /var/lib/serverinventory-helper/state.json"); out != "monitor" {
				t.Errorf("owner: %s", out)
			}
			_, unread := result(t, f.a.status(id), "services")
			if len(unread) == 0 {
				t.Error("an account without rights reads who listens")
			}
			must("echo 'monitor ALL=(root) NOPASSWD: ALL' > /etc/sudoers.d/monitor && chmod 440 /etc/sudoers.d/monitor")
			setup("--replace --user monitor --sudo")
			f.e.wait("reading with sudo", func() bool {
				_, unread = result(t, f.a.status(id), "services")
				return len(unread) == 0
			})
			f.state(id, "ok")

			must("/root/helper remove")
			if out := must("ls -d /var/lib/serverinventory-helper /usr/local/sbin/serverinventory-helper /etc/systemd/system/serverinventory-helper.service /etc/init.d/serverinventory-helper 2>/dev/null || true"); out != "" {
				t.Errorf("left: %s", out)
			}
			if f.e.count(`SELECT count(*) FROM helpers WHERE host_id=$1`, id) != 0 {
				t.Error("the server was not told")
			}
			t.Logf("%s: %v", name, system["os_name"])
		})
	}
}

// TestRealOutpostNetwork: the outpost of tests/helper/outpost.sh reaches a
// server in a network that has no way in or out, this machine included.
func TestRealOutpostNetwork(t *testing.T) {
	if os.Getenv("SI_REAL_OUTPOST") == "" {
		t.Skip("needs the network of tests/helper/outpost.sh")
	}
	f := newField(t)
	f.real = true
	patience = 2 * time.Minute
	t.Cleanup(func() { patience = 15 * time.Second })
	address, ca := f.overTLS()
	f.start()
	must := func(name, script string) string {
		t.Helper()
		out, err := inside(t, name, script)
		if err != nil {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
		return out
	}
	cred := f.credential("sudo", "sudoer", "sudo", nil)
	must("si-outpost-inside", "cd ~sudoer && mkdir -p .ssh && echo 'restrict "+cred.PublicKey+"' >> .ssh/authorized_keys && chown -R sudoer .ssh && chmod 700 .ssh && chmod 600 .ssh/authorized_keys")
	f.sudoRules(t, "si-outpost-inside", "sudoer")
	f.everywhere(cred.ID)
	const inner = "10.213.0.10"
	if c, err := net.DialTimeout("tcp", inner+":22", 3*time.Second); err == nil {
		_ = c.Close()
		t.Fatal("this machine reaches the network itself: the test would prove nothing")
	}
	if out, err := inside(t, "si-outpost-inside", "timeout 3 bash -c '</dev/tcp/1.1.1.1/443'"); err == nil {
		t.Fatalf("the network has a way out: %s", out)
	}
	id := f.a.add("/hosts", host("inside", inner))
	f.state(id, "unreachable")

	o := &playedOutpost{id: f.a.add("/outposts", map[string]any{"name": "Lab"})}
	bring(t, "si-outpost", ca, "/root/ca.pem")
	bring(t, "si-outpost", filepath.Join(os.Getenv("SI_HELPER_DIR"), "serverinventory-helper-linux-"+runtime.GOARCH), "/root/helper")
	_, _ = inside(t, "si-outpost", "timeout 60 systemctl is-system-running --wait")
	must("si-outpost", fmt.Sprintf("echo %s | /root/helper outpost setup --server %s --ca /root/ca.pem --networks 10.213.0.0/24", f.outpostCode(o), address))
	f.e.wait("the outpost", func() bool { return f.outpost(o.id).State == "on" })
	if out := must("si-outpost", "grep -E '^(Uid|Gid|CapEff):' /proc/$(systemctl show -p MainPID --value serverinventory-outpost)/status"); strings.Join(strings.Fields(out), " ") != "Uid: 65534 65534 65534 65534 Gid: 65534 65534 65534 65534 CapEff: 0000000000000000" {
		t.Errorf("runs as %s", out)
	}
	if out := must("si-outpost", "stat -c %a:%U /var/lib/serverinventory-outpost/state.json"); out != "600:root" {
		t.Errorf("state: %s", out)
	}
	n := f.a.add("/networks", map[string]any{"name": "Lab", "cidr": "10.213.0.0/24"})
	path := fmt.Sprintf("/networks/%d", n)
	f.a.must("PUT", path+"/connection", map[string]any{"route": "outpost", "outpost_id": o.id, "credentials": nil}, nil, 200)
	f.check(id)
	f.state(id, "key_new")
	f.trust(id)
	if s := f.state(id, "ok"); data(t, s)["hostname"] != must("si-outpost-inside", "cat /etc/hostname") {
		t.Errorf("%v", data(t, s))
	}
	// the search finds the outpost's own server and the one that is known already
	f.a.must("PUT", path+"/scan", map[string]any{"ports": []int{22}, "every_hours": 0, "per_second": 200}, nil, 200)
	f.a.must("POST", path+"/scan/start", nil, nil, 200)
	f.e.wait("the search", func() bool { return f.e.count(`SELECT count(*) FROM network_scans WHERE state='ok'`) == 1 })

	// it logs in itself, with a key that only works there and only it can read; the old one is gone from the server
	own := f.credential("own", "sudoer", "sudo", map[string]any{"outpost_id": o.id})
	must("si-outpost-inside", "echo 'restrict "+own.PublicKey+"' > ~sudoer/.ssh/authorized_keys")
	f.a.must("PUT", fmt.Sprintf("/outposts/%d", o.id), map[string]any{"logs_in": true}, nil, 200)
	f.check(id)
	if s := f.state(id, "no_access"); s.Detail != "outpost" {
		t.Errorf("%+v", s)
	}
	f.everywhere(cred.ID, own.ID)
	f.check(id)
	if s := f.state(id, "ok"); data(t, s)["hostname"] != must("si-outpost-inside", "cat /etc/hostname") {
		t.Errorf("%v", data(t, s))
	}

	// a restart of the service, then blocked
	must("si-outpost", "systemctl restart serverinventory-outpost")
	f.check(id)
	f.state(id, "ok")
	f.a.must("POST", fmt.Sprintf("/outposts/%d/block", o.id), nil, nil, 200)
	f.check(id)
	f.state(id, "outpost")
	f.e.wait("the refusal", func() bool {
		out, _ := inside(t, "si-outpost", "journalctl -u serverinventory-outpost --no-pager")
		return strings.Contains(out, "does not know this helper")
	})
	must("si-outpost", "/root/helper outpost remove")
	if out := must("si-outpost", "ls -d /var/lib/serverinventory-outpost /usr/local/sbin/serverinventory-helper /etc/systemd/system/serverinventory-outpost.service 2>/dev/null || true"); out != "" {
		t.Errorf("left: %s", out)
	}
}
