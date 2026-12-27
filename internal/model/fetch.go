package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The model that did best in the measurement (claude/plan-modell.md): Qwen3.5
// with 4 billion parameters, licence Apache 2.0, as Docker offers it.
const (
	FileName   = "model.gguf"
	registry   = "https://registry-1.docker.io"
	tokens     = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:ai/qwen3.5:pull" // #nosec G101 -- where everybody gets a token to read
	repository = "ai/qwen3.5"
	digest     = "00fe7986ff5f6b463e62455821146049db6f9313603938a70800d1fb69ef11a4"
	size       = 2740937888
)

// Source of a model file.
type Source struct {
	Tokens, URL, Digest string
	Size                int64
}

// Chosen is the model to use.
var Chosen = Source{Tokens: tokens, URL: registry + "/v2/" + repository + "/blobs/sha256:" + digest, Digest: digest, Size: size}

// Fetch puts the model into a folder, unless it is there already. What does
// not have the right checksum is never used.
func Fetch(ctx context.Context, s Source, folder string) error {
	file := filepath.Join(folder, FileName)
	if sum, err := sumOf(file); err == nil && sum == s.Digest {
		slog.Info("the model is there", "file", file)
		return nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	slog.Info("fetch the model", "megabytes", s.Size/1e6, "to", file)
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, ResponseHeaderTimeout: time.Minute, TLSHandshakeTimeout: 30 * time.Second}}
	token, err := token(ctx, c, s.Tokens)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+token) // not passed on when the registry sends us to another host
	a, err := c.Do(r)
	if err != nil {
		return err
	}
	defer func() { _ = a.Body.Close() }()
	if a.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch the model: %s", a.Status)
	}
	f, err := os.CreateTemp(folder, ".model-*")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close(); _ = os.Remove(f.Name()) }()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), &progress{r: io.LimitReader(a.Body, s.Size+1), size: s.Size})
	if err != nil {
		return err
	}
	if n != s.Size || hex.EncodeToString(h.Sum(nil)) != s.Digest {
		return errors.New("fetch the model: the checksum is wrong, nothing was changed")
	}
	if err := f.Chmod(0o400); err != nil { // the model runs as the same user
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return err
	}
	slog.Info("the model is ready", "file", file)
	return nil
}

func token(ctx context.Context, c *http.Client, address string) (string, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	a, err := c.Do(r)
	if err != nil {
		return "", err
	}
	defer func() { _ = a.Body.Close() }()
	var t struct {
		Token string `json:"token"`
	}
	if a.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(a.Body, 1<<20)).Decode(&t) != nil || t.Token == "" {
		return "", fmt.Errorf("fetch the model: no token: %s", a.Status)
	}
	return t.Token, nil
}

func sumOf(file string) (string, error) {
	f, err := os.Open(file) // #nosec G304 -- named at the command line
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// progress says every tenth how far it is.
type progress struct {
	r          io.Reader
	size, done int64
	told       int64
}

func (p *progress) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	if t := p.done * 10 / max(p.size, 1); t > p.told {
		p.told = t
		slog.Info("fetch the model", "percent", t*10)
	}
	return n, err
}
