package sources

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// asker answers with fixed words where a passage contains them.
type asker struct {
	got []model.Passage
	err error
	say map[string]model.Answer
}

func (a *asker) Ask(_ context.Context, p model.Passage) ([]model.Answer, error) {
	a.got = append(a.got, p)
	if a.err != nil {
		return nil, a.err
	}
	var out []model.Answer
	for w, x := range a.say {
		if strings.Contains(p.Text, w) {
			out = append(out, x)
		}
	}
	return out, nil
}

func TestPassages(t *testing.T) {
	things := []Thing{{"hosts", 1, []string{"web01.example.com", "web01"}}, {"sites", 2, []string{"shop.example.com"}}, {"sites", 3, []string{"shop.example.com"}}, {"sites", 4, []string{"wiki.example.com"}}}
	x := NewIndex(things)
	text := `# Betrieb

Um shop.example.com kümmert sich Eva Muster aus der IT,
das wiki.example.com betreut Jonas Probe (jonas.probe@example.com).

Zuständig: Paula Regel

Der Speicher ist voll und sonst nichts weiter.

root Kranich7x

## web01

Hier läuft die Buchung der Räume für alle Schulen.

- Zuständig: Rosa Regel
- gewartet wird das jeden Montag von Tina Techno und dem Team
`
	p := Passages(x, "doc", plaintext.Clean(text, "doc"), nil)
	if len(p) != 3 {
		t.Fatalf("%d passages: %+v", len(p), p)
	}
	a := p[0]
	if !slices.Equal(a.Things, []string{"shop.example.com", "wiki.example.com"}) || len(a.Subjects[0]) != 2 || a.Subjects[1][0] != (Ref{Kind: "sites", ID: 4}) || !slices.Equal(a.Lines, []int{3, 4}) {
		t.Errorf("first: %+v", a)
	}
	items := a.Items("a.md", []model.Answer{{Thing: 1, What: "technical", Quote: "Eva Muster"}, {Thing: 2, What: "technical", Quote: "Jonas Probe"}, {Thing: 2, What: "technical", Quote: "2024 neu"}, {Thing: 3, What: "technical", Quote: "Eva Muster"}, {Thing: 2, What: "purpose", Quote: "betreut"}})
	if len(items) != 4 || items[0].Thing.ID != 2 || items[1].Thing.ID != 3 || items[0].Value.Email != "" || items[2].Value.Email != "jonas.probe@example.com" || items[2].Line != 4 || !items[2].Model || items[3].What != "purpose" {
		t.Errorf("items: %+v", items)
	}
	for _, p := range p {
		if strings.Contains(p.Text, "Kranich") || strings.Contains(p.Excerpt, "Kranich") || strings.Contains(p.Text, "Regel") {
			t.Errorf("must not be asked: %q", p.Text)
		}
	}
	if p[2].Things[0] != "web01.example.com" && p[2].Things[0] != "web01" || !strings.Contains(p[2].Text, "Tina Techno") {
		t.Errorf("below a heading: %+v", p[2])
	}
	// a comment in a configuration
	p = Passages(x, "config", "# dafür ist Tina Techno zuständig, bitte anrufen\nserver_name shop.example.com;\nlisten 80;\n", nil)
	if len(p) != 1 || p[0].Things[0] != "shop.example.com" || strings.Contains(p[0].Text, "listen") {
		t.Errorf("config: %+v", p)
	}
	// nothing is lost of a long block, and no piece is too long
	long := strings.Repeat("Um shop.example.com kümmert sich jemand mit Namen. ", 100)
	n := 0
	for _, p := range Passages(x, "doc", long, nil) {
		if len([]rune(p.Text)) > model.MaxText {
			t.Errorf("%d characters", len([]rune(p.Text)))
		}
		n += strings.Count(p.Text, "kümmert")
	}
	if n != 100 {
		t.Errorf("%d of 100 sentences", n)
	}
}

func TestAlike(t *testing.T) {
	th := &Thing{Kind: "sites", ID: 1}
	rule := []Item{{Found: Found{Thing: th, What: "contact", Value: Value{Duty: "technical", Name: "Eva Muster", Email: "eva@example.com"}}, File: "a"}}
	same := Item{Found: Found{Thing: &Thing{Kind: "sites", ID: 1}, What: "contact", Value: Value{Duty: "technical", Name: "Eva Muster"}}, File: "a", Model: true}
	other := same
	other.Value.Duty = "privacy"
	if got := more(rule, []Item{same, other, other}); len(got) != 2 {
		t.Errorf("%+v", got)
	}
}

func TestVisitModel(t *testing.T) {
	page := "Impressum\nTurnverein Musterdorf\nVertreten durch die Obfrau Eva Muster, ruft einfach an"
	thing := &Thing{Kind: "sites", ID: 7}
	p := pagePassages("www.example.com", thing, page)
	if len(p) != 1 || p[0].Things[0] != "www.example.com" || p[0].Subjects[0][0].ID != 7 {
		t.Fatalf("%+v", p)
	}
	if i := p[0].Items("x", []model.Answer{{Thing: 1, What: "business", Quote: "Eva Muster"}}); len(i) != 1 || i[0].Line != 3 {
		t.Errorf("%+v", i)
	}
}

// TestHint: what the model is spared must not be what it is there for.
func TestHint(t *testing.T) {
	for _, f := range []string{"examples.json", "control.json", "pages.json", "pages_control.json"} {
		b, err := os.ReadFile("../model/testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		var list []struct {
			Text string         `json:"text"`
			Want []model.Answer `json:"want"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			if len(e.Want) > 0 && !hint.MatchString(e.Text) {
				t.Errorf("%s: %s", f, e.Text)
			}
		}
	}
}
