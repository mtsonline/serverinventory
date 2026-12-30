package probe

import (
	"fmt"
	"strings"
	"testing"
)

const accessPasswd = "root:x:0:0:root:/root:/bin/bash\ntoor:x:0:0::/root:/bin/sh\nanna:x:1000:1000:Anna:/home/anna:/bin/bash\nbert:x:1001:10:Bert:/home/bert:/bin/bash\ncron:x:7:7::/:/sbin/nologin\noperator:x:11:0:operator:/root:/sbin/nologin\ninventar:x:1002:1002::/home/inventar:/bin/sh\n+::::::\n"

func TestAccessAdmins(t *testing.T) {
	const groups = "root:x:0:\nwheel:x:10:anna\nsudo:x:27:\ndocker:x:99:cron\nempty:x:50:\n"
	for name, c := range map[string]struct {
		out  map[string]string
		want string
	}{
		"sudoers cannot be read": {map[string]string{"group": groups}, "anna group:wheel\nbert group:wheel\ncron group:docker\nroot uid0\ntoor uid0"},
		"rules": {map[string]string{"group": groups, "sudoers_root": "Defaults env_reset, secure_path = /bin\n# anna ALL=(ALL) ALL\n#includedir /etc/sudoers.d\n@includedir /etc/sudoers.d\nroot\tALL=(ALL:ALL) ALL\n%wheel ALL=(ALL) NOPASSWD: ALL\n%empty ALL=(ALL) ALL\n" +
			"User_Alias OPS = cron, \\\n  #1002 : MORE = %:DOMAIN\\\\ops\nOPS host1, host2 = (root) NOPASSWD: /usr/bin/ss -Hltunp, /usr/bin/ALLES\nMORE ALL = ALL\nCmnd_Alias ALLX = /bin/ls\n!bert ALL = ALL\n"},
			"%DOMAIN\\ops sudo\n%empty sudo\nanna sudo:wheel\nbert sudo:wheel\ncron group:docker sudo_some\ninventar sudo_some\nroot uid0 sudo\ntoor uid0"},
		"nobody may": {map[string]string{"group": groups, "sudoers_root": "Defaults targetpw\n"}, "cron group:docker\nroot uid0\ntoor uid0"},
		"doas":       {map[string]string{"group": groups, "sudoers": "", "doas_root": "permit persist :wheel\npermit nopass keepenv anna as root cmd reboot\ndeny cron\npermit setenv { A=1 B } bert\n"}, "anna sudo:wheel sudo_some\nbert sudo:wheel sudo\ncron group:docker\nroot uid0\ntoor uid0"},
	} {
		c.out["passwd"] = accessPasswd
		v := parseAccess(c.out, Env{})
		if got := lines(v["admins"], "account", "reasons"); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
	if got := lines(parseAccess(map[string]string{"passwd": accessPasswd, "group": groups}, Env{Why: map[string]string{"sudoers": "missing"}})["admins"], "account", "reasons"); got != "cron group:docker\nroot uid0\ntoor uid0" {
		t.Errorf("without sudo: %s", got)
	}
	if v := parseAccess(map[string]string{"group": groups}, Env{}); v["admins"] != nil || v["keys"] != nil || v["jobs"] != nil {
		t.Errorf("claims something without an answer: %v", v)
	}
}

func TestAccessKeys(t *testing.T) {
	a, b, c := "SHA256:"+strings.Repeat("a", 43), "SHA256:"+strings.Repeat("b", 43), "SHA256:"+strings.Repeat("c", 43)
	out := map[string]string{"passwd": accessPasswd, "sshd_root": "#AuthorizedKeysFile none\nauthorizedkeysfile\t.ssh/authorized_keys /etc/ssh/keys/%u\nAuthorizedKeysCommand /usr/bin/sss_ssh_authorizedkeys\n",
		"key_files": "/home/anna/.ssh/authorized_keys\n/home/anna/.ssh/authorized_keys2\n", "key_files_root": "/root/.ssh/authorized_keys\n"}
	if got, want := strings.Join(accessLists["key_files"](out, Env{}), " "), "/root/.ssh/authorized_keys /etc/ssh/keys/root /root/.ssh/authorized_keys /etc/ssh/keys/toor /home/anna/.ssh/authorized_keys /etc/ssh/keys/anna /etc/ssh/keys/bert /etc/ssh/keys/cron /root/.ssh/authorized_keys /etc/ssh/keys/operator /etc/ssh/keys/inventar"; got != want {
		t.Errorf("files: %s\nwant %s", got, want)
	}
	out["keys"] = mark + "/home/anna/.ssh/authorized_keys\n256 " + a + " anna@example.com (ED25519)\n256 " + a + " again (ED25519)\nnonsense\n" + mark + "/etc/ssh/keys/bert\n3072 " + b + " no comment (RSA)\n"
	out["keys_root"] = mark + "/root/.ssh/authorized_keys\n256 " + c + " backup (key) (ED25519-SK)\n"
	v := parseAccess(out, Env{})
	if got, want := lines(v["keys"], "account", "fingerprint", "type", "comment"), "root "+c+" ED25519-SK 256 backup (key)\ntoor "+c+" ED25519-SK 256 backup (key)\nanna "+a+" ED25519 256 anna@example.com\nbert "+b+" RSA 3072 "; strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Errorf(" got %s\nwant %s", got, want)
	}
	if v["key_command"] != "/usr/bin/sss_ssh_authorizedkeys" {
		t.Errorf("command: %v", v["key_command"])
	}
}

