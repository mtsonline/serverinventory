package helper

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/probe"
)

// recorder keeps the answers, to show them when something is wrong.
type recorder struct {
	probe.Runner
	answers []probe.Answer
}

func (r *recorder) Run(ctx context.Context, o probe.Order) (probe.Answer, error) {
	a, err := r.Runner.Run(ctx, o)
	r.answers = append(r.answers, a)
	return a, err
}

// TestRealFolders reads a folder of this machine with the commands of its system.
func TestRealFolders(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "www")
	for name, text := range map[string]string{"index.php": "hello", "a b/ä.txt": "x", "cache/x": "1", "sub/deep/y.log": "2", "sub/z": ""} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(w probe.Watch) (probe.Folder, map[string]probe.Entry) {
		t.Helper()
		var got probe.Folder
		seen := &recorder{Runner: &local{}}
		t.Cleanup(func() {
			if t.Failed() {
				t.Logf("%s: %+v", w.Path, seen.answers)
			}
		})
		if err := probe.ReadFolders(t.Context(), seen, []probe.Watch{w}, func(f probe.Folder) error { got = f; return nil }); err != nil {
			t.Fatal(err)
		}
		if _, ok := got.Checked(); !ok {
			t.Errorf("the server would refuse %+v", got)
		}
		m := map[string]probe.Entry{}
		for _, e := range got.Entries {
			m[strings.ReplaceAll(e.Path, `\`, "/")] = e
		}
		return got, m
	}
	w := probe.Watch{Path: dir, Content: true, Excludes: []string{"/cache", "*.log"}}
	if !w.GoodPath() {
		t.Skipf("the folder for tests has a name that is not allowed: %s", dir)
	}
	f, m := read(w)
	if f.Reason != "" || len(m) != 7 {
		t.Fatalf("%q: %v", f.Reason, m)
	}
	e := m["index.php"]
	if e.Kind != "file" || e.Size != 5 || e.Sum != "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" || e.Owner == "" || e.Time < 1_700_000_000 || runtime.GOOS != "windows" && e.Mode != "0600" || e.Mode == "" {
		t.Errorf("%+v", e)
	}
	if m[""].Kind != "dir" || m["sub/deep"].Kind != "dir" || m["a b/ä.txt"].Sum == "" || m["sub/z"].Sum != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Errorf("%v", m)
	}
	w.Content, w.Excludes = false, nil
	if f, m = read(w); f.Reason != "" || len(m) != 10 || m["index.php"].Sum != "" || m["cache/x"].Size != 1 {
		t.Errorf("without checksums: %q, %v", f.Reason, m)
	}
	w.Path += "x"
	if f, _ = read(w); f.Reason != "missing" {
		t.Errorf("a folder that is not there: %q", f.Reason)
	}
}
