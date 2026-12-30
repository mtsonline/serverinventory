package sources

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mtsonline/serverinventory/internal/model"
	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// Asker is the model.
type Asker interface {
	Ask(ctx context.Context, p model.Passage) ([]model.Answer, error)
}

// Subject is what one numbered thing of a passage stands for: a name can mean
// several things, such as a website with and without TLS.
type Subject []Ref

// Passage is running text for the model, with what is needed to make
// suggestions of its answer.
type Passage struct {
	model.Passage
	Subjects []Subject `json:"subjects"`
	Lines    []int     `json:"lines"` // of the file, for each line of the text
	Excerpt  string    `json:"excerpt"`
}

// Key: the same passage is asked only once, also after a change of the model.
func (p *Passage) Key() []byte {
	return sum(strings.Join(append([]string{model.Version, p.Text}, p.Things...), "\x1f"))
}

const minAsked = 15 // letters besides names

// hint: words without which a passage says nothing the model looks for. Wide
// on purpose, and two words like a name are enough; it only spares the model what is plainly something else.
var hint = regexp.MustCompile(`(?i:zuständ|verantwort|kümmer|betreu|betreib|betrieb|gehör|gehost|hosting|ansprech|kontakt|wend|frag|meld|ruf|hilft|schaut|macht|hält|halt|lauf|richtige|fällt|pfleg|wart|admin|technik|leit|eigent|inhaber|übernomm|übernimmt|vertret|` +
	`zweck|dient|dafür|für d|für uns|nutz|verwend|läuft|liegt bei|verwalt|zeigt|speicher|sammel|verkauf|verschick|buch|bestell|reserve|produktion|test|lösch|aufbewahr|aufgehoben|heben|entfernt|verschwind|datenschutz|` +
	`respons|owne|own|belong|contact|ask|call|write to|reach|look|maint|care|charge|run|operat|manage|team|handle|keep|kept|host|purpose|used|use|serve|store|hold|collect|sell|send|delete|remov|wipe|retain|disappear|privacy|data protection|backup|sicher)|\p{Lu}\p{Ll}+ \p{Lu}\p{Ll}+`)

// Passages returns the running text of a cleaned file that says something about
// known things. What has a label is left to the rules.
func Passages(x Index, kind, cleaned string, at []*Thing) []Passage {
	t := newText(x, kind, cleaned)
	var out []Passage
	for i := 0; i < len(t.lines); i++ {
		if strings.TrimSpace(t.lines[i]) == "" || t.level[i] > 0 || plaintext.Underline.MatchString(t.lines[i]) {
			continue
		}
		from, to := t.block(i, 0)
		i = to
		var body []string
		var lines []int
		var g group
		for j := from; j <= to; j++ {
			l := t.lines[j]
			if kind == "config" {
				m := comment.FindString(l)
				if m == "" {
					g.add(x, l) // what the comment stands beside
					continue
				}
				l = l[len(m):]
			}
			g.add(x, l)
			if l == plaintext.Gap || strings.Count(l, "|") > 1 || t.read(j) || plaintext.Fence.MatchString(l) {
				continue
			}
			body, lines = append(body, unmarked(strings.TrimLeft(strings.TrimSpace(l), "-*+>#/ \t"))), append(lines, j+1)
		}
		if len(g.names) == 0 && kind != "config" {
			if about := t.about(from, at); len(about) > 0 {
				g.put(about[0].Names[0], about)
			}
		}
		if len(g.names) == 0 || len(g.names) > model.MaxThings {
			continue
		}
		out = append(out, t.parts(g, body, lines)...)
	}
	return out
}

