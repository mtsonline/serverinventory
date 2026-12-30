package sources

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// WebPage is what a web page says, as text, and where it leads.
type WebPage struct {
	Title string
	Text  string
	Links []Link
}

// Link of a page.
type Link struct{ Href, Text string }

var blocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Br: true, atom.Li: true, atom.Tr: true, atom.Section: true, atom.Article: true, atom.Header: true, atom.Footer: true, atom.Main: true, atom.Nav: true,
	atom.Address: true, atom.Dt: true, atom.Dd: true, atom.Dl: true, atom.Ul: true, atom.Ol: true, atom.Table: true, atom.Blockquote: true, atom.Pre: true, atom.Hr: true, atom.Fieldset: true}
var headings = map[atom.Atom]string{atom.H1: "# ", atom.H2: "## ", atom.H3: "### ", atom.H4: "#### ", atom.H5: "##### ", atom.H6: "###### "}

// silent is not for people to read; forms ask, they do not tell.
var silent = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Noscript: true, atom.Template: true, atom.Svg: true, atom.Iframe: true, atom.Select: true, atom.Textarea: true, atom.Input: true, atom.Button: true}

var (
	// addresses written so that machines do not collect them: max [at] example [dot] com
	atSign = regexp.MustCompile(`(?i)\s*[\[({<]\s*(?:at|ät|@|klammeraffe|affenschwanz)\s*[\])}>]\s*|_at_`)
	dot    = regexp.MustCompile(`(?i)\s*[\[({<]\s*(?:dot|punkt)\s*[\])}>]\s*`)
	spoken = regexp.MustCompile(`(?i)([\pL\pN._-]+) (?:at|ät) ([\pL\pN-]+(?: (?:dot|punkt) [\pL\pN-]+)* (?:dot|punkt) \pL{2,})`)
	points = regexp.MustCompile(`(?i) (?:dot|punkt) `)
	hidden = regexp.MustCompile(`(?i)[\[({<_ ](?:at|ät|@|klammeraffe|affenschwanz)[\])}>_ ]|[\[({<]\s+(?:at|ät|@)\s+[\])}>]`)
	spaces = regexp.MustCompile(`[ \t\r\f\v\x{00a0}]+`)
	empty  = regexp.MustCompile(`\n[ \n]*\n`)
)

// metas are fields in the head of a page that say who is behind it. "author"
// is not among them: there often stands who made the design.
var metas = map[string]string{"publisher": "publisher", "dc.publisher": "publisher", "dcterms.publisher": "publisher", "article:publisher_name": "publisher", "owner": "owner", "contact": "contact", "reply-to": "contact", "copyright": "©", "dc.rights": "©", "dcterms.rights": "©"}

func told(n *html.Node) string {
	var name, content string
	for _, a := range n.Attr {
		switch a.Key {
		case "name", "property":
			name = strings.ToLower(strings.TrimSpace(a.Val))
		case "content":
			content = strings.Join(strings.Fields(a.Val), " ")
		}
	}
	if metas[name] == "" || content == "" || len(content) > 300 || strings.Contains(content, "://") {
		return ""
	}
	if metas[name] == "©" {
		return "\n© " + content + "\n"
	}
	return "\n" + metas[name] + ": " + content + "\n"
}

func unhide(l string) string {
	l = spoken.ReplaceAllStringFunc(l, func(m string) string {
		p := spoken.FindStringSubmatch(m)
		return p[1] + "@" + points.ReplaceAllString(p[2], ".")
	})
	return dot.ReplaceAllString(atSign.ReplaceAllString(l, "@"), ".")
}

// ParsePage turns HTML into text: a line per block, headings with #.
func ParsePage(source string) WebPage {
	var p WebPage
	doc, err := html.Parse(strings.NewReader(source)) // follows the standard: takes anything, limited in depth
	if err != nil {
		return p
	}
	var b strings.Builder
	var walk func(n *html.Node, depth int)
	walk = func(n *html.Node, depth int) {
		if depth > 512 {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(spaces.ReplaceAllString(strings.ReplaceAll(n.Data, "\n", " "), " "))
			return
		}
		if n.Type == html.ElementNode && silent[n.DataAtom] {
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Title && n.FirstChild != nil && p.Title == "" {
			p.Title = strings.Join(strings.Fields(n.FirstChild.Data), " ")
			p.Title = strings.NewReplacer("|", "·", ": ", " · ", "=", "·").Replace(p.Title) // "Kontakt | Beispiel" is no statement
			b.WriteString("\n" + p.Title + "\n")
			return
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.Meta {
			b.WriteString(told(n))
			return
		}
		block := n.Type == html.ElementNode && (blocks[n.DataAtom] || headings[n.DataAtom] != "")
		if block {
			b.WriteString("\n" + headings[n.DataAtom])
		}
		start := b.Len()
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, depth+1)
		}
		if n.Type == html.ElementNode && n.DataAtom == atom.A {
			href := ""
			for _, a := range n.Attr {
				if a.Key == "href" {
					href = strings.TrimSpace(a.Val)
				}
			}
			text := strings.TrimSpace(b.String()[start:])
			if to, isMail := strings.CutPrefix(strings.ToLower(href), "mailto:"); isMail {
				if to, _, _ = strings.Cut(to, "?"); !strings.Contains(strings.ToLower(text), to) {
					b.WriteString(" " + to + " ")
				}
			} else if href != "" && len(p.Links) < 2000 {
				p.Links = append(p.Links, Link{href, text})
			}
		}
		if n.Type == html.ElementNode && (n.DataAtom == atom.Td || n.DataAtom == atom.Th) {
			b.WriteString(" | ")
		}
		if block {
			b.WriteString("\n")
		}
	}
	walk(doc, 0)
	lines := strings.Split(b.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(unhide(lines[i]))
	}
	p.Text = strings.TrimSpace(empty.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
	return p
}
