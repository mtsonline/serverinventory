// Package helper is the program that runs on a host and reports about it. It
// asks the server whether a check is due and sends what the check modules
// read. It takes no commands: what it executes stands in its own manifests.
package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/probe"
)

const (
	stateFile = "state.json"
	agent     = "serverinventory-helper/"
	checkTime = 25 * time.Minute // one check at most, a little less than the server waits
	sumsTime  = 20 * time.Second // how long to wait for checksums
)

// State is what the helper remembers. The token is only for this host.
type State struct {
	Server    string `json:"server"`
	Token     string `json:"token"`
	Machine   string `json:"machine"`             // of the machine it was set up on
	Privilege string `json:"privilege,omitempty"` // how a helper without all rights gets them: "", sudo, doas
	CA        string `json:"ca,omitempty"`        // file with an own certificate authority
}

// Helper talks to the server.
type Helper struct {
	State
	Dir     string
	Version string
	Every   time.Duration // how often to ask (0: 1 minute)
	Client  *http.Client
	Runner  probe.Runner // nil: this host

	offset time.Duration // time of the server minus the own
}

var (
	// ErrRefused: the server does not know the token (any more).
	ErrRefused = errors.New("the server does not know this helper any more")
	// ErrMachine: somebody copied the state to another machine.
	ErrMachine = errors.New("this helper was set up on another machine; set it up here with a new code")
)

// CheckServer allows only encrypted ways, except to the own machine.
func CheckServer(s string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(s), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address of the server looks like https://inventory.example.com")
	}
	ip, _ := netip.ParseAddr(u.Hostname())
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || ip.IsLoopback())) {
		return "", errors.New("the address of the server must begin with https://")
	}
	return u.String(), nil
}

// NewClient trusts the authorities of the system and, if given, one more.
func NewClient(ca string) (*http.Client, error) {
	t := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: time.Minute, IdleConnTimeout: 2 * time.Minute,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	if ca != "" {
		b, err := os.ReadFile(ca) // #nosec G304 -- chosen by the administrator of the host
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(b) {
			return nil, errors.New("no certificate in " + ca)
		}
		t.TLSClientConfig.RootCAs = pool
	}
	return &http.Client{Transport: t, Timeout: 5 * time.Minute,
		// the token goes to the server it was made for, and nowhere else
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

// Load reads the state.
func Load(dir string) (State, error) {
	var s State
	return s, load(dir, &s)
}

func load(dir string, state any) error {
	b, err := os.ReadFile(filepath.Join(dir, stateFile)) // #nosec G304 -- fixed name in the folder of the helper
	if err != nil {
		return err
	}
	return json.Unmarshal(b, state)
}

// Save writes the state so that only this account can read it.
func (h *Helper) Save() error { return save(h.Dir, h.State) }

func save(dir string, state any) error {
	if err := protect(dir); err != nil {
		return err
	}
	b, err := json.Marshal(state)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*") // made with 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, stateFile))
}

// machine names this machine without telling anybody its real number.
func machine() string {
	id, err := machineID()
	if err != nil || strings.TrimSpace(id) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("serverinventory helper\n" + strings.TrimSpace(id)))
	return hex.EncodeToString(sum[:])
}

type about struct {
	Hostname string `json:"hostname"`
	System   string `json:"system"`
	Version  string `json:"version"`
	Root     bool   `json:"root"`
}

func (h *Helper) about() about {
	name, _ := os.Hostname()
	return about{Hostname: name, System: runtime.GOOS + "/" + runtime.GOARCH, Version: h.Version, Root: allRights() || h.Privilege != ""}
}

// failed is an answer of the server that is no success.
type failed struct {
	status  int
	message string
}

func (f *failed) Error() string { return fmt.Sprintf("the server answers %d: %s", f.status, f.message) }

func (h *Helper) call(ctx context.Context, method, path string, in, out any) error {
	offset, err := call(ctx, h.Client, method, h.Server+"/api/v1/helper/"+path, "Helper", h.Token, h.Version, in, out)
	if offset != nil {
		h.offset = *offset
	}
	return err
}

// call sends something to the server. offset: how far its clock is ahead, if it has said so.
func call(ctx context.Context, client *http.Client, method, address, scheme, token, version string, in, out any) (offset *time.Duration, err error) {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Requested-With", "serverinventory")
	req.Header.Set("User-Agent", agent+version)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", scheme+" "+token)
	}
	sent := time.Now()
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if at, err := http.ParseTime(res.Header.Get("Date")); err == nil {
		d := at.Add(500 * time.Millisecond).Sub(sent.Add(time.Since(sent) / 2)) // the header counts whole seconds
		offset = &d
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return offset, err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		return offset, refusal(res.StatusCode, e.Error.Message)
	}
	if out == nil {
		return offset, nil
	}
	return offset, json.Unmarshal(b, out)
}

func refusal(status int, message string) error {
	// only our server says it like this; a proxy in between may answer 401, too
	if status == http.StatusUnauthorized && (message == "err.helper_token" || message == "err.outpost_token") {
		return ErrRefused
	}
	return &failed{status, probe.Clean(message, 200)}
}

