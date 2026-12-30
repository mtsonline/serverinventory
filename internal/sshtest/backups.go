package sshtest

import (
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Backups is a server with backups: what find shows of them, and what systemd
// says about its services.
type Backups struct {
	Files  map[string]Stored
	Closed string // only root can read what is in this folder
	Jobs   []Job
}

// Stored is a file or, with Size -1, a folder.
type Stored struct {
	Size int64
	At   time.Time
}

// Job is a service of systemd. A zero time: not since the server was started.
type Job struct {
	Unit, About, Result string
	Started, Ended      time.Time
	Running             bool
}

var search = regexp.MustCompile(`^nice -n 19 find -H (\S+) (-xdev -type f|-mindepth 1 -maxdepth 1 -type d) (?:-name '(\S+)' )?(?:-mmin -(\d+) )?(?:-size \+(\d+)c )?-exec stat -c `)

// Answer for one command, false for one that has nothing to do with it.
func (b *Backups) Answer(line string, root bool) (Answer, bool) {
	if strings.HasPrefix(line, "env TZ=UTC systemctl show --type=service ") {
		return b.jobs(), true
	}
	m := search.FindStringSubmatch(line)
	if m == nil {
		return Answer{}, false
	}
	at, folders := m[1], strings.HasSuffix(m[2], "d")
	minutes, _ := strconv.Atoi(m[4])
	size, _ := strconv.ParseInt(m[5], 10, 64)
	there, a := false, Answer{}
	for _, name := range slices.Sorted(maps.Keys(b.Files)) {
		f := b.Files[name]
		inside := strings.HasPrefix(name, at+"/")
		there = there || inside || name == at
		if b.Closed != "" && !root && strings.HasPrefix(name, b.Closed+"/") && (inside || name == at) {
			a.Err, a.Exit = "find: '"+b.Closed+"': Permission denied\n", 1
			continue
		}
		fits, _ := path.Match(m[3], path.Base(name))
		if m[3] != "" && !fits || !inside && name != at || (f.Size < 0) != folders || folders && path.Dir(name) != at || !folders && f.Size <= size || minutes > 0 && time.Since(f.At) >= time.Duration(minutes)*time.Minute {
			continue
		}
		mode := "81a4"
		if folders {
			mode = "41ed"
		}
		a.Out += fmt.Sprintf("%s 0:0 %d %d root:root %s\n", mode, max(f.Size, 0), f.At.Unix(), name)
	}
	if !there {
		return Answer{Err: "find: '" + at + "': No such file or directory\n", Exit: 1}, true
	}
	return a, true
}

func (b *Backups) jobs() Answer {
	when := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.UTC().Format("Mon 2006-01-02 15:04:05 MST")
	}
	out := []string{}
	for _, j := range b.Jobs {
		state := "inactive"
		if j.Running {
			state = "activating"
		}
		out = append(out, fmt.Sprintf("Type=oneshot\nResult=%s\nExecMainStartTimestamp=%s\nExecMainExitTimestamp=%s\nId=%s\nDescription=%s\nLoadState=loaded\nActiveState=%s\nTriggeredBy=\n",
			j.Result, when(j.Started), when(j.Ended), j.Unit, j.About, state))
	}
	return Answer{Out: strings.Join(out, "\n")}
}
