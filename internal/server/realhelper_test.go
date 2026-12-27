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
	defer func() { patience = 15 * time.Second }()
	// the same server once more with TLS, at an address the containers reach
	srv := httptest.NewUnstartedServer(f.e.srv.Config.Handler)
	l, err := net.Listen("tcp", "0.0.0.0:0") // #nosec G102 -- only while the test runs
	if err != nil {
		t.Fatal(err)
	}
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.StartTLS()
	t.Cleanup(srv.Close)
	_, port, _ := net.SplitHostPort(l.Addr().String())
	address := "https://example.com:" + port
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	f.start()
	var programs []server.Program
	f.a.must("GET", "/helper-programs", nil, &programs, 200)
	if len(programs) != 1 || programs[0].Arch != runtime.GOARCH {
		t.Fatalf("programs: %+v", programs)
	}

	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			at := func(script string) (string, error) {
				b, err := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", script).CombinedOutput() // #nosec G204 -- a test
				return strings.TrimSpace(string(b)), err
			}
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
			if out, err := exec.CommandContext(t.Context(), "docker", "cp", ca, name+":/root/ca.pem").CombinedOutput(); err != nil { // #nosec G204 -- a test
				t.Fatalf("%v: %s", err, out)
			}
			if out, err := exec.CommandContext(t.Context(), "docker", "cp", filepath.Join(os.Getenv("SI_HELPER_DIR"), programs[0].Name), name+":/root/helper").CombinedOutput(); err != nil { // #nosec G204 -- a test
				t.Fatalf("%v: %s", err, out)
			}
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
