package sources

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html/charset"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// Site is a website to visit, on the server it was found on.
type Site struct {
	ID      int64
	Name    string   // domain, with folder
	Aliases []string // other names of the same website
	Ports   []int
	TLS     bool
}

const (
	maxPages  = 5
	maxPage   = 512 << 10
	pageTime  = 10 * time.Second
	pagePause = time.Second
)

// VisitStates besides new, ok and off say why nothing was read.
var VisitStates = []string{"new", "ok", "off", "outside", "unreachable", "elsewhere", "refused", "no_page", "error"}

var (
	errElsewhere = errors.New("leads to another address")
	imprint      = regexp.MustCompile(`(?i)impressum|imprint|legal[-_ ]?(notice|info)|offenlegung|medieninhaber`)
	contactPage  = regexp.MustCompile(`(?i)kontakt|contact|ansprechpartner`)
	privacyPage  = regexp.MustCompile(`(?i)datenschutz|privacy|data[-_ ]?protection|dsgvo|gdpr`)
	teamPage     = regexp.MustCompile(`(?i)\bteam\b|mitarbeite(?:r|nde)|\bpersonen\b|personal(?:verzeichnis|liste)|\bstaff\b|\bpeople\b|leitung|vorstand|organisation(?:seinheit)?\b|sekretariat|zust(?:ä|ae)ndig`)
	aboutPage    = regexp.MustCompile(`(?i)(?:über|ueber|ber)[-_ ]?uns|wir[-_ ]über[-_ ]uns|about|\binstitut\b|\babteilung\b|\bdepartment\b|wer[-_ ]wir[-_ ]sind|who[-_ ]we[-_ ]are`)
)

func (s Site) hosts() []string {
	var out []string
	for _, n := range append([]string{s.Name}, s.Aliases...) {
		n, _, _ = strings.Cut(strings.ToLower(n), "/")
		if n != "" && !strings.ContainsAny(n, "*:") {
			out = append(out, n)
		}
	}
	return out
}

