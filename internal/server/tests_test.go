package server_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/sources"
)

// TestTestSystems: what is marked, or stands on something marked, is left out of data protection.
func TestTestSystems(t *testing.T) {
	f := protect(t)
	a := f.a
	mark := func(kind string, test any, want int, ids ...int64) {
		t.Helper()
		a.must("POST", "/"+kind+"/test", map[string]any{"ids": ids, "test": test}, nil, want)
	}
	seen := func(when, want string) { // websites, applications, containers and servers of the overview
		t.Helper()
		got := []string{}
		for _, kind := range privacy.Kinds {
			var p privacy.Page
			a.must("GET", "/privacy?kind="+kind, nil, &p, 200)
			for _, x := range p.Items {
				if got = append(got, x.Name); x.Test {
					t.Errorf("%s: %s is a test system", when, x.Name)
				}
			}
			var n inventory.Shares
			if a.must("GET", "/privacy/counts?by=personal&kind="+kind, nil, &n, 200); n.Total != p.Total {
				t.Errorf("%s: %d counted, %d listed", when, n.Total, p.Total)
			}
		}
		if s := strings.Join(got, " "); s != want {
			t.Errorf("%s: %s, want %s", when, s, want)
		}
	}
	seen("nothing marked", "blog.example.com shop.example.com MariaDB kiste db web")

	// one website, then its whole server with an exception, then the container
	mark("sites", true, 200, f.blog)
	seen("one website", "shop.example.com MariaDB kiste db web")
	mark("sites", nil, 200, f.blog)
	mark("hosts", true, 200, f.web)
	seen("a server with all on it", "MariaDB db")
	mark("sites", false, 200, f.blog)
	seen("but not this website", "blog.example.com MariaDB db")
	mark("containers", false, 200, f.box)
	seen("the container and what is in it", "blog.example.com shop.example.com MariaDB kiste db")
	mark("hosts", false, 200, f.web)
	mark("containers", true, 200, f.box)
	seen("only the container", "blog.example.com MariaDB db web")

	// the lists of the inventory show it and can be filtered
	for q, want := range map[string]string{"?test=yes": "shop.example.com", "?test=no": "blog.example.com"} {
		if got := a.itemNames("sites", q); got != want {
			t.Errorf("%s: %s", q, got)
		}
	}
	shop := a.sites("?q=shop")[0]
	if blog := a.sites("?q=blog")[0]; !shop.Test || shop.TestOwn != nil || blog.Test || blog.TestOwn == nil || *blog.TestOwn {
		t.Errorf("%+v %+v", shop, blog)
	}
	mark("hosts", true, 200, f.db)
	var hosts inventory.Page
	if a.must("GET", "/hosts?test=yes", nil, &hosts, 200); hosts.Total != 1 || hosts.Hosts[0].Name != "db" || !hosts.Hosts[0].Test {
		t.Errorf("%+v", hosts)
	}
	for _, at := range []string{"/hosts", "/sites", "/apps", "/containers"} {
		var n inventory.Shares
		if a.must("GET", at+"/counts?by=test", nil, &n, 200); len(n.Items) == 0 || n.Items[0].Value != "yes" && n.Items[0].Value != "no" {
			t.Errorf("%s: %+v", at, n)
		}
		a.must("GET", at+"?test=perhaps", nil, nil, 400)
	}
	a.must("GET", "/privacy?test=no", nil, nil, 400)

	// they can be looked at, and the page of one says why it is not in the overview
	var p privacy.Page
	if a.must("GET", "/privacy?test=yes", nil, &p, 200); p.Total != 1 || p.Items[0].Name != "shop.example.com" || !p.Items[0].Test {
		t.Errorf("%+v", p)
	}
	if !a.thing("sites", f.shop).Thing.Test || a.thing("sites", f.blog).Thing.Test {
		t.Error("detail")
	}

	// neither in the records of processing nor in the table, only their number
	a.says("sites", map[string]any{"personal": "yes", "purpose": "Verkauf"}, 200, f.shop)
	a.must("PUT", "/privacy/settings", privacy.Settings{On: true}, nil, 200)
	if r := a.records(); len(r.Activities) != 0 || counted(r.Tests) != "sites:1 apps:1 containers:1 hosts:1" || counted(r.Open) != "sites:1 hosts:1" {
		t.Errorf("%+v", r)
	}
	r, err := a.hc.Get(f.srv.URL + "/api/v1/privacy/export.csv")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	_ = r.Body.Close()
	if r.StatusCode != 200 || strings.Contains(string(b), "shop.example.com") || !strings.Contains(string(b), "blog.example.com") {
		t.Errorf("%d %s", r.StatusCode, b)
	}

	// suggestions for it only on its own page
	f.exec(`INSERT INTO suggestions (site_id, what, value, key) VALUES ($1, 'purpose', '{"text":"Shop"}', 'a'), ($2, 'purpose', '{"text":"Blog"}', 'b')`, f.shop, f.blog)
	for q, want := range map[string]int{"": 1, fmt.Sprintf("?site=%d", f.shop): 1, fmt.Sprintf("?host=%d", f.web): 2} {
		var g sources.Page
		if a.must("GET", "/suggestions"+q, nil, &g, 200); g.Total != want || q == "" && g.Suggestions[0].Name != "blog.example.com" {
			t.Errorf("suggestions%s: %+v", q, g)
		}
	}

	// who may change only one server changes nothing on another, not even together with their own
	olga := f.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", f.db), "inventory.view", "inventory.edit")
	olga.must("POST", "/hosts/test", map[string]any{"ids": []int64{f.db, f.web}, "test": false}, nil, 404)
	olga.must("POST", "/sites/test", map[string]any{"ids": []int64{f.blog}, "test": true}, nil, 404)
	olga.must("POST", "/apps/test", map[string]any{"ids": []int64{f.app}, "test": true}, nil, 200)
	// rights, all or none, and the change log
	mark("hosts", nil, 400, f.web)
	mark("sites", true, 400)
	mark("sites", true, 404, f.blog, 999999)
	if a.sites("?q=blog")[0].Test {
		t.Error("half of it was done")
	}
	see := f.member(a, "sieht@example.com", "", "inventory.view", "privacy.view", "privacy.edit")
	see.must("POST", "/sites/test", map[string]any{"ids": []int64{f.blog}, "test": true}, nil, 403)
	n := f.count(`SELECT count(*) FROM audit_log WHERE action='test.save'`)
	mark("sites", false, 200, f.blog) // as it is
	if f.count(`SELECT count(*) FROM audit_log WHERE action='test.save'`) != n || n != 9 {
		t.Errorf("%d entries in the change log", n)
	}
}
