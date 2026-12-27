package sources

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha1" // #nosec G505 -- Git uses it
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cgi" // #nosec G504 -- a server for the test
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5/storage/memory"
	"golang.org/x/crypto/ssh"
)

// repository makes a bare repository with these files.
func repository(t *testing.T, files map[string]string) (root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root = t.TempDir()
	work := filepath.Join(root, "work")
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...) // #nosec G204 -- fixed in the test
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main", work)
	for name, text := range files {
		p := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(work, "link.md")); err != nil {
		t.Fatal(err)
	}
	run("-C", work, "add", ".")
	run("-C", work, "commit", "-qm", "one")
	run("clone", "-q", "--bare", work, filepath.Join(root, "docs.git"))
	return root
}

func named(r *Reading) string {
	out := []string{}
	for _, f := range r.Files {
		out = append(out, f.Name)
	}
	return strings.Join(out, " ")
}

func state(err error) string {
	var p *Problem
	if errors.As(err, &p) {
		return p.State
	}
	if err != nil {
		return "?? " + err.Error()
	}
	return ""
}

var sample = map[string]string{"README.md": "# Server\n", "web/shop.example.com.md": "Kontakt: Max Muster\n", "web/big.md": strings.Repeat("x", 300<<10), "web/id_ed25519": "geheim", "web/a.png": "\x89PNG"}

func TestGitHTTPS(t *testing.T) {
	root := repository(t, sample)
	path, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	back := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(path)), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); strings.HasPrefix(r.URL.Path, "/private/") {
			if user != "bot" || pass != "right" {
				w.Header().Set("WWW-Authenticate", "Basic")
				w.WriteHeader(401)
				return
			}
			r.URL.Path = strings.TrimPrefix(r.URL.Path, "/private")
		}
		if strings.HasPrefix(r.URL.Path, "/open/") { // leads away from https
			http.Redirect(w, r, "http://127.0.0.1:1/docs.git/info/refs?service=git-upload-pack", http.StatusFound)
			return
		}
		back.ServeHTTP(w, r)
	}))
	defer srv.Close()
	ctx := t.Context()
	if _, err := ReadGit(ctx, srv.URL+"/docs.git", "", "", GitLogin{Kind: "none"}); state(err) != "certificate" {
		t.Errorf("unknown certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	trust(pool)
	defer trust(nil)
	r, err := ReadGit(ctx, srv.URL+"/docs.git", "", "", GitLogin{Kind: "none"})
	if err != nil {
		t.Fatal(err)
	}
	if named(r) != "README.md web/shop.example.com.md" || strings.Join(r.Skipped, " ") != "web/big.md" || len(r.Revision) != 40 {
		t.Errorf("read %q, left out %q, revision %q", named(r), r.Skipped, r.Revision)
	}
	if r, err = ReadGit(ctx, srv.URL+"/private/docs.git", "main", "web", GitLogin{Kind: "password", Username: "bot", Secret: "right"}); err != nil || named(r) != "web/shop.example.com.md" {
		t.Errorf("folder with a password: %v %v", r, err)
	}
	for _, c := range []struct{ path, branch, folder, pass, want string }{
		{"/private/docs.git", "", "", "wrong", "login"}, {"/docs.git", "other", "", "", "no_branch"}, {"/docs.git", "", "nothing", "", "no_folder"},
		{"/none.git", "", "", "", "not_found"}, {"/open/docs.git", "", "", "", "elsewhere"},
	} {
		l := GitLogin{Kind: "none"}
		if c.pass != "" {
			l = GitLogin{Kind: "password", Username: "bot", Secret: c.pass}
		}
		if _, err := ReadGit(ctx, srv.URL+c.path, c.branch, c.folder, l); state(err) != c.want {
			t.Errorf("%s %s %s: %v, want %s", c.path, c.branch, c.folder, err, c.want)
		}
	}
	srv.Close()
	if _, err := ReadGit(ctx, srv.URL+"/docs.git", "", "", GitLogin{Kind: "none"}); state(err) != "unreachable" {
		t.Errorf("away: %v", err)
	}
}

func TestGitSSH(t *testing.T) {
	root := repository(t, sample)
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewSignerFromKey(hostPriv)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	user, _ := ssh.NewSignerFromKey(priv)
	tried := 0
	conf := &ssh.ServerConfig{PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		tried++
		if m.User() == "git" && bytes.Equal(k.Marshal(), user.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errors.New("no")
	}}
	conf.AddHostKey(hostKey)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, conf)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for n := range chans {
					ch, reqs, err := n.Accept()
					if err != nil {
						return
					}
					for r := range reqs {
						_ = r.Reply(r.Type == "exec", nil)
						if r.Type != "exec" {
							continue
						}
						cmd := exec.Command("git", "upload-pack", filepath.Join(root, "docs.git"))
						cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
						_ = cmd.Run()
						_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						_ = ch.Close()
					}
				}
			}()
		}
	}()
	address, ok := CleanURL("ssh://git@" + l.Addr().String() + "/docs.git")
	if !ok {
		t.Fatal("address")
	}
	login := GitLogin{Kind: "key", Secret: string(pem.EncodeToMemory(block))}
	_, err = ReadGit(t.Context(), address, "", "", login)
	if state(err) != "host_key" || fingerprint(Offered(err)) != ssh.FingerprintSHA256(hostKey.PublicKey()) || tried != 0 {
		t.Fatalf("a key nobody confirmed: %v, %d logins", err, tried)
	}
	login.HostKey = Offered(err)
	r, err := ReadGit(t.Context(), address, "", "", login)
	if err != nil || named(r) != "README.md web/shop.example.com.md" {
		t.Errorf("%v %v", r, err)
	}
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	block, _ = ssh.MarshalPrivateKey(other, "")
	login.Secret = string(pem.EncodeToMemory(block))
	if _, err := ReadGit(t.Context(), address, "", "", login); state(err) != "login" {
		t.Errorf("wrong key: %v", err)
	}
}

