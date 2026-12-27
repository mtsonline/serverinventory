package folders

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"encoding/json"
	"maps"
	"slices"

	"github.com/mtsonline/serverinventory/internal/probe"
)

// pack makes the entries small for the database, in the order of their paths.
func pack(list []probe.Entry) ([]byte, error) {
	list = slices.SortedFunc(slices.Values(list), func(a, b probe.Entry) int { return cmp.Compare(a.Path, b.Path) })
	if list == nil {
		list = []probe.Entry{}
	}
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if err := json.NewEncoder(z).Encode(list); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// state is what is in a folder, by path.
type state map[string]probe.Entry

func unpack(b []byte) (state, error) {
	z, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	var list []probe.Entry
	if err := json.NewDecoder(z).Decode(&list); err != nil {
		return nil, err
	}
	return stateOf(list), nil
}

func stateOf(list []probe.Entry) state {
	s := make(state, len(list))
	for _, e := range list {
		s[e.Path] = e
	}
	return s
}

func (s state) pack() ([]byte, error) { return pack(slices.Collect(maps.Values(s))) }

// without leaves out what the exclusions take away.
func (s state) without(w probe.Watch) state {
	if len(w.Excludes) == 0 {
		return s
	}
	excluded := w.Excluded()
	out := make(state, len(s))
	for p, e := range s {
		if !excluded(p) {
			out[p] = e
		}
	}
	return out
}

// difference between the state to compare with and the latest one.
type difference struct {
	Path     string
	Kind     string   // new, changed, gone
	What     []string // of a change: kind, content, mode, owner
	Old, New *probe.Entry
}

// compare finds what is different. When the folder itself came or went, that
// is the one difference, not each file in it.
func compare(base, now state) []difference {
	old, had := base[""]
	is, have := now[""]
	switch {
	case had && !have:
		return []difference{{Kind: "gone", Old: &old}}
	case !had && have:
		return []difference{{Kind: "new", New: &is}}
	}
	out := []difference{}
	for p, b := range base {
		n, ok := now[p]
		if !ok {
			out = append(out, difference{Path: p, Kind: "gone", Old: &b})
		} else if what := changed(b, n); len(what) > 0 {
			out = append(out, difference{Path: p, Kind: "changed", What: what, Old: &b, New: &n})
		}
	}
	for p, n := range now {
		if _, ok := base[p]; !ok {
			out = append(out, difference{Path: p, Kind: "new", New: &n})
		}
	}
	slices.SortFunc(out, func(a, b difference) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

func changed(a, b probe.Entry) []string {
	if a.Kind != b.Kind {
		return []string{"kind"}
	}
	what := []string{}
	if a.Kind != "dir" { // when something in it comes or goes, that is told of itself
		same := a.Size == b.Size && a.Time == b.Time
		if a.Sum != "" && b.Sum != "" { // only a new time is no change
			same = a.Sum == b.Sum
		}
		if !same {
			what = append(what, "content")
		}
	}
	if a.Mode != b.Mode {
		what = append(what, "mode")
	}
	if a.IDs != b.IDs || a.IDs == "" && a.Owner != b.Owner {
		what = append(what, "owner")
	}
	return what
}

// learn adds to the state to compare with what is only known now: the
// checksum of a file that has not changed, and the time of one that was only
// touched. true: there was something.
func (s state) learn(now state) bool {
	any := false
	for p, b := range s {
		n, ok := now[p]
		if !ok || b == n || n.Sum == "" || len(changed(b, n)) > 0 {
			continue
		}
		b.Sum, b.Time = n.Sum, n.Time
		if b != s[p] {
			s[p], any = b, true
		}
	}
	return any
}
