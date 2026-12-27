package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// serve stands in for the model on a socket.
func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "si-model") // the path of a socket must be short
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "m.sock"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	_ = srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(func() { srv.Close(); _ = os.RemoveAll(dir) })
	return New(filepath.Join(dir, "m.sock"))
}

func said(content, finish string) string {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": finish, "message": map[string]string{"role": "assistant", "content": content}}}})
	return string(b)
}

func TestAsk(t *testing.T) {
	var got map[string]any
	content, finish, status := "", "stop", 200
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(status)
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"small"}]}`)
		case "/v1/chat/completions":
			got = nil
			_ = json.NewDecoder(r.Body).Decode(&got)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, said(content, finish))
		}
	})
	p := Passage{Things: []string{"shop.example.com", "db"}, Text: "Um shop.example.com kümmert sich Eva\nMuster, gehostet bei Cloud AG. Daten bis 2024, dann zwei Jahre."}
	content = `{"found":[{"thing":1,"what":"technical","quote":"Eva Muster"},{"thing":1,"what":"technical","quote":"Eva Muster"},{"thing":1,"what":"technical","quote":"Max Erfunden"},{"thing":3,"what":"technical","quote":"Eva"},
		{"thing":1,"what":"technical","quote":"Eva Must"},{"thing":1,"what":"boss","quote":"Eva"},{"thing":1,"what":"purpose","quote":"shop.example.com"},{"thing":1,"what":"retention","quote":"2024"},{"thing":1,"what":"retention","quote":"zwei Jahre."},
		{"thing":1,"what":"processor","quote":"Cloud AG"},{"thing":1,"what":"technical","quote":"Cloud AG"}]}`
	a, err := c.Ask(t.Context(), p)
	want := []Answer{{1, "technical", "Eva Muster"}, {1, "retention", "zwei Jahre"}, {1, "processor", "Cloud AG"}}
	if err != nil || !slices.Equal(a, want) {
		t.Errorf("%v %+v", err, a)
	}
	if n := len(got["messages"].([]any)); n != 2+2*len(shown) || got["temperature"] != 0.0 {
		t.Errorf("asked: %d messages, %v", n, got["temperature"])
	}
	finish = "length" // no end
	if a, err := c.Ask(t.Context(), p); err != nil || len(a) != 0 {
		t.Errorf("%v %+v", err, a)
	}
	if n, err := c.Name(t.Context()); err != nil || n != "small" {
		t.Errorf("%q %v", n, err)
	}
	status = 503 // loading
	if _, err := c.Ask(t.Context(), p); !errors.Is(err, ErrNotReady) {
		t.Error(err)
	}
	if _, err := c.Name(t.Context()); !errors.Is(err, ErrNotReady) {
		t.Error(err)
	}
	status = 500
	if _, err := c.Ask(t.Context(), p); err == nil || errors.Is(err, ErrNotReady) {
		t.Error(err)
	}
	if _, err := New("/nowhere/m.sock").Ask(t.Context(), p); !errors.Is(err, ErrNotReady) {
		t.Error(err)
	}
	if _, err := c.Ask(t.Context(), Passage{Things: []string{"a"}, Text: strings.Repeat("ä", MaxText+1)}); err == nil {
		t.Error("too long")
	}
	slow := serve(t, func(http.ResponseWriter, *http.Request) { time.Sleep(200 * time.Millisecond) })
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := slow.Ask(ctx, p); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

// TestExamples: what the measurement expects stands in the examples, and they are not shown to the model.
func TestExamples(t *testing.T) {
	for _, f := range []string{"examples.json", "control.json"} {
		b, err := os.ReadFile(filepath.Join("testdata", f))
		if err != nil {
			t.Fatal(err)
		}
		var list []struct {
			ID string `json:"id"`
			Passage
			Want []Answer `json:"want"`
		}
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		for _, e := range list {
			for _, w := range e.Want {
				if w.Thing < 1 || w.Thing > len(e.Things) || !slices.Contains(Whats, w.What) || !slices.ContainsFunc(strings.Split(w.Quote, "|"), func(q string) bool { return strings.Contains(e.Text, q) }) {
					t.Errorf("%s %s: %+v", f, e.ID, w)
				}
			}
			for _, s := range shown {
				if s.Text == e.Text {
					t.Errorf("%s %s is shown", f, e.ID)
				}
			}
		}
	}
	for _, s := range shown {
		if got := check(s.Passage, s.Answers); !slices.Equal(got, s.Answers) {
			t.Errorf("shown: %+v", got)
		}
	}
}

func TestFetch(t *testing.T) {
	data := strings.Repeat("model", 1000)
	h := sha256.Sum256([]byte(data))
	give, asked := data, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			_, _ = fmt.Fprint(w, `{"token":"abc"}`)
			return
		}
		if asked++; r.Header.Get("Authorization") != "Bearer abc" {
			w.WriteHeader(401)
			return
		}
		_, _ = io.WriteString(w, give)
	}))
	defer srv.Close()
	s := Source{Tokens: srv.URL + "/token", URL: srv.URL + "/blob", Digest: hex.EncodeToString(h[:]), Size: int64(len(data))}
	dir := t.TempDir()
	files := func() string {
		l, _ := os.ReadDir(dir)
		out := ""
		for _, f := range l {
			out += f.Name() + " "
		}
		return out
	}
	for _, bad := range []string{"wrong", data + "x", strings.Replace(data, "m", "n", 1)} {
		give = bad
		if err := Fetch(t.Context(), s, dir); err == nil || files() != "" {
			t.Errorf("%.10s: %v, %s", bad, err, files())
		}
	}
	give = data
	if err := Fetch(t.Context(), s, dir); err != nil || files() != FileName+" " {
		t.Fatal(err, files())
	}
	n := asked
	if err := Fetch(t.Context(), s, dir); err != nil || asked != n {
		t.Error("fetched again", err)
	}
}
