//go:build !windows

package helper

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/mtsonline/serverinventory/internal/probe"
)

const searchPath = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/run/current-system/sw/bin"

func allRights() bool { return os.Geteuid() == 0 }

func (l *local) uname(probe.Command) (probe.Answer, bool) { return probe.Answer{}, false }

// line builds what is executed for a command.
func (l *local) line(cmd probe.Command) (name string, args []string, reason string) {
	run := cmd.Run
	if cmd.Root && !allRights() {
		switch l.privilege {
		case "sudo":
			run = "sudo -n -- " + run
		case "doas":
			run = "doas -n " + run
		default:
			return "", nil, "needs_root"
		}
	}
	return "/bin/sh", []string{"-c", run}, ""
}

// contain gives the command nothing of the own surroundings, and ends all it
// has started together with it.
func contain(c *exec.Cmd) {
	c.Env = []string{"LC_ALL=C", "LANG=C", searchPath}
	c.Dir = "/"
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second
}

// protect makes the folder for the state, for this account only.
func protect(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700) // #nosec G302 -- a folder needs the x
}
