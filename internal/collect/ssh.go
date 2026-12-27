package collect

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

const (
	dialTime      = 10 * time.Second
	handshakeTime = 20 * time.Second
	commandTime   = 30 * time.Second
	maxOutput     = 1 << 20 // bytes of one command
	maxErrors     = 8 << 10
	maxLogins     = 3 // more credentials per check after the one that worked last; OpenSSH locks out who tries too often
)

// failure ends a check with one of the states of host_checks.
type failure struct {
	state, detail string
	tried         int // credentials tried, for login_failed
}

func (f *failure) Error() string { return f.state + ": " + f.detail }

func fail(state, detail string) *failure { return &failure{state: state, detail: clean(detail, 300)} }

// credential as the collector needs it.
type credential struct {
	ID                  int64
	Kind                string
	Username, Privilege string
	Networks            []string
	Login, Sudo         []byte
}

// link is an open connection to a host.
type link struct {
	client    *ssh.Client
	cred      credential
	sudo      string // password for sudo
	closeJump func()
}

func (l *link) close() {
	_ = l.client.Close()
	l.closeJump()
}

// secret opens a sealed value and checks that it was entered for this use.
func (c *Collector) secret(name string, sealed []byte, cred credential) (string, error) {
	s, err := c.Key.Open(name, sealed)
	if err != nil {
		return "", fail("refused", "the stored secret cannot be opened with the key of this collector")
	}
	if s.Bound && (s.Username != cred.Username || !slices.Equal(s.Networks, cred.Networks)) {
		return "", fail("refused", "the password was entered for another user name or other address ranges")
	}
	return s.Value, nil
}

// auth prepares the login with a credential.
func (c *Collector) auth(cred credential, legacy bool) ([]ssh.AuthMethod, string, error) {
	login, err := c.secret(vault.LoginID(cred.ID), cred.Login, cred)
	if err != nil {
		return nil, "", err
	}
	sudo := ""
	if cred.Privilege == "sudo_password" {
		if sudo, err = c.secret(vault.SudoID(cred.ID), cred.Sudo, cred); err != nil {
			return nil, "", err
		}
	}
	if cred.Kind == "password" {
		ask := func(_, _ string, questions []string, echos []bool) ([]string, error) {
			if len(questions) == 0 {
				return nil, nil
			}
			if len(questions) > 1 || echos[0] { // not a question for a password
				return nil, errors.New("unknown question")
			}
			return []string{login}, nil
		}
		return []ssh.AuthMethod{ssh.Password(login), ssh.KeyboardInteractive(ask)}, sudo, nil
	}
	signer, err := ssh.ParsePrivateKey([]byte(login))
	if err != nil {
		return nil, "", fail("refused", "the stored key cannot be read")
	}
	if as, ok := signer.(ssh.AlgorithmSigner); ok && signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		algorithms := []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		if legacy {
			algorithms = append(algorithms, ssh.KeyAlgoRSA)
		}
		if signer, err = ssh.NewSignerWithAlgorithms(as, algorithms); err != nil {
			return nil, "", fail("refused", "the stored key cannot be used")
		}
	}
	return []ssh.AuthMethod{ssh.PublicKeys(signer)}, sudo, nil
}

// algorithms for the handshake. known: the type of the confirmed host key; a
// server with several keys then shows the same one again.
func algorithms(legacy bool, known string) (ssh.Config, []string) {
	a := ssh.SupportedAlgorithms()
	cfg := ssh.Config{KeyExchanges: a.KeyExchanges, Ciphers: a.Ciphers, MACs: a.MACs}
	keys := a.HostKeys
	if legacy {
		old := ssh.InsecureAlgorithms()
		cfg.KeyExchanges = append(slices.Clone(cfg.KeyExchanges), old.KeyExchanges...)
		cfg.Ciphers = append(slices.Clone(cfg.Ciphers), old.Ciphers...)
		cfg.MACs = append(slices.Clone(cfg.MACs), old.MACs...)
		keys = append(slices.Clone(keys), old.HostKeys...)
	}
	keys = slices.DeleteFunc(slices.Clone(keys), func(k string) bool {
		if strings.Contains(k, "-cert-") {
			return true // certificates would need a confirmed authority
		}
		plain := k
		if k == ssh.KeyAlgoRSASHA256 || k == ssh.KeyAlgoRSASHA512 {
			plain = ssh.KeyAlgoRSA
		}
		return known != "" && plain != known
	})
	return cfg, keys
}

