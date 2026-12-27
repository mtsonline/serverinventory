package folders

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/probe"
)

func file(path string, size, when int64, sum string) probe.Entry {
	return probe.Entry{Path: path, Kind: "file", Mode: "0644", Owner: "root:root", IDs: "0:0", Size: size, Time: when, Sum: sum}
}

func said(list []difference) string {
	out := []string{}
	for _, d := range list {
		out = append(out, strings.TrimSpace(fmt.Sprintf("%s %s %s", d.Path, d.Kind, strings.Join(d.What, "+"))))
	}
	return strings.Join(out, ", ")
}

func TestCompare(t *testing.T) {
	root := probe.Entry{Kind: "dir", Mode: "0755", Owner: "root:root", IDs: "0:0", Time: 1}
	touched := root
	touched.Time = 2 // a folder gets a new time with every file in it
	mode, owner, renamed, link := file("a", 1, 1, "x"), file("a", 1, 1, "x"), file("a", 1, 1, "x"), file("a", 1, 1, "x")
	mode.Mode, owner.Owner, owner.IDs, renamed.Owner, link.Kind = "0666", "www:www", "33:33", "admin:admin", "link"
	both := mode
	both.Sum = "y"
	one := func(e probe.Entry) state { return stateOf([]probe.Entry{root, e}) }
	base := one(file("a", 1, 1, "x"))
	for name, x := range map[string]struct {
		base, now state
		want      string
	}{
		"nothing":                 {base, stateOf([]probe.Entry{touched, file("a", 1, 1, "x")}), ""},
		"only touched":            {base, one(file("a", 1, 9, "x")), ""},
		"same size and time":      {base, one(file("a", 1, 1, "y")), "a changed content"},
		"without checksum":        {base, one(file("a", 1, 1, "")), ""},
		"without checksum, time":  {base, one(file("a", 1, 2, "")), "a changed content"},
		"without checksum, size":  {base, one(file("a", 2, 1, "")), "a changed content"},
		"rights":                  {base, one(mode), "a changed mode"},
		"owner":                   {base, one(owner), "a changed owner"},
		"only the name of owner":  {base, one(renamed), ""},
		"file to link":            {base, one(link), "a changed kind"},
		"content and rights":      {base, one(both), "a changed content+mode"},
		"new and gone":            {base, one(file("b", 1, 1, "x")), "a gone, b new"},
		"the folder is gone":      {base, state{}, "gone"},
		"the folder is new":       {state{}, base, "new"},
		"there never was one":     {state{}, state{}, ""},
		"unclear names stay so":   {one(probe.Entry{Path: "a", Kind: "unclear"}), one(probe.Entry{Path: "a", Kind: "unclear"}), ""},
		"unclear since yesterday": {base, one(probe.Entry{Path: "a", Kind: "unclear"}), "a changed kind"},
	} {
		if got := said(compare(x.base, x.now)); got != x.want {
			t.Errorf("%s: %q, want %q", name, got, x.want)
		}
	}
}

func TestLearn(t *testing.T) {
	base := stateOf([]probe.Entry{file("a", 1, 1, ""), file("b", 1, 1, "x"), file("c", 1, 1, "x")})
	if !base.learn(stateOf([]probe.Entry{file("a", 1, 1, "s"), file("b", 1, 7, "x"), file("c", 1, 7, "y")})) {
		t.Fatal("nothing learnt")
	}
	if base["a"].Sum != "s" || base["b"].Time != 7 || base["c"] != file("c", 1, 1, "x") {
		t.Errorf("%v", base)
	}
	if base.learn(base) {
		t.Error("again")
	}
}

func TestPack(t *testing.T) {
	s := stateOf([]probe.Entry{file("ä/b", 1, -2, "x"), {Kind: "dir"}})
	b, err := s.pack()
	if err != nil {
		t.Fatal(err)
	}
	again, err := unpack(b)
	if err != nil || len(again) != 2 || again["ä/b"] != s["ä/b"] {
		t.Fatalf("%v %v", again, err)
	}
	if b, err = (state{}).pack(); err != nil {
		t.Fatal(err)
	}
	if again, err = unpack(b); err != nil || len(again) != 0 {
		t.Fatalf("%v %v", again, err)
	}
	if _, err := unpack([]byte("x")); err == nil {
		t.Error("rubbish")
	}
}
