package helper

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/mtsonline/serverinventory/internal/hostlogin"
	"github.com/mtsonline/serverinventory/internal/tunnel"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

const (
	maxServed  = 16   // connections the collector talks through at the same time
	maxThrough = 1000 // connections into the network; more wait
	reachTime  = 10 * time.Second
	greetTime  = 20 * time.Second
	againMin   = time.Second
	againMax   = time.Minute
)

// OutpostState is what an outpost remembers.
type OutpostState struct {
	Server    string         `json:"server"`
	Token     string         `json:"token"`
	Machine   string         `json:"machine"`
	CA        string         `json:"ca,omitempty"`
	Key       string         `json:"key"`       // its own, with which it proves itself to the collector
	Collector string         `json:"collector"` // the only key it lets in
	Secrets   string         `json:"secrets"`   // its own key for credentials, if it logs in itself; it stays when the outpost is set up again
	Networks  []netip.Prefix `json:"networks"`  // only here it connects to
	Ports     []int32        `json:"ports"`
}

// Outpost lets the collector reach the network around this host. It opens the
// connection itself, over the web part. Through it the collector logs in with
// SSH and asks for connections, or lets the outpost itself log in to a host
// and run commands of the check modules, nothing else. Where to is decided
// here, by the state of the outpost.
type Outpost struct {
	OutpostState
	Dir     string
	Version string
	Client  *http.Client
	// Dial replaces the network in tests.
	Dial func(ctx context.Context, address string) (net.Conn, error)

	full    chan struct{}
	secrets *vault.PrivateKey
}

type outpostAbout struct {
	about
	Networks []netip.Prefix `json:"networks"`
	Ports    []int32        `json:"ports"`
	Seal     []byte         `json:"seal_key"` // credentials for this outpost are encrypted with it
}

func (o *Outpost) about() outpostAbout {
	name, _ := os.Hostname()
	return outpostAbout{about{Hostname: name, System: runtime.GOOS + "/" + runtime.GOARCH, Version: o.Version}, o.Networks, o.Ports, o.secrets.Public().Bytes()}
}

// unlock reads the key for credentials. made: there was none yet.
func (o *Outpost) unlock() (made bool, err error) {
	if o.Secrets != "" {
		o.secrets, err = vault.Parse(o.Secrets)
		return false, err
	}
	if o.secrets, err = vault.Generate(); err != nil {
		return false, err
	}
	o.Secrets, err = o.secrets.Text()
	return true, err
}

func (o *Outpost) call(ctx context.Context, path string, in, out any) error {
	_, err := call(ctx, o.Client, "POST", o.Server+"/api/v1/outpost/"+path, "Outpost", o.Token, o.Version, in, out)
	return err
}

// Ranges reads networks and ports as a person has typed them.
func Ranges(networks, ports string) ([]netip.Prefix, []int32, error) {
	split := func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' })
	}
	var nets []netip.Prefix
	for _, s := range split(networks) {
		n, err := netip.ParsePrefix(s)
		if err != nil {
			ip, ierr := netip.ParseAddr(s)
			if ierr != nil {
				return nil, nil, fmt.Errorf("%s is no network like 192.0.2.0/24", s)
			}
			n = netip.PrefixFrom(ip, ip.BitLen())
		}
		if n = n.Masked(); !slices.Contains(nets, n) {
			nets = append(nets, n)
		}
	}
	var list []int32
	for _, s := range split(ports) {
		p, err := strconv.ParseUint(s, 10, 16)
		if err != nil || p == 0 {
			return nil, nil, fmt.Errorf("%s is no port", s)
		}
		if !slices.Contains(list, int32(p)) { // #nosec G115 -- at most 65535
			list = append(list, int32(p)) // #nosec G115 -- see above
		}
	}
	if len(nets) == 0 || len(list) == 0 {
		return nil, nil, errors.New("say with --networks where the outpost may connect to, e.g. --networks 192.0.2.0/24,198.51.100.0/24")
	}
	return nets, list, nil
}