// start is the address of the first page.
func (s Site) start() string {
	host, folder, _ := strings.Cut(s.Name, "/")
	if folder != "" {
		folder += "/"
	}
	scheme, usual := "http", 80
	if s.TLS {
		scheme, usual = "https", 443
	}
	port := usual
	if len(s.Ports) > 0 && !slices.Contains(s.Ports, usual) {
		if port = s.Ports[0]; port == 80 && s.TLS { // the way to https is a redirect
			port = usual
		}
	}
	if port != usual {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return scheme + "://" + host + "/" + folder
}

// Visit reads the start page of a website and the pages that say who is
// behind it: a few, one after the other, only with GET. dial connects to the
// server the website was found on, whatever DNS or a page says: a website
// cannot send the collector anywhere else. failed are pages that gave nothing
// this time. m (nil: none) is asked only where the rules did not find a name.
func Visit(ctx context.Context, s Site, m Asker, dial func(ctx context.Context, port int) (net.Conn, error)) (items []Item, pages int, failed []string, err error) {
	hosts := s.hosts()
	if len(hosts) == 0 {
		return nil, 0, nil, &Problem{"no_page", errors.New("no name")}
	}
	known := func(u *url.URL) bool {
		h := strings.ToLower(u.Hostname())
		return (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && (slices.Contains(hosts, h) || slices.Contains(hosts, "www."+h) || slices.Contains(hosts, strings.TrimPrefix(h, "www.")))
	}
	verified := true
	c := &http.Client{Timeout: pageTime,
		Transport: &http.Transport{MaxConnsPerHost: 1, MaxResponseHeaderBytes: 64 << 10,
			DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(address)
				if err != nil {
					return nil, err
				}
				n, err := strconv.Atoi(port)
				if err != nil {
					return nil, err
				}
				if n != 80 && n != 443 && !slices.Contains(s.Ports, n) {
					return nil, errElsewhere
				}
				return dial(ctx, n)
			},
			// Nothing secret is sent, and without https the page would be read as well. So a certificate that is
			// not valid is no reason to stop, but the person who decides about a suggestion gets to know it.
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, // #nosec G402 -- checked below, the result is shown
				VerifyConnection: func(cs tls.ConnectionState) error {
					o := x509.VerifyOptions{DNSName: cs.ServerName, Intermediates: x509.NewCertPool()}
					for _, x := range cs.PeerCertificates[1:] {
						o.Intermediates.AddCert(x)
					}
					if _, err := cs.PeerCertificates[0].Verify(o); err != nil {
						verified = false
					}
					return nil
				}},
		},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 || !known(r.URL) {
				return errElsewhere
			}
			return nil
		}}
	defer c.CloseIdleConnections()

	index := Index{}
	thing := []*Thing{{Kind: "sites", ID: s.ID}}
	read := func(address string) (*WebPage, *url.URL, error) {
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, nil, &Problem{"no_page", err}
		}
		r.Header.Set("User-Agent", "serverinventory (+https://github.com/mtsonline/serverinventory)")
		r.Header.Set("Accept", "text/html")
		r.Header.Set("Accept-Language", "de, en;q=0.8")
		a, err := c.Do(r)
		if errors.Is(err, errElsewhere) {
			return nil, nil, &Problem{"elsewhere", err}
		}
		if err != nil {
			return nil, nil, &Problem{"unreachable", err}
		}
		defer func() { _ = a.Body.Close() }()
		if a.StatusCode != http.StatusOK {
			return nil, nil, &Problem{"refused", errors.New(a.Status)}
		}
		kind, _, _ := mime.ParseMediaType(a.Header.Get("Content-Type"))
		if kind != "text/html" && kind != "application/xhtml+xml" {
			return nil, nil, &Problem{"no_page", errors.New("not HTML")}
		}
		text, err := charset.NewReader(io.LimitReader(a.Body, maxPage), a.Header.Get("Content-Type"))
		if err != nil {
			return nil, nil, &Problem{"no_page", err}
		}
		b, err := io.ReadAll(text)
		if err != nil {
			return nil, nil, &Problem{"unreachable", err}
		}
		p := ParsePage(string(b))
		return &p, a.Request.URL, nil
	}
	var texts []pageText
	note := func(p *WebPage, at *url.URL, kind pageKind) {
		clean := plaintext.Clean(p.Text, "html")
		t := pageText{clean: clean, address: at.String(), kind: kind, verified: verified && at.Scheme == "https", title: p.Title}
		texts = append(texts, t)
		found := slices.DeleteFunc(Read(index, "html", clean, thing), func(f Found) bool { return f.What != "contact" })
		for _, f := range found {
			if !slices.ContainsFunc(items, func(i Item) bool { return i.Value.Key(i.What) == f.Value.Key(f.What) }) {
				items = append(items, Item{Found: f, File: t.address, Verified: t.verified})
			}
		}
	}

	first, at, err := read(s.start())
	if err != nil {
		return nil, 0, nil, err
	}
	pages = 1
	note(first, at, startOf)
	type next struct {
		address string
		kind    pageKind
	}
	var queue []next
	visited := []string{at.String()}
	for _, k := range []struct {
		kind pageKind
		form *regexp.Regexp
	}{{imprintOf, imprint}, {contactOf, contactPage}, {privacyOf, privacyPage}, {teamOf, teamPage}, {aboutOf, aboutPage}} {
		for _, l := range first.Links {
			u, err := at.Parse(l.Href)
			if err != nil || !known(u) || !k.form.MatchString(l.Text) && !k.form.MatchString(u.Path) {
				continue
			}
			u.Fragment = ""
			if a := u.String(); !slices.Contains(visited, a) {
				visited = append(visited, a)
				queue = append(queue, next{a, k.kind})
				break // one page of each kind
			}
		}
	}
	for _, n := range queue {
		if pages >= maxPages {
			break
		}
		select {
		case <-ctx.Done():
			return nil, 0, nil, &Problem{"unreachable", ctx.Err()}
		case <-time.After(pagePause):
		}
		p, at, err := read(n.address)
		if err != nil { // the others may still say something
			failed = append(failed, n.address)
			continue
		}
		pages++
		note(p, at, n.kind)
	}
	items = settled(items)
	items = append(items, whose(thing[0], items, texts)...)
	if m == nil || slices.ContainsFunc(items, func(i Item) bool { return i.Value.Duty != "privacy" && i.Value.Name != i.Value.Email }) {
		return items, pages, failed, nil
	}
	ask, cancel := context.WithTimeout(ctx, modelTime)
	defer cancel()
	for _, p := range worthAsking(s.Name, thing[0], texts) {
		answers, err := m.Ask(ask, p.Passage.Passage)
		if err != nil { // then it stays with what the rules say
			break
		}
		found := slices.DeleteFunc(p.Items(p.address, answers), func(i Item) bool { return i.What != "contact" })
		for i := range found {
			found[i].Verified = p.verified
		}
		items = more(items, found)
	}
	return byName(items), pages, failed, nil
}

