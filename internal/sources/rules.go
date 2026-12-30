package sources

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// Thing is a server or a website a text may be about.
type Thing struct {
	Kind  string // hosts, sites
	ID    int64
	Names []string
}

// Value is what a text says. Which fields count depends on Found.What.
type Value struct {
	Duty  string   `json:"duty,omitempty"` // technical, business, privacy
	Unit  bool     `json:"unit,omitempty"` // a team or company, not a person
	Name  string   `json:"name,omitempty"`
	Email string   `json:"email,omitempty"`
	Phone string   `json:"phone,omitempty"`
	Text  string   `json:"text,omitempty"`
	Legal []string `json:"legal,omitempty"`
}

// Found is one statement about a thing and where it stands.
type Found struct {
	Thing   *Thing
	What    string // see What in suggestions.go
	Value   Value
	Line    int // from 1
	Excerpt string
	weak    bool // only counts where nothing better stands
}

// Index finds things by their names.
type Index map[string][]*Thing

const maxSame = 10 // a name that so many things share says nothing

// NewIndex takes the names that can only mean a server or website: domains,
// addresses, and short names with a digit or hyphen ("web01", not "web").
func NewIndex(things []Thing) Index {
	x := Index{}
	for i := range things {
		t := &things[i]
		for _, n := range t.Names {
			n = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(n)), ".")
			host, _, _ := strings.Cut(n, "/")
			if strings.ContainsAny(n, "* \t") || !strings.ContainsAny(host, ".:") && (len(host) < 3 || !strings.ContainsAny(host, "0123456789-_")) {
				continue
			}
			forms := []string{n}
			if u, err := idna.ToUnicode(host); err == nil && u != host {
				forms = append(forms, u+n[len(host):])
			}
			for _, f := range forms {
				if !slices.Contains(x[f], t) {
					x[f] = append(x[f], t)
				}
			}
		}
	}
	for n, l := range x {
		if len(l) > maxSame {
			delete(x, n)
		}
	}
	return x
}

var name = regexp.MustCompile(`\[?[0-9A-Fa-f]*:[0-9A-Fa-f:]*:[0-9A-Fa-f.]*\]?|[\pL\pN_][\pL\pN_-]*(?:\.[\pL\pN_-]+)*`)
var folder = regexp.MustCompile(`^(?::\d+)?((?:/[\w.~-]+)+)`)

// in returns the things a line names, each once.
func (x Index) in(line string) []*Thing {
	var out []*Thing
	x.each(line, func(_ string, things []*Thing) {
		for _, t := range things {
			if !slices.Contains(out, t) {
				out = append(out, t)
			}
		}
	})
	return out
}

// each goes through the names in a line that mean something.
func (x Index) each(line string, do func(word string, things []*Thing)) {
	if strings.Contains(line, "@") { // the domain of an address is no website
		line = email.ReplaceAllString(line, " ")
	}
	low := strings.ToLower(line)
	for _, m := range name.FindAllStringIndex(low, -1) {
		w := strings.Trim(low[m[0]:m[1]], "[]-")
		if a, err := netip.ParseAddr(w); err == nil {
			w = a.String()
		}
		var hit []*Thing
		if p := folder.FindStringSubmatch(low[m[1]:]); p != nil { // a website in a folder of the domain: the deepest one
			for path := strings.TrimRight(p[1], "."); path != "" && hit == nil; path = path[:strings.LastIndexByte(path, '/')] {
				hit = x[w+path]
			}
		}
		if hit == nil {
			hit = x[w]
		}
		if hit == nil {
			hit = x[strings.TrimPrefix(w, "www.")]
		}
		if len(hit) > 0 {
			do(w, hit)
		}
	}
}