var (
	errUnknownKey = errors.New("host key is not confirmed")
	errOtherKey   = errors.New("host key is not the confirmed one")
)

// handshake opens SSH on a connection. It returns the key the host showed,
// also when it is refused. Without a confirmed key it ends before any login.
func handshake(ctx context.Context, conn net.Conn, user string, auth []ssh.AuthMethod, legacy bool, known []byte, knownType string) (*ssh.Client, ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTime)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() }) // connections through a jump host know no deadline
	defer stop()
	var shown ssh.PublicKey
	base, hostKeys := algorithms(legacy, knownType)
	cfg := &ssh.ClientConfig{Config: base, User: user, Auth: auth, HostKeyAlgorithms: hostKeys, ClientVersion: "SSH-2.0-Serverinventory",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			shown = key
			switch {
			case known == nil:
				return errUnknownKey
			case !bytes.Equal(known, key.Marshal()):
				return errOtherKey
			}
			return nil
		}}
	c, chans, reqs, err := ssh.NewClientConn(conn, conn.RemoteAddr().String(), cfg)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			err = errors.New("no answer in time")
		}
		return nil, shown, err
	}
	return ssh.NewClient(c, chans, reqs), shown, nil
}

// dial opens a connection to the port of a host, directly or through the jump host.
func (c *Collector) dial(ctx context.Context, t *target, e *connect.Effective, limited bool) (net.Conn, netip.Addr, func(), error) {
	port := strconv.Itoa(e.Port)
	if e.Route == "direct" {
		ctx, cancel := context.WithTimeout(ctx, dialTime)
		defer cancel()
		if c.Dial != nil {
			conn, ip, err := c.Dial(ctx, t.Address, port)
			return conn, ip, func() {}, err
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(t.Address, port))
		if err != nil {
			return nil, netip.Addr{}, nil, err
		}
		ip := netip.Addr{}
		if a, ok := conn.RemoteAddr().(*net.TCPAddr); ok {
			ip = a.AddrPort().Addr().Unmap()
		}
		return conn, ip, func() {}, nil
	}
	j, release, err := c.jumps.get(ctx, c, e.JumpHost)
	if err != nil {
		return nil, netip.Addr{}, nil, err
	}
	// The jump host looks up the name itself. With credentials limited to
	// address ranges the address must be the one we know.
	address, ip := t.Address, netip.Addr{}
	if t.IP != nil {
		ip = *t.IP
		if limited {
			address = ip.String()
		}
	}
	if !limited {
		ip = netip.Addr{}
	}
	ctx, cancel := context.WithTimeout(ctx, dialTime)
	defer cancel()
	conn, err := j.client.DialContext(ctx, "tcp", net.JoinHostPort(address, port))
	if err != nil {
		release()
		return nil, netip.Addr{}, nil, err
	}
	return conn, ip, release, nil
}

