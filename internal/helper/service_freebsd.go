package helper

import (
	"context"
	"errors"
	"os"
)

const (
	// StateDir is where the helper keeps its token.
	StateDir = "/var/db/" + Name

	rcName = "serverinventory_helper" // rc allows no hyphen in variables
	rcFile = "/usr/local/etc/rc.d/" + rcName
)

func services() (manager, error) { return rcd{}, nil }

type rcd struct{}

func rcScript(s Service) string {
	account := s.User
	if account == "" {
		account = "root"
	}
	return `#!/bin/sh
#
# PROVIDE: ` + rcName + `
# REQUIRE: LOGIN NETWORKING
# KEYWORD: shutdown

. /etc/rc.subr

name="` + rcName + `"
desc="` + description + `"
rcvar="${name}_enable"
pidfile="/var/run/${name}.pid"
command="/usr/sbin/daemon"
command_args="-P ${pidfile} -r -R 30 -S -T ` + Name + ` -u ` + account + ` ` + s.Program + ` run"

load_rc_config "$name"
: "${` + rcName + `_enable:=NO}"
run_rc_command "$1"
`
}

func (rcd) install(ctx context.Context, s Service) error {
	if err := os.MkdirAll("/usr/local/etc/rc.d", 0o755); err != nil { // #nosec G301 -- a folder of the system
		return err
	}
	if err := write(rcFile, rcScript(s), 0o755); err != nil {
		return err
	}
	if err := tool(ctx, "sysrc", rcName+"_enable=YES"); err != nil {
		return err
	}
	return tool(ctx, "service", rcName, "restart")
}

func (rcd) restart(ctx context.Context) error { return tool(ctx, "service", rcName, "restart") }

func (rcd) remove(ctx context.Context) error {
	if _, err := os.Stat(rcFile); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "service", rcName, "stop"), tool(ctx, "sysrc", "-x", rcName+"_enable"), os.Remove(rcFile))
}
