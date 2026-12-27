package helper

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckServer(t *testing.T) {
	for in, want := range map[string]string{
		"https://inventory.example.com":        "https://inventory.example.com",
		" https://inventory.example.com:8443/": "https://inventory.example.com:8443",
		"http://localhost:8087":                "http://localhost:8087",
		"http://127.0.0.1:8087":                "http://127.0.0.1:8087",
		"http://[::1]:8087":                    "http://[::1]:8087",
		"http://inventory.example.com":         "",
		"http://192.0.2.1":                     "",
		"http://localhost.example.com":         "",
		"https://a:b@inventory.example.com":    "",
		"https://inventory.example.com?x=1":    "",
		"inventory.example.com":                "",
		"file:///etc/passwd":                   "",
		"":                                     "",
	} {
		if got, err := CheckServer(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

// TestNoRedirect: the token goes to the server it was made for, and nowhere else.
func TestNoRedirect(t *testing.T) {
	seen := ""
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.Header.Get("Authorization") + "x" }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	client, err := NewClient("")
	if err != nil {
		t.Fatal(err)
	}
	h := &Helper{State: State{Server: srv.URL, Token: "sih_test"}, Client: client}
	if err := h.call(t.Context(), "POST", "next", nil, nil); err == nil || seen != "" {
		t.Fatalf("%v %q", err, seen)
	}
}

// TestRefusal: only our own server can say that a token is not valid any more.
func TestRefusal(t *testing.T) {
	if !errors.Is(refusal(401, "err.helper_token"), ErrRefused) || !errors.Is(refusal(401, "err.outpost_token"), ErrRefused) ||
		errors.Is(refusal(401, ""), ErrRefused) || errors.Is(refusal(502, "err.helper_token"), ErrRefused) {
		t.Fatal("wrong")
	}
}

func TestRanges(t *testing.T) {
	n, p, err := Ranges("192.0.2.77/24, 198.51.100.7 2001:db8::/32,192.0.2.0/24", "22, 2222,22")
	if err != nil || fmt.Sprint(n, p) != "[192.0.2.0/24 198.51.100.7/32 2001:db8::/32] [22 2222]" {
		t.Fatal(n, p, err)
	}
	for _, x := range [][2]string{{"", "22"}, {"192.0.2.0/33", "22"}, {"example.com", "22"}, {"192.0.2.0/24", ""}, {"192.0.2.0/24", "0"}, {"192.0.2.0/24", "65536"}, {"192.0.2.0/24", "-1"}} {
		if _, _, err := Ranges(x[0], x[1]); err == nil {
			t.Errorf("%v accepted", x)
		}
	}
}

// TestReach: only the networks and ports of the own settings, by whatever name.
func TestReach(t *testing.T) {
	nets, ports, err := Ranges("192.0.2.0/24,2001:db8::/32", "22")
	if err != nil {
		t.Fatal(err)
	}
	got := ""
	o := &Outpost{OutpostState: OutpostState{Networks: nets, Ports: ports}, Dial: func(_ context.Context, address string) (net.Conn, error) {
		got = address
		a, _ := net.Pipe()
		return a, nil
	}}
	for _, x := range []struct {
		host string
		port uint32
		want string
	}{
		{"192.0.2.9", 22, "192.0.2.9:22"},
		{"::ffff:192.0.2.9", 22, "192.0.2.9:22"},
		{"2001:db8::1", 22, "[2001:db8::1]:22"},
		{"192.0.2.9", 23, ""},
		{"192.0.2.9", 65536 + 22, ""},
		{"192.0.3.9", 22, ""},
		{"127.0.0.1", 22, ""},
		{"localhost", 22, ""},
		{"::1", 22, ""},
		{"2001:db8::1%eth0", 22, ""},
		{"", 22, ""},
	} {
		got = ""
		c, _, err := o.reach(t.Context(), x.host, x.port)
		if got != x.want || (err == nil) != (x.want != "") {
			t.Errorf("%s %d: %q %v", x.host, x.port, got, err)
		}
		if c != nil {
			_ = c.Close()
		}
		if x.want == "" && x.host != "" && !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("%s: %v", x.host, err)
		}
	}
}
