package probe

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed modules/backup_files.json
var backupFilesManifest []byte

//go:embed modules/backups.json
var backupsManifest []byte

// Backup is a place where a new backup has to turn up again and again.
type Backup struct {
	Kind    string `json:"kind"`    // files: at any depth; folders: right inside
	Path    string `json:"path"`    // a folder, or with files also a single file
	Pattern string `json:"pattern"` // of the names, with * for any characters; "" for all
	Hours   int    `json:"hours"`   // the last one must not be older
	Bytes   int64  `json:"bytes"`   // smaller files do not count
}

const (
	// MaxBackupHours and MaxBackupBytes are the limits for a place.
	MaxBackupHours = 9000
	MaxBackupBytes = 1_000_000_000_000_000

	backupsTime = 6 * time.Minute // for all places of a check
	future      = 24 * time.Hour  // a file from later than that says nothing about when it was made
)

// Good: all of it may be put into a command.
func (b Backup) Good() bool {
	w := Watch{Path: b.Path}
	return slices.Contains([]string{"files", "folders"}, b.Kind) && w.GoodPath() && (b.Pattern == "" || !strings.Contains(b.Pattern, "/") && w.GoodExclude(b.Pattern)) &&
		b.Hours >= 1 && b.Hours <= MaxBackupHours && b.Bytes >= 1 && b.Bytes <= MaxBackupBytes
}

// backupLook is a place as one command reads it.
type backupLook struct {
	Backup
	Newer bool `json:"newer"` // only what is new enough: a large folder is not listed in full for nothing
}

// Backed is what was found in a place.
type Backed struct {
	Backup
	// State: ok, late (the last one is too old), none (there is none), missing (there is no such folder), unread.
	State  string `json:"state"`
	Reason string `json:"reason"` // why it is unread
	// The last one, if it is known: Time 0 with ok means that there are too many to list, all new enough.
	Time int64  `json:"time"`
	Name string `json:"name"` // inside of the folder
	Size int64  `json:"size"`
}

var (
	backedStates  = []string{"ok", "late", "none", "missing", "unread"}
	backedReasons = []string{"incomplete", "part_root", "needs_root", "denied", "failed", "timeout", "too_large", "unsupported", "no_tool"}
)

// Checked is what a helper sent, made safe to keep. false: it is not in order.
func (b Backed) Checked() (Backed, bool) {
	return b, b.Good() && slices.Contains(backedStates, b.State) && (b.State == "unread") == (b.Reason != "") && (b.Reason == "" || slices.Contains(backedReasons, b.Reason)) &&
		b.Name == visible(b.Name) && b.Size >= 0 && b.Time >= 0 && b.Time < 1<<40
}

// orderBackup is order for a place with backups.
func (m *Module) orderBackup(cmd Command, l backupLook) (Order, error) {
	windows := Watch{Path: l.Path}.Windows()
	if !l.Good() || windows != (cmd.System == "Windows") || cmd.Each != l.Kind {
		return Order{}, errors.New("probe: command " + m.ID + "/" + cmd.ID + ": bad place")
	}
	name, newer := "", ""
	switch {
	case windows && l.Pattern == "":
		name = "*"
	case windows:
		name = l.Pattern
	case l.Pattern != "":
		name = "-name '" + l.Pattern + "' "
	}
	if l.Newer {
		newer = "-mmin -" + strconv.Itoa(l.Hours*60) + " "
	}
	cmd.Run = strings.NewReplacer("{each}", l.Path, "{name} ", name, "{name}", name, "{newer} ", newer, "{bytes}", strconv.FormatInt(l.Bytes-1, 10)).Replace(cmd.Run)
	return Order{cmd: cmd, module: m.ID, backup: &l}, nil
}

