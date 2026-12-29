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
	low := strings.ToLower(email.ReplaceAllString(line, " ")) // the domain of an address is no website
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

// labels before a value, German and English. The longest one counts.
var labels = []struct {
	what, duty, words string
	form              *regexp.Regexp
}{
	{"contact", "privacy", `datenschutz(?:beauftragte[rn]?|koordinat(?:or|orin|ion)|kontakt)|dsb|dpo|data protection (?:officer|contact)|privacy (?:officer|contact)`, nil},
	{"contact", "technical", `technische[rn]?[ -]?(?:ansprech(?:partner(?:in)?|person)|kontakt|betreu(?:er|erin|ung)|verantwortliche[rn]?|zuständige[rn]?|zuständigkeit|leitung)|technisch (?:zuständig|verantwortlich|betreut)|technik|` +
		`administrator(?:in)?|administration|sysadmin|betreuer(?:in)?|betreuung|betreut (?:von|durch)|gewartet (?:von|durch)|wartung|webmaster|maintainers?|maintained by|technical (?:contact|owner|lead)|operated by|operator|administered by`, nil},
	{"contact", "business", `fachliche[rn]?[ -]?(?:ansprech(?:partner(?:in)?|person)|kontakt|verantwortliche[rn]?|zuständige[rn]?|zuständigkeit|leitung)|fachlich (?:zuständig|verantwortlich)|fachverantwortliche[rn]?|(?:daten|system|service)?eigentümer(?:in)?|inhaber(?:in)?|` +
		`ansprech(?:partner(?:in)?|person(?:en)?)|kontakt(?:person)?|zuständige?[rn]?|zuständigkeit|verantwortliche[rn]?|verantwortlich|auftraggeber(?:in)?|medieninhaber(?:in)?(?: und herausgeber(?:in)?)?|herausgeber(?:in)?|betreiber(?:in)?|(?:für den )?inhalt(?:lich)? verantwortlich|` +
		`(?:business|product|service|system|site|data)?[ -]?owner|contact(?: person)?|responsible(?: person| for (?:the )?content)?|publisher|published by`, nil},
	{"purpose", "", `(?:verwendungs|verarbeitungs)?zweck(?: der verarbeitung)?|purpose(?: of processing)?`, nil},
	{"legal", "", `rechtsgrundlage(?: der verarbeitung)?|legal basis|lawful basis`, nil},
	{"retention", "", `löschfrist(?:en)?|aufbewahrung(?:sfrist|sdauer)?|speicher(?:frist|dauer)|retention(?: period| time)?|storage period`, nil},
	{"processor", "", `auftragsverarbeiter(?:in)?|auftragsdatenverarbeiter|(?:data )?processors?`, nil},
	{"subjects", "", `betroffene personen|betroffenengruppen?|kategorien (?:von |der )?betroffene[nr]? personen|personengruppen|(?:categories of )?data subjects`, nil},
	// "recipient" alone also stands in the settings of mail programs
	{"recipient", "", `datenempfänger|empfänger (?:der|von) (?:personenbezogenen )?daten|empfängerkategorien|kategorien (?:von |der )?empfängern?|data recipients?|recipients? of (?:the |personal )?data|categories of recipients`, nil},
	{"measures", "", `technische und organisatorische maßnahmen|toms|(?:schutz|sicherheits)maßnahmen|technical and organi[sz]ational measures|security measures`, nil},
}

// labelWords are the words of all labels.
func labelWords() string {
	var all []string
	for _, l := range labels {
		all = append(all, l.words)
	}
	return strings.Join(all, "|")
}

