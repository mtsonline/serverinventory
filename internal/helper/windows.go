//go:build windows

package helper

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/mtsonline/serverinventory/internal/probe"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func allRights() bool { return windows.GetCurrentProcessToken().IsElevated() }

func machineID() (string, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return "", err
	}
	defer func() { _ = k.Close() }()
	id, _, err := k.GetStringValue("MachineGuid")
	return id, err
}

// uname answers what this system has no command for.
func (l *local) uname(cmd probe.Command) (probe.Answer, bool) {
	if !strings.HasPrefix(cmd.Run, "uname ") {
		return probe.Answer{}, false
	}
	v := windows.RtlGetVersion()
	release := fmt.Sprintf("%d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	if cmd.Run == "uname -sr" {
		return probe.Answer{Out: "Windows " + release + "\n"}, true
	}
	name, _ := os.Hostname()
	arch := map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[runtime.GOARCH]
	return probe.Answer{Out: "Windows " + name + " " + release + " " + arch + "\n"}, true
}

// line builds what is executed for a command: PowerShell without the profile
// of anybody, with an answer in UTF-8. Only the modules of Windows count: a
// list inherited from PowerShell 7 names some that do not load here (Get-Acl).
func (l *local) line(cmd probe.Command) (name string, args []string, reason string) {
	if cmd.System != "Windows" { // meant for the shell of other systems
		return "", nil, "missing"
	}
	if cmd.Root && !allRights() {
		return "", nil, "needs_root"
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", nil, "failed"
	}
	script := "$ErrorActionPreference='Stop';$ProgressPreference='SilentlyContinue';$env:PSModulePath=\"$PSHOME\\Modules\";[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false);" + cmd.Run
	return filepath.Join(dir, "WindowsPowerShell", "v1.0", "powershell.exe"), []string{"-NoProfile", "-NonInteractive", "-NoLogo", "-EncodedCommand", encoded(script)}, ""
}

func encoded(script string) string {
	b := []byte{}
	for _, u := range utf16.Encode([]rune(script)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// contain keeps the window of a command away, and does not wait for what it left running.
func contain(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	c.WaitDelay = 5 * time.Second
}

const onlySystem = "O:BAG:BAD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"

// protect makes the folder for the state, for the system and administrators only.
func protect(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if !allRights() { // a folder of the person who runs it
		return nil
	}
	return rights(dir, onlySystem)
}

// letIn lets one more account read the folder.
func letIn(dir, account string) error {
	sid, _, _, err := windows.LookupSID("", account)
	if err != nil {
		return err
	}
	return rights(dir, onlySystem+"(A;OICI;GRGX;;;"+sid.String()+")")
}

func rights(dir, text string) error {
	sd, err := windows.SecurityDescriptorFromString(text)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, dacl, nil)
}

// stepDown: the service has an account without rights from the start.
func stepDown() error { return nil }