var (
	label = starting(wordsOf(labels), `(?:\s*\([^)]*\))?[*_\x60"' ]*[:=|]`)
	alone = starting(wordsOf(labels), `(?:\s*\([^)]*\))?[\s*_:#]*$`)
	// "Admin - Max Muster", only where a line begins
	dashed    = starting(wordsOf(labels), `(?:\s*\([^)]*\))?[*_\x60"']*(?:\s+[-–—]\s+|\s*(?:->|=>|→|⇒)\s*|\t+)`)
	email     = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN-]+(?:\.[\pL\pN-]+)+`)
	phone     = regexp.MustCompile(`(?:\+|\b00?)[1-9][\d ()/.-]{5,20}\d|\b0\d[\d ()/.-]{4,20}\d`)
	phoneWord = regexp.MustCompile(`(?i)\b(tel(efon)?|phone|mobil(e|telefon)?|handy|fax|e-?mail|mail)\b\.?\s*:?`)
	unit      = regexp.MustCompile(`(?i:\b(?:edv|gmbh|mbh|gbr|e\.?\s?v\.?|e\.?\s?u\.?|firma|verein|verband|helpdesk|help desk|hotline|support|service|amt|office|ltd|limited|inc|llc|plc|corp|stadt|gemeinde|marktgemeinde|land|bund|agentur|agency|redaktion|sekretariat|secretariat|verwaltung|administration|vorstand|direktion|staff|firm|company|association|society|foundation|union|committee|operations|devops|admins|administrators)(?:$|[^\pL])|` +
		`(?:^|[^\pL])[\pL-]*(?:team|abteilung|referat|stelle|dezernat|institute?|gruppe|group|department|division|faculty|fakultät|fachbereich|lehrstuhl|bereich|zentrum|zentrale|centre|center|schule|school|universität|university|hochschule|college|bibliothek|library|museum|archiv|ministerium|ministry|magistrat|kanzlei|stiftung|gesellschaft|genossenschaft|initiative|klub|club|verlag|büro|werkstatt|kirche|pfarre|feuerwehr|kammer|praxis|klinik|krankenhaus|hospital|verein|verband|amt)(?:$|[^\pL]))|(?:^|[^\pL])(?:IT|AG|KG|OG|UG|SE|SRE|NOC)(?:$|[^\pL])`)
	person      = regexp.MustCompile(`^(?:(?:Dr|Mag|DI|Ing|Prof|Dipl|MSc|BSc)\.?(?:-Ing\.?)?\s+)*\p{Lu}[\pL'’.-]*(?:\s+(?:von|van|de|der|zu|da|di))*(?:\s+\p{Lu}[\pL'’.-]*){1,4}(?:,?\s*(?:MSc|BSc|MA|BA|PhD)\.?)*$`)
	personStart = regexp.MustCompile(`^(?:(?:Dr|Mag|DI|Ing|Prof|Dipl)\.?\s+)*\p{Lu}[\pL'’-]+(?:\s+(?:von|van|de|der|zu|da|di))*(?:\s+\p{Lu}[\pL'’-]+){1,3}(?:\s|$)`)
	article     = regexp.MustCompile(`(?i)\blit(?:\.|era|t\.)?\s*([a-f])\b|\b6\s*\(1\)\s*\(?([a-f])\)?|\b6\s*\(1\)\([a-f]\)`)
	markup      = regexp.MustCompile("[*`]{1,3}|\\b_{1,3}|_{1,3}\\b") // an underscore within a word belongs to it
	link        = regexp.MustCompile(`\[([^\]]*)\]\((?:mailto:)?([^)\s]*)\)`)
	comment     = regexp.MustCompile(`^\s*(#|//|;|--|<!--|/\*)+\s?`)
)

// which label is it? Without what: none.
func which(s string) kindOfLabel {
	text := strings.TrimFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ')' })
	s = strings.ToLower(text)
	for _, list := range [][]kindOfLabel{labels, dated} {
		for _, l := range list {
			if l.form.MatchString(s) {
				l.label = text
				return l
			}
		}
	}
	return kindOfLabel{}
}

// text of a file, line by line, with what each line names.
type text struct {
	kind  string
	lines []string // cleaned
	names [][]*Thing
	level []int // of headings
	said  [][]said
	done  []bool // said is known
}

func newText(x Index, kind, cleaned string) *text {
	t := &text{kind: kind, lines: plaintext.Split(cleaned)}
	t.names, t.level, t.said, t.done = make([][]*Thing, len(t.lines)), make([]int, len(t.lines)), make([][]said, len(t.lines)), make([]bool, len(t.lines))
	fenced := false
	for i, l := range t.lines {
		if l == plaintext.Gap {
			continue
		}
		if hidden.MatchString(l) {
			l = unhide(l)
			t.lines[i] = l
		}
		t.names[i] = x.in(l)
		if plaintext.Fence.MatchString(l) {
			fenced = !fenced
		} else if kind != "config" && !fenced {
			t.level[i] = plaintext.Heading(t.lines, i)
		}
	}
	return t
}