// login opens a connection to a host with the settings that count for it.
func (c *Collector) login(ctx context.Context, t *target) (*link, error) {
	e, err := connect.Resolve(ctx, c.Pool, t.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case e.Method == "off":
		return nil, fail("off", "")
	case len(e.Conflicts) > 0:
		names := []string{}
		for _, x := range e.Conflicts {
			names = append(names, x.Setting)
		}
		return nil, fail("conflict", strings.Join(names, ", "))
	case e.Route == "jump" && e.JumpHost == 0:
		return nil, fail("jump", "gone")
	}
	creds, err := c.credentials(ctx, e.Credentials)
	if err != nil {
		return nil, err
	}
	if len(creds) == 0 {
		return nil, fail("no_access", "")
	}
	known, knownType, err := c.trusted(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	limited := slices.ContainsFunc(creds, func(x credential) bool { return len(x.Networks) > 0 })
	// try makes one connection with one credential (nil: only to see the host key).
	try := func(cred *credential, keyType string) (*link, error) {
		var auth []ssh.AuthMethod
		l := &link{}
		user := "serverinventory"
		if cred != nil {
			var err error
			if auth, l.sudo, err = c.auth(*cred, e.Legacy); err != nil {
				return nil, err
			}
			l.cred, user = *cred, cred.Username
		}
		conn, ip, release, err := c.dial(ctx, t, e, limited)
		if err != nil {
			var f *failure
			if errors.As(err, &f) {
				return nil, f
			}
			return nil, fail("unreachable", err.Error())
		}
		if cred != nil && !connect.Covers(cred.Networks, ip) {
			_ = conn.Close()
			release()
			return nil, errNotCovered
		}
		client, shown, err := handshake(ctx, conn, user, auth, e.Legacy, known, keyType)
		if err == nil {
			l.client, l.closeJump = client, release
			return l, nil
		}
		release()
		switch {
		case errors.Is(err, errUnknownKey), errors.Is(err, errOtherKey):
			state, kerr := c.showKey(ctx, t.ID, shown, known != nil)
			if kerr != nil {
				return nil, kerr
			}
			return nil, fail(state, ssh.FingerprintSHA256(shown))
		case shown != nil && (strings.Contains(err.Error(), "unable to authenticate") || strings.Contains(err.Error(), "ssh: disconnect")):
			return nil, errLogin
		}
		return nil, err
	}
	once := func(cred *credential) (*link, error) {
		l, err := try(cred, knownType)
		var n *ssh.AlgorithmNegotiationError
		if knownType != "" && errors.As(err, &n) { // perhaps the host has no key of this type any more
			l, err = try(cred, "")
		}
		var f *failure
		if err != nil && !errors.As(err, &f) && !errors.Is(err, errLogin) && !errors.Is(err, errNotCovered) && ctx.Err() == nil {
			err = fail("unreachable", err.Error())
		}
		return l, err
	}
	if known == nil {
		_, err := once(nil)
		return nil, err
	}
	order := attempts(creds, t.Credential, t.Skip)
	tried, limit := 0, maxLogins
	again := t.Credential != nil && order[0].ID == *t.Credential // comes on top, and does not count for the others
	if again {
		limit++
	}
	var refused *failure
	for _, cred := range order {
		l, err := once(&cred)
		var f *failure
		switch {
		case errors.Is(err, errNotCovered):
			continue
		case errors.As(err, &f) && f.state == "refused":
			refused = f
			continue
		case errors.Is(err, errLogin):
			if tried++; tried < limit {
				continue
			}
		default:
			return l, err
		}
		break
	}
	switch {
	case tried > 0:
		f := fail("login_failed", "")
		if f.tried = tried; again {
			f.tried--
		}
		return nil, f
	case refused != nil:
		return nil, refused
	}
	return nil, fail("no_access", "address")
}

var (
	errLogin      = errors.New("the host refused the login")
	errNotCovered = errors.New("credential is not for this address")
)

// attempts orders the credentials: the one that worked last, then the
// others in their order, starting where the last check without success ended.
func attempts(creds []credential, last *int64, skip int) []credential {
	out, rest := []credential{}, []credential{}
	for _, c := range creds {
		if last != nil && c.ID == *last {
			out = append(out, c)
		} else {
			rest = append(rest, c)
		}
	}
	if len(rest) > 0 {
		skip %= len(rest)
		rest = append(slices.Clone(rest[skip:]), rest[:skip]...)
	}
	return append(out, rest...)
}

// answer of one command.
type answer struct {
	out    string
	reason string // why it did not work; "" if it did; "incomplete": it answered, but not everything
}

const searchPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/run/current-system/sw/bin"

// line builds what is executed for a command.
func (l *link) line(cmd Command) (line, stdin string, ok bool) {
	prefix := ""
	if cmd.Root && l.cred.Username != "root" {
		switch l.cred.Privilege {
		case "sudo":
			prefix = "sudo -n -- "
		case "sudo_password":
			prefix, stdin = "sudo -S -k -p '' -- ", l.sudo+"\n"
		case "doas":
			prefix = "doas -n "
		case "root": // another name for root
		default:
			return "", "", false
		}
	}
	return "env LC_ALL=C LANG=C " + searchPath + " " + prefix + cmd.Run, stdin, true
}

// run executes a command of a module: the only way to execute something, and
// only by the id in the manifest. The error is for a broken connection.
// values are put in for {each}.
func (l *link) run(ctx context.Context, m *Module, id string, values ...string) (answer, error) {
	cmd, ok := m.command(id)
	if !ok {
		return answer{}, errors.New("collect: command " + m.ID + "/" + id + " is not registered")
	}
	if cmd.Each != "" {
		if len(values) == 0 || slices.ContainsFunc(values, func(v string) bool { return !goodValue(v) }) {
			return answer{}, errors.New("collect: command " + m.ID + "/" + id + ": bad value")
		}
		cmd.Run = fill(cmd.Run, values)
	}
	line, stdin, ok := l.line(cmd)
	if !ok {
		return answer{reason: "needs_root"}, nil
	}
	s, err := l.client.NewSession()
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = s.Close() }()
	stdout, err := s.StdoutPipe()
	if err != nil {
		return answer{}, err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		return answer{}, err
	}
	s.Stdin = strings.NewReader(stdin)
	if err := s.Start(line); err != nil {
		var exit *ssh.ExitError
		if ctx.Err() == nil && !errors.As(err, &exit) && strings.Contains(err.Error(), "command") { // "ssh: command … failed": not allowed here
			return answer{reason: "denied"}, nil
		}
		return answer{}, err
	}
	type read struct {
		out, errs []byte
		err       error
	}
	done := make(chan read, 1)
	go func() {
		var r read
		errs := make(chan []byte, 1)
		go func() {
			b, _ := io.ReadAll(io.LimitReader(stderr, maxErrors))
			errs <- b
			_, _ = io.Copy(io.Discard, stderr)
		}()
		r.out, _ = io.ReadAll(io.LimitReader(stdout, cmd.limit()+1))
		if int64(len(r.out)) <= cmd.limit() {
			r.err = s.Wait()
			r.errs = <-errs
		}
		done <- r
	}()
	timer := time.NewTimer(commandTime)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return answer{}, ctx.Err()
	case <-timer.C:
		return answer{reason: "timeout"}, nil
	case r := <-done:
		return judge(cmd, string(r.out), string(r.errs), r.err)
	}
}

