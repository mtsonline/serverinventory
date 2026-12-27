package collect

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/sshtest"
	"golang.org/x/crypto/ssh"
)

func parsed(t *testing.T, change map[string]string) Values {
	t.Helper()
	m := modules[0]
	out := map[string]string{}
	at := map[string]time.Time{}
	answers := sshtest.Debian("web1")
	for _, c := range m.Commands {
		if a, ok := answers[c.Run]; ok {
			out[c.ID] = a.Out
		}
		at[c.ID] = time.Unix(1_700_000_001, 0)
	}
	for k, v := range change {
		if v == "" {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return m.check(m.parse(out, Env{Now: time.Unix(1_700_000_100, 0), At: at}))
}

func TestSystem(t *testing.T) {
	v := parsed(t, nil)
	want := map[string]any{"os_name": "Debian GNU/Linux 13 (trixie)", "os_id": "debian", "os_version": "13", "kernel": "Linux 6.12.48+deb13-amd64", "architecture": "x86_64",
		"hostname": "web1", "boot_time": int64(1_700_000_000), "clock_offset": int64(0), "cpu_count": int64(4), "cpu_model": "Example CPU @ 2.40GHz",
		"memory": int64(8130564 << 10), "swap": int64(0), "virtualization": "kvm", "vendor": "Example Inc.", "model": "Virtual Machine", "serial": "SN-0001",
		"addresses": []Row{{"interface": "eth0", "address": "192.0.2.10/24"}, {"interface": "eth0", "address": "2001:db8::10/64"}},
		"filesystems": []Row{{"mount": "/", "device": "/dev/sda1", "type": "ext4", "size": int64(40973536 << 10), "used": int64(8123456 << 10), "free": int64(30735616 << 10)},
			{"mount": "/srv/data store", "device": "/dev/sdb1", "type": "xfs", "size": int64(104857600 << 10), "used": int64(524288 << 10), "free": int64(104333312 << 10)}}}
	for k, w := range want {
		if !reflect.DeepEqual(v[k], w) {
			t.Errorf("%s: %#v, want %#v", k, v[k], w)
		}
	}
	if len(v) != len(want) {
		t.Errorf("fields: %v", v)
	}
	v = parsed(t, map[string]string{"os_release": "", "redhat_release": "CentOS release 6.10 (Final)\n", "clock": "1700000301"})
	if v["os_name"] != "CentOS release 6.10 (Final)" || v["os_id"] != "centos" || v["os_version"] != "6.10" || v["clock_offset"] != int64(300) {
		t.Errorf("old system: %v", v)
	}
	v = parsed(t, map[string]string{"os_release": "", "uname": "Darwin mac 25.0.0 arm64", "macos": "ProductName:\t\tmacOS\nProductVersion:\t\t26.1\n"})
	if v["os_name"] != "macOS 26.1" || v["os_id"] != "macos" {
		t.Errorf("macOS: %v", v)
	}
	v = parsed(t, map[string]string{"os_release": "", "uname": "FreeBSD bsd 15.0-RELEASE amd64"})
	if v["os_name"] != "FreeBSD" || v["kernel"] != "FreeBSD 15.0-RELEASE" {
		t.Errorf("FreeBSD: %v", v)
	}
}

// What a host answers may be anything.
func TestHostile(t *testing.T) {
	long := strings.Repeat("ä", 5000)
	v := parsed(t, map[string]string{"os_release": "PRETTY_NAME=\"\x1b[31m<b>\u202e" + long + "\"\nID", "boot": "btime 99999999999999", "cpus": "-4", "memory": "MemTotal: 99999999999999999999 kB\nSwapTotal:",
		"disks": "a b\n/dev/x ext4 9223372036854775807 1 1 1% /\n", "addresses": "2: eth0 inet\n3: x inet nonsense\n", "clock": "x", "machine": ":::"})
	name, _ := v["os_name"].(string)
	if len([]rune(name)) != maxText || strings.ContainsAny(name, "\x1b\u202e") || !strings.HasPrefix(name, "[31m<b>ä") {
		t.Errorf("name: %.40q (%d)", name, len([]rune(name)))
	}
	for _, f := range []string{"boot_time", "cpu_count", "memory", "clock_offset", "swap"} {
		if x, ok := v[f]; ok {
			t.Errorf("%s: %v", f, x)
		}
	}
	if len(v["filesystems"].([]Row)) != 0 || len(v["addresses"].([]Row)) != 0 {
		t.Errorf("rows: %v %v", v["filesystems"], v["addresses"])
	}
	m := modules[0]
	if out := m.check(Values{"unknown": "x", "os_name": int64(4), "memory": "text", "addresses": "x"}); len(out) != 0 {
		t.Errorf("undeclared values were kept: %v", out)
	}
	rows := make([]Row, maxRows+5)
	if got := m.check(Values{"addresses": rows})["addresses"].([]Row); len(got) != maxRows {
		t.Errorf("%d rows", len(got))
	}
}

func TestManifest(t *testing.T) {
	good := `{"id":"x","name":{"de":"X","en":"X"},"version":"1.0.0","commands":[{"id":"a","run":"cat /x","root":true}],"fields":[{"id":"f","type":"text","from":["a"],"label":{"de":"F","en":"F"}}]}`
	if _, err := parseManifest([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{`cat /x`, `cat /x; rm /y`}, {`cat /x`, `cat /x > /y`}, {`cat /x`, `cat $(x)`}, {`cat /x`, "cat `x`"}, {`cat /x`, `cat '/x'`},
		{`"from":["a"]`, `"from":["b"]`}, {`"type":"text"`, `"type":"table"`}, {`"id":"x"`, `"id":"X"`}, {`"root":true`, `"write":true`},
		{`"root":true`, `"after":"b"`},
	} {
		if _, err := parseManifest([]byte(strings.Replace(good, change[0], change[1], 1))); err == nil {
			t.Errorf("accepted: %s", change[1])
		}
	}
}

func TestJudge(t *testing.T) {
	exit := func(n int) error {
		return &ssh.ExitError{Waitmsg: waitmsg(n)}
	}
	for _, x := range []struct {
		cmd       Command
		out, errs string
		err       error
		want      string
	}{
		{Command{}, "x", "warning", nil, ""},
		{Command{}, "none", "", exit(1), ""},
		{Command{}, "x", "df: /mnt: Permission denied", exit(1), "incomplete"},
		{Command{}, "", "cat: Permission denied", exit(1), "denied"},
		{Command{}, "", "not found", exit(127), "failed"},
		{Command{Optional: true}, "", "not found", exit(127), "missing"},
		{Command{Root: true, Optional: true}, "", "sudo: a password is required", exit(1), "denied"},
		{Command{Root: true, Optional: true}, "", "sh: not found", exit(127), "denied"},
		{Command{Root: true, Optional: true}, "", "cat: no such file", exit(1), "missing"},
		{Command{}, strings.Repeat("x", maxOutput+1), "", nil, "too_large"},
	} {
		a, err := judge(x.cmd, x.out, x.errs, x.err)
		if err != nil || a.reason != x.want {
			t.Errorf("%+v %.20q %q: %q %v, want %q", x.cmd, x.out, x.errs, a.reason, err, x.want)
		}
	}
	if _, err := judge(Command{}, "", "", &ssh.ExitMissingError{}); err == nil {
		t.Error("a broken connection is no answer")
	}
	if _, err := judge(Command{}, "", "", errors.New("x")); err != nil {
		t.Error(err)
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
	cmd := Command{Run: "cat /x", Root: true}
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
	if _, err := (&link{}).run(t.Context(), modules[0], "rm"); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Errorf("a command that is not in the manifest: %v", err)
	}
}
