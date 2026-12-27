package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// Name of the program, and of the service that reports about the host.
	Name   = "serverinventory-helper"
	caFile = "ca.pem"
)

// Part is one of the two things the program does. Each has a service and a
// state of its own, and a host can have both.
type Part struct {
	Name        string
	Dir         string // where the state is
	description string
	args        string // what the service starts the program with
	idle        bool   // steps back when others need the machine
	closed      bool   // needs nothing of the host but the network
}

var (
	// Reporter reports about the host.
	Reporter = Part{Name: Name, Dir: stateBase + Name, description: "Serverinventar: reports about this server", args: "run", idle: true}
	// Outposts lets the collector reach the network around the host.
	Outposts = Part{Name: outpostName, Dir: stateBase + outpostName, description: "Serverinventar: way into this network", args: "outpost run", closed: true}
)

const outpostName = "serverinventory-outpost"

func (p Part) installed() bool {
	_, err := os.Stat(filepath.Join(p.Dir, stateFile))
	return err == nil
}

// Service is what the system starts on its own.
type Service struct {
	Part
	Program string // where the program is
	User    string // account it runs as; "": with all rights
	Rights  bool   // it gets more rights with sudo or doas, so the service must not forbid that
}

// manager starts and stops services in the way of one system.
type manager interface {
	install(ctx context.Context, s Service) error // also starts it
	restart(ctx context.Context) error
	remove(ctx context.Context) error
}

// Setup is what a person has chosen for this host.
type Setup struct {
	Server    string
	CA        string // file with an own certificate authority
	User      string // account to run as
	Privilege string // sudo or doas, for the account
	Replace   bool   // forget an older setup
	NoService bool   // somebody else starts the program
	Version   string
}

var userName = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// Install sets the helper up on this host: program, token and service.
func Install(ctx context.Context, in Setup, code func() (string, error), out io.Writer) error {
	if !allRights() {
		return errors.New("setting up needs all rights (root, or an elevated prompt on Windows)")
	}
	server, err := CheckServer(in.Server)
	if err != nil {
		return err
	}
	if in.User != "" && (!userName.MatchString(in.User) || !accounts) || in.Privilege != "" && in.User == "" {
		return errors.New("--sudo and --doas need --user with an existing account; both exist only on Linux, macOS and FreeBSD")
	}
	if Reporter.installed() && !in.Replace {
		return errors.New("a helper is already set up here: use --replace to set it up again, or “update” to replace the program")
	}
	var m manager
	if !in.NoService {
		if m, err = services(Reporter); err != nil {
			return err
		}
	}
	client, err := NewClient(in.CA)
	if err != nil {
		return err
	}
	h := &Helper{State: State{Server: server, Privilege: in.Privilege}, Dir: Reporter.Dir, Version: in.Version, Client: client}
	if err := protect(h.Dir); err != nil {
		return err
	}
	if h.CA, err = ownCA(in.CA, h.Dir); err != nil {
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
	if err := h.Join(ctx, c); err != nil {
		return err
	}
	if in.User != "" {
		if err := give(h.Dir, in.User); err != nil {
			return err
		}
	}
	if m == nil {
		_, _ = fmt.Fprintf(out, "Set up. Start it with: %s run\n", Program)
		return nil
	}
	if err := m.install(ctx, Service{Part: Reporter, Program: Program, User: in.User, Rights: in.Privilege != ""}); err != nil {
		return fmt.Errorf("the token is saved, but the service could not be started: %w", err)
	}
	_, _ = fmt.Fprintln(out, "Set up. The helper is running and reports to", server)
	return nil
}

// ownCA keeps a copy of a certificate authority next to the state.
func ownCA(file, dir string) (string, error) {
	own := filepath.Join(dir, caFile)
	if file == "" || file == own {
		return file, nil
	}
	return own, copyFile(file, own, 0o600)
}

// Update puts this program in the place of the installed one.
func Update(ctx context.Context) error {
	if !allRights() {
		return errors.New("updating needs all rights (root, or an elevated prompt on Windows)")
	}
	if !Reporter.installed() && !Outposts.installed() {
		return errors.New("nothing is set up here")
	}
	if err := program(); err != nil {
		return err
	}
	var problems []error
	for _, p := range []Part{Reporter, Outposts} {
		if !p.installed() {
			continue
		}
		m, err := services(p)
		if err != nil {
			return err
		}
		problems = append(problems, m.restart(ctx))
	}
	return errors.Join(problems...)
}

// Uninstall tells the server and takes everything away again. force: also
// when the server does not answer.
func Uninstall(ctx context.Context, version string, force bool) error {
	return uninstall(ctx, Reporter, force, func() error {
		h, err := Open(Reporter.Dir, version)
		if err != nil {
			return err
		}
		return h.Leave(ctx)
	})
}

func uninstall(ctx context.Context, p Part, force bool, leave func() error) error {
	if !allRights() {
		return errors.New("removing needs all rights (root, or an elevated prompt on Windows)")
	}
	if p.installed() {
		if err := leave(); err != nil && !force {
			return fmt.Errorf("the server could not be told (--force removes it all the same): %w", err)
		}
	}
	var problems []error
	if m, err := services(p); err == nil {
		problems = append(problems, m.remove(ctx))
	}
	problems = append(problems, os.RemoveAll(p.Dir))
	if !Reporter.installed() && !Outposts.installed() { // the program belongs to both
		problems = append(problems, removeProgram())
	}
	return errors.Join(problems...)
}

// Open returns the helper that is set up in a folder.
func Open(dir, version string) (*Helper, error) {
	s, err := Load(dir)
	if err != nil {
		return nil, err
	}
	client, err := NewClient(s.CA)
	return &Helper{State: s, Dir: dir, Version: version, Client: client}, err
}

// program copies the running program to its place.
func program() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if a, err := os.Stat(self); err == nil {
		if b, err := os.Stat(Program); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(Program), 0o755); err != nil { // #nosec G301 -- a folder for programs is open to all
		return err
	}
	return copyFile(self, Program, 0o755)
}

// copyFile writes next to the target first, so that there is never half a
// file, and a running program can be replaced.
func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from) // #nosec G304 -- the own program, or a file the administrator named
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(to), ".new-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := errors.Join(tmp.Chmod(mode), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return swap(tmp.Name(), to)
}

// give makes an account the owner of the state.
func give(dir, name string) error {
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	return chown(dir, u)
}

// tool runs a program of the system and says what it answered if it fails.
func tool(ctx context.Context, name string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, name, args...) // #nosec G204 -- fixed programs of the service manager
	c.WaitDelay = 5 * time.Second                // a service that has inherited the output does not hold it up
	b, err := c.CombinedOutput()
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(b)))
	}
	return nil
}