// ReadBackups looks for the last backup in each place.
func ReadBackups(ctx context.Context, r Runner, now func() time.Time, places []Backup, keep func(Backed) error) error {
	if len(places) == 0 {
		return nil
	}
	m := Find("backup_files")
	a, err := m.run(ctx, r, "uname")
	if err != nil {
		return err
	}
	system, _, _ := strings.Cut(strings.TrimSpace(a.Out), " ")
	end := time.Now().Add(backupsTime)
	for _, p := range places {
		if time.Now().After(end) {
			return nil // the others come first the next time
		}
		b, err := m.backup(ctx, r, system, now(), p)
		if err != nil {
			return err
		}
		if err := keep(b); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) backup(ctx context.Context, r Runner, system string, now time.Time, p Backup) (Backed, error) {
	out := Backed{Backup: p}
	if (Watch{Path: p.Path}).Windows() != (system == "Windows") {
		out.State = "missing"
		return out, nil
	}
	fresh := now.Add(-time.Duration(p.Hours) * time.Hour).Unix()
	judge := func(last Entry, isNew bool, reason string) (Backed, error) {
		found := last.Kind != ""
		if found {
			out.Time, out.Name, out.Size = max(last.Time, 0), last.Path, last.Size
		}
		switch {
		case found && isNew: // whatever else could not be read
			out.State = "ok"
		case reason == "missing":
			out.State = "missing"
		case reason != "":
			out.State, out.Reason = "unread", reason
		case found:
			out.State = "late"
		default:
			out.State = "none"
		}
		return out, nil
	}
	if system != "Windows" && p.Kind == "files" {
		last, reason, err := m.lastOf(ctx, r, system, now, backupLook{p, true})
		switch {
		case err != nil:
			return out, err
		case last.Kind != "":
			return judge(last, true, "") // the clock of the server decides
		case reason == "too_large": // so many files, all new enough and large enough
			out.State = "ok"
			return out, nil
		case reason != "" && reason != "incomplete" && reason != "part_root":
			return judge(last, false, reason)
		}
	}
	last, reason, err := m.lastOf(ctx, r, system, now, backupLook{p, false})
	switch {
	case err != nil:
		return out, err
	case reason == "too_large" && system != "Windows" && p.Kind == "files": // but none of them is new, or it would have been found before
		out.State = "late"
		return out, nil
	}
	return judge(last, last.Time >= fresh, reason)
}

// lastOf returns the newest entry of a place, and why it may not be the
// newest. It asks for the rights of root only when a part cannot be read.
func (m *Module) lastOf(ctx context.Context, r Runner, system string, now time.Time, l backupLook) (Entry, string, error) {
	last, reason := Entry{}, "unsupported"
	for _, cmd := range m.Commands {
		partly := reason == "incomplete"
		if cmd.System != system || cmd.Each != l.Kind || cmd.After != "" && !partly && reason != "denied" {
			continue
		}
		o, err := m.orderBackup(cmd, l)
		if err != nil {
			return last, reason, err
		}
		a, err := r.Run(ctx, o)
		if err != nil {
			return last, reason, err
		}
		why := a.Reason
		if why == "" || a.some() {
			e, whole := latest(l, a.Out, now)
			if e.Kind != "" && (last.Kind == "" || e.Time > last.Time) {
				last = e
			}
			if !whole {
				why = "incomplete"
			}
			if system == "Windows" && strings.TrimSpace(a.Out) == "" { // it always ends with a dot
				why = "missing"
			}
		}
		switch {
		case !partly || why == "" || why == "too_large":
			reason = why
		case why == "needs_root": // that is what is missing for the rest
			reason = "part_root"
		}
	}
	return last, reason, nil
}

// latest reads what stat wrote; on Windows only the newest is in the answer.
func latest(l backupLook, text string, now time.Time) (last Entry, whole bool) {
	w := Watch{Path: l.Path}
	limit := now.Add(future).Unix()
	if w.Windows() {
		whole = true
		for line := range strings.Lines(text) {
			f := strings.SplitN(strings.TrimRight(line, "\r\n"), "\t", 4)
			if f[0] == "!" {
				whole = false
			}
			if len(f) != 4 {
				continue
			}
			when, err1 := strconv.ParseInt(f[1], 10, 64)
			size, err2 := strconv.ParseInt(f[2], 10, 64)
			if name, ok := within(w, f[3]); ok && err1 == nil && err2 == nil && size >= 0 {
				last = Entry{Path: visible(name), Kind: "file", Time: when, Size: size}
			}
		}
		return last, whole
	}
	list, whole := parseFolder(w, text)
	for _, e := range list {
		if e.Kind == map[string]string{"files": "file", "folders": "dir"}[l.Kind] && e.Time <= limit && (last.Kind == "" || e.Time > last.Time) && (e.Kind == "dir" || e.Size >= l.Bytes) {
			last = e
		}
	}
	return last, whole
}

// Services of the distribution that only keep a copy of a list of their own.
var ownCopies = regexp.MustCompile(`^(dpkg-db-backup|backup-(rpmdb|sysconfig)|rpmdb-.*)\.service$`)

// parseBackups lists the services of systemd that make backups by their name:
// those that run once and end, and those a timer starts.
func parseBackups(out map[string]string, _ Env) Values {
	s, ok := out["jobs"]
	if !ok {
		return Values{}
	}
	when := func(s string) int64 {
		t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", s)
		if err != nil || !strings.HasSuffix(s, " UTC") || t.Unix() <= 0 {
			return 0
		}
		return t.Unix()
	}
	rows, seen := []Row{}, map[string]bool{}
	for part := range strings.SplitSeq(strings.TrimSpace(s), "\n\n") {
		kv := map[string]string{}
		for l := range strings.Lines(part) {
			if k, v, ok := strings.Cut(strings.TrimRight(l, "\r\n"), "="); ok {
				kv[k] = v
			}
		}
		unit := kv["Id"]
		if !strings.HasSuffix(unit, ".service") || seen[unit] || kv["LoadState"] != "loaded" || ownCopies.MatchString(unit) || kv["Type"] != "oneshot" && kv["TriggeredBy"] == "" {
			continue
		}
		seen[unit] = true
		row := Row{"unit": unit, "description": kv["Description"], "result": kv["Result"]}
		start, end := when(kv["ExecMainStartTimestamp"]), when(kv["ExecMainExitTimestamp"])
		if start > 0 {
			row["started"] = start
		}
		if end > 0 {
			row["ended"] = end
		}
		row["running"] = int64(0)
		if kv["ActiveState"] == "activating" || kv["ActiveState"] == "active" && kv["Type"] != "oneshot" {
			row["running"] = int64(1)
		}
		rows = append(rows, row)
	}
	return Values{"jobs": rows}
}
