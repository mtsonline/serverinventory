package helper

import (
	"context"
	"errors"
	"os"
)

const (
	// StateDir is where the helper keeps its token.
	StateDir = "/var/db/" + Name

	label     = "io.github.mtsonline." + Name
	plistFile = "/Library/LaunchDaemons/" + label + ".plist"
)

func services() (manager, error) { return launchd{}, nil }

type launchd struct{}

func plist(s Service) string {
	account := ""
	if s.User != "" {
		account = "	<key>UserName</key><string>" + s.User + "</string>\n"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>` + label + `</string>
	<key>ProgramArguments</key><array><string>` + s.Program + `</string><string>run</string></array>
` + account + `	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>ThrottleInterval</key><integer>30</integer>
	<key>ProcessType</key><string>Background</string>
	<key>StandardErrorPath</key><string>/var/log/` + Name + `.log</string>
</dict>
</plist>
`
}

func (l launchd) install(ctx context.Context, s Service) error {
	if err := write(plistFile, plist(s), 0o644); err != nil {
		return err
	}
	_ = tool(ctx, "launchctl", "bootout", "system/"+label) // of an older setup
	return tool(ctx, "launchctl", "bootstrap", "system", plistFile)
}

func (launchd) restart(ctx context.Context) error {
	return tool(ctx, "launchctl", "kickstart", "-k", "system/"+label)
}

func (launchd) remove(ctx context.Context) error {
	if _, err := os.Stat(plistFile); os.IsNotExist(err) {
		return nil
	}
	return errors.Join(tool(ctx, "launchctl", "bootout", "system/"+label), os.Remove(plistFile))
}
