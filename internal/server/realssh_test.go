package server_test

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/notice"

	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/doors"
)

// installedPackages counts what is installed.
var installedPackages = map[string]string{
	"apt-get": "dpkg-query -W -f '${db:Status-Status}\\n' | grep -c '^installed$'",
	"dnf":     "rpm -qa | grep -vc '^gpg-pubkey'",
	"zypper":  "rpm -qa | grep -vc '^gpg-pubkey'",
	"apk":     "apk info -q | wc -l",
}

// missingUpdates counts them in another way than the collector does.
var missingUpdates = map[string]string{
	"apt-get": `apt-get -s dist-upgrade | grep -c '^Inst [^ ]* \['`,
	"dnf":     `dnf -C -q repoquery --upgrades --qf '%{name}.%{arch}\n' | sort -u | grep -c .`,
	"zypper":  `zypper -q --no-refresh list-updates | grep -c '^v '`,
	"apk":     `apk --no-network version -l '<' | grep -c ' < '`,
}

var sshVersion = map[string]string{
	"apt-get": `dpkg-query -W -f '${Version}' openssh-server`,
	"dnf":     `rpm -q --qf '%{VERSION}-%{RELEASE}' openssh-server`,
	"zypper":  `rpm -q --qf '%{VERSION}-%{RELEASE}' openssh-server`,
	"apk":     `apk --no-network list -I openssh-server 2>/dev/null | cut -d' ' -f1`,
}

