package probe

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestReadBackups(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	file := func(hours int, size int64, name string) string {
		return fmt.Sprintf("81a4 0:0 %d %d root:root /srv/%s\n", size, now.Unix()-int64(hours)*3600, name)
	}
	linux, nothing := Answer{Out: "Linux x 6 x86_64\n"}, Answer{}
	win := Answer{Out: "Windows x 10 x86_64\n"}
	line := func(hours int, name string) string {
		return fmt.Sprintf("3\t%d\t900\t%s\r\n", now.Unix()-int64(hours)*3600, name)
	}
	files, folders := Backup{"files", "/srv", "", 26, 100}, Backup{"folders", "/srv", "", 26, 1}
	windows := Backup{"files", `D:\Backup`, "", 26, 1}
	for name, x := range map[string]struct {
		in      Backup
		answers []Answer
		want    string // state, reason, name
		hours   int64  // age of the last one, -1: not known
	}{
		"a new one":                              {files, []Answer{linux, {Out: file(30, 500, "a") + file(2, 500, "b") + file(5, 500, "c")}}, "ok  b", 2},
		"what find lets through is looked at":    {files, []Answer{linux, {Out: file(2, 99, "small") + file(-30, 500, "future") + "81a4 0:0 500 1799999999 root:root /else/x\n41ed 0:0 500 1799999999 root:root /srv/dir\n"}, nothing}, "none  ", -1},
		"only old ones":                          {files, []Answer{linux, nothing, {Out: file(30, 500, "a") + file(60, 500, "b")}}, "late  a", 30},
		"none":                                   {files, []Answer{linux, nothing, nothing}, "none  ", -1},
		"no such folder":                         {files, []Answer{linux, {Reason: "missing"}}, "missing  ", -1},
		"a new one, the rest is closed":          {files, []Answer{linux, {Out: file(2, 500, "a"), Reason: "incomplete"}, {Reason: "needs_root"}}, "ok  a", 2},
		"root sees a newer one":                  {files, []Answer{linux, {Out: file(20, 500, "a"), Reason: "incomplete"}, {Out: file(20, 500, "a") + file(1, 500, "b")}}, "ok  b", 1},
		"old ones, the rest is closed":           {files, []Answer{linux, nothing, {Out: file(30, 500, "a"), Reason: "incomplete"}, {Reason: "needs_root"}}, "unread part_root a", 30},
		"closed":                                 {files, []Answer{linux, {Reason: "denied"}, {Reason: "needs_root"}}, "unread needs_root ", -1},
		"root reads":                             {files, []Answer{linux, {Reason: "denied"}, {Out: file(2, 500, "a")}}, "ok  a", 2},
		"no answer":                              {files, []Answer{linux, {Reason: "timeout"}}, "unread timeout ", -1},
		"too many new ones to list":              {files, []Answer{linux, {Reason: "too_large"}}, "ok  ", -1},
		"too many old ones to list":              {files, []Answer{linux, nothing, {Reason: "too_large"}}, "late  ", -1},
		"a new folder":                           {folders, []Answer{linux, {Out: strings.ReplaceAll(file(3, 0, "2027-01-15"), "81a4", "41ed")}}, "ok  2027-01-15", 3},
		"too many folders say nothing":           {folders, []Answer{linux, {Reason: "too_large"}}, "unread too_large ", -1},
		"another system":                         {files, []Answer{{Out: "SunOS x 5 sun4v\n"}}, "unread unsupported ", -1},
		"a path of another system":               {files, []Answer{win}, "missing  ", -1},
		"Windows: a new one":                     {windows, []Answer{win, {Out: line(2, `D:\Backup\a b.bak`) + ".\r\n"}}, `ok  a b.bak`, 2},
		"Windows: an old one":                    {windows, []Answer{win, {Out: line(40, `D:\Backup\x\a.bak`) + ".\r\n"}}, `late  x\a.bak`, 40},
		"Windows: old, and a part is not to see": {windows, []Answer{win, {Out: "!\r\n" + line(40, `D:\Backup\a.bak`) + ".\r\n"}}, `unread incomplete a.bak`, 40},
		"Windows: none":                          {windows, []Answer{win, {Out: ".\r\n"}}, "none  ", -1},
		"Windows: no such folder":                {windows, []Answer{win, nothing}, "missing  ", -1},
	} {
		a := &answers{list: x.answers}
		var got Backed
		if err := ReadBackups(t.Context(), a, func() time.Time { return now }, []Backup{x.in}, func(b Backed) error { got = b; return nil }); err != nil {
			t.Fatal(err)
		}
		age := int64(-1)
		if got.Time > 0 {
			age = (now.Unix() - got.Time) / 3600
		}
		if s := got.State + " " + got.Reason + " " + got.Name; s != x.want || age != x.hours || len(a.list) != 0 || got.Backup != x.in {
			t.Errorf("%s: %q, %d hours, %d answers left, want %q, %d", name, s, age, len(a.list), x.want, x.hours)
		}
		if _, ok := got.Checked(); !ok {
			t.Errorf("%s: refused: %+v", name, got)
		}
	}
}

