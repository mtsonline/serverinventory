package sources

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mtsonline/serverinventory/internal/model"
)

func TestVisit(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var asked []string
	pages := map[string]string{
		"/":          `<html><head><title>Shop</title><script>var kontakt="x@example.com"</script></head><body><h1>Shop</h1><a href="/impressum">Impressum</a> <a href="https://elsewhere.example.org/kontakt">Kontakt</a> <a href="/privacy">Datenschutz</a> <a href="/warenkorb">Warenkorb</a></body></html>`,
		"/impressum": `<h1>Impressum</h1><p>Medieninhaber: Muster GmbH, office [at] example.com</p><p>Passwort für Presse: Kranich7x</p>`,
		"/privacy":   `<table><tr><th>Datenschutzbeauftragte</th><td>Eva Beispiel <a href="mailto:dsb@example.com?subject=x">schreiben</a></td></tr></table><p>Zweck: Bestellungen</p>`,
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.Host+r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/away/":
			http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
		case "/file/":
			w.Header().Set("Content-Type", "application/pdf")
		case "/loop/":
			http.Redirect(w, r, "/loop/", http.StatusFound)
		default:
			if p, ok := pages[r.URL.Path]; ok {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = fmt.Fprint(w, p)
				return
			}
			w.WriteHeader(404)
		}
	})
	port := func(srv *httptest.Server) int {
		u, _ := url.Parse(srv.URL)
		n, _ := strconv.Atoi(u.Port())
		return n
	}
	open, safe := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer open.Close()
	defer safe.Close()
	dial := func(ctx context.Context, p int) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
	}
	for _, site := range []Site{{ID: 7, Name: "shop.example.com", Ports: []int{port(open)}}, {ID: 7, Name: "shop.example.com", Ports: []int{port(safe)}, TLS: true}} {
		items, n, failed, err := Visit(t.Context(), site, nil, dial)
		if err != nil || n != 3 || len(failed) != 0 {
			t.Fatalf("%v, %d pages, failed %v", err, n, failed)
		}
		out := []string{}
		for _, i := range items {
			if i.Thing.ID != 7 || i.Verified || strings.Contains(i.Excerpt, "geheim") || !strings.Contains(i.Excerpt, i.Value.Name) {
				t.Errorf("%+v", i)
			}
			out = append(out, i.File[strings.LastIndex(i.File, "/"):]+" "+i.What+" "+i.Value.Duty+" "+i.Value.Name+" "+i.Value.Email)
		}
		if got := strings.Join(out, "\n"); got != "/impressum contact business Muster GmbH office@example.com\n/privacy contact privacy Eva Beispiel dsb@example.com" {
			t.Error(got)
		}
	}
	for _, a := range asked {
		if !strings.HasPrefix(a, "GET shop.example.com") || strings.Contains(a, "warenkorb") {
			t.Errorf("asked for %s", a)
		}
	}
	for name, want := range map[string]string{"shop.example.com/away": "elsewhere", "shop.example.com/file": "no_page", "shop.example.com/loop": "elsewhere", "shop.example.com/none": "refused", "*.example.com": "no_page"} {
		if _, _, _, err := Visit(t.Context(), Site{Name: name, Ports: []int{port(open)}}, nil, dial); state(err) != want {
			t.Errorf("%s: %v, want %s", name, err, want)
		}
	}
	if _, _, _, err := Visit(t.Context(), Site{Name: "shop.example.com", Ports: []int{1}}, nil, dial); state(err) != "unreachable" {
		t.Errorf("nobody there: %v", err)
	}
}

