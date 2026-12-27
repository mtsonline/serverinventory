//go:build !linux && !windows

package helper

import (
	"context"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var hardwareID = regexp.MustCompile(`"IOPlatformUUID" = "([0-9A-Fa-f-]+)"`)

func machineID() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" {
		b, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
		if m := hardwareID.FindSubmatch(b); m != nil {
			return string(m[1]), nil
		}
		return "", err
	}
	b, err := exec.CommandContext(ctx, "/sbin/sysctl", "-n", "kern.hostuuid").Output()
	return strings.TrimSpace(string(b)), err
}
