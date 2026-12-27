package collect

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/hostlogin"
	"github.com/mtsonline/serverinventory/internal/probe"
	"golang.org/x/crypto/ssh"
)

const (
	dialTime  = 10 * time.Second
	maxLogins = 3 // more credentials per check after the one that worked last; OpenSSH locks out who tries too often
)

// failure ends a check with one of the states of host_checks.
type failure struct {
	state, detail string
	tried         int // credentials tried, for login_failed
}

func (f *failure) Error() string { return f.state + ": " + f.detail }

func fail(state, detail string) *failure {
	return &failure{state: state, detail: probe.Clean(detail, 300)}
}

type credential = hostlogin.Credential

// link is an open connection to a host.
type link struct {
	client    *ssh.Client // nil: an outpost holds it
	on        probe.Runner
	cred      int64
	closeHost func()
	closeJump func()
}

func (l *link) close() {
	if l.closeHost != nil {
		l.closeHost()
	}
	l.closeJump()
}

// dial opens a connection to the port of a host, directly or through a jump host or an outpost.
func (c *Collector) dial(ctx context.Context, t *target, e *connect.Effective, limited bool) (net.Conn, netip.Addr, func(), error) {
	port := strconv.Itoa(e.Port)
	v, between := way(e)
	if !between {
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
	j, release, err := c.jumps.get(ctx, c, v)
	if err != nil {
		return nil, netip.Addr{}, nil, err
	}
	// Who stands between looks up the name itself. With credentials limited to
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
		var o *ssh.OpenChannelError
		if v.outpost && errors.As(err, &o) && o.Reason == ssh.Prohibited {
			err = errNotThere
		}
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
	}
	if v, between := way(e); between && v.id == 0 {
		return nil, fail(v.state(), "gone")
	}
	creds, err := c.credentials(ctx, e)
	if err != nil {
		return nil, err
	}
	if len(creds) == 0 {
		return nil, fail("no_access", map[bool]string{true: "outpost"}[e.OutpostLogsIn])
	}
	known, knownType, err := c.trusted(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	limited := slices.ContainsFunc(creds, func(x credential) bool { return len(x.Networks) > 0 })
	// try makes one connection with one credential (nil: only to see the host key).
	try := func(cred *credential, keyType string) (*link, error) {
		r := hostlogin.Request{Address: t.Address, Port: e.Port, Legacy: e.Legacy, Known: known, KnownType: keyType, Credential: cred}
		var l *link
		var err error
		if e.OutpostLogsIn {
			l, err = c.askOutpost(ctx, e.Outpost, r)
		} else {
			l, err = c.open(ctx, t, e, r, limited)
		}
		var p *hostlogin.Problem
		if !errors.As(err, &p) {
			return l, err
		}
		switch p.Kind {
		case hostlogin.UnknownKey, hostlogin.OtherKey:
			shown, err := ssh.ParsePublicKey(p.Key)
			if err != nil {
				return nil, fail("unreachable", "damaged host key")
			}
			state, err := c.showKey(ctx, t.ID, shown, known != nil)
			if err != nil {
				return nil, err
			}
			return nil, fail(state, ssh.FingerprintSHA256(shown))
		case hostlogin.NotAllowed:
			return nil, errNotThere
		case hostlogin.Unusable:
			return nil, fail("refused", p.Text)
		}
		return nil, p
	}
	is := func(err error, kind string) bool {
		var p *hostlogin.Problem
		return errors.As(err, &p) && p.Kind == kind
	}
	once := func(cred *credential) (*link, error) {
		l, err := try(cred, knownType)
		if knownType != "" && is(err, hostlogin.Algorithms) { // perhaps the host has no key of this type any more
			l, err = try(cred, "")
		}
		var p *hostlogin.Problem
		if errors.As(err, &p) && p.Kind != hostlogin.Refused && p.Kind != hostlogin.NotCovered && ctx.Err() == nil {
			err = fail("unreachable", p.Text)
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
		case is(err, hostlogin.NotCovered):
			continue
		case errors.As(err, &f) && f.state == "refused":
			refused = f
			continue
		case is(err, hostlogin.Refused):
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

// open makes one attempt from here, directly or through what stands between.
func (c *Collector) open(ctx context.Context, t *target, e *connect.Effective, r hostlogin.Request, limited bool) (*link, error) {
	release := func() {}
	h, err := hostlogin.Open(ctx, c.Key, r, func(ctx context.Context, _ string, _ int) (net.Conn, netip.Addr, error) {
		conn, ip, end, err := c.dial(ctx, t, e, limited)
		if err != nil {
			var f *failure
			if !errors.As(err, &f) {
				err = fail("unreachable", err.Error())
			}
			return nil, ip, err
		}
		release = end
		return conn, ip, nil
	})
	if err != nil {
		release()
		return nil, err
	}
	l := &link{client: h.Client, on: h, closeHost: h.Close, closeJump: release}
	if r.Credential != nil {
		l.cred = r.Credential.ID
	}
	return l, nil
}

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

// lost: the way to the host broke while it was asked.
type lost struct{ err error }

func (e *lost) Error() string { return e.err.Error() }

// Run executes a command of a module over SSH.
func (l *link) Run(ctx context.Context, o probe.Order) (probe.Answer, error) {
	a, err := l.on.Run(ctx, o)
	if err != nil {
		return a, &lost{err}
	}
	return a, nil
}
