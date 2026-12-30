package targets

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"http://10.0.0.5:8080/app/":                  "10.0.0.5:8080 false",
		"http://10.0.0.5:8080, http://10.0.0.6:8080": "10.0.0.5:8080 false, 10.0.0.6:8080 false",
		"https://Backend.Example.com":                "backend.example.com:443 true",
		"https://www.example.com$request_uri":        "www.example.com:443 true",
		"https://www.example.com%{REQUEST_URI}":      "www.example.com:443 true",
		"https://www.example.com{uri}":               "www.example.com:443 true",
		"https://user:secret@www.example.com/":       "www.example.com:443 true",
		":3000":                                      ":3000 false",
		"localhost:3000, 127.0.0.1:3000, [::1]:3000": ":3000 false",
		"http://0.0.0.0:81":                          ":81 false",
		"[2001:db8::1]:8080":                         "2001:db8::1:8080 false",
		"http://[2001:db8::1]":                       "2001:db8::1:80 false",
		"app:3000":                                   "app:3000 false",
		"h2c://app":                                  "app:80 false",
		"https://$host$request_uri":                  "",
		"https://www.$host/":                         "",
		"https://{host}{uri}":                        "",
		"https://www$sub.example.com$request_uri":    "",
		"http://$backend":                            "",
		"app":                                        "",
		"unix//run/app.sock":                         "",
		"http://unix:/run/app.sock:/":                "",
		"/run/app.sock":                              "",
		"ajp://10.0.0.5:8009":                        "",
		"http://10.0.0.5:0, http://10.0.0.5:99999, http://a b/, http://": "",
		"": "",
	} {
		got := []string{}
		for _, x := range Parse(in) {
			got = append(got, fmt.Sprintf("%s:%d %t", x.Host, x.Port, x.TLS))
		}
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%q: %q, want %q", in, s, want)
		}
	}
	if n := len(Parse(strings.Repeat("a.example.com:1,", 3) + func() (s string) {
		for i := range 50 {
			s += fmt.Sprintf("a.example.com:%d,", i+10)
		}
		return
	}())); n != Max {
		t.Error(n)
	}
}

func TestReachable(t *testing.T) {
	for ip, want := range map[string]bool{"10.0.0.1": true, "2001:db8::1": true, "192.0.2.1": true, "127.0.0.1": false, "::ffff:127.0.0.1": false, "::1": false, "0.0.0.0": false, "169.254.169.254": false, "fe80::1": false, "224.0.0.1": false, "255.255.255.255": false} {
		if Reachable(netip.MustParseAddr(ip)) != want {
			t.Error(ip)
		}
	}
	if Web(25) || Web(9100) || Web(22) || !Web(80) || !Web(8080) || !Web(3000) {
		t.Error("ports")
	}
}

func TestAsk(t *testing.T) {
	asked := []string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.Method+" "+r.Host+r.URL.String())
		w.Header().Set("Server", "nginx")
		w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
		if r.Host == "away.example.com" {
			w.Header().Set("Location", "https://user:geheim@else.example.com/login?token=geheim")
			w.WriteHeader(302)
			return
		}
		_, _ = w.Write([]byte("<html><head><title>\n  B\xfccher &#27;&#x202e;&amp; mehr </title><meta NAME=Generator content='WordPress 6.8.1'></head><body><title>x</title>" + strings.Repeat("x", 1<<20)))
	}))
	defer srv.Close()
	dial := func(context.Context) (net.Conn, error) { return net.Dial("tcp", srv.Listener.Addr().String()) }
	x := Target{Host: "10.0.0.5", Port: 8443, TLS: true}
	a, err := Ask(t.Context(), x, "Shop.example.com/blog", dial)
	if err != nil || a.Status != 200 || a.Title != "Bücher & mehr" || a.Product != "WordPress 6.8.1" || a.Server != "nginx" {
		t.Errorf("%+v %v", a, err)
	}
	if a, err = Ask(t.Context(), x, "away.example.com", dial); err != nil || a.Status != 302 || a.Location != "https://else.example.com/login" {
		t.Errorf("%+v %v", a, err)
	}
	if _, err = Ask(t.Context(), x, "*.example.com", dial); err != nil {
		t.Error(err)
	}
	// only the start page, and nobody goes where it leads
	if s := strings.Join(asked, " "); s != "GET shop.example.com/ GET away.example.com/ GET 10.0.0.5:8443/" {
		t.Error(s)
	}
}
