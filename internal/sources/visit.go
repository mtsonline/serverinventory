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
	aboutPage    = regexp.MustCompile(`(?i)über[-_ ]?uns|ueber[-_ ]?uns|about|\bteam\b`)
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
// this time. m (nil: none) is asked only where the rules found nobody.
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
	type said struct {
		clean, address string
		verified       bool
	}
	var texts []said
	note := func(p *WebPage, at *url.URL, isImprint bool) {
		clean := plaintext.Clean(p.Text, "html")
		texts = append(texts, said{clean, at.String(), verified && at.Scheme == "https"})
		found := slices.DeleteFunc(Read(index, "html", clean, thing), func(f Found) bool { return f.What != "contact" })
		if len(found) == 0 && isImprint { // no label, but only one address: that is the one
			if m := slices.Compact(slices.Sorted(slices.Values(email.FindAllString(strings.ToLower(clean), -1)))); len(m) == 1 {
				lines := plaintext.Split(clean)
				n := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(strings.ToLower(l), m[0]) })
				t := &text{lines: lines}
				found = []Found{{Thing: thing[0], What: "contact", Value: Value{Duty: "business", Name: m[0], Email: m[0]}, Line: n + 1, Excerpt: t.excerpt(n, n)}}
			}
		}
		for _, f := range found {
			if !slices.ContainsFunc(items, func(i Item) bool { return i.Value.Key(i.What) == f.Value.Key(f.What) }) {
				items = append(items, Item{Found: f, File: at.String(), Verified: verified && at.Scheme == "https"})
			}
		}
	}

	first, at, err := read(s.start())
	if err != nil {
		return nil, 0, nil, err
	}
	pages = 1
	note(first, at, false)
	type next struct {
		address string
		imprint bool
	}
	var queue []next
	visited := []string{at.String()}
	for _, form := range []*regexp.Regexp{imprint, contactPage, privacyPage, aboutPage} {
		for _, l := range first.Links {
			u, err := at.Parse(l.Href)
			if err != nil || !known(u) || !form.MatchString(l.Text) && !form.MatchString(u.Path) {
				continue
			}
			u.Fragment = ""
			if a := u.String(); !slices.Contains(visited, a) {
				visited = append(visited, a)
				queue = append(queue, next{a, form == imprint})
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
		note(p, at, n.imprint)
	}
	if m == nil || len(items) > 0 {
		return items, pages, failed, nil
	}
	ask, cancel := context.WithTimeout(ctx, modelTime)
	defer cancel()
	left := maxAsked
	for _, t := range append(texts[1:len(texts):len(texts)], texts[0]) { // the start page last
		for _, p := range pagePassages(s.Name, thing[0], t.clean) {
			if left--; left < 0 {
				return items, pages, failed, nil
			}
			answers, err := m.Ask(ask, p.Passage)
			if err != nil { // then it stays with what the rules say
				return items, pages, failed, nil
			}
			found := slices.DeleteFunc(p.Items(t.address, answers), func(i Item) bool { return i.What != "contact" })
			for i := range found {
				found[i].Verified = t.verified
			}
			items = more(items, found)
		}
	}
	return items, pages, failed, nil
}

const (
	maxAsked  = 4 // passages of one website for the model
	modelTime = 2 * time.Minute
)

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
	return t.parts(g, body, lines)
}
