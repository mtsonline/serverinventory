package hostlogin

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/probe"
	"golang.org/x/crypto/ssh"
)

// Only a connection that broke before anything came is no answer.
func TestEnded(t *testing.T) {
	if _, err := ended(probe.Command{}, "", "", &ssh.ExitMissingError{}); err == nil {
		t.Error("a broken connection is no answer")
	}
	for out, err := range map[string]error{"": errors.New("x"), "x": &ssh.ExitMissingError{}} {
		if a, err := ended(probe.Command{}, out, "", err); err != nil || a.Reason != "incomplete" {
			t.Errorf("%+v %v", a, err)
		}
	}
	if a, err := ended(probe.Command{}, "", "x: Permission denied", &ssh.ExitError{Waitmsg: waitmsg(1)}); err != nil || a.Reason != "denied" {
		t.Errorf("%+v %v", a, err)
	}
}

func waitmsg(n int) (w ssh.Waitmsg) {
	// the fields are not exported
	v := reflect.ValueOf(&w).Elem().FieldByName("status")
	reflect.NewAt(v.Type(), v.Addr().UnsafePointer()).Elem().SetInt(int64(n))
	return w
}

// TestSudoLine: what is executed is the command of the manifest, word for word.
func TestLine(t *testing.T) {
	cmd := probe.Command{Run: "cat /x", Root: true}
	for privilege, want := range map[string]string{"sudo": "sudo -n -- cat /x", "sudo_password": "sudo -S -k -p '' -- cat /x", "doas": "doas -n cat /x", "root": "cat /x"} {
		l := Link{cred: Credential{Username: "inventar", Privilege: privilege}, sudo: "geheim"}
		line, stdin, ok := l.line(cmd)
		if !ok || !strings.HasSuffix(line, "/bin "+want) || (stdin != "") != (privilege == "sudo_password") || strings.Contains(line, "geheim") {
			t.Errorf("%s: %q %q", privilege, line, stdin)
		}
	}
	if _, _, ok := (&Link{cred: Credential{Username: "inventar", Privilege: "none"}}).line(cmd); ok {
		t.Error("a normal user got the command for root")
	}
	if line, _, ok := (&Link{cred: Credential{Username: "root", Privilege: "none"}}).line(cmd); !ok || !strings.HasSuffix(line, "/bin cat /x") {
		t.Errorf("root: %q", line)
	}
}