// Read finds what a cleaned text says about the things of an index. at is
// where the text itself belongs to: things its file name or source names.
func Read(x Index, kind, cleaned string, at []*Thing) []Found {
	t := newText(x, kind, cleaned)
	var out []Found
	add := func(line, from, to int, k kindOfLabel, v Value, things []*Thing) {
		for _, th := range things {
			f := Found{Thing: th, What: k.what, Value: v, Line: line + 1, Excerpt: t.excerpt(from, to), weak: k.weak}
			n := slices.IndexFunc(out, func(o Found) bool { return o.Thing == th && o.What == f.What && o.Value.Key(f.What) == v.Key(f.What) })
			if n < 0 {
				out = append(out, f)
			} else if !f.weak {
				out[n].weak = false
			}
		}
	}
	for i := range t.lines {
		says, dates, phrases := t.says(i), t.dates(i), t.phrases(i)
		if len(says)+len(dates)+len(phrases) == 0 {
			continue
		}
		things := t.about(i, at)
		for _, s := range slices.Concat(says, dates, phrases) {
			for _, v := range values(s.kindOfLabel, s.value) {
				add(i, i-s.up, s.to, s.kindOfLabel, v, things)
			}
		}
	}
	for _, r := range t.table() {
		for _, v := range values(r.kindOfLabel, r.value) {
			add(r.line, r.line, r.line, r.kindOfLabel, v, r.things)
		}
	}
	if kind == "doc" {
		for i := range t.lines {
			if v, ok := t.bare(i); ok {
				add(i, i, i, kindOfLabel{what: "contact", weak: true}, v, t.about(i, at))
			}
		}
	}
	if kind != "html" {
		for _, p := range t.prose() {
			add(p.from, p.from, p.to, kindOfLabel{what: "comment"}, Value{Text: p.text}, p.things)
		}
	}
	return latest(settle(out))
}

const maxWeak = 3 // so many heads and departments say nothing about who it is

// settle drops contacts that only count where nothing better stands, and all
// of them when they are too many to tell which one is meant.
func settle(list []Found) []Found {
	type about struct {
		kind, duty string
		id         int64
	}
	strong, weak := map[about]bool{}, map[about]int{}
	of := func(f Found) about { return about{f.Thing.Kind, f.Value.Duty, f.Thing.ID} }
	for _, f := range list {
		if f.What == "contact" && f.weak {
			weak[of(f)]++
		} else if f.What == "contact" {
			strong[of(f)] = true
		}
	}
	return slices.DeleteFunc(list, func(f Found) bool { return f.What == "contact" && f.weak && (strong[of(f)] || weak[of(f)] > maxWeak) })
}

// latest leaves one date of each kind for a thing: the first day it was there
// and the last day it was changed.
func latest(list []Found) []Found {
	return slices.DeleteFunc(slices.Clone(list), func(f Found) bool {
		if f.What != "created" && f.What != "changed" {
			return false
		}
		day := dayOf(f.Value.Text)
		return slices.ContainsFunc(list, func(o Found) bool {
			other := dayOf(o.Value.Text)
			return *o.Thing.ref() == *f.Thing.ref() && o.What == f.What && (f.What == "created" && other < day || f.What == "changed" && other > day)
		})
	})
}

func (t *Thing) ref() *Ref { return &Ref{Kind: t.Kind, ID: t.ID} }

type said struct {
	kindOfLabel
	value string
	to    int // last line of the value
	up    int // so many lines above the label it begins
}

