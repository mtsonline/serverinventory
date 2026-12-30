package helper

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/tunnel"
	"golang.org/x/crypto/ssh"
)

// TestRealSystem reads the machine of the test, whatever system it has, and
// compares it with what Go knows. SI_REAL_SYSTEM=1, with all rights.
func TestRealSystem(t *testing.T) {
	if os.Getenv("SI_REAL_SYSTEM") == "" {
		t.Skip("reads this machine; SI_REAL_SYSTEM=1 with all rights")
	}
	got := map[string]probe.Result{}
	if err := Show(t.Context(), func(r probe.Result) error {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		var in probe.Report // the same way as to the server
		if err := json.Unmarshal(b, &in); err != nil {
			return err
		}
		again, ok := in.Result()
		if !ok {
			t.Errorf("the server would refuse: %s", b)
		}
		got[r.Module] = again
		if len(b) > 4000 {
			b = append(b[:4000], "…"...)
		}
		t.Logf("%s", b)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for id, r := range got {
		if len(r.Unread) > 0 {
			t.Errorf("%s not readable: %v", id, r.Unread)
		}
	}
	v := got["system"].Values
	name, _ := os.Hostname()
	if !strings.EqualFold(v["hostname"].(string), name) || v["cpu_count"] != int64(runtime.NumCPU()) {
		t.Errorf("name %v (%s), processors %v (%d)", v["hostname"], name, v["cpu_count"], runtime.NumCPU())
	}
	for _, f := range []string{"os_name", "os_version", "kernel", "architecture", "boot_time", "memory", "filesystems", "addresses", "clock_offset"} {
		if v[f] == nil || v[f] == "" {
			t.Errorf("no %s", f)
		}
	}
	if d, ok := v["clock_offset"].(int64); !ok || d != 0 {
		t.Errorf("clock: %v", v["clock_offset"])
	}
	if rows, _ := v["filesystems"].([]probe.Row); len(rows) == 0 {
		t.Error("no file system")
	}
	// a port that is open now must be in the list, with this program behind it
	if runtime.GOOS != "linux" {
		if rows, _ := got["services"].Values["ports"].([]probe.Row); len(rows) == 0 {
			t.Error("no open port")
		}
		if rows, ok := got["services"].Values["programs"].([]probe.Row); !ok {
			t.Errorf("programs: %v", rows)
		}
		if got["updates"].Values["lists"] == "unsupported" {
			t.Error("updates are not supported")
		}
	}
	if os.Getenv("SI_REAL_IIS") != "" {
		rows, _ := got["web"].Values["sites"].([]probe.Row)
		if !slices.ContainsFunc(rows, func(r probe.Row) bool {
			return r["name"] == "shop.example.com" && r["kind"] == "html" && r["running"] == "yes" && r["ports"] == "8081"
		}) {
			t.Errorf("sites: %v", rows)
		}
	}
}

// TestRealService installs the program in SI_REAL_SERVICE as a service on
// this machine, lets it report, and removes it. With all rights.
func TestRealService(t *testing.T) {
	program := os.Getenv("SI_REAL_SERVICE")
	if program == "" {
		t.Skip("installs a service; SI_REAL_SERVICE=program with all rights")
	}
	var mu sync.Mutex
	reports, asked, done, left := map[string]bool{}, 0, 0, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		answer := any(map[string]bool{"ok": true})
		step := strings.TrimPrefix(r.URL.Path, "/api/v1/helper/")
		if step != "join" && r.Header.Get("Authorization") != "Helper sih_test" {
			w.WriteHeader(http.StatusUnauthorized)
			answer = map[string]any{"error": map[string]string{"message": "err.helper_token"}}
			step = ""
		}
		switch step {
		case "join":
			answer = map[string]string{"token": "sih_test"}
		case "next":
			asked++
			answer = task{Check: done == 0}
		case "report":
			var in probe.Report
			if json.NewDecoder(r.Body).Decode(&in) == nil {
				if _, ok := in.Result(); ok {
					reports[in.Module] = true
				}
			}
		case "done":
			done++
		case "leave":
			left = true
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	defer srv.Close()
	run := func(in string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, program, args...) // #nosec G204 -- a test
		c.Stdin = strings.NewReader(in)
		b, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, b)
		}
		return string(b)
	}
	defer func() { _ = exec.Command(program, "remove", "--force").Run() }() // #nosec G204 -- a test
	t.Log(run("sic_test\n", "setup", "--server", srv.URL))
	finished := func(n int) {
		t.Helper()
		for end := time.Now().Add(4 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
			mu.Lock()
			ok, seen := done >= n && asked > 0, len(reports)
			mu.Unlock()
			if ok {
				return
			}
			if time.Now().After(end) {
				t.Fatalf("no report: %d modules", seen)
			}
		}
	}
	finished(1)
	mu.Lock()
	if len(reports) != len(probe.Manifests())-3 || reports["files"] || reports["texts"] || reports["backup_files"] { // no folder is watched or read here, no place with backups is known
		t.Errorf("reports: %v", reports)
	}
	done = 0
	mu.Unlock()
	run("", "update")
	finished(1)
	run("", "remove")
	mu.Lock()
	defer mu.Unlock()
	if !left {
		t.Error("the server was not told")
	}
	for _, p := range []string{Reporter.Dir, Program} {
		if _, err := os.Stat(p); err == nil && !(runtime.GOOS == "windows" && p == Program) {
			t.Errorf("left: %s", p)
		}
	}
}