// TestRealServers checks the collector against real OpenSSH servers in
// Docker, started by tests/ssh/run.sh: what it reads must be what the server
// itself says, with every kind of rights.
func TestRealServers(t *testing.T) {
	names := strings.Fields(os.Getenv("SI_REAL_SSH"))
	if len(names) == 0 {
		t.Skip("needs the servers of tests/ssh/run.sh")
	}
	f := newField(t)
	f.real = true
	patience = 2 * time.Minute // zypper needs several seconds for each answer
	defer func() { patience = 15 * time.Second }()
	f.start()
	accounts := []struct {
		name string
		root bool
		more map[string]any
	}{
		{"plain", false, map[string]any{"username": "plain", "privilege": "none"}},
		{"password", false, map[string]any{"username": "plain", "privilege": "none", "kind": "password", "password": "plain-pw"}},
		{"sudo", true, map[string]any{"username": "sudoer", "privilege": "sudo"}},
		{"sudo with password", true, map[string]any{"username": "sudopw", "privilege": "sudo_password", "sudo_password": "sudo-pw"}},
		{"root", true, map[string]any{"username": "root", "privilege": "root"}},
	}
	creds := []connect.Credential{}
	for _, a := range accounts {
		creds = append(creds, f.credential(a.name, a.more["username"].(string), a.more["privilege"].(string), a.more))
	}
	refused := f.credential("sudo without the right", "plain", "sudo", nil)
	f.everywhere(creds[0].ID)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			says := func(line string) string {
				out, _ := exec.CommandContext(t.Context(), "docker", "exec", name, "sh", "-c", line).Output() // #nosec G204 -- lines of this test
				return strings.TrimSpace(string(out))
			}
			ip, err := exec.CommandContext(t.Context(), "docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", name).Output() // #nosec G204 -- names of run.sh
			if err != nil {
				t.Fatal(err)
			}
			address := strings.TrimSpace(string(ip))
			for _, c := range append(slices.Clone(creds), refused) { // the line for authorized_keys as the app shows it
				if c.Kind == "key" {
					says("cd ~" + c.Username + " && mkdir -p .ssh && echo 'restrict " + c.PublicKey + "' >> .ssh/authorized_keys && chown -R " + c.Username + " .ssh && chmod 700 .ssh && chmod 600 .ssh/authorized_keys")
				}
			}
			id := f.a.add("/hosts", host(name, address))
			f.state(id, "key_new")
			f.trust(id)
			serial := says("cat /sys/class/dmi/id/product_serial")
			check := func(what string, cred int64, root bool, reason string) {
				t.Helper()
				a0 := map[string]string{"sudo with password": "sudopw", "root": "root"}[what]
				f.a.must("PUT", fmt.Sprintf("/hosts/%d/connection", id), map[string]any{"credentials": []int64{cred}}, nil, 200)
				f.check(id)
				s := f.settled(id)
				if s.State != "ok" && s.State != "partial" {
					t.Fatalf("%s: %s %s", what, s.State, s.Detail)
				}
				d, unread := result(t, s, "system")
				t.Logf("%s: %s, not readable: %v", what, s.State, unread)
				for field, want := range map[string]string{
					"os_name": says(". /etc/os-release; echo $PRETTY_NAME"), "os_id": says(". /etc/os-release; echo $ID"),
					"kernel": says("uname -s") + " " + says("uname -r"), "architecture": says("uname -m"), "hostname": says("uname -n"),
				} {
					if got := fmt.Sprint(d[field]); got != want {
						t.Errorf("%s: %s is %q, the server says %q", what, field, got, want)
					}
				}
				if want := says("grep -c ^processor /proc/cpuinfo"); fmt.Sprintf("%.0f", d["cpu_count"]) != want {
					t.Errorf("%s: %v processors, the server says %s", what, d["cpu_count"], want)
				}
				for _, field := range []string{"memory", "boot_time", "clock_offset"} {
					if d[field] == nil {
						t.Errorf("%s: %s is missing", what, field)
					}
				}
				if a := fmt.Sprint(d["addresses"]); !strings.Contains(a, address+"/") {
					t.Errorf("%s: addresses %s without %s", what, a, address)
				}
				if a := fmt.Sprint(d["filesystems"]); !strings.Contains(a, "mount:/ ") {
					t.Errorf("%s: file systems without /: %s", what, a)
				}
				switch {
				case !root && unread["serial"] != reason:
					t.Errorf("%s: serial number: %q, want %q", what, unread["serial"], reason)
				case root && unread["serial"] != "", root && serial != "" && d["serial"] != serial:
					t.Errorf("%s: serial number %v (%s), the server says %q", what, d["serial"], unread["serial"], serial)
				}
				for field, why := range unread {
					if field != "serial" {
						t.Errorf("%s: %s cannot be read: %s", what, field, why)
					}
				}
				u, unread := result(t, s, "updates")
				manager := says("for m in apt-get dnf zypper apk; do command -v $m >/dev/null && echo $m && break; done")
				missing := says(missingUpdates[manager])
				t.Logf("%s: updates %v, security %v, restart %v, not readable %v, the server says %s", what, u["updates"], u["security"], u["reboot"], unread, missing)
				switch {
				case u["manager"] != strings.TrimSuffix(manager, "-get") || u["lists"] != "ok" || u["lists_at"] == nil:
					t.Errorf("%s: package manager %v (%s), list %v of %v", what, u["manager"], manager, u["lists"], u["lists_at"])
				case manager == "dnf" && !root:
					if unread["updates"] != reason {
						t.Errorf("%s: updates: %q, want %q", what, unread["updates"], reason)
					}
				case fmt.Sprint(u["updates"]) != missing:
					t.Errorf("%s: %v updates missing, the server says %s: %v", what, u["updates"], missing, u["packages"])
				}
				d, unread = result(t, s, "packages")
				if want := says(installedPackages[manager]); fmt.Sprint(d["count"]) != want {
					t.Errorf("%s: %v packages (%v), the server says %s", what, d["count"], unread, want)
				}
				// who gets in: the accounts of setup.sh, and the keys this test has put there
				doorsHere := f.a.doors(fmt.Sprintf("?host=%d&limit=250", id))
				got := map[string]string{}
				for _, d := range doorsHere {
					if d.Kind == "admin" && d.State != "gone" {
						got[d.Account] = strings.Join(d.Reasons, " ")
					}
				}
				if !strings.Contains(got["root"], "uid0") || got["plain"] != "" || (a0 == "sudopw" || a0 == "root") && (!strings.Contains(got["sudopw"], "sudo") || got["sudoer"] != "sudo_some") {
					t.Errorf("%s: administrators %v", what, got)
				}
				if a0 == "sudopw" || a0 == "root" {
					for _, c := range creds {
						if c.Kind == "key" && !slices.ContainsFunc(doorsHere, func(d doors.Door) bool { return d.Kind == "key" && d.Account == c.Username && d.What == c.Fingerprint }) {
							t.Errorf("%s: without the key of %s: %+v", what, c.Username, doorsHere)
						}
					}
					var here doors.OfHost
					if f.a.must("GET", fmt.Sprintf("/hosts/%d/doors", id), nil, &here, 200); len(here.Reads) != 3 || slices.ContainsFunc(here.Reads, func(r doors.Read) bool { return !r.Whole }) || len(here.Open) != 0 {
						t.Errorf("%s: read %+v, open %+v", what, here.Reads, here.Open)
					}
				}
				// the SSH server itself: its port, and its version from the package manager
				d, unread = result(t, s, "services")
				t.Logf("%s: ports %v, programs %v, not readable %v", what, d["ports"], d["programs"], unread)
				if version := strings.TrimPrefix(says(sshVersion[manager]), "openssh-server-"); version == "" || !strings.Contains(fmt.Sprint(d["programs"]), "name:OpenSSH-Server") || !strings.Contains(fmt.Sprint(d["programs"]), "version:"+version) {
					t.Errorf("%s: programs %v without OpenSSH %q", what, d["programs"], version)
				}
				if p := fmt.Sprint(d["ports"]); !strings.Contains(p, "port:22") || root && !strings.Contains(fmt.Sprint(d["owners"]), "map[ports:22 process:sshd]") || !root && unread["owners"] != reason {
					t.Errorf("%s: ports %v, programs behind them %v %q", what, p, d["owners"], unread["owners"])
				}
			}
			for i, a := range accounts {
				check(a.name, creds[i].ID, a.root, "needs_root")
			}
			// somebody leaves a way back
			says("mkdir -p /etc/cron.d; echo '* * * * * root /usr/bin/id --password=geheim' > /etc/cron.d/si; echo 'plain ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/si; chmod 440 /etc/sudoers.d/si; ssh-keygen -q -t ed25519 -N '' -C evil@example.com -f /tmp/si; cat /tmp/si.pub >> ~root/.ssh/authorized_keys")
			f.check(id)
			f.settled(id)
			if got := told(f.a.doors(fmt.Sprintf("?host=%d&state=open", id))); got != "/usr/bin/id …:open:new evil@example.com:open:new plain:open:new" {
				t.Errorf("a way back: %s", got)
			}
			says("rm /etc/cron.d/si /etc/sudoers.d/si; sed -i /evil@example.com/d ~root/.ssh/authorized_keys")
			f.check(id)
			f.settled(id)
			if n, m := len(f.a.doors(fmt.Sprintf("?host=%d&state=gone", id))), len(f.a.doors(fmt.Sprintf("?host=%d&state=open", id))); n != 3 || m != 0 {
				t.Errorf("the way back is gone: %d gone, %d open", n, m)
			}
			check("sudo without the right", refused.ID, false, "denied")
			// a watched folder: read by root, changed, and then read by somebody who may not see all of it
			says("mkdir -p /opt/si/closed; cd /opt/si; echo a > a; echo b > b; echo s > closed/s; chmod 755 /opt /opt/si; chmod 644 a b; chmod 700 closed")
			f.a.add(fmt.Sprintf("/hosts/%d/watches", id), watch("/opt/si", 2, nil))
			folder := func(account int, state string, open int) int64 {
				t.Helper()
				check(accounts[account].name, creds[account].ID, accounts[account].root, "needs_root")
				l := f.a.folders(fmt.Sprintf("?host=%d", id))
				if len(l) != 1 || l[0].State != state || l[0].Added+l[0].Changed+l[0].Gone != open || l[0].Entries != 5 {
					t.Fatalf("%s: %+v", accounts[account].name, l)
				}
				return l[0].ID
			}
			folder(4, "ok", 0)
			says("cd /opt/si; echo x > a; chmod 600 b; rm closed/s; echo n > new")
			if got := f.a.changes(folder(4, "changed", 4), ""); got != "a changed content, b changed mode, closed/s gone, new new" {
				t.Error(got)
			}
			if l := f.a.folders(fmt.Sprintf("?host=%d", folder(0, "changed", 4))); len(l) > 0 && l[0].Reason != "part_root" {
				t.Errorf("%+v", l[0])
			}
			// backups: root finds the new one, somebody who may not see all of it does not say that there is none
			says("mkdir -p /opt/bk/closed; echo a > /opt/bk/a.gz; echo b > /opt/bk/closed/b.gz; touch -t 202001010000 /opt/bk/a.gz; chmod 755 /opt/bk; chmod 700 /opt/bk/closed")
			f.a.must("PUT", "/backups/settings", map[string]any{"on": true}, nil, 200)
			f.a.add(fmt.Sprintf("/hosts/%d/backup-places", id), place("files", "/opt/bk", "*.gz", nil))
			backup := func(account int, want, last string) {
				t.Helper()
				check(accounts[account].name, creds[account].ID, accounts[account].root, "needs_root")
				if l := f.a.backups(fmt.Sprintf("?kind=files&host=%d", id)); len(l) != 1 || l[0].State+" "+l[0].Reason != want || l[0].LastName != last {
					t.Errorf("%s: %+v", accounts[account].name, l)
				}
			}
			backup(4, "ok ", "closed/b.gz")
			backup(0, "unread needs_root", "closed/b.gz") // the last one that is known stays
			// a message for the missing updates, exactly one although the host has been checked several times
			told := func() string {
				t.Helper()
				f.e.tell()
				var p notice.Page
				f.a.must("GET", "/me/notices", nil, &p, 200)
				kinds := []string{}
				for _, n := range p.Notices {
					if n.Warning != nil && n.Warning.HostID == id && n.Warning.Rule == "updates" {
						kinds = append(kinds, n.Kind)
					}
				}
				return strings.Join(kinds, " ")
			}
			check("root", creds[4].ID, true, "")
			u, _ := result(t, f.settled(id), "updates")
			outdated := fmt.Sprint(u["updates"]) != "0"
			if got := told(); outdated != (got == "raised") {
				t.Errorf("%v updates missing, messages %q", u["updates"], got)
			}
			says("export DEBIAN_FRONTEND=noninteractive; for c in 'apt-get -y dist-upgrade' 'dnf -y upgrade' 'dnf -q makecache' 'zypper -n dup' 'apk upgrade'; do command -v ${c%% *} >/dev/null && $c; done >/tmp/upgrade.log 2>&1")
			check("root", creds[4].ID, true, "")
			if u, _ := result(t, f.settled(id), "updates"); fmt.Sprint(u["updates"]) != "0" {
				t.Errorf("after all updates: %v missing: %v\n%s", u["updates"], u["packages"], says("tail -n 20 /tmp/upgrade.log"))
			}
			if got := told(); outdated && got != "resolved raised" || !outdated && got != "" {
				t.Errorf("after all updates: messages %q", got)
			}
		})
	}
}