func (c Command) limit() int64 {
	if c.Large {
		return 16 * maxOutput
	}
	return maxOutput
}

// judge decides what the end of a command means.
func judge(cmd Command, out, errs string, err error) (answer, error) {
	if int64(len(out)) > cmd.limit() {
		return answer{reason: "too_large"}, nil
	}
	if err == nil {
		if cmd.Errors {
			out += errs
		}
		return answer{out: out}, nil
	}
	var exit *ssh.ExitError
	if !errors.As(err, &exit) {
		var missing *ssh.ExitMissingError
		if errors.As(err, &missing) && out == "" {
			return answer{}, err // the connection broke
		}
		return answer{out: out, reason: "incomplete"}, nil
	}
	errs = strings.ToLower(errs)
	if cmd.Optional { // what is not there is no problem, what cannot be read is
		left := ""
		for l := range strings.Lines(errs) {
			if !strings.Contains(l, "no such file or directory") {
				left += l
			}
		}
		if errs != "" && left == "" && strings.TrimSpace(out) == "" {
			return answer{reason: "missing"}, nil
		}
		errs = left
	}
	denied := strings.Contains(errs, "permission denied") || strings.Contains(errs, "not permitted")
	switch {
	case cmd.Nothing != 0 && exit.ExitStatus() == cmd.Nothing && strings.TrimSpace(out+errs) == "":
		return answer{}, nil
	case strings.TrimSpace(out) != "" && strings.TrimSpace(errs) == "":
		return answer{out: out}, nil // e.g. grep and systemd-detect-virt answer with an exit code, too
	case strings.TrimSpace(out) != "":
		return answer{out: out, reason: "incomplete"}, nil
	case denied, cmd.Root && (exit.ExitStatus() == 127 || strings.Contains(errs, "sudo:") || strings.Contains(errs, "doas:") || strings.Contains(errs, "sorry, ")):
		return answer{reason: "denied"}, nil
	case cmd.Optional:
		return answer{reason: "missing"}, nil
	}
	return answer{reason: "failed"}, nil
}