// denied: what stands before a label turns it around.
var denied = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:nicht(?: mehr)?|kein[ens]?|früher(?:e[rnms]?)?|ehemals|ehemalige[rnms]?|vormals|vorherige[rnms]?|vorige[rnms]?|bisherige[rnms]?|alte[rnms]?|ex|not|no|no longer|formerly|former|previously|previous|old|past)[ -]+(?:[\pL]+[ -]+)?$`)

const marks = " \t\r#*_>+-"

// isLabel: the line is only a label, its value stands below.
func isLabel(l string) bool {
	return len(l) <= 250 && alone.here(strings.TrimLeft(l, marks)) != nil
}

func hasLabel(l string) bool {
	return strings.ContainsAny(l, ":=|") && len(label.all(l)) > 0
}

// says returns the labels of a line with their values.
func (t *text) says(i int) []said {
	if !t.done[i] {
		t.done[i], t.said[i] = true, t.saying(i)
	}
	return t.said[i]
}

func (t *text) saying(i int) []said {
	l := t.lines[i]
	if l == plaintext.Gap || strings.Count(l, "|") > 3 { // a row of a table with several columns: see table
		return nil
	}
	if isLabel(l) && len(whoIn(l)) == 0 { // the value stands below
		return t.below(i)
	}
	var at [][]int
	if strings.ContainsAny(l, ":=|") {
		at = label.all(l)
	}
	if t.kind != "html" {
		n := len(l) - len(strings.TrimLeft(l, marks+"/;"))
		if m := dashed.here(l[n:]); m != nil && (len(at) == 0 || at[0][0] >= n+m[1]) {
			at = append([][]int{{n, n + m[1]}}, at...)
		}
	}
	var out []said
	for n, m := range at {
		end := len(l)
		if n+1 < len(at) {
			end = at[n+1][0]
		}
		k := which(l[m[0]:m[1]])
		if value := strings.TrimSpace(l[m[1]:end]); k.what != "" && value != "" && !strings.HasPrefix(value, "//") && !denied.MatchString(l[:m[0]]+" ") {
			to := i
			if n == len(at)-1 {
				switch k.what {
				case "contact":
					value, to = t.reach(i, value)
				case "comment", "purpose":
					value, to = t.goesOn(i, value, k.what)
				}
			}
			out = append(out, said{k, value, to, 0})
		}
	}
	return out
}

// below reads the value under a line that is only a label.
func (t *text) below(i int) []said {
	k := which(t.lines[i])
	if k.what == "" || t.kind == "html" && k.what == "contact" && (!k.weak || t.level[i] > 0) && t.many(i) {
		return nil
	}
	if t.kind == "html" && k.weak { // on a card with a photo the name often stands above
		above, under := t.next(i, -1), t.next(i, 1)
		if above >= 0 && isPerson(strings.TrimSpace(t.lines[above])) && t.level[i] == 0 {
			if under >= 0 && isPerson(strings.TrimSpace(t.lines[under])) {
				return nil // one of them, but which?
			}
			value, to := t.reach(i, strings.TrimSpace(t.lines[above]))
			return []said{{k, value, to, i - above}}
		}
	}
	var value []string
	j := i + 1
	for ; j < len(t.lines) && j <= i+8 && t.level[j] == 0; j++ {
		b := strings.TrimSpace(t.lines[j])
		if b == "" && len(value) == 0 || plaintext.Underline.MatchString(t.lines[j]) {
			continue
		}
		if b == "" || b == plaintext.Gap || isLabel(b) || hasLabel(b) && !phoneWord.MatchString(b) {
			break
		}
		value = append(value, strings.TrimLeft(b, "-*+#/ \t"))
	}
	if len(value) == 0 || k.unit && !isUnit(value[0]) { // below "Team" stand people, not its name
		return nil
	}
	if k.what != "contact" {
		return []said{{k, strings.Join(value, " "), j - 1, 0}}
	}
	all, to := strings.Join(value, ", "), j-1
	if t.kind == "html" {
		all, to = t.reach(to, all)
	}
	return []said{{k, all, to, 0}}
}

// next is the nearest line with text above or below, or -1.
func (t *text) next(i, step int) int {
	for j := i + step; j >= 0 && j < len(t.lines); j += step {
		if strings.TrimSpace(t.lines[j]) != "" {
			return j
		}
	}
	return -1
}

const maxPeople = 3 // addresses of people below one heading: a list of staff

// many: below this line stand the addresses of so many people that none of
// them can be meant.
func (t *text) many(i int) bool {
	var people []string
	for j := i + 1; j < len(t.lines) && (t.level[i] == 0 || t.level[j] == 0 || t.level[j] > t.level[i]); j++ {
		for _, m := range email.FindAllString(strings.ToLower(t.lines[j]), -1) {
			if mailbox(m) == "" && !slices.Contains(people, m) {
				people = append(people, m)
			}
		}
	}
	return len(people) >= maxPeople
}

var folded = regexp.MustCompile(`^[>|][+-]?$`)

// goesOn adds the lines a comment or a purpose is continued on.
func (t *text) goesOn(i int, value, what string) (string, int) {
	to := i
	if t.kind == "config" && folded.MatchString(value) { // YAML: the text stands below, indented further
		var body []string
		for j := i + 1; j < len(t.lines) && j <= i+20 && strings.TrimSpace(t.lines[j]) != "" && plaintext.Indent(t.lines[j]) > plaintext.Indent(t.lines[i]); j++ {
			if l := strings.TrimSpace(t.lines[j]); l != plaintext.Gap {
				body, to = append(body, l), j
			}
		}
		return strings.Join(body, " "), to
	}
	if letters(value) == 0 {
		return value, to
	}
	mark := func(j int) string { return strings.TrimSpace(comment.FindString(t.lines[j])) }
	for j := i + 1; j < len(t.lines) && j <= i+20 && t.level[j] == 0; j++ {
		l := strings.TrimSpace(t.lines[j])
		if t.kind == "config" {
			if mark(i) == "" || mark(j) != mark(i) {
				break
			}
			l = strings.TrimSpace(t.lines[j][len(comment.FindString(t.lines[j])):])
		}
		first, _ := utf8.DecodeRuneInString(l)
		if l == "" || l == plaintext.Gap || strings.Contains(l, "|") || !unicode.IsLetter(first) && !unicode.IsDigit(first) && !strings.ContainsRune("(„\"", first) || plaintext.Indent(t.lines[j]) < plaintext.Indent(t.lines[i]) ||
			hasLabel(l) || isLabel(l) || otherLine.MatchString(l) || what == "purpose" && !unicode.IsLower(first) {
			break
		}
		value, to = value+" "+l, j
	}
	return value, to
}

// read: rules make something of the labels of this line. Comments and dates
// may say more than the rules understand, so they do not count.
func (t *text) read(i int) bool {
	return slices.ContainsFunc(t.says(i), func(s said) bool { return s.what != "comment" && len(values(s.kindOfLabel, s.value)) > 0 })
}

var (
	reachLine = regexp.MustCompile(`(?i)^[\s*_+#/>-]*(?:tel(?:efon)?|phone|mobil(?:e|telefon)?|handy|e-?mail|mail)\b`)
	onlyMail  = regexp.MustCompile(`^` + email.String() + `$`)
	otherLine = regexp.MustCompile(`^[\s*_+#/>-]*\pL[\pL\pN ()./&-]{1,40}:`)
	register  = regexp.MustCompile(`(?i)^\W*(?:fax|uid|ust|umsatzsteuer|steuernummer|firmenbuch|fn\b|zvr|hrb|handelsregister|register|vat|company|sitz|adresse|anschrift|address|rechtsform|gerichtsstand|behörde|aufsicht|kammer|web(?:site|seite)?\b|internet|www)`)
)