// Join trades the code for a token, and keys with the collector.
func (o *Outpost) Join(ctx context.Context, code string) (name string, err error) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return "", err
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		return "", err
	}
	if _, err := o.unlock(); err != nil {
		return "", err
	}
	in := struct {
		Code string `json:"code"`
		Key  string `json:"public_key"`
		outpostAbout
	}{strings.TrimSpace(code), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), o.about()}
	var out struct {
		Name      string `json:"name"`
		Token     string `json:"token"`
		Collector string `json:"collector_key"`
	}
	if err := o.call(ctx, "join", in, &out); err != nil {
		return "", err
	}
	if out.Token == "" || out.Collector == "" {
		return "", errors.New("this is not the server of Serverinventar")
	}
	o.Token, o.Collector, o.Key, o.Machine = out.Token, out.Collector, string(pem.EncodeToMemory(block)), machine()
	return out.Name, save(o.Dir, o.OutpostState)
}

// OpenOutpost returns the outpost that is set up in a folder.
func OpenOutpost(dir, version string) (*Outpost, error) {
	o := &Outpost{Dir: dir, Version: version}
	if err := load(dir, &o.OutpostState); err != nil {
		return nil, err
	}
	made, err := o.unlock()
	if err != nil {
		return nil, err
	}
	if made { // set up by a program that did not know it yet
		if err := save(dir, o.OutpostState); err != nil {
			return nil, err
		}
	}
	o.Client, err = NewClient(o.CA)
	return o, err
}

// Run keeps a connection to the web part open until ctx ends or the server
// throws the outpost out. Whenever the collector talks through it, the next one is opened.
func (o *Outpost) Run(ctx context.Context) error {
	if m := machine(); o.Machine != "" && m != "" && m != o.Machine {
		return ErrMachine
	}
	cfg, err := o.server()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	o.full = make(chan struct{}, maxThrough)
	served := make(chan struct{}, maxServed)
	open := *o.Client
	open.Timeout = 0
	pause, told, trouble := againMin, false, false
	for {
		var conn net.Conn
		if !told { // networks and ports may have changed since the last start
			err = o.call(ctx, "about", o.about(), nil)
			told = err == nil
		}
		if told {
			if conn, err = tunnel.Dial(ctx, &open, o.Server+"/api/v1/outpost/line", "Outpost "+o.Token, agent+o.Version, true); err != nil {
				if no := (*tunnel.Refused)(nil); errors.As(err, &no) {
					err = refusal(no.Status, no.Message)
				}
			}
		}
		if err == nil {
			if trouble {
				slog.Info("the server answers again")
			}
			trouble = false
			first := make([]byte, 32<<10)
			stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
			var n int
			since := time.Now()
			if n, err = conn.Read(first); err == nil {
				pause = againMin
				select {
				case served <- struct{}{}:
				case <-ctx.Done():
				}
				wg.Add(1)
				go func() {
					defer func() { stop(); _ = conn.Close(); <-served; wg.Done() }()
					o.serve(ctx, &begun{Conn: conn, first: bytes.NewReader(first[:n])}, cfg)
				}()
				continue
			}
			stop()
			_ = conn.Close()
			if time.Since(since) > againMax {
				pause = againMin
			}
		}
		switch {
		case ctx.Err() != nil:
			return nil
		case errors.Is(err, ErrRefused):
			return err
		}
		if !trouble {
			slog.Warn("no connection to the server; trying again", "err", err)
		}
		trouble = true
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Duration(float64(pause) * (0.5 + mathrand.Float64()))): // #nosec G404 -- spreads the load, no secret
		}
		pause = min(2*pause, againMax)
	}
}

// begun is a connection of which something has been read already.
type begun struct {
	net.Conn
	first *bytes.Reader
}

func (b *begun) Read(p []byte) (int, error) {
	if b.first.Len() > 0 {
		return b.first.Read(p)
	}
	return b.Conn.Read(p)
}

func (o *Outpost) server() (*ssh.ServerConfig, error) {
	key, err := ssh.ParsePrivateKey([]byte(o.Key))
	if err != nil {
		return nil, err
	}
	collector, _, _, _, err := ssh.ParseAuthorizedKey([]byte(o.Collector))
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ServerConfig{MaxAuthTries: 1, ServerVersion: "SSH-2.0-Serverinventory-Outpost",
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if !bytes.Equal(k.Marshal(), collector.Marshal()) {
				return nil, errors.New("not the key of the collector")
			}
			return &ssh.Permissions{}, nil
		}}
	cfg.AddHostKey(key)
	return cfg, nil
}

