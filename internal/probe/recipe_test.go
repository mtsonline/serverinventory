package probe

import (
	"encoding/json"
	"testing"
)

// TestRecipe: from what goes to an outpost it makes exactly the same order, and nothing that is not in a manifest.
func TestRecipe(t *testing.T) {
	orders := []Order{}
	for _, m := range modules {
		for _, c := range m.Commands {
			var o Order
			var err error
			switch {
			case c.Each == "":
				o, err = m.order(c.ID)
			case m.parse == nil && c.System == "Windows":
				o, err = m.orderFolder(c, Watch{Path: `C:\inetpub\wwwroot`})
			case m.parse == nil:
				o, err = m.orderFolder(c, Watch{Path: "/srv/www", Excludes: []string{"cache", "/tmp"}, Content: true})
			default:
				o, err = m.order(c.ID, "/srv/www", "/srv/x")
			}
			if err != nil {
				t.Fatalf("%s/%s: %v", m.ID, c.ID, err)
			}
			orders = append(orders, o)
		}
	}
	for _, o := range orders {
		b, err := json.Marshal(o.Recipe())
		if err != nil {
			t.Fatal(err)
		}
		var r Recipe
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		if got, ok := r.Order(); !ok || got.cmd.Run != o.cmd.Run || got.cmd.Root != o.cmd.Root {
			t.Errorf("%s: %q, want %q", b, got.cmd.Run, o.cmd.Run)
		}
	}
	good := orders[0].Recipe()
	web, err := Find("web").order("files", "/srv/www")
	if err != nil {
		t.Fatal(err)
	}
	folder := Recipe{Module: "files", Command: "sums", Watch: &Watch{Path: "/srv/$(id)"}}
	for name, change := range map[string]func() Recipe{
		"another module":  func() Recipe { r := good; r.Module = "x"; return r },
		"another command": func() Recipe { r := good; r.Command = "rm"; return r },
		"changed text":    func() Recipe { r := good; r.Sum = "0" + r.Sum[1:]; return r },
		"bad value":       func() Recipe { r := web.Recipe(); r.Values = []string{"/srv; id"}; return r },
		"other value":     func() Recipe { r := web.Recipe(); r.Values = []string{"/etc"}; return r },
		"bad folder":      func() Recipe { return folder },
	} {
		if _, ok := change().Order(); ok {
			t.Errorf("%s: accepted", name)
		}
	}
}