const maxReach = 10 // lines below a name

// reach adds the mail address and the telephone number that stand below a
// name on lines of their own, as in a legal notice. On a web page lines with
// an address may stand between; whatever names something else ends it.
func (t *text) reach(i int, value string) (string, int) {
	to := i
	for j := i + 1; j < len(t.lines) && j <= i+maxReach && t.level[j] == 0; j++ {
		l := strings.TrimSpace(t.lines[j])
		if (reachLine.MatchString(l) || t.kind == "html" && onlyMail.MatchString(l)) && plaintext.Indent(t.lines[j]) >= plaintext.Indent(t.lines[i]) {
			if email.MatchString(l) && !email.MatchString(value) || phone.MatchString(l) && !phone.MatchString(value) {
				value, to = value+", "+l, j
			}
			continue
		}
		if t.kind != "html" || l == plaintext.Gap || isPerson(l) || isLabel(l) || otherLine.MatchString(l) && !register.MatchString(l) {
			break
		}
	}
	return value, to
}

// about says which things a statement in line i is about: those of the same
// line, of the lines it belongs to by indentation, of its block, of the
// headings above, of the file. The nearest one that names something counts;
// a block that names different things says nothing.
func (t *text) about(i int, at []*Thing) []*Thing {
	if n := t.names[i]; len(n) > 0 {
		return few(n)
	}
	in := plaintext.Indent(t.lines[i])
	for j := i - 1; j >= 0 && in > 0; j-- { // outwards
		if n, b := plaintext.Indent(t.lines[j]), strings.TrimSpace(t.lines[j]); b != "" && b != plaintext.Gap && n < in {
			if len(t.names[j]) > 0 {
				return few(t.names[j])
			}
			if n, sure := t.beside(i, in); sure {
				return n
			}
			in = n
		}
	}
	if n, sure := t.beside(i, 0); sure {
		return n
	}
	level := 7
	for j := i; j >= 0; j-- {
		if t.level[j] > 0 && t.level[j] < level {
			if level = t.level[j]; len(t.names[j]) > 0 {
				return few(t.names[j])
			}
			if strings.HasSuffix(t.lines[j], plaintext.Gap) { // the name may have stood there
				return nil
			}
		}
	}
	return at
}