func (o *Outpost) serve(ctx context.Context, conn net.Conn, cfg *ssh.ServerConfig) {
	late := time.AfterFunc(greetTime, func() { _ = conn.Close() })
	c, channels, requests, err := ssh.NewServerConn(conn, cfg)
	if !late.Stop() || err != nil {
		slog.Warn("somebody who is not the collector of the setup was refused", "err", err)
		return
	}
	go ssh.DiscardRequests(requests)
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); _ = c.Close(); wg.Wait() }()
	for n := range channels {
		var do func(context.Context, ssh.NewChannel)
		switch n.ChannelType() {
		case "direct-tcpip":
			do = o.through
		case hostlogin.Channel:
			do = o.login
		default: // no shell, no files
			_ = n.Reject(ssh.UnknownChannelType, "only connections into the network and checks")
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); do(ctx, n) }()
	}
}

// room waits until there may be one connection more.
func (o *Outpost) room(ctx context.Context) (leave func(), ok bool) {
	select {
	case o.full <- struct{}{}:
		return func() { <-o.full }, true
	case <-ctx.Done():
		return nil, false
	}
}

// login lets this outpost itself log in to a host, with a credential that only it can open.
func (o *Outpost) login(ctx context.Context, n ssh.NewChannel) {
	leave, ok := o.room(ctx)
	if !ok {
		return
	}
	defer leave()
	ch, requests, err := n.Accept()
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	stop := context.AfterFunc(ctx, func() { _ = ch.Close() })
	defer stop()
	_ = hostlogin.Serve(ctx, ch, o.secrets, func(ctx context.Context, address string, port int) (net.Conn, netip.Addr, error) {
		conn, ip, err := o.reach(ctx, address, uint32(min(max(port, 0), 65536))) // #nosec G115 -- in range
		if errors.Is(err, errNotAllowed) {
			err = &hostlogin.Problem{Kind: hostlogin.NotAllowed}
		}
		return conn, ip, err
	}) // however it ends, the collector knows it already
}

// through opens one connection into the network.
func (o *Outpost) through(ctx context.Context, n ssh.NewChannel) {
	var to struct { // RFC 4254, 7.2
		Host       string
		Port       uint32
		Origin     string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(n.ExtraData(), &to); err != nil {
		_ = n.Reject(ssh.ConnectionFailed, "damaged request")
		return
	}
	leave, ok := o.room(ctx)
	if !ok {
		return
	}
	defer leave()
	conn, _, err := o.reach(ctx, to.Host, to.Port)
	if err != nil {
		reason := ssh.ConnectionFailed
		switch {
		case errors.Is(err, errNotAllowed):
			reason = ssh.Prohibited
		case errors.Is(err, syscall.EMFILE), errors.Is(err, syscall.ENFILE), errors.Is(err, syscall.EADDRNOTAVAIL):
			reason = ssh.ResourceShortage
		}
		_ = n.Reject(reason, err.Error())
		return
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	ch, requests, err := n.Accept()
	if err != nil {
		return
	}
	defer func() { _ = ch.Close() }()
	go ssh.DiscardRequests(requests)
	back := make(chan struct{})
	go func() {
		defer close(back)
		_, _ = io.Copy(ch, conn)
		_ = ch.CloseWrite()
	}()
	_, _ = io.Copy(conn, ch)
	if half, ok := conn.(interface{ CloseWrite() error }); ok {
		_ = half.CloseWrite()
	}
	<-back
}

var errNotAllowed = errors.New("the outpost is not allowed to connect there")

// reach connects to a host if its address and port are in the ranges of this
// outpost. It connects to the very address it has looked at.
func (o *Outpost) reach(ctx context.Context, host string, port uint32) (net.Conn, netip.Addr, error) {
	if port > 65535 || !slices.Contains(o.Ports, int32(port)) { // #nosec G115 -- checked just before
		return nil, netip.Addr{}, errNotAllowed
	}
	ctx, cancel := context.WithTimeout(ctx, reachTime)
	defer cancel()
	ips := []netip.Addr{}
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = append(ips, ip)
	} else if ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host); err != nil {
		return nil, netip.Addr{}, err
	}
	err := errNotAllowed
	for _, ip := range ips {
		if ip = ip.Unmap(); ip.Zone() != "" || !slices.ContainsFunc(o.Networks, func(n netip.Prefix) bool { return n.Contains(ip) }) {
			continue
		}
		var conn net.Conn
		address := netip.AddrPortFrom(ip, uint16(port)).String() // #nosec G115 -- checked above
		if o.Dial != nil {
			conn, err = o.Dial(ctx, address)
		} else {
			conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
		}
		if err == nil {
			return conn, ip, nil
		}
	}
	return nil, netip.Addr{}, err
}