// Join trades the code for a token and keeps it.
func (h *Helper) Join(ctx context.Context, code string) error {
	in := struct {
		Code string `json:"code"`
		about
	}{strings.TrimSpace(code), h.about()}
	var out struct {
		Token string `json:"token"`
	}
	if err := h.call(ctx, "POST", "join", in, &out); err != nil {
		return err
	}
	if out.Token == "" {
		return errors.New("this is not the server of Serverinventar")
	}
	h.Token, h.Machine = out.Token, machine()
	return h.Save()
}

// Leave tells the server that there is no helper any more, and forgets the token.
func (h *Helper) Leave(ctx context.Context) error {
	err := h.call(ctx, "POST", "leave", nil, nil)
	if err != nil && !errors.Is(err, ErrRefused) {
		return err
	}
	return os.Remove(filepath.Join(h.Dir, stateFile))
}

type task struct {
	Waiting bool           `json:"waiting"`
	Check   bool           `json:"check"`
	Rest    []string       `json:"rest"`
	Watches []probe.Watch  `json:"watches"`
	Texts   []string       `json:"texts"`
	Backups []probe.Backup `json:"backups"`
}

// Run asks and reports until ctx ends or the server throws the helper out.
func (h *Helper) Run(ctx context.Context) error {
	if m := machine(); h.Machine != "" && m != "" && m != h.Machine {
		return ErrMachine
	}
	every := h.Every
	if every == 0 {
		every = time.Minute
	}
	wait, waiting, trouble := time.Duration(0), false, false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		wait = time.Duration(float64(every) * (0.8 + 0.4*rand.Float64())) // #nosec G404 -- spreads the load, no secret
		var t task
		err := h.call(ctx, "POST", "next", h.about(), &t)
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrRefused):
			return err
		case err != nil:
			if !trouble {
				slog.Warn("no answer from the server; trying again", "err", err)
			}
			trouble = true
			continue
		}
		if trouble {
			slog.Info("the server answers again")
		}
		if trouble = false; t.Waiting != waiting {
			if waiting = t.Waiting; waiting {
				slog.Info("somebody has to confirm this helper in the inventory first")
			}
		}
		if t.Check {
			if err := h.check(ctx, t); err != nil {
				if errors.Is(err, ErrRefused) {
					return err
				}
				if ctx.Err() == nil {
					slog.Warn("check", "err", err)
				}
			}
		}
	}
}

func (h *Helper) check(ctx context.Context, t task) error {
	run, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	runner := h.Runner
	if runner == nil {
		runner = &local{privilege: h.Privilege}
	}
	err := probe.Check{Runner: runner,
		Clock: func() time.Time { return time.Now().Add(h.offset) },
		Sums:  func(version, locale string) map[string]string { return h.checksums(run, version, locale) },
		Plugins: probe.WaitForPlugins(run, sumsTime, func(p probe.Plugin) (files probe.PluginFiles, wait bool, err error) {
			var out struct {
				Files probe.PluginFiles `json:"files"`
				Wait  bool              `json:"wait"`
			}
			err = h.call(run, "GET", "plugin-checksums?"+url.Values{"slug": {p.Slug}, "version": {p.Version}}.Encode(), nil, &out)
			return out.Files, out.Wait, err
		}),
		Rests: func(m *probe.Module) bool { return slices.Contains(t.Rest, m.ID) },
		Keep:  func(r probe.Result) error { return h.call(run, "POST", "report", r, nil) },
		// one the server should not have sent is left out: the others count all the same
		Watches:    slices.DeleteFunc(t.Watches, func(w probe.Watch) bool { return !w.Good() }),
		KeepFolder: func(f probe.Folder) error { return h.call(run, "POST", "folder", f, nil) },
		Texts:      slices.DeleteFunc(t.Texts, func(s string) bool { return !probe.GoodTextFolder(s) }),
		KeepTexts:  func(x probe.Texts) error { return h.call(run, "POST", "texts", x, nil) },
		Backups:    slices.DeleteFunc(t.Backups, func(b probe.Backup) bool { return !b.Good() }),
		KeepBackup: func(b probe.Backed) error { return h.call(run, "POST", "backup", b, nil) },
	}.Do(run)
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	end, done := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	defer done()
	return errors.Join(err, h.call(end, "POST", "done", map[string]string{"problem": problem}, nil))
}

func (h *Helper) checksums(ctx context.Context, version, locale string) map[string]string {
	end := time.Now().Add(sumsTime)
	for {
		var out struct {
			Files map[string]string `json:"files"`
			Wait  bool              `json:"wait"`
		}
		if err := h.call(ctx, "GET", "checksums?"+url.Values{"version": {version}, "locale": {locale}}.Encode(), nil, &out); err != nil {
			return nil
		}
		if out.Files != nil || !out.Wait || time.Now().After(end) {
			return out.Files
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
}

// Show reads this host once without telling anybody.
func Show(ctx context.Context, keep func(probe.Result) error) error {
	s, _ := Load(Reporter.Dir) // for sudo or doas, if it is set up
	return probe.Check{Runner: &local{privilege: s.Privilege},
		Sums:  func(string, string) map[string]string { return nil },
		Rests: func(*probe.Module) bool { return false },
		Keep:  keep,
	}.Do(ctx)
}
