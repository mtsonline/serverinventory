package sources

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// Problem is a reason why a source could not be read, for people.
type Problem struct {
	State string // see States
	err   error
}

func (p *Problem) Error() string { return fmt.Sprintf("source: %s: %v", p.State, p.err) }
func (p *Problem) Unwrap() error { return p.err }

// States a source can be in, besides those that say why it was not read.
var States = []string{"new", "ok", "partly", "login", "not_found", "no_branch", "no_folder", "unreachable", "elsewhere", "certificate", "host_key", "too_large", "key_lost", "denied", "unsupported", "error"}

const (
	maxPack     = 128 << 20 // bytes of a repository as it is sent
	maxInflated = 384 << 20 // bytes of all its objects together
	maxObject   = 64 << 20  // bytes of one object
)

var errLarge = errors.New("larger than allowed")

func init() {
	gitssh.DefaultSSHConfig = nil // only what the source says counts, not files of this machine
	trust(nil)
	client.InstallProtocol("http", nil)
	client.InstallProtocol("git", nil)
	client.InstallProtocol("file", nil)
}

// trust sets the certificates that count (nil: those of the system). Only
// encrypted ways are possible, and a body that never ends stops.
func trust(roots *x509.CertPool) {
	client.InstallProtocol("https", githttp.NewClient(&http.Client{Transport: limited{&http.Transport{
		Proxy: http.ProxyFromEnvironment, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: time.Minute, ForceAttemptHTTP2: true}}}))
}

type limited struct{ next http.RoundTripper }

func (l limited) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" { // a redirect to an open way
		return nil, errors.New("only https is allowed")
	}
	a, err := l.next.RoundTrip(r)
	if err == nil {
		a.Body = &limitedBody{a.Body, maxPack + 1<<20}
	}
	return a, err
}

type limitedBody struct {
	io.ReadCloser
	left int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, errLarge
	}
	n, err := b.ReadCloser.Read(p[:min(int64(len(p)), b.left)])
	b.left -= int64(n)
	return n, err
}

// store keeps a repository in memory. It looks through what the server sent
// before anything is unpacked: a few bytes can claim to be gigabytes.
type store struct{ *memory.Storage }

func (s store) PackfileWriter() (io.WriteCloser, error) { return &packWriter{to: s.Storage}, nil }

type packWriter struct {
	b  bytes.Buffer // not embedded: its ReadFrom knows no limit
	to *memory.Storage
}

func (w *packWriter) Write(p []byte) (int, error) {
	if w.b.Len()+len(p) > maxPack {
		return 0, errLarge
	}
	return w.b.Write(p)
}

func (w *packWriter) Close() error {
	if w.b.Len() == 0 {
		return nil
	}
	if err := weigh(w.b.Bytes()); err != nil {
		return err
	}
	return packfile.UpdateObjectStorage(w.to, bytes.NewReader(w.b.Bytes()))
}

// counter takes the first bytes of an object and stops when there are more than announced.
type counter struct {
	left int64
	head []byte
}

func (c *counter) Write(p []byte) (int, error) {
	if c.left -= int64(len(p)); c.left < 0 {
		return 0, errLarge
	}
	if n := 32 - len(c.head); n > 0 {
		c.head = append(c.head, p[:min(n, len(p))]...)
	}
	return len(p), nil
}

func weigh(pack []byte) error {
	s := packfile.NewScanner(bytes.NewReader(pack))
	_, n, err := s.Header()
	if err != nil {
		return err
	}
	total := int64(0)
	for range n {
		h, err := s.NextObjectHeader()
		if err != nil {
			return err
		}
		if h.Length < 0 || h.Length > maxObject {
			return errLarge
		}
		c := &counter{left: h.Length}
		if _, _, err := s.NextObject(c); err != nil {
			return err
		}
		if total += h.Length; h.Type == plumbing.OFSDeltaObject || h.Type == plumbing.REFDeltaObject {
			_, rest := varint(c.head)
			size, _ := varint(rest) // what the delta grows to
			if size > maxObject {
				return errLarge
			}
			total += size
		}
		if total > maxInflated {
			return errLarge
		}
	}
	return nil
}

func varint(b []byte) (int64, []byte) {
	var v int64
	for i, c := range b {
		if i > 8 {
			return 1 << 62, nil
		}
		v |= int64(c&0x7f) << (7 * i)
		if c < 0x80 {
			return v, b[i+1:]
		}
	}
	return v, nil
}

var scp = regexp.MustCompile(`^(?:([\w.-]+)@)?([\w.-]+):([^/\s].*)$`)

// CleanURL checks the address of a repository: https or SSH, without a
// password in it. The short form of SSH becomes the long one.
func CleanURL(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if m := scp.FindStringSubmatch(s); m != nil && !strings.Contains(s, "://") {
		user := m[1]
		if user == "" {
			user = "git"
		}
		s = "ssh://" + user + "@" + m[2] + "/" + m[3]
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "ssh" || strings.Trim(u.Path, "/") == "" || u.RawQuery != "" || u.Fragment != "" || len(s) > 1000 ||
		strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", false
	}
	if u.User != nil {
		if _, has := u.User.Password(); has || u.Scheme == "https" {
			return "", false
		}
	}
	u.Host = strings.ToLower(u.Host)
	return u.String(), true
}