// beside looks at the block around line i: lines without a gap, indented at
// least as far. sure: the block names something, even if that is no help.
func (t *text) beside(i, in int) (things []*Thing, sure bool) {
	from, to := t.block(i, in)
	lines := 0
	for j := from; j <= to; j++ {
		if len(t.names[j]) > 0 {
			lines++
			things = t.names[j]
		}
	}
	if lines > 1 {
		return nil, true
	}
	return few(things), lines == 1
}

func (t *text) block(i, in int) (from, to int) {
	inside := func(j int) bool {
		return j >= 0 && j < len(t.lines) && strings.TrimSpace(t.lines[j]) != "" && t.level[j] == 0 && (in == 0 || plaintext.Indent(t.lines[j]) >= in)
	}
	for from = i; inside(from - 1); from-- {
	}
	for to = i; inside(to + 1); to++ {
	}
	return from, to
}

// few: a line that names many different things is a list, not a statement.
func few(things []*Thing) []*Thing {
	if len(things) > maxSame {
		return nil
	}
	return things
}

type cell struct {
	said
	line   int
	things []*Thing
}

func cells(l string) []string {
	parts := strings.Split(strings.Trim(strings.TrimSpace(l), "|"), "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

// table reads tables whose heading row has labels and whose rows name things.
func (t *text) table() []cell {
	var out []cell
	var head []said
	for i, l := range t.lines {
		if strings.Count(l, "|") < 2 {
			head = nil
			continue
		}
		c := cells(l)
		if head == nil {
			for _, x := range c {
				head = append(head, said{kindOfLabel: which(markup.ReplaceAllString(x, "")), value: plain(x)})
			}
			continue
		}
		if len(t.names[i]) == 0 {
			continue
		}
		for n, x := range c {
			if n < len(head) && head[n].what != "" && x != "" {
				if head[n].what == "created" || head[n].what == "changed" { // the date alone does not say what it is
					x = head[n].value + ": " + plain(x)
				}
				out = append(out, cell{said{head[n].kindOfLabel, x, i, 0}, i, few(t.names[i])})
			}
		}
	}
	return out
}

type prose struct {
	from, to int
	text     string
	things   []*Thing
}

const minProse = 30 // letters besides names

// prose returns blocks of running text that name exactly one group of things
// or stand below a heading that does; in configurations only their comments.
func (t *text) prose() []prose {
	var out []prose
	for i := 0; i < len(t.lines); i++ {
		if strings.TrimSpace(t.lines[i]) == "" || t.level[i] > 0 || plaintext.Underline.MatchString(t.lines[i]) {
			continue
		}
		from, to := t.block(i, 0)
		i = to
		var body []string
		var named [][]*Thing
		letters, skip := 0, -1
		for j := from; j <= to; j++ {
			l := t.lines[j]
			if len(t.names[j]) > 0 {
				named = append(named, t.names[j])
			}
			for _, s := range t.says(j) {
				if s.what == "comment" || s.what == "purpose" { // with the lines it goes on
					skip = max(skip, s.to)
				}
			}
			if t.kind == "config" {
				m := comment.FindString(l)
				if m == "" {
					continue
				}
				l = l[len(m):]
			}
			if l == plaintext.Gap || strings.Count(l, "|") > 1 || len(t.says(j)) > 0 || j <= skip || plaintext.Fence.MatchString(l) {
				continue
			}
			rest := name.ReplaceAllStringFunc(l, func(w string) string {
				if strings.Contains(w, ".") {
					return ""
				}
				return w
			})
			if len(strings.Fields(rest)) < 3 && t.kind == "config" { // something switched off
				continue
			}
			for _, r := range rest {
				if unicode.IsLetter(r) {
					letters++
				}
			}
			body = append(body, strings.TrimSpace(l))
		}
		if letters < minProse {
			continue
		}
		var things []*Thing
		for _, n := range named {
			if things == nil {
				things = n
			} else if !slices.Equal(things, n) {
				things = nil
				break
			}
		}
		if len(named) == 0 && t.kind == "doc" { // below a heading
			things = t.about(from, nil)
		}
		if things = few(things); len(things) == 0 {
			continue
		}
		out = append(out, prose{from, to, cut(strings.Join(body, "\n"), 1500), things})
	}
	return out
}

func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}

// excerpt shows a few lines around a statement, as they stand after cleaning.
func (t *text) excerpt(from, to int) string {
	from, to = max(0, from-1), min(len(t.lines)-1, min(to, from+10)+1)
	for from < to && strings.TrimSpace(t.lines[from]) == "" {
		from++
	}
	for to > from && strings.TrimSpace(t.lines[to]) == "" {
		to--
	}
	return cut(strings.Join(t.lines[from:to+1], "\n"), 1000)
}

// plain takes away the marks of Markdown and configuration around a value.
func plain(s string) string {
	return strings.TrimSpace(strings.Trim(unmarked(s), `|"',;`))
}

func unmarked(s string) string {
	if !strings.ContainsAny(s, "*_`[") && !strings.Contains(s, "-->") {
		return strings.TrimSpace(s)
	}
	s = link.ReplaceAllStringFunc(s, func(m string) string {
		p := link.FindStringSubmatch(m)
		if email.MatchString(p[2]) && !strings.Contains(p[1], p[2]) {
			return p[1] + " " + p[2]
		}
		return p[1]
	})
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(markup.ReplaceAllString(s, "")), "-->"))
}

