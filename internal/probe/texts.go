package probe

import (
	"context"
	_ "embed"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

//go:embed modules/texts.json
var textsManifest []byte

// Texts is what stands in the text files of a folder. Lines that may tell how
// to log in somewhere are already gone: they never leave this program.
type Texts struct {
	Path string `json:"path"`
	// Reason: "" and incomplete: Files has what could be read; otherwise nothing could be read.
	Reason  string     `json:"reason"`
	Files   []TextFile `json:"files"`
	Skipped []string   `json:"skipped"` // too large or not readable
}

// TextFile is one file, cleaned.
type TextFile struct {
	Name string `json:"name"` // below the folder, with slashes
	Text string `json:"text"`
}

// MaxTextFolders of one server.
const MaxTextFolders = 20

// GoodTextFolder: the folder may be put into a command.
func GoodTextFolder(s string) bool { return Watch{Path: s}.GoodPath() }

var textReasons = []string{"", "missing", "incomplete", "denied", "failed", "timeout", "too_large", "unsupported", "no_tool"}

// Checked is what a helper sent, made safe to keep. false: it is not in order.
func (t Texts) Checked() (Texts, bool) {
	total := 0
	for i := range t.Files {
		f := &t.Files[i]
		if total += len(f.Text); len(f.Text) > plaintext.MaxFile+1024 || f.Name != visible(f.Name) || f.Name == "" {
			return t, false
		}
		f.Text = plaintext.Clean(f.Text, plaintext.KindOf(f.Name)) // a helper of another version may know less
	}
	for _, s := range t.Skipped {
		if s != visible(s) {
			return t, false
		}
	}
	good := t.Reason == "" || t.Reason == "incomplete"
	return t, slices.Contains(textReasons, t.Reason) && len(t.Files) <= plaintext.MaxFiles && len(t.Skipped) <= 4*plaintext.MaxFiles && total <= plaintext.MaxAll && (good || len(t.Files) == 0)
}

// ReadTexts reads folders with texts, with the rights of the login and never
// with those of root: who names a folder here must not get to see more.
func ReadTexts(ctx context.Context, r Runner, folders []string, keep func(Texts) error) error {
	if len(folders) == 0 {
		return nil
	}
	m := Find("texts")
	a, err := m.run(ctx, r, "uname")
	if err != nil {
		return err
	}
	system, _, _ := strings.Cut(strings.TrimSpace(a.Out), " ")
	for _, folder := range folders {
		t, err := m.texts(ctx, r, system, folder)
		if err != nil {
			return err
		}
		if err := keep(t); err != nil {
			return err
		}
	}
	return nil
}

func (m *Module) texts(ctx context.Context, r Runner, system, folder string) (Texts, error) {
	w := Watch{Path: folder}
	out := Texts{Path: folder, Reason: "unsupported", Files: []TextFile{}, Skipped: []string{}}
	if w.Windows() != (system == "Windows") {
		out.Reason = "missing"
		return out, nil
	}
	for _, cmd := range m.Commands {
		if cmd.System != system || cmd.Each == "" {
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
		if out.Reason = a.Reason; a.Reason == "" || a.some() {
			out.Files, out.Skipped = parseTexts(w, a.Out)
		}
	}
	return out, nil
}

var textLine = regexp.MustCompile(`^(.+?):(\d+):(.*)$`)

// parseTexts puts the lines of grep -Hn together to files again. A line with a
// name alone is a file that was left out.
func parseTexts(w Watch, text string) ([]TextFile, []string) {
	files, skipped := []TextFile{}, []string{}
	at := map[string]*strings.Builder{}
	order := []string{}
	total := 0
	inside := func(full string) (string, bool) {
		name, ok := strings.CutPrefix(full, w.Path+w.separator())
		name = strings.ReplaceAll(name, w.separator(), "/")
		return name, ok && name == visible(name) && path.Clean(name) == name
	}
	for l := range strings.Lines(text) {
		l = strings.TrimRight(l, "\r\n")
		m := textLine.FindStringSubmatch(l)
		if m == nil {
			if name, ok := inside(l); ok && plaintext.Wanted(name) {
				skipped = append(skipped, name)
			}
			continue
		}
		name, ok := inside(m[1])
		if !ok || !plaintext.Wanted(name) {
			continue
		}
		b := at[name]
		if b == nil {
			b = &strings.Builder{}
			at[name] = b
			order = append(order, name)
		}
		b.WriteString(m[3] + "\n")
	}
	for _, name := range order {
		t, ok := plaintext.Text([]byte(at[name].String()))
		if total += len(t); !ok || len(files) >= plaintext.MaxFiles || total > plaintext.MaxAll {
			if len(skipped) < 4*plaintext.MaxFiles {
				skipped = append(skipped, name)
			}
			continue
		}
		files = append(files, TextFile{name, plaintext.Clean(t, plaintext.KindOf(name))})
	}
	return files, skipped
}
