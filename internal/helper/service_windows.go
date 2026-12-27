package helper

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

const accounts = false // the service runs as the system

var (
	stateBase = known(windows.FOLDERID_ProgramData) + `\\`
	// Program is where the program is installed.
	Program = filepath.Join(known(windows.FOLDERID_ProgramFiles), Name, Name+".exe")
)

// known asks the system for the folder: an environment variable could be changed by anybody.
func known(id *windows.KNOWNFOLDERID) string {
	p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT)
	if err != nil {
		panic(err)
	}
	return p
}

// swap moves the running program aside first: Windows does not let it be overwritten.
func swap(from, to string) error {
	old := to + ".old"
	_ = os.Remove(old)
	if err := os.Rename(to, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		return errors.Join(err, os.Rename(old, to))
	}
	_ = os.Remove(old) // works only when it does not run any more; else the next update does it
	return nil
}

func chown(string, *user.User) error { return errors.ErrUnsupported }

// removeProgram takes the folder away. The program may be the one that runs:
// then Windows deletes it with the next start.
func removeProgram() error {
	dir := filepath.Dir(Program)
	if os.RemoveAll(dir) == nil {
		return nil
	}
	for _, p := range []string{Program, Program + ".old", dir} {
		name, err := windows.UTF16PtrFromString(p)
		if err != nil {
			return err
		}
		if _, err := os.Stat(p); err == nil {
			if err := windows.MoveFileEx(name, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT); err != nil {
				return err
			}
		}
	}
	return nil
}

func services(p Part) (manager, error) { return scm{p}, nil }

type scm struct{ Part }

// with opens the service, if there is one.
func (w scm) with(fn func(s *mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	s, err := m.OpenService(w.Name)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	return fn(s)
}

func (w scm) install(ctx context.Context, in Service) error {
	if err := w.remove(ctx); err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer func() { _ = m.Disconnect() }()
	cfg := mgr.Config{DisplayName: in.Name, Description: in.description, StartType: mgr.StartAutomatic, DelayedAutoStart: true}
	if in.closed {
		cfg.ServiceStartName = in.account()
	}
	s, err := m.CreateService(in.Name, in.Program, cfg, strings.Fields(in.args)...)
	if err != nil {
		return err
	}
	defer func() { _ = s.Close() }()
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{{Type: mgr.ServiceRestart, Delay: 30 * time.Second}}, 86400); err != nil {
		return err
	}
	if err := w.admit(); err != nil {
		return err
	}
	if err := eventlog.InstallAsEventCreate(in.Name, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
		_ = eventlog.Remove(in.Name) // left over
		if err := eventlog.InstallAsEventCreate(in.Name, eventlog.Info|eventlog.Warning|eventlog.Error); err != nil {
			return err
		}
	}
	return s.Start()
}

// account is one only this service has, without rights.
func (p Part) account() string { return `NT SERVICE\` + p.Name }

// admit lets the account of the service read its state. Saving takes that away again.
func (w scm) admit() error {
	if !w.closed {
		return nil
	}
	return letIn(w.Dir, w.account())
}

// stop waits until the service has ended.
func stop(ctx context.Context, s *mgr.Service) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State == svc.Stopped {
		return nil
	}
	if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return err
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(200 * time.Millisecond) {
		if st, err = s.Query(); err != nil || st.State == svc.Stopped {
			return err
		}
	}
	return errors.New("the service does not stop")
}

func (w scm) restart(ctx context.Context) error {
	return w.with(func(s *mgr.Service) error {
		if err := stop(ctx, s); err != nil {
			return err
		}
		if err := w.admit(); err != nil {
			return err
		}
		return s.Start()
	})
}

func (w scm) remove(ctx context.Context) error {
	err := w.with(func(s *mgr.Service) error {
		if err := stop(ctx, s); err != nil {
			return err
		}
		return s.Delete()
	})
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	_ = eventlog.Remove(w.Name)
	return err
}
