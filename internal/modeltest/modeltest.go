// Package modeltest stands in for the language model in tests: it answers the
// same requests over a socket, but only knows one phrase.
package modeltest

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Name of the model it says it is.
const Name = "test-model"

var phrase = regexp.MustCompile(`(\p{Lu}\pL+ \p{Lu}\pL+) hält das am Laufen`)

// Model remembers what it was asked.
type Model struct {
	mu    sync.Mutex
	notes []string
	fail  bool
	srv   *http.Server
}

// Start listens on a socket.
func Start(socket string) (*Model, error) {
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	m := &Model{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]string{"id": Name}}})
	})
	mux.HandleFunc("POST /v1/chat/completions", m.answer)
	m.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = m.srv.Serve(l) }()
	return m, nil
}

func (m *Model) answer(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || len(in.Messages) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	note := in.Messages[len(in.Messages)-1].Content
	m.mu.Lock()
	m.notes = append(m.notes, note)
	fail := m.fail
	m.mu.Unlock()
	if fail {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	found := []any{}
	for _, x := range phrase.FindAllStringSubmatch(note, -1) {
		found = append(found, map[string]any{"thing": 1, "what": "technical", "quote": x[1]}, map[string]any{"thing": 1, "what": "technical", "quote": "Max Erfunden"})
	}
	b, _ := json.Marshal(map[string]any{"found": found})
	_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]string{"role": "assistant", "content": string(b)}}}})
}

// Fail makes it answer with errors, or stops that.
func (m *Model) Fail(on bool) { m.mu.Lock(); m.fail = on; m.mu.Unlock() }

// Asked are all questions so far.
func (m *Model) Asked() string { m.mu.Lock(); defer m.mu.Unlock(); return strings.Join(m.notes, "\n") }

// Count of the questions so far.
func (m *Model) Count() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.notes) }

// Close ends it.
func (m *Model) Close() { _ = m.srv.Close() }