var nothing = regexp.MustCompile(`(?i)^(\W*|n/?a|tbd|todo|unbekannt|unknown|offen|\?+|siehe .*|see .*|null|~|true|false)$`)

// values reads a value: several people may stand in one line.
func values(k kindOfLabel, s string) []Value {
	s = plain(s)
	if nothing.MatchString(s) || strings.Contains(s, plaintext.Gap) {
		return nil
	}
	switch k.what {
	case "contact":
		return contacts(k, s)
	case "created", "changed":
		if dayOf(s) == "" {
			return nil
		}
		return []Value{{Text: cut(s, 200)}}
	case "comment":
		if len(strings.Fields(s)) < 2 || letters(s) < 8 {
			return nil
		}
	case "purpose":
		if letters(s) < 3 {
			return nil
		}
	case "legal":
		if l := legal(s); len(l) > 0 {
			return []Value{{Legal: l}}
		}
		return nil
	case "processor", "recipient":
		if first := strings.ToLower(strings.Fields(s)[0]); slices.Contains([]string{"nein", "keine", "keiner", "no", "none"}, first) { // says a person, not a text
			return nil
		}
		if k.what == "processor" && !looksNamed(s) { // "provider = aws" in a configuration
			return nil
		}
		return []Value{{Name: cut(s, 200)}}
	case "retention", "subjects":
		return []Value{{Text: cut(s, 500)}}
	}
	return []Value{{Text: cut(s, 1500)}}
}

func letters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// noName: names do not begin like this. As a surname the same word may well
// stand: Freitag, March, Page.
var noName = regexp.MustCompile(`(?i)^(?:montags?|dienstags?|mittwochs?|donnerstags?|freitags?|samstags?|sonntags?|monday|tuesday|wednesday|thursday|friday|saturday|sunday|januar|jänner|februar|märz|juli|august|september|oktober|november|dezember|january|february|march|july|october|december|` +
	`jede[rnms]?|every|each|täglich|daily|wöchentlich|weekly|monatlich|monthly|jährlich|yearly|siehe|see|kein[er]?|none|nur|only|nach|after|bei|bitte|please|noch|alle|all|everyone|intern|extern|internal|external|unbekannt|unknown|the|this|our|your|unser[e]?|ihr[e]?|diese[rs]?|red|cloud|online|shop|seite|webseite|website|homepage|startseite|home|page|` +
	`telefon|telephone|phone|adresse|address|kontakt|contact|formular|form|impressum|datenschutz|privacy|öffnungszeiten)(?:$|[\s,.-])`)

