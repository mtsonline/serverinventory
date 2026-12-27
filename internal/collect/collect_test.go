package collect

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestAttempts(t *testing.T) {
	creds := []credential{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}, {ID: 5}}
	three, gone := int64(3), int64(9)
	for _, x := range []struct {
		last *int64
		skip int
		want []int64
	}{{nil, 0, []int64{1, 2, 3, 4, 5}}, {nil, 3, []int64{4, 5, 1, 2, 3}}, {&three, 0, []int64{3, 1, 2, 4, 5}}, {&three, 6, []int64{3, 4, 5, 1, 2}}, {&gone, 5, []int64{1, 2, 3, 4, 5}}} {
		got := []int64{}
		for _, c := range attempts(creds, x.last, x.skip) {
			got = append(got, c.ID)
		}
		if !reflect.DeepEqual(got, x.want) {
			t.Errorf("skip %d: %v, want %v", x.skip, got, x.want)
		}
	}
}

func TestWait(t *testing.T) {
	for _, x := range []struct {
		state             string
		failures, minutes int
		want              time.Duration
	}{
		{"ok", 0, 30, 30 * time.Minute}, {"login_failed", 1, 30, time.Hour}, {"login_failed", 3, 30, 4 * time.Hour}, {"login_failed", 99, 30, 24 * time.Hour},
		{"unreachable", 1, 360, 15 * time.Minute}, {"unreachable", 9, 60, 6 * time.Hour}, {"unreachable", 1, 5, 5 * time.Minute}, {"key_new", 1, 60, 24 * time.Hour},
		{"key_new", 1, 10080, 7 * 24 * time.Hour},
	} {
		for range 20 {
			if d := wait(x.state, x.failures, x.minutes); d < x.want*9/10 || d > x.want*11/10 {
				t.Fatalf("%s %d: %v, want about %v", x.state, x.failures, d, x.want)
			}
		}
	}
}

// TestSudoLine: what is executed is the command of the manifest, word for word.
func TestLine(t *testing.T) {
	cmd := probe.Command{Run: "cat /x", Root: true}
	for privilege, want := range map[string]string{"sudo": "sudo -n -- cat /x", "sudo_password": "sudo -S -k -p '' -- cat /x", "doas": "doas -n cat /x", "root": "cat /x"} {
		l := link{cred: credential{Username: "inventar", Privilege: privilege}, sudo: "geheim"}
		line, stdin, ok := l.line(cmd)
		if !ok || !strings.HasSuffix(line, "/bin "+want) || (stdin != "") != (privilege == "sudo_password") || strings.Contains(line, "geheim") {
			t.Errorf("%s: %q %q", privilege, line, stdin)
		}
	}
	if _, _, ok := (&link{cred: credential{Username: "inventar", Privilege: "none"}}).line(cmd); ok {
		t.Error("a normal user got the command for root")
	}
	if line, _, ok := (&link{cred: credential{Username: "root", Privilege: "none"}}).line(cmd); !ok || !strings.HasSuffix(line, "/bin cat /x") {
		t.Errorf("root: %q", line)
	}
}

func TestRestartMarks(t *testing.T) {
	at := func(hours int) time.Time { return time.Unix(int64(hours)*3600+1_800_000_000, 0) }
	recent := func(m restartMarks) int64 { return m[len(m)-1][1] - m[0][1] }
	var m restartMarks
	step := func(what string, hours int, count int64, same, restarting bool, want int64) {
		t.Helper()
		if m = m.next(count, at(hours), same, restarting); recent(m) != want {
			t.Errorf("%s: %d restarts, want %d (%v)", what, recent(m), want, m)
		}
	}
	step("counted before anybody looked, and calm", 0, 40, false, false, 0)
	step("one more", 5, 41, true, false, 1)
	step("the first look is a day ago", 28, 43, true, false, 3)
	step("calm for a day", 60, 43, true, false, 0)
	step("started by hand, the counter begins anew", 61, 2, true, false, 2)
	step("another container with the name", 62, 9, false, false, 9)
	m = nil
	step("found in a loop", 0, 12, false, true, 12)
	for h := 1; h < 200; h++ {
		want := int64(24)
		if h < 24 { // with those from before it was found
			want = int64(12 + h)
		}
		step("once an hour", h, int64(12+h), true, true, want)
	}
	if len(m) > 30 {
		t.Errorf("%d marks are kept", len(m))
	}
}