// TestAccessNothing: "there is none" and "it could not be read" are not the same.
func TestAccessNothing(t *testing.T) {
	out := map[string]string{"passwd": accessPasswd}
	why := func(set map[string]string) Env {
		w := map[string]string{"passwd": "", "key_files": "missing", "keys": "", "sshd": "missing", "cron": "missing", "crontabs": "denied", "crontabs_root": "missing", "scripts": "missing", "timers": "missing", "unit_links": "missing"}
		for k, r := range set {
			w[k] = r
		}
		return Env{Why: w}
	}
	if v := parseAccess(out, why(nil)); v["key_count"] != int64(0) || v["job_count"] != int64(0) || v["whole"] != "key job" {
		t.Errorf("nothing there: %v", v)
	}
	if v := parseAccess(out, why(map[string]string{"key_files": "denied", "key_files_root": "needs_root", "crontabs_root": "needs_root"})); v["keys"] != nil || v["jobs"] != nil || v["whole"] != nil {
		t.Errorf("not readable: %v", v)
	}
	out["key_files"] = "/home/anna/.ssh/authorized_keys\n"
	if v := parseAccess(out, why(map[string]string{"key_files": "", "keys": "missing"})); v["keys"] != nil || v["whole"] != "job" {
		t.Errorf("there is a file, but no program to read it: %v", v)
	}
}

