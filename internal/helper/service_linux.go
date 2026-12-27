package helper

import (
	"context"
	"errors"
	"os"
)

// StateDir is where the helper keeps its token.
const StateDir = "/var/lib/" + Name

func services() (manager, error) {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return systemd{}, nil
	}
	if _, err := os.Stat("/sbin/openrc-run"); err == nil {
		return openrc{}, nil
	}
	return nil, errors.New("neither systemd nor OpenRC is running here: use --no-service and start “" + Program + " run” yourself")
}

type systemd struct{}

const unitFile = "/etc/systemd/system/" + Name + ".service"

func unit(s Service) string {
	t := `[Unit]
Description=` + description + `
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=` + s.Program + ` run
Restart=always
RestartSec=30
UMask=0077
Nice=10
IOSchedulingClass=idle
LockPersonality=yes
RestrictRealtime=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
`
	if s.User != "" {
		t += "User=" + s.User + "\n"
	} else { // an account may need sudo, or what rootless Podman does
		t += "NoNewPrivileges=yes\nRestrictSUIDSGID=yes\n"
	}
	return t + `
[Install]
WantedBy=multi-user.target
`
}

func (systemd) install(ctx context.Context, s Service) error {
	if err := write(unitFile, unit(s), 0o644); err != nil {
		return err
	}
	if err := tool(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := tool(ctx, "systemctl", "enable", Name); err != nil {
		return err
	}
	return tool(ctx, "systemctl", "restart", Name)
}

func (systemd) restart(ctx context.Context) error { return tool(ctx, "systemctl", "restart", Name) }

func (systemd) remove(ctx context.Context) error {
	if _, err := os.Stat(unitFile); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "systemctl", "disable", "--now", Name), os.Remove(unitFile), tool(ctx, "systemctl", "daemon-reload"))
}

type openrc struct{}

const rcFile = "/etc/init.d/" + Name

func rcScript(s Service) string {
	t := `#!/sbin/openrc-run
description="` + description + `"
supervisor=supervise-daemon
command="` + s.Program + `"
command_args="run"
respawn_delay=30
respawn_max=0
umask=0077
output_log="/var/log/` + Name + `.log"
error_log="/var/log/` + Name + `.log"
`
	if s.User != "" {
		t += `command_user="` + s.User + `"
start_pre() {
	checkpath -f -m 0640 -o "` + s.User + `" "$error_log"
}
`
	}
	return t + `
depend() {
	need net
	after firewall
}
`
}

func (openrc) install(ctx context.Context, s Service) error {
	if err := write(rcFile, rcScript(s), 0o755); err != nil {
		return err
	}
	if err := tool(ctx, "rc-update", "add", Name, "default"); err != nil {
		return err
	}
	return tool(ctx, "rc-service", Name, "restart")
}

func (openrc) restart(ctx context.Context) error { return tool(ctx, "rc-service", Name, "restart") }

func (openrc) remove(ctx context.Context) error {
	if _, err := os.Stat(rcFile); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "rc-service", Name, "stop"), tool(ctx, "rc-update", "del", Name, "default"), os.Remove(rcFile))
}