// TestRealOutpost installs an outpost as a service on this machine, connects
// through it like the collector does, and removes it. With all rights.
func TestRealOutpost(t *testing.T) {
	program := os.Getenv("SI_REAL_SERVICE")
	if program == "" {
		t.Skip("installs a service; SI_REAL_SERVICE=program with all rights")
	}
	// something in the network, once allowed and once not
	listen := func() (net.Listener, string) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := l.Accept()
				if err != nil {
					return
				}
				_, _ = c.Write([]byte("here"))
				_ = c.Close()
			}
		}()
		_, port, _ := net.SplitHostPort(l.Addr().String())
		return l, port
	}
	in, port := listen()
	defer func() { _ = in.Close() }()
	out, closed := listen()
	defer func() { _ = out.Close() }()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	lines, own, left := make(chan net.Conn, 100), make(chan string, 1), make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch strings.TrimPrefix(r.URL.Path, "/api/v1/outpost/") {
		case "join":
			var in struct {
				Key string `json:"public_key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			own <- in.Key
			_ = json.NewEncoder(w).Encode(map[string]string{"name": "Test", "token": "sio_test", "collector_key": string(ssh.MarshalAuthorizedKey(signer.PublicKey()))})
		case "leave":
			left <- true
			_, _ = w.Write([]byte("{}"))
		case "line":
			if ws, err := tunnel.Accept(w, r); err == nil {
				lines <- websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
				<-r.Context().Done()
			}
		default:
			_, _ = w.Write([]byte("{}"))
		}
	}))
	defer srv.Close()
	run := func(in string, args ...string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, program, args...) // #nosec G204 -- a test
		c.Stdin = strings.NewReader(in)
		if b, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, b)
		}
	}
	defer func() { _ = exec.Command(program, "outpost", "remove", "--force").Run() }() // #nosec G204 -- a test
	defer func() {
		if !t.Failed() {
			return
		}
		script := "journalctl -u " + Outposts.Name + " --no-pager 2>/dev/null; tail -n 20 /var/log/" + Outposts.Name + ".log; ls -la " + Outposts.Dir
		c := exec.Command("/bin/sh", "-c", script) // #nosec G204 -- a test
		if runtime.GOOS == "windows" {
			c = exec.Command("powershell.exe", "-NoProfile", "-Command", "Get-WinEvent -FilterHashtable @{LogName='Application';ProviderName='"+Outposts.Name+"'} | Format-List TimeCreated,Message; "+
				"Get-WinEvent -FilterHashtable @{LogName='System';ProviderName='Service Control Manager'} -MaxEvents 8 | Format-List TimeCreated,Message; sc.exe query "+Outposts.Name+"; icacls '"+Outposts.Dir+"\\*'") // #nosec G204 -- a test
		}
		b, _ := c.CombinedOutput()
		t.Logf("%s", b)
	}()
	run("soc_test\n", "outpost", "setup", "--server", srv.URL, "--networks", "127.0.0.0/8", "--ports", port)
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(<-own))
	if err != nil {
		t.Fatal(err)
	}
	through := func(port string) (string, error) {
		t.Helper()
		for {
			var line net.Conn
			select {
			case line = <-lines:
			case <-time.After(time.Minute):
				t.Fatal("no connection of the outpost")
			}
			c, channels, requests, err := ssh.NewClientConn(line, "outpost", &ssh.ClientConfig{User: "collector", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: ssh.FixedHostKey(key)})
			if err != nil { // of the service before a restart
				t.Log(err)
				continue
			}
			client := ssh.NewClient(c, channels, requests)
			defer func() { _ = client.Close() }()
			conn, err := client.Dial("tcp", net.JoinHostPort("localhost", port))
			if err != nil {
				return "", err
			}
			b, err := io.ReadAll(conn)
			return string(b), err
		}
	}
	if s, err := through(port); err != nil || s != "here" {
		t.Fatalf("%q %v", s, err)
	}
	if _, err := through(closed); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("a port that is not in its settings: %v", err)
	}
	// no rights are left
	switch runtime.GOOS {
	case "windows":
		b, _ := exec.Command("sc.exe", "qc", Outposts.Name).CombinedOutput() // #nosec G204 -- a test
		if !strings.Contains(string(b), `NT SERVICE\`+Outposts.Name) {
			t.Errorf("account: %s", b)
		}
	default:
		b, _ := exec.Command("ps", "axo", "user,args").CombinedOutput()
		found := false
		for l := range strings.Lines(string(b)) {
			if f := strings.Fields(l); len(f) > 1 && f[1] == Program && strings.Contains(l, "outpost run") {
				found = true
				if f[0] != "nobody" {
					t.Errorf("runs as %s", l)
				}
			}
		}
		if !found {
			t.Errorf("not running: %s", b)
		}
	}
	run("", "outpost", "allow", "--networks", "127.0.0.0/8", "--ports", closed)
	for len(lines) > 0 {
		<-lines
	}
	if s, err := through(closed); err != nil || s != "here" {
		t.Fatalf("after the change: %q %v", s, err)
	}
	run("", "outpost", "remove")
	if !<-left {
		t.Error("the server was not told")
	}
	if _, err := os.Stat(Outposts.Dir); err == nil {
		t.Error("the state is left")
	}
}
