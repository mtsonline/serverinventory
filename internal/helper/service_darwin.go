package helper

import (
	"context"
	"errors"
	"os"
	"strings"
)

const stateBase = "/var/db/"

func services(p Part) (manager, error) { return launchd{p}, nil }

type launchd struct{ Part }

func (p Part) label() string { return "io.github.mtsonline." + p.Name }

func (p Part) plistFile() string { return "/Library/LaunchDaemons/" + p.label() + ".plist" }

func plist(s Service) string {
	account := ""
	if s.User != "" {
		account = "	<key>UserName</key><string>" + s.User + "</string>\n"
	}
	args := ""
	for _, a := range strings.Fields(s.args) {
		args += "<string>" + a + "</string>"
	}
	kind := "Standard"
	if s.idle {
		kind = "Background"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + s.label() + `</string>
	<key>ProgramArguments</key><array><string>` + s.Program + `</string>` + args + `</array>
` + account + `	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>ProcessType</key><string>` + kind + `</string>
	<key>StandardErrorPath</key><string>/var/log/` + s.Name + `.log</string>
</dict>
</plist>
`
}

func (m launchd) install(ctx context.Context, s Service) error {
	if err := write(m.plistFile(), plist(s), 0o644); err != nil {
		return err
	}
	_ = tool(ctx, "launchctl", "bootout", "system/"+m.label()) // of an older setup
	return tool(ctx, "launchctl", "bootstrap", "system", m.plistFile())
}

func (m launchd) restart(ctx context.Context) error {
	return tool(ctx, "launchctl", "kickstart", "-k", "system/"+m.label())
}

func (m launchd) remove(ctx context.Context) error {
	if _, err := os.Stat(m.plistFile()); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "launchctl", "bootout", "system/"+m.label()), os.Remove(m.plistFile()))
}
