package probe

import (
	"context"
	"strings"
	"testing"
)

func TestWatchForms(t *testing.T) {
	for path, want := range map[string]bool{"/etc": true, "/var/www/a-b_c.example.com": true, "/etc/": false, "/": false, "//x": false, "/a//b": false, "/a/../b": false, "/a/./b": false, "/a b": false, "/a;id": false, "/a'": false, "/ä": false, "etc": false, "": false,
		`C:\inetpub\wwwroot`: true, `C:\Program Files (x86)\App 1`: true, `C:\`: false, `C:`: false, `C:\a\..\b`: false, `C:\a.`: false, `C:\a '`: false, `C:\a’b`: false, `C:/a`: false, `\\host\share`: false, `C:\a[1]`: false, "C:\\a`b": false} {
		if got := (Watch{Path: path}).GoodPath(); got != want {
			t.Errorf("%q: %v", path, got)
		}
	}
	for s, want := range map[string]bool{"/cache": true, "/a/*/b": true, "*.log": true, "node_modules": true, ".git": true, "": false, "/": false, "*": false, "/*": false, "a/b": false, "-delete": false, "/a/../b": false, "a b": false, "a'b": false, "a?": false, "[a]": false, "/a/": false} {
		if got := (Watch{Path: "/etc"}).GoodExclude(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
	if !(Watch{Path: `C:\a`}).GoodExclude("/Temp Files/x") || (Watch{Path: `C:\a`}).GoodExclude("x'") {
		t.Error("exclusions on Windows")
	}
}

func TestExcluded(t *testing.T) {
	x := Watch{Path: "/srv", Excludes: []string{"/cache", "/sites/*/tmp", "*.log", "node_modules"}}.Excluded()
	for name, want := range map[string]bool{"": false, "cache": true, "cache/a/b": true, "a/cache": false, "sites/x/tmp": true, "sites/x/y/tmp/z": true, "sites/tmp": false, "a.log": true, "b/c.log/d": true, "a.logs": false, "a/node_modules/b": true} {
		if x(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
	w := Watch{Path: `C:\srv`, Excludes: []string{"/Cache/x", "*.LOG"}}.Excluded()
	if !w(`cache\X\y`) || !w(`a\b.log`) || w(`cache\y`) {
		t.Error("Windows")
	}
}

func TestParseFolder(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	w := Watch{Path: "/srv/www", Content: true, Excludes: []string{"/skip"}}
	list, whole := parseFolder(w, "41ed 0:0 4096 1700000000 root:root /srv/www\n81a4 33:33 5 1700000001 www-data:domain users /srv/www/a b.php\n"+sum+"  /srv/www/a b.php\n"+
		"a1ff 0:0 7 -5 root:root /srv/www/link\n81a4 0:0 1 1 root:root /srv/www/skip/x\n81a4 0:0 1 1 root:root /srv/other\nrubbish\n"+
		"89ed 0:0 9 1 root:root /srv/www/bell\a\n1180 0:0 0 1 root:root /srv/www/fifo\n"+
		"81a4 0:0 1 1 root:root /srv/www/two\n81a4 0:0 2 1 root:root /srv/www/two\n"+
		"81a4 0:0 1 1 root:root /srv/www/back\\slash\n\\"+sum+"  /srv/www/back\\\\slash\n")
	equal(t, "entries", list, []Entry{{Kind: "dir", Mode: "0755", Owner: "root:root", IDs: "0:0", Time: 1700000000}, {Path: "a b.php", Kind: "file", Mode: "0644", Owner: "www-data:domain users", IDs: "33:33", Size: 5, Time: 1700000001, Sum: sum},
		{Path: "link", Kind: "link", Mode: "0777", Owner: "root:root", IDs: "0:0", Size: 7, Time: -5}, {Path: `bell\u0007`, Kind: "file", Mode: "4755", Owner: "root:root", IDs: "0:0", Size: 9, Time: 1},
		{Path: "fifo", Kind: "other", Mode: "0600", Owner: "root:root", IDs: "0:0", Time: 1}, {Path: "two", Kind: "unclear"}, {Path: `back\slash`, Kind: "file", Mode: "0644", Owner: "root:root", IDs: "0:0", Size: 1, Time: 1, Sum: sum}})
	if !whole {
		t.Error("whole")
	}
	list, whole = parseFolder(Watch{Path: `C:\srv`}, "dir\t0\t1700000000\tBUILTIN\\Administrators\tD:AI(A;;FA;;;BA)\t\tC:\\srv\r\nfile\t3\t1700000000\tBUILTIN\\Administrators\tD:\t"+strings.ToUpper(sum)+"\tc:\\SRV\\a\\b.txt\r\n!\tC:\\srv\\x\r\n")
	equal(t, "Windows", list, []Entry{{Kind: "dir", Mode: "D:AI(A;;FA;;;BA)", Owner: `BUILTIN\Administrators`, Time: 1700000000}, {Path: `a\b.txt`, Kind: "file", Mode: "D:", Owner: `BUILTIN\Administrators`, Size: 3, Time: 1700000000, Sum: sum}})
	if whole {
		t.Error("something was not readable")
	}
}

// answers a runner gives, one after the other.
type answers struct {
	list []Answer
	ran  []Command
}

func (a *answers) Run(_ context.Context, o Order) (Answer, error) {
	a.ran = append(a.ran, o.Command())
	x := a.list[0]
	a.list = a.list[1:]
	return x, nil
}

func TestReadFolders(t *testing.T) {
	linux, part := Answer{Out: "Linux x 6 x86_64\n"}, Answer{Out: "41ed 0:0 0 1 root:root /srv\n", Reason: "incomplete"}
	whole := Answer{Out: part.Out + "8180 0:0 1 1 root:root /srv/secret\n"}
	for name, x := range map[string]struct {
		answers []Answer
		reason  string
		entries int
	}{
		"all":                    {[]Answer{linux, whole}, "", 2},
		"root reads the rest":    {[]Answer{linux, part, whole}, "", 2},
		"no rights for the rest": {[]Answer{linux, part, {Reason: "needs_root"}}, "part_root", 1},
		"root did not work":      {[]Answer{linux, part, {Reason: "timeout"}}, "incomplete", 1},
		"denied":                 {[]Answer{linux, {Reason: "denied"}, {Reason: "needs_root"}}, "denied", 0},
		"only root":              {[]Answer{linux, {Reason: "denied"}, whole}, "", 2},
		"not there":              {[]Answer{linux, {Reason: "missing"}}, "missing", 0},
		"timeout":                {[]Answer{linux, {Reason: "timeout"}}, "timeout", 0},
		"nothing usable":         {[]Answer{linux, {Out: "rubbish"}}, "failed", 0},
		"another system":         {[]Answer{{Out: "SunOS x 5 sun4v\n"}}, "unsupported", 0},
		"Windows":                {[]Answer{{Out: "Windows x 10 x86_64\n"}}, "missing", 0},
	} {
		a := &answers{list: x.answers}
		var got Folder
		if err := ReadFolders(t.Context(), a, []Watch{{Path: "/srv", Content: true}}, func(f Folder) error { got = f; return nil }); err != nil {
			t.Fatal(name, err)
		}
		if got.Reason != x.reason || len(got.Entries) != x.entries || len(a.list) != 0 {
			t.Errorf("%s: %q, %d entries, %d answers left", name, got.Reason, len(got.Entries), len(a.list))
		}
		if _, ok := got.Checked(); !ok {
			t.Errorf("%s: the server would refuse it", name)
		}
	}
	a := &answers{list: []Answer{{Out: "Windows x 10 x86_64\n"}, {}, {Out: "Windows x 10 x86_64\n"}, {Out: "!\tC:\\srv\r\n"}}}
	for _, want := range []string{"missing", "failed"} {
		if err := ReadFolders(t.Context(), a, []Watch{{Path: `C:\srv`, Excludes: []string{"/a/b", "*.log"}}}, func(f Folder) error {
			if f.Reason != want {
				t.Errorf("Windows: %s, not %s", f.Reason, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if run := a.ran[1].Run; !strings.Contains(run, `$r='C:\srv'; $x=@('C:\srv\a\b'); $y=@('*.log');`) || strings.Contains(run, "SHA256") {
		t.Error(run)
	}
	m := Find("files")
	for _, w := range []Watch{{Path: "/a b"}, {Path: "/a", Excludes: []string{"x'y"}}, {Path: `C:\a`}} {
		if _, err := m.orderFolder(m.Commands[1], w); err == nil {
			t.Errorf("%v got into a command", w)
		}
	}
	// what is missing must not look like a folder that is gone
	for errs, want := range map[string]string{
		"nice: 'find': No such file or directory": "no_tool", "nice: can't execute 'find': No such file or directory": "no_tool", "sh: nice: not found": "no_tool", "sh: sudo: not found": "denied",
	} {
		if got := Judge(m.Commands[2], "", errs, 127).Reason; got != want {
			t.Errorf("%s: %s", errs, got)
		}
	}
	for errs, want := range map[string]string{"find: /srv: No such file or directory": "missing", "find: '/srv': Permission denied": "denied", "something else": "failed"} {
		if got := Judge(m.Commands[1], "", errs, 1).Reason; got != want {
			t.Errorf("%s: %s", errs, got)
		}
	}
	if got := Judge(m.Commands[1], "81a4 0:0 2 1 root:root /srv/a", "find: 'sha256sum': No such file or directory", 1).Reason; got != "incomplete" {
		t.Errorf("no checksums: %s", got)
	}
}

func TestCheckedFolder(t *testing.T) {
	good := Entry{Path: "a", Kind: "file", Mode: "0644", Owner: "root:root", IDs: "0:0"}
	for name, x := range map[string]struct {
		f    Folder
		want bool
	}{
		"good":        {Folder{Path: "/a", Entries: []Entry{good}}, true},
		"twice":       {Folder{Path: "/a", Entries: []Entry{good, good}}, false},
		"empty":       {Folder{Path: "/a"}, false},
		"reason":      {Folder{Path: "/a", Reason: "x"}, false},
		"both":        {Folder{Path: "/a", Reason: "timeout", Entries: []Entry{good}}, false},
		"kind":        {Folder{Path: "/a", Entries: []Entry{{Path: "a", Kind: "x"}}}, false},
		"name":        {Folder{Path: "/a", Entries: []Entry{{Path: "a\x1b", Kind: "file"}}}, false},
		"sum":         {Folder{Path: "/a", Entries: []Entry{{Path: "a", Kind: "file", Sum: "x"}}}, false},
		"mode":        {Folder{Path: "/a", Entries: []Entry{{Path: "a", Kind: "file", Mode: "rwx"}}}, false},
		"Windows":     {Folder{Path: `C:\a`, Entries: []Entry{{Path: "a", Kind: "file", Mode: "D:(A;;FA;;;BA)"}}}, true},
		"owner":       {Folder{Path: "/a", Entries: []Entry{{Path: "a", Kind: "file", Owner: "a\u202eb"}}}, false},
		"not so many": {Folder{Path: "/a", Entries: make([]Entry, MaxEntries+1)}, false},
	} {
		if _, ok := x.f.Checked(); ok != x.want {
			t.Errorf("%s: %v", name, ok)
		}
	}
}