// pageKind is what a page of a website is about.
type pageKind int

const (
	startOf pageKind = iota
	imprintOf
	contactOf
	privacyOf
	teamOf
	aboutOf
)

type pageText struct {
	clean, address, title string
	kind                  pageKind
	verified              bool
}

const (
	maxAsked  = 4 // passages of one website for the model
	modelTime = 2 * time.Minute
)

// settled does for all pages together what settle does for one.
func settled(items []Item) []Item {
	var all []Found
	for _, i := range items {
		all = append(all, i.Found)
	}
	keep := settle(all)
	return slices.DeleteFunc(items, func(i Item) bool {
		return !slices.ContainsFunc(keep, func(f Found) bool { return f.Value.Key(f.What) == i.Value.Key(i.What) })
	})
}

// byName leaves out an address without a name once somebody with it is named.
func byName(items []Item) []Item {
	return slices.DeleteFunc(slices.Clone(items), func(i Item) bool {
		return i.Value.Email != "" && i.Value.Name == i.Value.Email && slices.ContainsFunc(items, func(o Item) bool {
			return o.Value.Email == i.Value.Email && o.Value.Name != o.Value.Email && o.Value.Duty == i.Value.Duty
		})
	})
}

var (
	// an institute or department names itself in the title, in the first heading or beside the ©
	officeName = regexp.MustCompile(`(?i)^(?:[\pL.-]+ )?[\pL-]*(?:institute?|abteilung|fachabteilung|fachbereich|fachgruppe|arbeitsgruppe|forschungsgruppe|referat|dezernat|fakultät|lehrstuhl|professur|zentrum|fachschaft|stabsstelle|department|division|faculty|centre|center|research group|chair) (?:für|fuer|der|des|of|for|on) \pL|^(?:abteilung|referat|dezernat|fachbereich|institut|department) \p{Lu}[\pL ,&-]+$|^[\pL -]{3,60} (?:institute|department|faculty)$`)
	copyright  = regexp.MustCompile(`(?i)©|\(c\)\s|copyright`)
	rights     = regexp.MustCompile(`(?i)©|\(c\)|copyright|(?:19|20)\d\d(?:\s*[-–/]\s*(?:(?:19|20)\d\d|\d\d))?|\b(?:by|von)\b|all rights reserved.*|alle rechte vorbehalten.*`)
	parted     = regexp.MustCompile(`\s+[|·•–—-]\s+|\s*[|•·»>]\s*|:\s`)
)