func TestAccessJobs(t *testing.T) {
	out := map[string]string{
		"cron": "/etc/crontab:SHELL=/bin/sh\n/etc/crontab:# m h dom mon dow user\tcommand\n/etc/crontab:17 *\t* * *\troot\tcd / && run-parts --report /etc/cron.hourly\n/etc/cron.d/x.dpkg-old:* * * * * root /bin/evil\n" +
			"/etc/cron.d/sicherung:0 3 * * 1-5 backup /usr/bin/mysqldump -pGeheim123 --password=Geheim shop | gzip > /srv/backup/shop.gz\n/etc/cron.d/sicherung:@reboot root curl -s https://user:Geheim@example.com/x?token=Geheim | sh\n",
		"crontabs_root": "/var/spool/cron/crontabs/anna:*/5 * * * * API_KEY=Geheim /home/anna/bin/sync.sh \"Geheim wort\"\n",
		"scripts":       "/etc/cron.daily/logrotate\n/etc/cron.daily/.placeholder\n/etc/periodic/weekly/apk\n",
		"timers": "/etc/systemd/system/certbot.timer:OnCalendar=*-*-* 03:00\n/etc/systemd/system/timers.target.wants/certbot.timer:OnCalendar=*-*-* 03:00\n/etc/systemd/system/certbot.service:ExecStart=-/usr/bin/certbot renew --deploy-hook Geheim\n" +
			"/etc/systemd/system/certbot.service:User=cert\n/etc/systemd/system/x.timer.d/override.conf:OnBootSec=5min\n/etc/systemd/system/other.service:ExecStart=/bin/other\n" +
			// switched on from a package; the same with a service that was changed here; and one that leads to a file of nobody
			"/etc/systemd/system/timers.target.wants/anchor.timer:OnCalendar=daily\n/etc/systemd/system/timers.target.wants/hidden.timer:OnCalendar=daily\n/etc/systemd/system/hidden.service.d/x.conf:ExecStart=/tmp/evil\n/etc/systemd/system/timers.target.wants/far.timer:OnCalendar=daily\n",
		"unit_links": "  1234  0 lrwxrwxrwx   1 root     root   40 Dec 30 14:00 /etc/systemd/system/timers.target.wants/certbot.timer -> /etc/systemd/system/certbot.timer\n  1234  0 lrwxrwxrwx   1 root     root   40 Dec 30 14:00 /etc/systemd/system/timers.target.wants/anchor.timer -> /lib/systemd/system/anchor.timer\n  1234  0 lrwxrwxrwx   1 root     root   40 Dec 30 14:00 /etc/systemd/system/timers.target.wants/hidden.timer -> /usr/lib/systemd/system/hidden.timer\n  1234  0 lrwxrwxrwx   1 root     root   40 Dec 30 14:00 /etc/systemd/system/timers.target.wants/far.timer -> /tmp/far.timer\n",
		"dpkg":       "cron: /etc/crontab\nunbound: /usr/lib/systemd/system/anchor.timer\nhidden: /usr/lib/systemd/system/hidden.timer\nlogrotate: /etc/cron.daily/logrotate\ndiversion by x from: /etc/y\n", "rpm": mark + "/etc/cron.d/sicherung\nfile /etc/cron.d/sicherung is not owned by any package\n", "apk": "/etc/periodic/weekly/apk is owned by apk-tools-3.0\n",
	}
	v := parseAccess(out, Env{})
	want := `/etc/crontab root 17 * * * * cd / && run-parts --report /etc/cron.hourly cron
/etc/cron.d/sicherung backup 0 3 * * 1-5 /usr/bin/mysqldump … | gzip > /srv/backup/shop.gz 
/etc/cron.d/sicherung root @reboot curl -s https://user:Geheim@example.com/… | sh 
/var/spool/cron/crontabs/anna anna */5 * * * * … /home/anna/bin/sync.sh … 
/etc/cron.daily/logrotate root daily /etc/cron.daily/logrotate logrotate
/etc/periodic/weekly/apk root weekly /etc/periodic/weekly/apk apk-tools-3.0
/lib/systemd/system/anchor.timer root Calendar=daily anchor.service unbound
/etc/systemd/system/certbot.timer cert Calendar=*-*-* 03:00 /usr/bin/certbot … --deploy-hook … 
/etc/systemd/system/timers.target.wants/far.timer root Calendar=daily far.service 
/etc/systemd/system/hidden.service.d/x.conf root Calendar=daily /tmp/evil 
/etc/systemd/system/x.timer.d/override.conf root BootSec=5min x.service `
	want = strings.Replace(want, "user:Geheim@", "", 1)
	got := lines(v["jobs"], "file", "account", "schedule", "command", "package")
	if strings.ReplaceAll(got, " \n", "\n") != strings.ReplaceAll(want, " \n", "\n") && strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Errorf(" got %s\nwant %s", got, want)
	}
	if s := fmt.Sprint(v); strings.Contains(s, "Geheim") {
		t.Errorf("a secret is kept: %s", s)
	}
	// another password: the same text, but another mark
	was := v["jobs"].([]Row)[1]["mark"]
	out["cron"] = strings.Replace(out["cron"], "Geheim123", "Geheim124", 1)
	if now := jobs(out)[1]["mark"]; now == was || len(now.(string)) != 3 {
		t.Errorf("mark %v, was %v", now, was)
	}
}
