package probe

import (
	"context"
	_ "embed"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed modules/files.json
var filesManifest []byte

// Watch is a folder whose files are compared with an earlier state.
type Watch struct {
	Path string `json:"path"`
	// Excludes: with a slash at the beginning a path inside the folder,
	// otherwise a name at any depth. * stands for any characters.
	Excludes []string `json:"excludes"`
	Content  bool     `json:"content"` // with checksums
}

const (
	// MaxEntries of one folder.
	MaxEntries = 50_000
	// MaxExcludes of one folder.
	MaxExcludes = 30

	foldersTime = 9 * time.Minute // for all folders of a check
	maxName     = 1000            // characters of a path inside of a folder
)

var (
	windowsFolder  = regexp.MustCompile(`^[A-Za-z]:(\\[A-Za-z0-9._()@+-]([A-Za-z0-9 ._()@+-]*[A-Za-z0-9_()@+-])?)+$`)
	unixExclude    = regexp.MustCompile(`^(/[A-Za-z0-9._@+*-]+)+$|^[A-Za-z0-9._@+*][A-Za-z0-9._@+*-]*$`)
	windowsExclude = regexp.MustCompile(`^(/[A-Za-z0-9 ._()@+*-]+)+$|^[A-Za-z0-9._()@+*][A-Za-z0-9 ._()@+*-]*$`)
)

// Windows: the folder is one of Windows.
func (w Watch) Windows() bool { return !strings.HasPrefix(w.Path, "/") }

// GoodPath: the folder may be put into a command.
func (w Watch) GoodPath() bool {
	if w.Windows() {
		return len(w.Path) <= 200 && windowsFolder.MatchString(w.Path)
	}
	return len(w.Path) <= 200 && pathValue.MatchString(w.Path) && !slices.ContainsFunc(strings.Split(w.Path[1:], "/"), func(s string) bool { return s == "" || s == "." || s == ".." })
}

// GoodExclude: this exclusion may be put into a command.
func (w Watch) GoodExclude(s string) bool {
	form := unixExclude
	if w.Windows() {
		form = windowsExclude
	}
	return len(s) <= 100 && form.MatchString(s) && strings.Trim(s, "/*") != "" && !slices.ContainsFunc(strings.Split(s, "/"), func(s string) bool { return s == "." || s == ".." })
}

// Good: all of it may be put into a command.
func (w Watch) Good() bool {
	return w.GoodPath() && len(w.Excludes) <= MaxExcludes && !slices.ContainsFunc(w.Excludes, func(s string) bool { return !w.GoodExclude(s) })
}

// separator between folders.
func (w Watch) separator() string {
	if w.Windows() {
		return `\`
	}
	return "/"
}

// inside turns an exclusion with a slash into a path of the host.
func (w Watch) inside(s string) string { return w.Path + strings.ReplaceAll(s, "/", w.separator()) }

// Excluded says whether a path inside of the folder is left out, like the command does it.
func (w Watch) Excluded() func(name string) bool {
	paths, names := []*regexp.Regexp{}, []*regexp.Regexp{}
	for _, s := range w.Excludes {
		into := &names
		if strings.HasPrefix(s, "/") {
			s, into = strings.ReplaceAll(s[1:], "/", w.separator()), &paths
		}
		form := "(?s)^" + strings.ReplaceAll(regexp.QuoteMeta(s), `\*`, ".*") + "$"
		if w.Windows() {
			form = "(?i)" + form
		}
		*into = append(*into, regexp.MustCompile(form))
	}
	return func(name string) bool {
		if name == "" || len(w.Excludes) == 0 {
			return false
		}
		at := ""
		for _, part := range strings.Split(name, w.separator()) { // what is below something left out is not read either
			at += part
			if slices.ContainsFunc(names, func(r *regexp.Regexp) bool { return r.MatchString(part) }) || slices.ContainsFunc(paths, func(r *regexp.Regexp) bool { return r.MatchString(at) }) {
				return true
			}
			at += w.separator()
		}
		return false
	}
}

// Entry is one file or folder inside of a watched folder.
type Entry struct {
	Path  string `json:"p"`           // inside of the folder; "" is the folder itself
	Kind  string `json:"k"`           // file, dir, link, other, unclear (two answers for the same name)
	Mode  string `json:"m,omitempty"` // "0644"; on Windows the list of rights
	Owner string `json:"o,omitempty"` // "www-data:www-data"
	IDs   string `json:"i,omitempty"` // "33:33"
	Size  int64  `json:"s,omitempty"`
	Time  int64  `json:"t,omitempty"` // of the last change, in seconds
	Sum   string `json:"h,omitempty"` // SHA-256; "" = not read
}

// Folder is what was read of a watched folder.
type Folder struct {
	Path string `json:"path"`
	// Reason: "" all was read; missing: there is no such folder; incomplete
	// and part_root: a part is in Entries; otherwise nothing could be read.
	Reason  string  `json:"reason"`
	Entries []Entry `json:"entries"`
}

// Partly: some of it could be read.
func (f Folder) Partly() bool { return f.Reason == "incomplete" || f.Reason == "part_root" }

var folderReasons = []string{"", "missing", "incomplete", "part_root", "needs_root", "denied", "failed", "timeout", "too_large", "unsupported", "no_tool"}

var (
	sumForm  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	modeForm = regexp.MustCompile(`^[0-7]{4}$`)
	idsForm  = regexp.MustCompile(`^\d{1,10}:\d{1,10}$`)
)

// Checked is a folder as a helper sent it, made safe to keep. false: it is not in order.
func (f Folder) Checked() (Folder, bool) {
	if !slices.Contains(folderReasons, f.Reason) || len(f.Entries) > MaxEntries || (f.Reason == "" || f.Partly()) != (len(f.Entries) > 0) {
		return f, false
	}
	windows := Watch{Path: f.Path}.Windows()
	seen := make(map[string]bool, len(f.Entries))
	for i := range f.Entries {
		e := &f.Entries[i]
		if seen[e.Path] || e.Path != visible(e.Path) || !slices.Contains([]string{"file", "dir", "link", "other", "unclear"}, e.Kind) || e.Size < 0 ||
			e.Sum != "" && !sumForm.MatchString(e.Sum) || e.IDs != "" && !idsForm.MatchString(e.IDs) || e.Owner != Clean(e.Owner, 200) ||
			!windows && e.Mode != "" && !modeForm.MatchString(e.Mode) || e.Mode != Clean(e.Mode, 2000) {
			return f, false
		}
		seen[e.Path] = true
	}
	return f, true
}

// visible writes the name of a file so that nothing in it can hide or do harm.
func visible(s string) string {
	b := strings.Builder{}
	n := 0
	for i, r := range s {
		if n++; n > maxName {
			return b.String() + "…"
		}
		switch _, size := utf8.DecodeRuneInString(s[i:]); {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// orderFolder is order for a watched folder with its exclusions.
func (m *Module) orderFolder(cmd Command, w Watch) (Order, error) {
	if !w.Good() || w.Windows() != (cmd.System == "Windows") {
		return Order{}, fmt.Errorf("probe: command %s/%s: bad folder", m.ID, cmd.ID)
	}
	skip, paths, names := "", []string{}, []string{}
	for _, s := range w.Excludes {
		if strings.HasPrefix(s, "/") {
			skip += "-path '" + w.inside(s) + "' -prune -o "
			paths = append(paths, "'"+w.inside(s)+"'")
		} else {
			skip += "-name '" + s + "' -prune -o "
			names = append(names, "'"+s+"'")
		}
	}
	cmd.Run = strings.NewReplacer("{each}", w.Path, "{skip} ", skip, "{paths}", strings.Join(paths, ","), "{names}", strings.Join(names, ",")).Replace(cmd.Run)
	return Order{cmd: cmd, module: m.ID, watch: &w}, nil
}

// ReadFolders reads watched folders, one after the other. Which command it is
// follows from the system, the rights and whether checksums are wanted.
func ReadFolders(ctx context.Context, r Runner, watches []Watch, keep func(Folder) error) error {
	if len(watches) == 0 {
		return nil
	}
	m := Find("files")
	a, err := m.run(ctx, r, "uname")
	if err != nil {
		return err
	}
	system, _, _ := strings.Cut(strings.TrimSpace(a.Out), " ")
	end := time.Now().Add(foldersTime)
	for _, w := range watches {
		if time.Now().After(end) {
			return nil // the others come first the next time
		}
		f, err := m.folder(ctx, r, system, w)
		if err != nil {
			return err
		}
		if err := keep(f); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) folder(ctx context.Context, r Runner, system string, w Watch) (Folder, error) {
	out := Folder{Path: w.Path, Reason: "unsupported", Entries: []Entry{}}
	if w.Windows() != (system == "Windows") {
		out.Reason = "missing"
		return out, nil
	}
	list := "plain"
	if w.Content {
		list = "sums"
	}
	for _, cmd := range m.Commands {
		if cmd.System != system || cmd.Each != list || cmd.After != "" && !out.Partly() && out.Reason != "denied" {
			continue
		}
		o, err := m.orderFolder(cmd, w)
		if err != nil {
			return out, err
		}
		a, err := r.Run(ctx, o)
		if err != nil {
			return out, err
		}
		if a.Reason == "" || a.some() {
			entries, whole := parseFolder(w, a.Out)
			switch {
			case len(entries) > MaxEntries:
				return Folder{Path: w.Path, Reason: "too_large", Entries: []Entry{}}, nil
			case len(entries) == 0 && w.Windows() && whole:
				a.Reason = "missing"
			case len(entries) == 0:
				a.Reason = "failed"
			case !whole:
				a.Reason = "incomplete"
			}
			if len(entries) > 0 {
				out.Entries, out.Reason = entries, a.Reason
				continue
			}
		}
		switch {
		case cmd.After == "":
			out.Reason = a.Reason
		case a.Reason == "needs_root" && out.Partly(): // that is what is missing for the rest
			out.Reason = "part_root"
		case !out.Partly(): // without rights for root it stays with what the first one said
			if a.Reason != "needs_root" {
				out.Reason = a.Reason
			}
		}
	}
	return out, nil
}

var (
	statLine = regexp.MustCompile(`^([0-9a-f]{1,8}) (\d+:\d+) (\d+) (-?\d+) (.*)$`)
	hashLine = regexp.MustCompile(`^(\\?)([0-9a-f]{64}) [ *]?(.+)$`)
	unescape = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\r`, "\r")
)

// parseFolder reads what stat and sha256sum wrote. whole: nothing in it said
// that something could not be read. Two different answers for one name are
// possible when a file name has a line break in it: then it counts as unclear.
func parseFolder(w Watch, text string) (list []Entry, whole bool) {
	at, sums := map[string]int{}, map[string]string{}
	excluded := w.Excluded()
	add := func(e Entry) {
		if excluded(e.Path) {
			return
		}
		e.Path, e.Owner = visible(e.Path), Clean(e.Owner, 200)
		if i, ok := at[e.Path]; !ok {
			at[e.Path] = len(list)
			list = append(list, e)
		} else if list[i] != e {
			list[i] = Entry{Path: e.Path, Kind: "unclear"}
		}
	}
	whole = true
	if w.Windows() {
		for l := range strings.Lines(text) {
			f := strings.Split(strings.TrimRight(l, "\r\n"), "\t")
			if f[0] == "!" {
				whole = false
				continue
			}
			if len(f) != 7 {
				continue
			}
			name, ok := within(w, f[6])
			size, err1 := strconv.ParseInt(f[1], 10, 64)
			when, err2 := strconv.ParseInt(f[2], 10, 64)
			if !ok || err1 != nil || err2 != nil || !slices.Contains([]string{"file", "dir", "link"}, f[0]) {
				continue
			}
			sum := strings.ToLower(f[5])
			if !sumForm.MatchString(sum) {
				sum = ""
			}
			add(Entry{Path: name, Kind: f[0], Size: size, Time: when, Owner: f[3], Mode: Clean(f[4], 2000), Sum: sum})
		}
		return list, whole
	}
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\n")
		if f := hashLine.FindStringSubmatch(l); f != nil {
			if f[1] != "" {
				f[3] = unescape.Replace(f[3])
			}
			if name, ok := within(w, f[3]); ok {
				if was, ok := sums[visible(name)]; ok && was != f[2] {
					f[2] = "unclear"
				}
				sums[visible(name)] = f[2]
			}
			continue
		}
		f := statLine.FindStringSubmatch(l)
		if f == nil {
			continue
		}
		i := strings.Index(f[5], " "+w.Path)
		if i < 0 {
			continue
		}
		name, ok := within(w, f[5][i+1:])
		mode, err1 := strconv.ParseUint(f[1], 16, 32)
		size, err2 := strconv.ParseInt(f[3], 10, 64)
		when, err3 := strconv.ParseInt(f[4], 10, 64)
		if !ok || err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		kind := map[uint64]string{0o100000: "file", 0o040000: "dir", 0o120000: "link"}[mode&0o170000]
		if kind == "" {
			kind = "other"
		}
		if kind == "dir" {
			size = 0 // says nothing about what is inside
		}
		add(Entry{Path: name, Kind: kind, Mode: fmt.Sprintf("%04o", mode&0o7777), Owner: f[5][:i], IDs: f[2], Size: size, Time: when})
	}
	for name, sum := range sums {
		if i, ok := at[name]; ok {
			if sum == "unclear" || list[i].Kind != "file" {
				list[i] = Entry{Path: name, Kind: "unclear"}
			} else {
				list[i].Sum = sum
			}
		}
	}
	return list, whole
}

// within returns the path inside of the folder.
func within(w Watch, full string) (string, bool) {
	if len(full) < len(w.Path) || full[:len(w.Path)] != w.Path && !(w.Windows() && strings.EqualFold(full[:len(w.Path)], w.Path)) {
		return "", false
	}
	rest := full[len(w.Path):]
	if rest == "" {
		return "", true
	}
	return strings.CutPrefix(rest, w.separator())
}