// TestGitBomb: a few bytes that claim or grow to be gigabytes stop before they are unpacked.
func TestGitBomb(t *testing.T) {
	pack := func(kind byte, size uint64, plain []byte, base bool) []byte {
		b := &bytes.Buffer{}
		b.WriteString("PACK")
		_ = binary.Write(b, binary.BigEndian, uint32(2))
		_ = binary.Write(b, binary.BigEndian, uint32(1))
		c := kind<<4 | byte(size&15)
		for size >>= 4; size > 0; size >>= 7 {
			b.WriteByte(c | 0x80)
			c = byte(size & 0x7f)
		}
		b.WriteByte(c)
		if base {
			b.Write(make([]byte, 20))
		}
		z := zlib.NewWriter(b)
		_, _ = z.Write(plain)
		_ = z.Close()
		sum := sha1.Sum(b.Bytes()) // #nosec G401 -- Git uses it
		b.Write(sum[:])
		return b.Bytes()
	}
	grows := append([]byte{10}, binary.AppendUvarint(nil, 1<<40)...)
	for name, p := range map[string][]byte{"claims": pack(3, 1<<40, []byte("x"), false), "more than it says": pack(3, 10, make([]byte, 100_000), false), "delta": pack(7, uint64(len(grows)), grows, true)} {
		w, _ := store{memory.NewStorage()}.PackfileWriter()
		_, _ = w.Write(p)
		if err := w.Close(); err == nil || name != "more than it says" && stateOf(context.Background(), err) != "too_large" {
			t.Errorf("%s: %v", name, err)
		}
	}
	w, _ := store{memory.NewStorage()}.PackfileWriter()
	if _, err := io.CopyN(w, zero{}, maxPack+1); !errors.Is(err, errLarge) {
		t.Errorf("endless: %v", err)
	}
}

type zero struct{}

func (zero) Read(p []byte) (int, error) { return len(p), nil }

func TestCleanURL(t *testing.T) {
	for in, want := range map[string]string{"https://git.example.com/docs.git": "https://git.example.com/docs.git", "git@git.example.com:team/docs.git": "ssh://git@git.example.com/team/docs.git", "ssh://git@GIT.example.com:2222/docs": "ssh://git@git.example.com:2222/docs",
		"http://git.example.com/docs": "", "file:///etc": "", "/etc": "", "https://max:geheim@example.com/x": "", "https://token@example.com/x": "", "ssh://a:b@example.com/x": "", "https://example.com/": "", "https://example.com/x?token=1": "", "ext::sh -c x": ""} {
		got, ok := CleanURL(in)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", in, got, ok)
		}
	}
	for in, want := range map[string]string{"": "", "/docs/": "docs", "a/./b": "a/b", "../x": "-", "a/../../b": "-", `a\b`: "-"} {
		got, ok := CleanFolder(in)
		if !ok {
			got = "-"
		}
		if got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestReadFolder(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{"docs/a.md": "a", "docs/deep/b.txt": "b", "docs/deep/x.png": "x", "docs/.git/c.md": "c", "docs/big.md": strings.Repeat("x", 300<<10), "other/d.md": "d"} {
		p := filepath.Join(root, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.Symlink("/etc", filepath.Join(root, "docs", "etc")), os.Symlink("/etc", filepath.Join(root, "etc"))); err != nil {
		t.Fatal(err)
	}
	r, err := ReadFolder(t.Context(), root, "docs")
	if err != nil || named(r) != "docs/a.md docs/deep/b.txt" || strings.Join(r.Skipped, " ") != "docs/big.md" {
		t.Errorf("%+v %v", r, err)
	}
	for _, folder := range []string{"none", "etc", "../x"} {
		if r, err := ReadFolder(t.Context(), root, folder); err == nil {
			t.Errorf("%s: %+v", folder, r)
		}
	}
	if _, err := ReadFolder(t.Context(), filepath.Join(root, "missing"), "docs"); state(err) != "no_folder" {
		t.Error(err)
	}
}