// noPerson: these words are no surname either.
var noPerson = regexp.MustCompile(`(?i)(?:^|[\s-])(?:linux|debian|ubuntu|windows|centos|almalinux|suse|fedora|freebsd|macos|server|apache|nginx|tomcat|java|php|python|mysql|mariadb|postgresql|oracle|docker|kubernetes|ansible|puppet|terraform|vmware|proxmox|wordpress|typo3|drupal|joomla|uhr|webseite|website|homepage|startseite|straße|street|road|avenue)(?:$|[\s,.-])`)

func isPerson(s string) bool {
	return person.MatchString(s) && !noName.MatchString(s) && !noPerson.MatchString(s)
}

var turned = regexp.MustCompile(`^(\p{Lu}[\pL'’-]+),\s*((?:\p{Lu}[\pL'’-]+\s?){1,2})(?:$|[,<(;])`) // "Muster, Max"

var several = regexp.MustCompile(`\s*(?:;|\s/\s|\s&\s|\s+und\s+|\s+and\s+)\s*`)

func contacts(k kindOfLabel, s string) []Value {
	parts := several.Split(s, -1)
	if n := len(email.FindAllString(s, -1)); n > 1 && len(parts) == 1 {
		parts = strings.Split(s, ",")
	}
	if m := turned.FindStringSubmatch(s); m != nil && !unit.MatchString(m[0]) && isPerson(strings.TrimSpace(m[2])+" "+m[1]) {
		parts = []string{strings.TrimSpace(m[2]) + " " + m[1] + ", " + s[len(m[0]):]}
	}
	var out []Value
	for _, p := range parts {
		v := Value{Duty: k.duty, Email: strings.ToLower(email.FindString(p))}
		rest := strings.Replace(p, email.FindString(p), "", 1)
		if v.Phone = strings.TrimSpace(phone.FindString(rest)); v.Phone != "" {
			rest = strings.Replace(rest, v.Phone, "", 1)
		}
		rest = phoneWord.ReplaceAllString(rest, "")
		for _, x := range strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(",()<>[]|", r) }) {
			x = strings.Join(strings.Fields(strings.Trim(x, " .:-–")), " ")
			if isUnit(x) || isPerson(x) {
				v.Name, v.Unit = x, isUnit(x)
				break
			}
			if n := strings.TrimSpace(personStart.FindString(x)); n != "" && v.Email != "" && isPerson(n) { // "Eva Beispiel write a mail": the address says that it is somebody
				v.Name = n
				break
			}
		}
		if v.Name == "" && v.Email == "" { // "see wiki" is nobody
			continue
		}
		if v.Name == "" {
			v.Name = v.Email
		}
		out = append(out, v)
	}
	if word := cut(s, 80); len(out) == 0 && k.unit && !strings.ContainsAny(k.label, " (") && looksNamed(word) && letters(word) > 2 && !noName.MatchString(word) && !noPerson.MatchString(word) && !strings.ContainsAny(word, ".,:;/") { // "Abteilung: Einkauf"
		first, size := utf8.DecodeRuneInString(k.label)
		out = append(out, Value{Duty: k.duty, Name: string(unicode.ToUpper(first)) + k.label[size:] + " " + word, Unit: true})
	}
	return out
}

func isUnit(s string) bool {
	return unit.MatchString(s) && len(s) <= 100 && len(strings.Fields(s)) <= 9
}

func legal(s string) []string {
	var out []string
	for _, m := range article.FindAllStringSubmatch(s, -1) {
		out = append(out, strings.ToLower(m[1]+m[2]))
	}
	if len(out) == 0 {
		for l, words := range map[string]string{"a": `einwilligung|consent`, "b": `vertragserfüllung|erfüllung eines vertrags|performance of a contract`, "c": `rechtliche verpflichtung|legal obligation`,
			"d": `lebenswichtige|vital interest`, "e": `öffentliche(s|n)? (interesse|gewalt)|public (task|interest)`, "f": `berechtigte(s|n)? interesse|legitimate interest`} {
			if regexp.MustCompile(`(?i)` + words).MatchString(s) {
				out = append(out, l)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Key tells whether two values say the same: what was refused must not come
// back because somebody added a space.
func (v Value) Key(what string) string {
	norm := func(s string) string {
		return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
	}
	who := norm(v.Name)
	if what == "contact" && v.Email != "" {
		who = v.Email
	}
	return strings.Join([]string{what, v.Duty, who, norm(v.Text), strings.Join(v.Legal, "")}, "\x1f")
}