// Leave tells the server that this outpost is given up.
func (o *Outpost) Leave(ctx context.Context) error {
	if err := o.call(ctx, "leave", nil, nil); err != nil && !errors.Is(err, ErrRefused) {
		return err
	}
	return nil
}

// OutpostSetup is what a person has chosen for an outpost.
type OutpostSetup struct {
	Server    string
	CA        string
	Networks  []netip.Prefix
	Ports     []int32
	Replace   bool
	NoService bool
	Version   string
}

// InstallOutpost sets an outpost up on this host.
func InstallOutpost(ctx context.Context, in OutpostSetup, code func() (string, error), out io.Writer) error {
	if !allRights() {
		return errors.New("setting up needs all rights (root, or an elevated prompt on Windows)")
	}
	server, err := CheckServer(in.Server)
	if err != nil {
		return err
	}
	if Outposts.installed() && !in.Replace {
		return errors.New("an outpost is already set up here: use --replace to set it up again, “outpost allow” to change its networks, or “update” to replace the program")
	}
	var m manager
	if !in.NoService {
		if m, err = services(Outposts); err != nil {
			return err
		}
	}
	client, err := NewClient(in.CA)
	if err != nil {
		return err
	}
	o := &Outpost{OutpostState: OutpostState{Server: server, Networks: in.Networks, Ports: in.Ports}, Dir: Outposts.Dir, Version: in.Version, Client: client}
	if before := (OutpostState{}); load(o.Dir, &before) == nil { // set up again: the credentials entered for it stay readable
		o.Secrets = before.Secrets
	}
	if err := protect(o.Dir); err != nil {
		return err
	}
	if o.CA, err = ownCA(in.CA, o.Dir); err != nil {
		return err
	}
	if err := program(); err != nil {
		return err
	}
	// what can go wrong here on this host is done: only now is the code used up
	c, err := code()
	if err != nil {
		return err
	}
	name, err := o.Join(ctx, c)
	if err != nil {
		return err
	}
	if m == nil {
		_, _ = fmt.Fprintf(out, "Set up as “%s”. Start it with: %s %s\n", name, Program, Outposts.args)
		return nil
	}
	if err := m.install(ctx, Service{Part: Outposts, Program: Program}); err != nil {
		return fmt.Errorf("the token is saved, but the service could not be started: %w", err)
	}
	_, _ = fmt.Fprintf(out, "Set up. The outpost “%s” is running and keeps a connection to %s\n", name, server)
	return nil
}

// Allow changes where the outpost connects to. Only here, at the place itself, can that be done.
func Allow(ctx context.Context, version string, networks []netip.Prefix, ports []int32) error {
	if !allRights() {
		return errors.New("changing this needs all rights (root, or an elevated prompt on Windows)")
	}
	o, err := OpenOutpost(Outposts.Dir, version)
	if err != nil {
		return err
	}
	o.Networks, o.Ports = networks, ports
	if err := save(o.Dir, o.OutpostState); err != nil {
		return err
	}
	m, err := services(Outposts)
	if err != nil {
		return err
	}
	return m.restart(ctx)
}

// UninstallOutpost tells the server and takes the outpost away again.
func UninstallOutpost(ctx context.Context, version string, force bool) error {
	return uninstall(ctx, Outposts, force, func() error {
		o, err := OpenOutpost(Outposts.Dir, version)
		if err != nil {
			return err
		}
		return o.Leave(ctx)
	})
}

// StepDown gives up the rights a service was started with, once it has read its state.
func StepDown() error { return stepDown() }
