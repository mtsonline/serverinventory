package helper

import (
	"context"
	"encoding/json"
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

	"github.com/mtsonline/serverinventory/internal/probe"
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
	if len(reports) != len(probe.Manifests()) {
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
