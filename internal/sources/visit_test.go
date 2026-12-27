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