// parts cuts a long block between lines or sentences.
func (t *text) parts(g group, body []string, lines []int) []Passage {
	var out []Passage
	var part []string
	var at []int
	size := 0
	flush := func() {
		s := strings.Join(part, "\n")
		letters := 0
		for _, r := range name.ReplaceAllStringFunc(s, func(w string) string {
			if strings.Contains(w, ".") {
				return ""
			}
			return w
		}) {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters >= minAsked && hint.MatchString(s) {
			out = append(out, Passage{model.Passage{Things: g.names, Text: s}, g.subjects(), at, t.excerpt(at[0]-1, at[len(at)-1]-1)})
		}
		part, at, size = nil, nil, 0
	}
	for i, l := range body {
		for _, l := range sentences(l) {
			n := utf8.RuneCountInString(l) + 1
			if size+n > model.MaxText && size > 0 {
				flush()
			}
			part, at, size = append(part, l), append(at, lines[i]), size+n
		}
	}
	if size > 0 {
		flush()
	}
	return out
}

// sentences cuts a line that is longer than a passage may be.
func sentences(l string) []string {
	r := []rune(l)
	var out []string
	for len(r) >= model.MaxText {
		n := model.MaxText - 1
		for i := n - 1; i > model.MaxText/2; i-- {
			if r[i] == ' ' && strings.ContainsRune(".!?;", r[i-1]) {
				n = i
				break
			}
		}
		out, r = append(out, strings.TrimSpace(string(r[:n]))), r[n:]
	}
	return append(out, strings.TrimSpace(string(r)))
}

// group collects the names in a block with what they mean.
type group struct {
	names  []string
	things [][]*Thing
}

func (g *group) put(n string, things []*Thing) {
	for i, have := range g.things {
		if slices.Equal(have, things) { // another name for the same
			if !strings.Contains(g.names[i], n) && len(g.names[i]) < 200 {
				g.names[i] += " (" + n + ")"
			}
			return
		}
	}
	g.names, g.things = append(g.names, n), append(g.things, things)
}

func (g *group) add(x Index, line string) {
	x.each(line, func(word string, things []*Thing) { g.put(word, things) })
}

func (g *group) subjects() []Subject {
	out := make([]Subject, len(g.things))
	for i, l := range g.things {
		for _, t := range l {
			out[i] = append(out[i], Ref{Kind: t.Kind, ID: t.ID})
		}
	}
	return out
}

// Items makes statements of the answers of the model, as strict as with rules:
// a contact has to look like one.
func (p *Passage) Items(file string, answers []model.Answer) []Item {
	var out []Item
	for _, a := range answers {
		if a.Thing < 1 || a.Thing > len(p.Subjects) {
			continue
		}
		var what string
		var v Value
		switch a.What {
		case "technical", "business", "privacy":
			who, ok := p.who(a.What, a.Quote)
			if !ok {
				continue
			}
			what, v = "contact", who
		case "processor":
			if !looksNamed(a.Quote) {
				continue
			}
			what, v = "processor", Value{Name: a.Quote}
		case "purpose", "retention":
			what, v = a.What, Value{Text: a.Quote}
		default:
			continue
		}
		for _, r := range p.Subjects[a.Thing-1] {
			i := Item{Found: Found{Thing: &Thing{Kind: r.Kind, ID: r.ID}, What: what, Value: v, Line: p.line(a.Quote), Excerpt: p.Excerpt}, File: file, Verified: true, Model: true}
			if !slices.ContainsFunc(out, func(o Item) bool {
				return *sameThing(o) == *sameThing(i) && o.Value.Key(what) == v.Key(what) && o.What == what
			}) {
				out = append(out, i)
			}
		}
	}
	return out
}

func sameThing(i Item) *Ref { return &Ref{Kind: i.Thing.Kind, ID: i.Thing.ID} }

// looksNamed: a name begins with a capital letter and is short.
func looksNamed(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return unicode.IsUpper(r) && len(strings.Fields(s)) <= 7 && len(s) <= 100
}

// who makes a contact of a quote. Its mail address and telephone number are
// taken from the passage where only they can be meant.
func (p *Passage) who(duty, quote string) (Value, bool) {
	var v Value
	if c := contacts(kindOfLabel{duty: duty}, quote); len(c) == 1 {
		v = c[0]
	} else if len(c) == 0 && looksNamed(quote) {
		v = Value{Duty: duty, Name: quote, Unit: true}
	} else {
		return v, false
	}
	if v.Email != "" {
		return v, true
	}
	if v.Unit && p.Page { // the address of the office, if there is only one
		var boxes []string
		for _, m := range email.FindAllString(strings.ToLower(p.Text), -1) {
			if mailbox(m) == duty && !slices.Contains(boxes, m) {
				boxes = append(boxes, m)
			}
		}
		if len(boxes) == 1 {
			v.Email = boxes[0]
		}
		return v, true
	}
	low := func(s string) string {
		return strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss").Replace(strings.ToLower(s))
	}
	words := strings.Fields(low(v.Name))
	for _, m := range email.FindAllString(p.Text, -1) {
		if local, _, _ := strings.Cut(low(m), "@"); !v.Unit && len(words) > 1 && len(words[len(words)-1]) > 2 && strings.Contains(local, words[len(words)-1]) {
			v.Email = strings.ToLower(m)
			break
		}
	}
	return v, true
}

func (p *Passage) line(quote string) int {
	for i, l := range strings.Split(p.Text, "\n") {
		if i < len(p.Lines) && strings.Contains(strings.Join(strings.Fields(l), " "), quote) {
			return p.Lines[i]
		}
	}
	if len(p.Lines) == 0 {
		return 1
	}
	return p.Lines[0]
}
