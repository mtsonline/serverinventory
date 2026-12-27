// Package hostlogin logs in to a host over SSH and executes the commands of
// the check modules there. The collector uses it, and an outpost that logs in
// itself: secrets are opened only by whoever logs in, with a key of its own.
package hostlogin

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

// HandshakeTime is how long a host may take from the connection to the login.
const HandshakeTime = 20 * time.Second

// Credential with its secrets sealed.
type Credential struct {
	ID        int64    `json:"id"`
	Kind      string   `json:"kind"`
	Username  string   `json:"username"`
	Privilege string   `json:"privilege"`
	Networks  []string `json:"networks"`
	Login     []byte   `json:"login"`
	Sudo      []byte   `json:"sudo"`
}

// Request is one attempt to log in to one host.
type Request struct {
	Address    string      `json:"address"`
	Port       int         `json:"port"`
	Legacy     bool        `json:"legacy"`     // old algorithms, too
	Known      []byte      `json:"known"`      // the confirmed host key; without it nobody logs in
	KnownType  string      `json:"known_type"` // a server with several keys then shows the same one again
	Credential *Credential `json:"credential"` // nil: only to see the host key
}

// Kinds of a Problem.
const (
	Unusable   = "unusable"    // the credential cannot be used, with any host
	UnknownKey = "unknown_key" // the host key is not confirmed
	OtherKey   = "other_key"   // the host shows another key than the confirmed one
	Refused    = "refused"     // the host refused the login
	NotCovered = "not_covered" // the credential is not for this address
	NotAllowed = "not_allowed" // whoever logs in may not connect there
	Algorithms = "algorithms"  // nothing in common; perhaps the host has no key of the known type any more
	Failed     = "failed"
)

// Problem says why there is no login.
type Problem struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Key  []byte `json:"key,omitempty"` // that the host showed, for UnknownKey and OtherKey
}

func (p *Problem) Error() string { return p.Kind + ": " + p.Text }

// Dial opens the connection to a host and says which address it really has.
type Dial func(ctx context.Context, address string, port int) (net.Conn, netip.Addr, error)

// Link is an open connection to a host.
type Link struct {
	Client *ssh.Client
	cred   Credential
	sudo   string // password for sudo
}

// Close ends the connection.
func (l *Link) Close() { _ = l.Client.Close() }

// Open makes one attempt. An error of dial comes back as it is, everything else as a Problem.
func Open(ctx context.Context, key *vault.PrivateKey, r Request, dial Dial) (*Link, error) {
	l := &Link{}
	var auth []ssh.AuthMethod
	user := "serverinventory"
	if r.Credential != nil {
		if r.Known == nil {
			return nil, &Problem{Kind: UnknownKey}
		}
		var err error
		if auth, l.sudo, err = prepare(key, *r.Credential, r.Legacy); err != nil {
			return nil, err
		}
		l.cred, user = *r.Credential, r.Credential.Username
	}
	conn, ip, err := dial(ctx, r.Address, r.Port)
	if err != nil {
		return nil, err
	}
	if r.Credential != nil && !covers(r.Credential.Networks, ip) {
		_ = conn.Close()
		return nil, &Problem{Kind: NotCovered}
	}
	client, shown, err := Handshake(ctx, conn, user, auth, r.Legacy, r.Known, r.KnownType)
	if err == nil {
		l.Client = client
		return l, nil
	}
	p := &Problem{Kind: Failed, Text: err.Error()}
	var none *ssh.AlgorithmNegotiationError
	switch {
	case errors.Is(err, ErrUnknownKey):
		p.Kind, p.Key = UnknownKey, shown.Marshal()
	case errors.Is(err, ErrOtherKey):
		p.Kind, p.Key = OtherKey, shown.Marshal()
	case shown != nil && IsRefused(err):
		p.Kind = Refused
	case errors.As(err, &none):
		p.Kind = Algorithms
	}
	return nil, p
}

// covers reports whether a credential with these address ranges may be used for ip.
func covers(networks []string, ip netip.Addr) bool {
	return len(networks) == 0 || slices.ContainsFunc(networks, func(n string) bool {
		pre, err := netip.ParsePrefix(n)
		return err == nil && ip.IsValid() && pre.Contains(ip.Unmap())
	})
}

// open reads a sealed value and checks that it was entered for this use.
func open(key *vault.PrivateKey, name string, sealed []byte, cred Credential) (string, error) {
	s, err := key.Open(name, sealed)
	if err != nil {
		return "", &Problem{Kind: Unusable, Text: "the stored secret cannot be opened with the key of who logs in"}
	}
	if s.Bound && (s.Username != cred.Username || !slices.Equal(s.Networks, cred.Networks)) {
		return "", &Problem{Kind: Unusable, Text: "the password was entered for another user name or other address ranges"}
	}
	return s.Value, nil
}