var (
	label       = regexp.MustCompile(`(?i)(?:^|[^\pL\pN])(?:` + labelWords() + `)(?:\s*\([^)]*\))?[*_\x60"' ]*[:=|]`)
	labelLine   = regexp.MustCompile(`(?i)^[\s#*_>+-]*(?:` + labelWords() + `)[\s*_:#]*$`)
	email       = regexp.MustCompile(`[\pL\pN._%+-]+@[\pL\pN-]+(?:\.[\pL\pN-]+)+`)
	phone       = regexp.MustCompile(`(?:\+|\b00?)[1-9][\d ()/.-]{5,20}\d|\b0\d[\d ()/.-]{4,20}\d`)
	phoneWord   = regexp.MustCompile(`(?i)\b(tel(efon)?|phone|mobil(e|telefon)?|handy|fax|e-?mail|mail)\b\.?\s*:?`)
	unit        = regexp.MustCompile(`(?i)\b(team|abteilung|referat|stabsstelle|edv|it|gmbh|ag|kg|og|e\.?\s?v\.?|verein|verband|helpdesk|support|service|institut|amt|gruppe|group|department|office|ltd|inc|llc|stadt|gemeinde|agentur|agency|redaktion)\b`)
	person      = regexp.MustCompile(`^(?:(?:Dr|Mag|DI|Ing|Prof|Dipl|MSc|BSc)\.?(?:-Ing\.?)?\s+)*\p{Lu}[\pL'’.-]*(?:\s+(?:von|van|de|der|zu|da|di))*(?:\s+\p{Lu}[\pL'’.-]*){1,4}(?:,?\s*(?:MSc|BSc|MA|BA|PhD)\.?)*$`)
	personStart = regexp.MustCompile(`^(?:(?:Dr|Mag|DI|Ing|Prof|Dipl)\.?\s+)*\p{Lu}[\pL'’-]+(?:\s+(?:von|van|de|der|zu|da|di))*(?:\s+\p{Lu}[\pL'’-]+){1,3}(?:\s|$)`)
	article     = regexp.MustCompile(`(?i)\blit(?:\.|era|t\.)?\s*([a-f])\b|\b6\s*\(1\)\s*\(?([a-f])\)?|\b6\s*\(1\)\([a-f]\)`)
	markup      = regexp.MustCompile("[*_`]{1,3}")
	link        = regexp.MustCompile(`\[([^\]]*)\]\((?:mailto:)?([^)\s]*)\)`)
	comment     = regexp.MustCompile(`^\s*(#|//|;|--|<!--|/\*)+\s?`)
)

// which label is it?
func which(s string) (what, duty string) {
	s = strings.ToLower(strings.TrimFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ')' }))
	for _, l := range labels {
		if l.form.MatchString(s) {
			return l.what, l.duty
		}
	}
	return "", ""
}

func init() {
	for i := range labels {
		labels[i].form = regexp.MustCompile(`^(?:` + labels[i].words + `)(?:\s*\([^)]*\))?$`)
	}
}

// text of a file, line by line, with what each line names.
type text struct {
	kind  string
	lines []string // cleaned
	names [][]*Thing
	level []int // of headings
}

