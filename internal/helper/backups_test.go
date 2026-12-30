package helper

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/probe"
)

// TestRealBackups looks for backups on this machine with the commands of its system.
func TestRealBackups(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "backup")
	if !(probe.Watch{Path: dir}).GoodPath() {
		t.Skipf("the folder for tests has a name that is not allowed: %s", dir)
	}
	now := time.Now()
	for name, x := range map[string]struct {
		size int
		age  time.Duration
	}{"db/db-1.gz": {500, 50 * time.Hour}, "db/db-2.gz": {600, 30 * time.Hour}, "db/db-3.gz": {3, time.Hour}, "db/db-4.gz": {900, -72 * time.Hour}, "db/log.txt": {900, 2 * time.Hour}, "sub/deep/x.tar": {700, 3 * time.Hour}} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, make([]byte, x.size), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, now.Add(-x.age), now.Add(-x.age)); err != nil {
			t.Fatal(err)
		}
	}
	for name, age := range map[string]time.Duration{"db": 80 * time.Hour, "sub": 20 * time.Hour} {
		if err := os.Chtimes(filepath.Join(dir, name), now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	sep := string(filepath.Separator)
	for _, x := range []struct {
		what        string
		in          probe.Backup
		state, name string
		size        int64
	}{
		{"any file", probe.Backup{Kind: "files", Path: dir, Hours: 26, Bytes: 100}, "ok", "db" + sep + "log.txt", 900},
		{"by its name: the small one and the one from the future do not count", probe.Backup{Kind: "files", Path: dir, Pattern: "db-*.gz", Hours: 48, Bytes: 100}, "ok", "db" + sep + "db-2.gz", 600},
		{"too old", probe.Backup{Kind: "files", Path: dir, Pattern: "db-*.gz", Hours: 26, Bytes: 100}, "late", "db" + sep + "db-2.gz", 600},
		{"none", probe.Backup{Kind: "files", Path: dir, Pattern: "*.zip", Hours: 26, Bytes: 1}, "none", "", 0},
		{"a single file", probe.Backup{Kind: "files", Path: filepath.Join(dir, "sub", "deep", "x.tar"), Hours: 26, Bytes: 700}, "ok", "", 700},
		{"it is smaller", probe.Backup{Kind: "files", Path: filepath.Join(dir, "sub", "deep", "x.tar"), Hours: 26, Bytes: 701}, "none", "", 0},
		{"folders", probe.Backup{Kind: "folders", Path: dir, Hours: 26, Bytes: 1}, "ok", "sub", 0},
		{"a folder that is too old", probe.Backup{Kind: "folders", Path: dir, Pattern: "d*", Hours: 26, Bytes: 1}, "late", "db", 0},
		{"only folders right inside", probe.Backup{Kind: "folders", Path: dir, Pattern: "deep", Hours: 26, Bytes: 1}, "none", "", 0},
		{"no such folder", probe.Backup{Kind: "files", Path: dir + "x", Hours: 26, Bytes: 1}, "missing", "", 0},
	} {
		var got probe.Backed
		seen := &recorder{Runner: &local{}}
		if err := probe.ReadBackups(t.Context(), seen, time.Now, []probe.Backup{x.in}, func(b probe.Backed) error { got = b; return nil }); err != nil {
			t.Fatal(err)
		}
		if _, ok := got.Checked(); !ok {
			t.Errorf("%s: the server would refuse %+v", x.what, got)
		}
		if got.State != x.state || got.Name != x.name || got.Size != x.size || got.Reason != "" || (got.Time > 0) != (x.size > 0 || x.name != "") {
			t.Errorf("%s on %s: %+v, answers %+v", x.what, runtime.GOOS, got, seen.answers)
		}
	}
}