// prepare gets the login with a credential ready.
func prepare(key *vault.PrivateKey, cred Credential, legacy bool) ([]ssh.AuthMethod, string, error) {
	login, err := open(key, vault.LoginID(cred.ID), cred.Login, cred)
	if err != nil {
		return nil, "", err
	}
	sudo := ""
	if cred.Privilege == "sudo_password" {
		if sudo, err = open(key, vault.SudoID(cred.ID), cred.Sudo, cred); err != nil {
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
		return nil, "", &Problem{Kind: Unusable, Text: "the stored key cannot be read"}
	}
	if as, ok := signer.(ssh.AlgorithmSigner); ok && signer.PublicKey().Type() == ssh.KeyAlgoRSA {
		algorithms := []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
		if legacy {
			algorithms = append(algorithms, ssh.KeyAlgoRSA)
		}
		if signer, err = ssh.NewSignerWithAlgorithms(as, algorithms); err != nil {
			return nil, "", &Problem{Kind: Unusable, Text: "the stored key cannot be used"}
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

// Errors of Handshake about the key a host showed.
var (
	ErrUnknownKey = errors.New("host key is not confirmed")
	ErrOtherKey   = errors.New("host key is not the confirmed one")
)

// Handshake opens SSH on a connection. It returns the key the host showed,
// also when it is refused. Without a confirmed key it ends before any login.
func Handshake(ctx context.Context, conn net.Conn, user string, auth []ssh.AuthMethod, legacy bool, known []byte, knownType string) (*ssh.Client, ssh.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, HandshakeTime)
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
				return ErrUnknownKey
			case !bytes.Equal(known, key.Marshal()):
				return ErrOtherKey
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

// IsRefused: the host did not take the login.
func IsRefused(err error) bool {
	return strings.Contains(err.Error(), "unable to authenticate") || strings.Contains(err.Error(), "ssh: disconnect")
}

const searchPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/run/current-system/sw/bin"

// line builds what is executed for a command.
func (l *Link) line(cmd probe.Command) (line, stdin string, ok bool) {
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

// Run executes a command of a module. An error means that the connection broke.
func (l *Link) Run(ctx context.Context, o probe.Order) (probe.Answer, error) {
	cmd := o.Command()
	line, stdin, ok := l.line(cmd)
	if !ok {
		return probe.Answer{Reason: "needs_root"}, nil
	}
	s, err := l.Client.NewSession()
	if err != nil {
		return probe.Answer{}, err
	}
	defer func() { _ = s.Close() }()
	stdout, err := s.StdoutPipe()
	if err != nil {
		return probe.Answer{}, err
	}
	stderr, err := s.StderrPipe()
	if err != nil {
		return probe.Answer{}, err
	}
	s.Stdin = strings.NewReader(stdin)
	if err := s.Start(line); err != nil {
		var exit *ssh.ExitError
		if ctx.Err() == nil && !errors.As(err, &exit) && strings.Contains(err.Error(), "command") { // "ssh: command … failed": not allowed here
			return probe.Answer{Reason: "denied"}, nil
		}
		return probe.Answer{}, err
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
			b, _ := io.ReadAll(io.LimitReader(stderr, probe.MaxErrors))
			errs <- b
			_, _ = io.Copy(io.Discard, stderr)
		}()
		r.out, _ = io.ReadAll(io.LimitReader(stdout, cmd.Limit()+1))
		if int64(len(r.out)) <= cmd.Limit() {
			r.err = s.Wait()
			r.errs = <-errs
		}
		done <- r
	}()
	timer := time.NewTimer(cmd.Time())
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return probe.Answer{}, ctx.Err()
	case <-timer.C:
		return probe.Answer{Reason: "timeout"}, nil
	case r := <-done:
		return ended(cmd, string(r.out), string(r.errs), r.err)
	}
}

func ended(cmd probe.Command, out, errs string, err error) (probe.Answer, error) {
	code := 0
	var exit *ssh.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitStatus()
	case err != nil && int64(len(out)) <= cmd.Limit():
		var missing *ssh.ExitMissingError
		if errors.As(err, &missing) && out == "" {
			return probe.Answer{}, err // the connection broke
		}
		return probe.Answer{Out: out, Reason: "incomplete"}, nil
	}
	return probe.Judge(cmd, out, errs, code), nil
}