// TestWhose: who is behind a website that says it without a label, and when the model is asked.
func TestWhose(t *testing.T) {
	t.Parallel()
	const team = `<title>Team | Institut für Moorkunde</title><h1>Team</h1><div>Prof. Dr. Eva Beispiel</div><div>eva.beispiel@example.com</div><div>Max Muster</div><div>max.muster@example.com</div><div>Rosa Probe</div><div>rosa.probe@example.com</div><div>Otto Test</div><div>otto.test@example.com</div><div>Ina Fall</div><div>ina.fall@example.com</div>`
	lead := map[string]model.Answer{"Eva Beispiel": {Thing: 1, What: "business", Quote: "Eva Beispiel"}}
	for _, c := range []struct {
		name  string
		pages map[string]string
		say   map[string]model.Answer
		want  string
		asked int // passages
	}{
		{"a team, the office stands in the title", map[string]string{"/": team}, lead, "business Institut für Moorkunde", 0},
		{"a team and nothing else", map[string]string{"/": `<h1>Willkommen</h1><a href="/team">Team</a>`, "/team": strings.Replace(team, "<title>Team | Institut für Moorkunde</title>", "", 1)}, lead, "business Eva Beispiel eva.beispiel@example.com", 1},
		{"a team, and the model knows nothing", map[string]string{"/": strings.Replace(team, " | Institut für Moorkunde", "", 1)}, nil, "", 1},
		{"a team with a marked head", map[string]string{"/": strings.Replace(team, "<div>eva.b", "<div>Institutsleiterin</div><div>eva.b", 1)}, nil, "business Prof. Dr. Eva Beispiel eva.beispiel@example.com", 0},
		{"one address of an office among many", map[string]string{"/": `<h1>Hallo</h1><a href="/kontakt">Kontakt</a>`, "/kontakt": `<h1>Kontakt</h1><p>office@example.com</p><p>eva@example.com</p><p>max@example.com</p><p>rosa@example.com</p><p>webmaster@example.com</p>`}, nil, "business office@example.com office@example.com\ntechnical webmaster@example.com webmaster@example.com", 1},
		{"copyright", map[string]string{"/": `<h1>Hallo</h1><footer>© 2019–2026 Fachbereich Geschichte | Design: Agentur Muster</footer>`}, nil, "business Fachbereich Geschichte", 0},
		{"the head of the page", map[string]string{"/": `<head><meta name="publisher" content="Muster GmbH"><meta name="author" content="Agentur Beispiel"></head><h1>Hallo</h1>`}, nil, "business Muster GmbH", 0},
		{"the title is no person", map[string]string{"/": `<title>Kontakt | Bunte Blumen</title><h1>Hallo</h1>`}, nil, "", 1},
		{"only data protection: the model is asked for the others", map[string]string{"/": `<p>Datenschutzbeauftragte: Rosa Probe</p><p>Die Seite betreut mit viel Freude Eva Beispiel aus dem Verein.</p>`}, lead, "privacy Rosa Probe\nbusiness Eva Beispiel", 1},
		{"written for people", map[string]string{"/": `<p>Medieninhaber: Muster GmbH</p><p>E-Mail: office (at) example (dot) com</p>`}, nil, "business Muster GmbH office@example.com", 0},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := c.pages[r.URL.Path]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = fmt.Fprint(w, p)
		}))
		u, _ := url.Parse(srv.URL)
		port, _ := strconv.Atoi(u.Port())
		m := &asker{say: c.say}
		items, _, _, err := Visit(t.Context(), Site{ID: 7, Name: "www.example.com", Ports: []int{port}}, m, func(ctx context.Context, _ int) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", u.Host)
		})
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, i := range items {
			out = append(out, i.Value.Duty+or(" ", i.Value.Name)+or(" ", i.Value.Email))
			if !strings.Contains(i.Excerpt, i.Value.Name) {
				t.Errorf("%s: %q is not in %q", c.name, i.Value.Name, i.Excerpt)
			}
		}
		if got := strings.Join(out, "\n"); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.name, got, c.want)
		}
		if len(m.got) != c.asked {
			t.Errorf("%s: asked %d times, want %d: %+v", c.name, len(m.got), c.asked, m.got)
		}
		for _, p := range m.got {
			if !p.Page {
				t.Errorf("%s: not asked as a page", c.name)
			}
		}
	}
}
