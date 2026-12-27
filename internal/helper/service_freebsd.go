package helper

import (
	"context"
	"errors"
	"os"
	"strings"
)

const stateBase = "/var/db/"

func services(p Part) (manager, error) { return rcd{p}, nil }

type rcd struct{ Part }

// rcName: rc allows no hyphen in variables.
func (p Part) rcName() string { return strings.ReplaceAll(p.Name, "-", "_") }

func (p Part) rcFile() string { return "/usr/local/etc/rc.d/" + p.rcName() }

func rcScript(s Service) string {
	account := s.User
	if account == "" {
		account = "root"
	}
	return `#!/bin/sh
#
# PROVIDE: ` + s.rcName() + `
# REQUIRE: LOGIN NETWORKING
# KEYWORD: shutdown

. /etc/rc.subr

name="` + s.rcName() + `"
desc="` + s.description + `"
rcvar="${name}_enable"
pidfile="/var/run/${name}.pid"
command="/usr/sbin/daemon"
command_args="-f -P ${pidfile} -r -R 30 -S -T ` + s.Name + ` -u ` + account + ` ` + s.Program + ` ` + s.args + `"

load_rc_config "$name"
: "${` + s.rcName() + `_enable:=NO}"
run_rc_command "$1"
`
}

func (m rcd) install(ctx context.Context, s Service) error {
	if err := os.MkdirAll("/usr/local/etc/rc.d", 0o755); err != nil { // #nosec G301 -- a folder of the system
		return err
	}
	if err := write(m.rcFile(), rcScript(s), 0o755); err != nil {
		return err
	}
	if err := tool(ctx, "sysrc", m.rcName()+"_enable=YES"); err != nil {
		return err
	}
	return tool(ctx, "service", m.rcName(), "restart")
}

func (m rcd) restart(ctx context.Context) error { return tool(ctx, "service", m.rcName(), "restart") }

func (m rcd) remove(ctx context.Context) error {
	if _, err := os.Stat(m.rcFile()); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "service", m.rcName(), "stop"), tool(ctx, "sysrc", "-x", m.rcName()+"_enable"), os.Remove(m.rcFile()))
}
