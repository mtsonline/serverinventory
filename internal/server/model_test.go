package server_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/modeltest"
	"github.com/mtsonline/serverinventory/internal/sources"
)

// TestModel: what rules cannot read goes to the model, without passwords, once; its answers become suggestions with their place.
func TestModel(t *testing.T) {
	f := newField(t)
	f.texts = t.TempDir()
	dir, err := os.MkdirTemp("", "si-model")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	socket := filepath.Join(dir, "m.sock")
	f.model = model.New(socket)
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(f.texts, "docs"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.texts, "docs", "a.md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	web := f.a.add("/hosts", host("web1", "10.1.0.11"))
	f.e.exec(`INSERT INTO sites (host_id, server, name) VALUES ($1, 'nginx', 'shop.example.com'), ($1, 'nginx', 'wiki.example.com')`, web)
	const shop = "Beim Shop shop.example.com ist es so: Eva Muster hält das am Laufen, meistens.\n\n"
	const wiki = "Bei wiki.example.com ist es anders, Jonas Probe hält das am Laufen.\nPasswort: " + canary + "\n"
	write(shop + wiki)
	status := func() sources.ModelStatus {
		t.Helper()
		var m sources.ModelStatus
		f.a.must("GET", "/model", nil, &m, 200)
		return m
	}
	if m := status(); m.State != "off" {
		t.Errorf("before the start: %+v", m)
	}
	// it is set up, but does not run yet: nothing is lost
	f.start()
	f.e.wait("the model to be missed", func() bool { return status().State == "unreachable" })
	id := f.a.add("/sources", source("Doku", "folder", map[string]any{"path": "docs"}))
	f.e.wait("the source", func() bool { s := f.a.source(id); return s.State == "ok" && s.Waiting == 2 && status().Waiting == 2 })
	for _, table := range f.dump() {
		if strings.Contains(table, canary) {
			t.Errorf("the password is in the database: %.200s", table)
		}
	}
	for range 5 { // it goes away between the look and the question
		if did, err := sources.AskNext(t.Context(), f.e.pool, f.model); did || !errors.Is(err, model.ErrNotReady) {
			t.Fatalf("%t %v", did, err)
		}
	}
	if n := f.e.count(`SELECT count(*) FROM model_questions WHERE answers IS NULL AND tries=0 AND next_at <= now()`); n != 2 {
		t.Errorf("%d passages wait for it", n)
	}
	m, err := modeltest.Start(socket)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	contacts := func() string { got, _ := f.a.suggested("?what=contact"); return got }
	f.e.wait("the answers", func() bool { return f.a.source(id).Waiting == 0 })
	want := "shop.example.com contact technical Eva Muster\nwiki.example.com contact technical Jonas Probe"
	if got := contacts(); got != want {
		t.Errorf("suggestions:\n%s", got)
	}
	_, l := f.a.suggested("?what=contact")
	for _, g := range l {
		if p := g.Places[0]; !p.Model || p.File != "docs/a.md" || p.Line < 1 || !strings.Contains(p.Excerpt, "am Laufen") {
			t.Errorf("place: %+v", p)
		}
	}
	if s := status(); s.State != "ok" || s.Name != modeltest.Name || s.Seen == nil || s.Waiting != 0 {
		t.Errorf("status: %+v", s)
	}
	if n := f.e.count(`SELECT count(*) FROM model_questions WHERE places IS NOT NULL`); n != 0 {
		t.Errorf("%d passages are still in the database", n)
	}
	if strings.Contains(m.Asked(), canary) || m.Count() != 2 {
		t.Errorf("asked %d: %s", m.Count(), m.Asked())
	}
	// read again: not asked again; what is gone from the text goes; what a rule finds is not there twice
	f.a.decide("dismiss", nil, 200, l[1].ID)
	write(shop + "\n## shop.example.com\n\nBetreuer: Eva Muster\n")
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("the second reading", func() bool { return f.e.count(`SELECT count(*) FROM model_questions`) == 1 && !f.a.source(id).Reading })
	if got := contacts(); got != "shop.example.com contact technical Eva Muster" || m.Count() != 2 {
		t.Errorf("after the change (%d): %s", m.Count(), got)
	}
	if n := f.e.count(`SELECT count(*) FROM suggestion_places`); n != 2 && n != 1 {
		t.Errorf("%d places", n)
	}
	// a small change of a passage does not bring back what somebody refused
	_, l = f.a.suggested("?what=contact")
	f.a.decide("dismiss", nil, 200, l[0].ID)
	write(strings.Replace(shop, "meistens", "immer", 1))
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("the new wording", func() bool { return m.Count() == 3 && f.a.source(id).Waiting == 0 })
	if got := contacts(); got != "" {
		t.Errorf("refused, and back: %s", got)
	}
	if got, _ := f.a.suggested("?what=contact&state=dismissed"); got != "shop.example.com contact technical Eva Muster" {
		t.Errorf("dismissed: %s", got)
	}
	write("Beim Shop shop.example.com hält das niemand am Laufen.\n")
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("nobody to be left", func() bool {
		return f.e.count(`SELECT count(*) FROM suggestions WHERE what='contact'`) == 0 && m.Count() == 4
	})
	// a passage it cannot cope with does not stop the others
	m.Fail(true)
	write(wiki)
	f.a.must("POST", fmt.Sprintf("/sources/%d/read", id), nil, nil, 200)
	f.e.wait("an attempt", func() bool { return m.Count() == 5 })
	for n := 6; n <= 7; n++ {
		f.e.wait("the end of it", func() bool {
			return f.e.count(`SELECT count(*) FROM model_questions WHERE answers IS NULL AND next_at > now() + interval '7 minutes'`) == 1
		})
		f.e.exec(`UPDATE model_questions SET next_at=now() WHERE answers IS NULL`)
		f.e.wait("an attempt", func() bool { return m.Count() == n })
	}
	f.e.wait("giving up", func() bool { s := f.a.source(id); return s.Waiting == 0 && s.Unasked == 1 })
}
