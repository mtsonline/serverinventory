package targets

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

// States of a target. local: the server itself, nothing to ask; no_list: no
// own network is set, so nothing is asked; outside: not in the own network.
var States = []string{"new", "ok", "local", "no_list", "outside", "off", "no_name", "no_web", "unreachable", "error"}

const (
	maxPage = 256 << 10
	askTime = 15 * time.Second
)

// Answer is what a target says about itself.
type Answer struct {
	Status   int
	Server   string // what the web server calls itself
	Product  string // generator of the page, or the language behind it
	Title    string
	Location string // where it sends visitors on; nobody goes there
}

var space = regexp.MustCompile(`\s+`)

func short(s string, n int) string {
	s = strings.TrimSpace(space.ReplaceAllString(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '\uFFFD' || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, " ")), " "))
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// noWeb are ports of services that could take a line of HTTP for an order
// or print it. The configuration of a server is not trusted to name them.
var noWeb = []int{1, 7, 9, 11, 13, 15, 17, 19, 20, 21, 22, 23, 25, 37, 42, 43, 53, 69, 79, 87, 95, 101, 102, 109, 110, 111, 113, 115, 117, 119, 123, 135, 137, 139, 143, 161, 179, 389, 427, 445, 465, 502, 512, 513, 514, 515, 526, 530, 531, 532, 540, 548, 554, 556, 563, 587, 601, 636, 989, 990, 993, 995, 1433, 1521, 1719, 1720, 1723, 2049, 3306, 3389, 3659, 4045, 4190, 5060, 5061, 5432, 5672, 6000, 6379, 6566, 6665, 6666, 6667, 6668, 6669, 6679, 6697, 9100, 10080, 11211, 27017}

// Web: a port that may be asked for a page.
func Web(port int) bool { return !slices.Contains(noWeb, port) }

// Reachable leaves out addresses that mean something else for everybody who
// uses them: this machine itself, the neighbours on the cable (there are the
// credentials of cloud servers), many at once.
func Reachable(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast() && ip != netip.AddrFrom4([4]byte{255, 255, 255, 255})
}

// Ask gets the start page of a target, once, and follows nothing. name is the
// website visitors ask for ("" or with "*": the target itself). No path of
// the configuration is used: what a GET does there is not known.
func Ask(ctx context.Context, t Target, name string, dial func(context.Context) (net.Conn, error)) (*Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, askTime)
	defer cancel()
	host := t.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	scheme, usual := "http", 80
	if t.TLS {
		scheme, usual = "https", 443
	}
	if t.Port != usual {
		host += ":" + strconv.Itoa(t.Port)
	}
	tr := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) },
		// nothing secret is sent, and servers behind a proxy rarely have a certificate others trust
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}} // #nosec G402 -- see above
	defer tr.CloseIdleConnections()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+host+"/", nil)
	if err != nil {
		return nil, err
	}
	if name, _, _ = strings.Cut(strings.ToLower(name), "/"); hostName.MatchString(name) {
		r.Host = name
	}
	r.Header.Set("User-Agent", "serverinventory (+https://github.com/mtsonline/serverinventory)")
	r.Header.Set("Accept", "text/html")
	a, err := tr.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	defer func() { _ = a.Body.Close() }()
	out := &Answer{Status: a.StatusCode, Server: short(a.Header.Get("Server"), 100), Product: short(a.Header.Get("X-Powered-By"), 100), Location: short(location(a.Header.Get("Location")), 300)}
	kind := a.Header.Get("Content-Type")
	if !strings.HasPrefix(strings.ToLower(kind), "text/html") {
		return out, nil
	}
	text, err := charset.NewReader(io.LimitReader(a.Body, maxPage), kind)
	if err != nil {
		if errors.Is(err, io.EOF) { // an empty page
			return out, nil
		}
		return nil, err
	}
	title, generator := head(text)
	out.Title = short(title, 200)
	if generator != "" {
		out.Product = short(generator, 100)
	}
	return out, nil
}

// location without what may be secret in it.
func location(s string) string {
	s, _, _ = strings.Cut(s, "?")
	s, _, _ = strings.Cut(s, "#")
	if a, b, ok := strings.Cut(s, "://"); ok {
		at, rest, more := strings.Cut(b, "/")
		if at = at[strings.LastIndex(at, "@")+1:]; more {
			at += "/" + rest
		}
		s = a + "://" + at
	}
	return s
}

// head reads the title and the generator of a page.
func head(r io.Reader) (title, generator string) {
	z := html.NewTokenizer(r)
	in := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return title, generator
		case html.TextToken:
			if in {
				title += string(z.Text())
			}
		case html.EndTagToken:
			if n, _ := z.TagName(); string(n) == "title" {
				in = false
			} else if string(n) == "head" {
				return title, generator
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			switch t.Data {
			case "title":
				in = title == ""
			case "body":
				return title, generator
			case "meta":
				at := map[string]string{}
				for _, a := range t.Attr {
					at[a.Key] = a.Val
				}
				if strings.EqualFold(at["name"], "generator") && generator == "" {
					generator = at["content"]
				}
			}
		}
	}
}
