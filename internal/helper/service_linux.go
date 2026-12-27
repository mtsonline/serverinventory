package helper

import (
	"context"
	"errors"
	"os"
)

const stateBase = "/var/lib/"

func services(p Part) (manager, error) {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return systemd{p}, nil
	}
	if _, err := os.Stat("/sbin/openrc-run"); err == nil {
		return openrc{p}, nil
	}
	return nil, errors.New("neither systemd nor OpenRC is running here: use --no-service and start “" + Program + " " + p.args + "” yourself")
}

type systemd struct{ Part }

func (m systemd) file() string { return "/etc/systemd/system/" + m.Name + ".service" }

func unit(s Service) string {
	t := `[Unit]
Description=` + s.description + `
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=` + s.Program + ` ` + s.args + `
Restart=always
RestartSec=30
UMask=0077
LockPersonality=yes
RestrictRealtime=yes
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
`
	if s.idle {
		t += "Nice=10\nIOSchedulingClass=idle\n"
	}
	if s.closed { // it gives its rights up as soon as it has read its state
		t += "CapabilityBoundingSet=CAP_SETUID CAP_SETGID\nProtectSystem=strict\nProtectHome=yes\nPrivateTmp=yes\nPrivateDevices=yes\n" +
			"ProtectKernelTunables=yes\nProtectKernelModules=yes\nProtectControlGroups=yes\nMemoryDenyWriteExecute=yes\n"
	}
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

func (m systemd) install(ctx context.Context, s Service) error {
	if err := write(m.file(), unit(s), 0o644); err != nil {
		return err
	}
	if err := tool(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if err := tool(ctx, "systemctl", "enable", m.Name); err != nil {
		return err
	}
	return tool(ctx, "systemctl", "restart", m.Name)
}

func (m systemd) restart(ctx context.Context) error { return tool(ctx, "systemctl", "restart", m.Name) }

func (m systemd) remove(ctx context.Context) error {
	if _, err := os.Stat(m.file()); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "systemctl", "disable", "--now", m.Name), os.Remove(m.file()), tool(ctx, "systemctl", "daemon-reload"))
}

type openrc struct{ Part }

func (m openrc) file() string { return "/etc/init.d/" + m.Name }

func rcScript(s Service) string {
	t := `#!/sbin/openrc-run
description="` + s.description + `"
supervisor=supervise-daemon
command="` + s.Program + `"
command_args="` + s.args + `"
respawn_delay=30
respawn_max=0
umask=0077
output_log="/var/log/` + s.Name + `.log"
error_log="/var/log/` + s.Name + `.log"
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

func (m openrc) install(ctx context.Context, s Service) error {
	if err := write(m.file(), rcScript(s), 0o755); err != nil {
		return err
	}
	if err := tool(ctx, "rc-update", "add", m.Name, "default"); err != nil {
		return err
	}
	return tool(ctx, "rc-service", m.Name, "restart")
}

func (m openrc) restart(ctx context.Context) error { return tool(ctx, "rc-service", m.Name, "restart") }

func (m openrc) remove(ctx context.Context) error {
	if _, err := os.Stat(m.file()); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "rc-service", m.Name, "stop"), tool(ctx, "rc-update", "del", m.Name, "default"), os.Remove(m.file()))
}