func TestCheckedBackup(t *testing.T) {
	good := Backed{Backup: Backup{"files", "/srv", "*.gz", 26, 1}, State: "ok", Time: 1_800_000_000, Name: "a", Size: 1}
	if _, ok := good.Checked(); !ok {
		t.Fatal("refused")
	}
	for name, change := range map[string]func(b *Backed){
		"state": func(b *Backed) { b.State = "fine" }, "kind": func(b *Backed) { b.Kind = "job" }, "a reason without need": func(b *Backed) { b.Reason = "failed" }, "no reason": func(b *Backed) { b.State = "unread" },
		"unknown reason": func(b *Backed) { b.State, b.Reason = "unread", "x" }, "name": func(b *Backed) { b.Name = "a\nb" }, "size": func(b *Backed) { b.Size = -1 }, "time": func(b *Backed) { b.Time = 1 << 50 },
		"path": func(b *Backed) { b.Path = "/srv/../x" }, "pattern": func(b *Backed) { b.Pattern = "$(id)" }, "folder in the name": func(b *Backed) { b.Pattern = "/a/b" }, "hours": func(b *Backed) { b.Hours = 0 }, "bytes": func(b *Backed) { b.Bytes = 0 },
	} {
		b := good
		if change(&b); true {
			if _, ok := b.Checked(); ok {
				t.Errorf("%s: %+v", name, b)
			}
		}
	}
}

func TestBackupJobs(t *testing.T) {
	unit := func(id, kind, triggered, load, state, result, start, end string) string {
		return "Type=" + kind + "\nResult=" + result + "\nExecMainStartTimestamp=" + start + "\nExecMainExitTimestamp=" + end + "\nId=" + id + "\nDescription=x = y\nLoadState=" + load + "\nActiveState=" + state + "\nTriggeredBy=" + triggered + "\n"
	}
	early, late := "Fri 2027-01-15 07:00:00 UTC", "Fri 2027-01-15 08:00:00 UTC"
	out := strings.Join([]string{
		unit("restic.service", "oneshot", "", "loaded", "inactive", "success", early, late),
		unit("borg.service", "simple", "borg.timer", "loaded", "failed", "exit-code", early, late),
		unit("backup.service", "oneshot", "", "loaded", "activating", "success", late, ""),
		unit("backup-server.service", "simple", "", "loaded", "active", "success", early, ""), // runs all the time and makes none
		unit("old-backup.service", "oneshot", "", "not-found", "inactive", "success", "", ""),
		unit("dpkg-db-backup.service", "oneshot", "dpkg-db-backup.timer", "loaded", "inactive", "success", early, late),
		unit("restic.service", "oneshot", "", "loaded", "inactive", "success", early, late),
		unit("backup.timer", "oneshot", "", "loaded", "inactive", "success", early, late),
		unit("odd-backup.service", "oneshot", "", "loaded", "inactive", "success", "Fri 2027-01-15 07:00:00 CET", "n/a"),
	}, "\n")
	row := func(unit, result string, running, start, end int64) Row {
		r := Row{"unit": unit, "description": "x = y", "result": result, "running": running}
		if start > 0 {
			r["started"] = start
		}
		if end > 0 {
			r["ended"] = end
		}
		return r
	}
	equal(t, "jobs", parseBackups(map[string]string{"jobs": out}, Env{}), Values{"jobs": []Row{row("restic.service", "success", 0, 1799996400, 1800000000), row("borg.service", "exit-code", 0, 1799996400, 1800000000),
		row("backup.service", "success", 1, 1800000000, 0), row("odd-backup.service", "success", 0, 0, 0)}})
	equal(t, "no systemd", parseBackups(map[string]string{}, Env{}), Values{})
	equal(t, "none", parseBackups(map[string]string{"jobs": "\n"}, Env{}), Values{"jobs": []Row{}})
}