func newText(x Index, kind, cleaned string) *text {
	t := &text{kind: kind, lines: plaintext.Split(cleaned)}
	t.names, t.level = make([][]*Thing, len(t.lines)), make([]int, len(t.lines))
	fenced := false
	for i, l := range t.lines {
		if l == plaintext.Gap {
			continue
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
	add := func(line, to int, what string, v Value, things []*Thing) {
		for _, th := range things {
			f := Found{Thing: th, What: what, Value: v, Line: line + 1, Excerpt: t.excerpt(line, to)}
			if !slices.ContainsFunc(out, func(o Found) bool { return o.Thing == th && o.What == what && o.Value.Key(what) == v.Key(what) }) {
				out = append(out, f)
			}
		}
	}
	for i := range t.lines {
		for _, s := range t.says(i) {
			if things := t.about(i, at); len(things) > 0 {
				for _, v := range values(s.what, s.duty, s.value) {
					add(i, s.to, s.what, v, things)
				}
			}
		}
	}
	for _, r := range t.table() {
		for _, v := range values(r.what, r.duty, r.value) {
			add(r.line, r.line, r.what, v, r.things)
		}
	}
	if kind != "html" {
		for _, p := range t.prose() {
			add(p.from, p.to, "comment", Value{Text: p.text}, p.things)
		}
	}
	return out
}

type said struct {
	what, duty, value string
	to                int // last line of the value
}

// says returns the labels of a line with their values.
func (t *text) says(i int) []said {
	l := t.lines[i]
	if l == plaintext.Gap || strings.Count(l, "|") > 3 { // a row of a table with several columns: see table
		return nil
	}
	if labelLine.MatchString(l) { // the value stands below
		what, duty := which(l)
		var value []string
		j := i + 1
		for ; j < len(t.lines) && j <= i+8 && t.level[j] == 0; j++ {
			b := strings.TrimSpace(t.lines[j])
			if b == "" && len(value) == 0 || plaintext.Underline.MatchString(t.lines[j]) {
				continue
			}
			if b == "" || b == plaintext.Gap || labelLine.MatchString(b) || label.MatchString(b) && !phoneWord.MatchString(b) {
				break
			}
			value = append(value, strings.TrimLeft(b, "-*+#/ \t"))
		}
		sep := ", "
		if what != "contact" {
			sep = " "
		}
		if len(value) == 0 {
			return nil
		}
		return []said{{what, duty, strings.Join(value, sep), j - 1}}
	}
	at := label.FindAllStringIndex(l, -1)
	var out []said
	for n, m := range at {
		end := len(l)
		if n+1 < len(at) {
			end = at[n+1][0]
		}
		what, duty := which(l[m[0]:m[1]])
		if value := strings.TrimSpace(l[m[1]:end]); what != "" && value != "" && !strings.HasPrefix(value, "//") {
			to := i
			if what == "contact" && n == len(at)-1 {
				value, to = t.reach(i, value)
			}
			out = append(out, said{what, duty, value, to})
		}
	}
	return out
}

var (
	reachLine = regexp.MustCompile(`(?i)^[\s*_+#/>-]*(?:tel(?:efon)?|phone|mobil(?:e|telefon)?|handy|e-?mail|mail)\b`)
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
		if reachLine.MatchString(l) && plaintext.Indent(t.lines[j]) >= plaintext.Indent(t.lines[i]) {
			if email.MatchString(l) && !email.MatchString(value) || phone.MatchString(l) && !phone.MatchString(value) {
				value, to = value+", "+l, j
			}
			continue
		}
		if t.kind != "html" || l == plaintext.Gap || labelLine.MatchString(l) || otherLine.MatchString(l) && !register.MatchString(l) {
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
				what, duty := which(markup.ReplaceAllString(x, ""))
				head = append(head, said{what: what, duty: duty})
			}
			continue
		}
		if len(t.names[i]) == 0 {
			continue
		}
		for n, x := range c {
			if n < len(head) && head[n].what != "" && x != "" {
				out = append(out, cell{said{head[n].what, head[n].duty, x, i}, i, few(t.names[i])})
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
		letters := 0
		for j := from; j <= to; j++ {
			l := t.lines[j]
			if len(t.names[j]) > 0 {
				named = append(named, t.names[j])
			}
			if t.kind == "config" {
				m := comment.FindString(l)
				if m == "" {
					continue
				}
				l = l[len(m):]
			}
			if l == plaintext.Gap || strings.Count(l, "|") > 1 || len(t.says(j)) > 0 || plaintext.Fence.MatchString(l) {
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
func values(what, duty, s string) []Value {
	s = plain(s)
	if nothing.MatchString(s) || strings.Contains(s, plaintext.Gap) {
		return nil
	}
	switch what {
	case "contact":
		return contacts(duty, s)
	case "legal":
		if l := legal(s); len(l) > 0 {
			return []Value{{Legal: l}}
		}
		return nil
	case "processor", "recipient":
		if first := strings.ToLower(strings.Fields(s)[0]); slices.Contains([]string{"nein", "keine", "keiner", "no", "none"}, first) { // says a person, not a text
			return nil
		}
		return []Value{{Name: cut(s, 200)}}
	case "retention", "subjects":
		return []Value{{Text: cut(s, 500)}}
	}
	return []Value{{Text: cut(s, 1500)}}
}

func contacts(duty, s string) []Value {
	parts := regexp.MustCompile(`\s*(?:;|\s/\s|\s&\s|\s+und\s+|\s+and\s+)\s*`).Split(s, -1)
	if n := len(email.FindAllString(s, -1)); n > 1 && len(parts) == 1 {
		parts = strings.Split(s, ",")
	}
	var out []Value
	for _, p := range parts {
		v := Value{Duty: duty, Email: strings.ToLower(email.FindString(p))}
		rest := strings.Replace(p, email.FindString(p), "", 1)
		if v.Phone = strings.TrimSpace(phone.FindString(rest)); v.Phone != "" {
			rest = strings.Replace(rest, v.Phone, "", 1)
		}
		rest = phoneWord.ReplaceAllString(rest, "")
		for _, x := range strings.FieldsFunc(rest, func(r rune) bool { return strings.ContainsRune(",()<>[]|", r) }) {
			x = strings.Join(strings.Fields(strings.Trim(x, " .:-–")), " ")
			if person.MatchString(x) || unit.MatchString(x) && len(x) <= 100 {
				v.Name, v.Unit = x, unit.MatchString(x)
				break
			}
			if n := strings.TrimSpace(personStart.FindString(x)); n != "" && v.Email != "" { // "Eva Beispiel write a mail": the address says that it is somebody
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
	return out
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