// GitLogin is how to sign in to a repository. The secret was opened by the collector.
type GitLogin struct {
	Kind     string // none, password, key
	Username string
	Secret   string
	HostKey  string // confirmed key of an SSH server
}

// File is one text of a source.
type File struct {
	Name string
	Data []byte
}

// Reading is what a source gave.
type Reading struct {
	Files    []File
	Skipped  []string // belong to it, but were too large, too many or not readable
	Revision string
	Partly   bool // something is missing that has no name
	total    int
}

// take adds a file within the limits.
func (r *Reading) take(name string, size int64, read func() ([]byte, error)) {
	if !plaintext.Wanted(name) {
		return
	}
	if size > plaintext.MaxFile || len(r.Files) >= plaintext.MaxFiles || r.total+int(size) > plaintext.MaxAll {
		r.Skipped = append(r.Skipped, name)
		return
	}
	b, err := read()
	if err != nil {
		r.Skipped = append(r.Skipped, name)
		return
	}
	r.total += len(b)
	r.Files = append(r.Files, File{name, b})
}

// shown is the key a server offered when it is not the confirmed one.
type shown struct{ key string }

func (s *shown) Error() string { return "the key of the server is not confirmed" }

// Offered returns the key the server showed, if it was not the confirmed one.
func Offered(err error) string {
	var s *shown
	if errors.As(err, &s) {
		return s.key
	}
	return ""
}

// ReadGit fetches the newest state of a branch and returns the texts in a folder.
func ReadGit(ctx context.Context, address, branch, folder string, l GitLogin) (*Reading, error) {
	o := &git.CloneOptions{URL: address, Depth: 1, SingleBranch: true, NoCheckout: true, Tags: git.NoTags}
	if branch != "" {
		o.ReferenceName = plumbing.NewBranchReferenceName(branch)
	}
	var offered error
	if strings.HasPrefix(address, "ssh://") {
		u, err := url.Parse(address)
		if err != nil {
			return nil, &Problem{"error", err}
		}
		user := u.User.Username()
		if user == "" {
			user = "git"
		}
		check := func(_ string, _ net.Addr, k ssh.PublicKey) error {
			line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
			if l.HostKey != line {
				offered = &shown{line}
				return offered
			}
			return nil
		}
		switch l.Kind {
		case "key":
			signer, err := ssh.ParsePrivateKey([]byte(l.Secret))
			if err != nil {
				return nil, &Problem{"key_lost", err}
			}
			o.Auth = &gitssh.PublicKeys{User: user, Signer: signer, HostKeyCallbackHelper: gitssh.HostKeyCallbackHelper{HostKeyCallback: check}}
		default:
			o.Auth = &gitssh.Password{User: user, Password: l.Secret, HostKeyCallbackHelper: gitssh.HostKeyCallbackHelper{HostKeyCallback: check}}
		}
	} else if l.Kind == "password" {
		user := l.Username
		if user == "" {
			user = "git"
		}
		o.Auth = &githttp.BasicAuth{Username: user, Password: l.Secret}
	}
	repo, err := git.CloneContext(ctx, store{memory.NewStorage()}, nil, o)
	if offered != nil {
		return nil, &Problem{"host_key", offered}
	}
	if err != nil {
		return nil, &Problem{stateOf(ctx, err), err}
	}
	head, err := repo.Head()
	if err != nil {
		return nil, &Problem{"error", err}
	}
	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, &Problem{"error", err}
	}
	tree, err := commit.Tree()
	if err != nil {
		return nil, &Problem{"error", err}
	}
	if folder != "" {
		if tree, err = tree.Tree(folder); err != nil {
			return nil, &Problem{"no_folder", err}
		}
	}
	out := &Reading{Revision: head.Hash().String()}
	walk := object.NewTreeWalker(tree, true, nil)
	defer walk.Close()
	for {
		if ctx.Err() != nil {
			return nil, &Problem{"unreachable", ctx.Err()}
		}
		name, e, err := walk.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, &Problem{"error", err}
		}
		if e.Mode != filemode.Regular && e.Mode != filemode.Executable { // no links
			continue
		}
		blob, err := repo.BlobObject(e.Hash)
		if err != nil {
			return nil, &Problem{"error", err}
		}
		out.take(path.Join(folder, name), blob.Size, func() ([]byte, error) {
			r, err := blob.Reader()
			if err != nil {
				return nil, err
			}
			defer func() { _ = r.Close() }()
			return io.ReadAll(io.LimitReader(r, plaintext.MaxFile))
		})
	}
}

func stateOf(ctx context.Context, err error) string {
	var unknown x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var other x509.HostnameError
	var dns *net.DNSError
	var op net.Error
	switch {
	case errors.Is(err, errLarge):
		return "too_large"
	case errors.As(err, &unknown), errors.As(err, &invalid), errors.As(err, &other):
		return "certificate"
	case strings.Contains(err.Error(), "redirect"):
		return "elsewhere"
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed), strings.Contains(err.Error(), "unable to authenticate"):
		return "login"
	case errors.Is(err, transport.ErrRepositoryNotFound), errors.Is(err, transport.ErrEmptyRemoteRepository):
		return "not_found"
	case errors.Is(err, plumbing.ErrReferenceNotFound), errors.As(err, new(git.NoMatchingRefSpecError)):
		return "no_branch"
	case ctx.Err() != nil, errors.As(err, &dns), errors.As(err, &op):
		return "unreachable"
	}
	return "error"
}