// whose finds who is behind a website where no page says it with a label: the
// office that names itself, and the one mail address that is not of a person.
// Of several people on a page it picks nobody.
func whose(thing *Thing, items []Item, texts []pageText) []Item {
	have := func(duty string) bool {
		return slices.ContainsFunc(items, func(i Item) bool { return i.Value.Duty == duty })
	}
	by := slices.Clone(texts)
	slices.SortStableFunc(by, func(a, b pageText) int { return rank[b.kind] - rank[a.kind] })
	type at struct {
		value Value
		page  pageText
		line  int
	}
	var office *at
	boxes := map[string][]at{}
	var alone *at // the only address of the legal notice
	for _, p := range by {
		lines := plaintext.Split(p.clean)
		var here []at
		for n, l := range lines {
			for _, a := range email.FindAllString(strings.ToLower(l), -1) {
				if !slices.ContainsFunc(here, func(x at) bool { return x.value.Email == a }) {
					here = append(here, at{Value{Name: a, Email: a}, p, n})
				}
			}
			if office != nil {
				continue
			}
			own := copyright.MatchString(l)
			if !own && plaintext.Heading(lines, n) != 1 && (p.title == "" || strings.TrimSpace(l) != strings.TrimSpace(unhide(p.title))) {
				continue
			}
			for _, x := range parted.Split(strings.Trim(l, "# "), -1) {
				if own {
					x = rights.ReplaceAllString(x, " ")
				}
				x = strings.Join(strings.Fields(strings.Trim(x, " .,;:-–")), " ")
				if officeName.MatchString(x) && len(x) <= 120 || own && isUnit(x) && looksNamed(x) {
					office = &at{Value{Name: x, Unit: true}, p, n}
					break
				}
			}
		}
		if p.kind == privacyOf || p.kind == startOf && len(by) > 1 && len(here) > 1 {
			continue
		}
		if p.kind == imprintOf && len(here) == 1 && alone == nil {
			alone = &here[0]
		}
		for _, x := range here {
			if d := mailbox(x.value.Email); d != "" && !slices.ContainsFunc(boxes[d], func(o at) bool { return o.value.Email == x.value.Email }) {
				boxes[d] = append(boxes[d], x)
			}
		}
	}
	var out []Item
	add := func(duty string, x *at) {
		if x == nil || have(duty) {
			return
		}
		x.value.Duty = duty
		t := &text{lines: plaintext.Split(x.page.clean)}
		out = append(out, Item{Found: Found{Thing: thing, What: "contact", Value: x.value, Line: x.line + 1, Excerpt: t.excerpt(x.line, x.line)}, File: x.page.address, Verified: x.page.verified})
	}
	var box *at
	if b := boxes["business"]; len(b) == 1 {
		box = &b[0]
	} else if len(b) == 0 {
		box = alone
		if box != nil && mailbox(box.value.Email) == "technical" {
			box = nil
		}
	}
	if office != nil && box != nil && box.page.address == office.page.address && mailbox(box.value.Email) == "business" {
		office.value.Email = box.value.Email
	}
	if office != nil {
		add("business", office)
	} else {
		add("business", box)
	}
	if b := boxes["technical"]; len(b) == 1 {
		add("technical", &b[0])
	}
	return out
}

// rank: which page says best who is behind a website.
var rank = map[pageKind]int{imprintOf: 4, contactOf: 3, teamOf: 3, aboutOf: 2, startOf: 1, privacyOf: 0}

type pagePassage struct {
	Passage
	address  string
	verified bool
	worth    int
}

var leads = regexp.MustCompile(`(?i)leit(?:ung|er)|vorst(?:and|änd)|direktor|dekan|head of|director|\bchair|geschäftsführ|verantwort|zuständig|responsible|institut|abteilung|department|fachbereich|lehrstuhl|webmaster|betreu|betreib|verein|gmbh|obmann|obfrau`)

// worthAsking are the few passages of all pages that most likely say who is
// behind the website, the best first.
func worthAsking(site string, thing *Thing, texts []pageText) []pagePassage {
	var out []pagePassage
	for _, t := range texts {
		for n, p := range pagePassages(site, thing, t.clean) {
			w := pagePassage{p, t.address, t.verified, rank[t.kind]*2 - 2*n}
			if leads.MatchString(p.Text) {
				w.worth += 4
			}
			if email.MatchString(p.Text) {
				w.worth += 2
			}
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(a, b pagePassage) int { return b.worth - a.worth })
	return out[:min(len(out), maxAsked)]
}

// pagePassages are the pieces of a page that may say who is behind it. The
// lines of a page hang together, whatever stands between them.
func pagePassages(site string, about *Thing, clean string) []Passage {
	t := newText(Index{}, "html", clean)
	var g group
	g.put(site, []*Thing{about})
	var body []string
	var lines []int
	for i, l := range t.lines {
		if l = strings.TrimSpace(l); l != "" && l != plaintext.Gap {
			body, lines = append(body, l), append(lines, i+1)
		}
	}
	out := t.parts(g, body, lines)
	for i := range out {
		out[i].Page = true
	}
	return out
}
