package probe

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

const debian = "ID=debian\n"

func updates(t *testing.T, out map[string]string) Values {
	t.Helper()
	i := slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "updates" })
	for id := range out {
		if !slices.ContainsFunc(modules[i].Commands, func(c Command) bool { return c.ID == id }) {
			t.Fatalf("no command %s", id)
		}
	}
	return modules[i].check(modules[i].parse(out, Env{}))
}

func short(v Values) string {
	s := fmt.Sprintf("%v %v updates=%v security=%v known=%v", v["manager"], v["lists"], v["updates"], v["security"], v["security_known"])
	rows, _ := v["packages"].([]Row)
	for _, r := range rows {
		s += fmt.Sprintf("\n%v %v %v>%v", r["name"], r["kind"], r["installed"], r["available"])
	}
	return s
}

func TestUpdates(t *testing.T) {
	apt := map[string]string{
		"os_release": debian,
		"apt_lists":  "1700000000 /var/lib/apt/lists/deb.debian.org_debian_dists_trixie_InRelease\n1700000500 /var/lib/apt/lists/security.debian.org_debian-security_dists_trixie-security_InRelease\n",
		"apt": "Calculating upgrade...\nThe following packages have been kept back:\n  docker-ce held\nThe following upgrades have been deferred due to phasing:\n  phased\nThe following packages will be upgraded:\n  between libc6 tzdata\n" +
			"Inst libc6 [2.41-1] (2.41-2 Debian:13.1/stable, Debian-Security:13/stable-security [amd64]) [x:amd64 ]\nInst between [1.0] (1.3 Debian:13.1/stable-updates [amd64])\nInst tzdata [2025a] (2025b Debian:13.1/stable-updates [all])\nInst linux-image-new (6.12 Debian:13.1/stable [amd64])\nConf libc6 (2.41-2 Debian [amd64])\n",
		"apt_list": "Listing...\nbetween/stable-updates 1.3 amd64 [upgradable from: 1.0]\nbetween/stable-security 1.2 amd64\nbetween/stable,now 1.0 amd64 [installed,upgradable to: 1.3]\n\n" +
			"held/stable-security 2.0 amd64 [upgradable from: 1.9]\nheld/now 1.9 amd64 [installed,upgradable to: 2.0]\n\nlibc6/stable,stable-security 2.41-2 amd64 [upgradable from: 2.41-1]\nlibc6/now 2.41-1 amd64 [installed,upgradable to: 2.41-2]\n\n" +
			"tzdata/stable-updates 2025b all [upgradable from: 2025a]\ntzdata/stable-security,now 2025a all [installed,upgradable to: 2025b]\ntzdata/stable-security 2024a all\n",
	}
	with := func(base map[string]string, change map[string]string) map[string]string {
		m := maps.Clone(base)
		for k, v := range change {
			if v == "-" {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	dnf := map[string]string{"os_release": "ID=\"rocky\"\n", "rpm_system": "Rocky Linux release 10.0", "dnf_version": "4.20.0", "dnf_lists": "1700000000 /var/cache/dnf/baseos-1/repodata/repomd.xml",
		"dnf":          "\nbash.x86_64      5.2.26-6.el10     baseos\nvery-long-package-name-that-needs-its-own-line.noarch\n                 1:4.8.1-3.el10_0  appstream\nkernel.x86_64 6.12.0-55.el10 baseos\nObsoleting Packages\nnew.x86_64 2-1.el10 baseos\n    old.x86_64 1-1.el10 @baseos\n",
		"dnf_security": "kernel.x86_64 6.12.0-55.el10 baseos\n"}
	zypper := map[string]string{"os_release": "ID=\"opensuse-leap\"\n", "zypper_lists": "1700000000 /var/cache/zypp/raw/repo-oss/repodata/repomd.xml",
		"zypper":         `<?xml version='1.0'?><stream><message type="info">Loading…</message><update-status version="0.6"><update-list><update kind="package" name="curl" edition="8.6-2" edition-old="8.6-1" arch="x86_64"><summary>x</summary></update></update-list></update-status></stream>`,
		"zypper_patches": `<?xml version='1.0'?><stream><update-status version="0.6"><update-list><update kind="patch" name="openSUSE-2026-1" edition="1" category="security" status="needed"/><update kind="patch" name="openSUSE-2026-2" edition="1" category="security" status="applied"/></update-list></update-status></stream>`}
	for name, x := range map[string]struct {
		out  map[string]string
		want string
	}{
		"apt": {apt, `apt ok updates=5 security=3 known=yes
between security 1.0>1.3
docker-ce held <nil>><nil>
held held_security 1.9>2.0
libc6 security 2.41-1>2.41-2
tzdata normal 2025a>2025b`},
		"apt: up to date":          {with(apt, map[string]string{"apt": "Calculating upgrade...\n", "apt_list": "Listing...\n"}), "apt ok updates=0 security=0 known=yes"},
		"apt: no list":             {with(apt, map[string]string{"apt_lists": "", "apt": "Calculating upgrade...\n", "apt_list": ""}), "apt missing updates=<nil> security=<nil> known=<nil>"},
		"apt: broken":              {with(apt, map[string]string{"apt": "-"}), "apt ok updates=<nil> security=<nil> known=yes"},
		"apt: no source for fixes": {with(apt, map[string]string{"apt_lists": "1700000000 /var/lib/apt/lists/example_InRelease", "apt": ""}), "apt ok updates=0 security=<nil> known=no"},
		"apt: kind cannot be read": {with(apt, map[string]string{"apt_list": "-", "apt": ""}), "apt ok updates=0 security=<nil> known=no"},
		"dnf": {dnf, `dnf ok updates=3 security=1 known=yes
bash.x86_64 normal <nil>>5.2.26-6.el10
kernel.x86_64 security <nil>>6.12.0-55.el10
very-long-package-name-that-needs-its-own-line.noarch normal <nil>>1:4.8.1-3.el10_0`},
		"dnf: up to date":        {with(dnf, map[string]string{"dnf": "", "dnf_security": ""}), "dnf ok updates=0 security=0 known=yes"},
		"dnf: without rights":    {with(dnf, map[string]string{"dnf": "-", "dnf_security": "-"}), "dnf ok updates=<nil> security=<nil> known=yes"},
		"dnf: no list":           {with(dnf, map[string]string{"dnf": "", "dnf_lists": ""}), "dnf missing updates=<nil> security=<nil> known=<nil>"},
		"dnf: no notices":        {with(dnf, map[string]string{"os_release": "ID=\"centos\"", "dnf": "", "dnf_security": ""}), "dnf ok updates=0 security=<nil> known=no"},
		"zypper":                 {zypper, "zypper ok updates=1 security=1 known=yes\nopenSUSE-2026-1 security <nil>>1\ncurl normal 8.6-1>8.6-2"},
		"zypper: no answer":      {with(zypper, map[string]string{"zypper": "<stream><message>x</message></stream>"}), "zypper ok updates=<nil> security=<nil> known=yes"},
		"zypper: rolling system": {with(zypper, map[string]string{"os_release": "ID=\"opensuse-tumbleweed\""}), "zypper ok updates=1 security=<nil> known=no\ncurl normal 8.6-1>8.6-2"},
		"apk": {map[string]string{"apk_lists": "1700000000 /var/cache/apk/APKINDEX.0.tar.gz", "apk": "WARNING: x\nca-certificates-bundle-20250911-r0 x86_64 {ca-certificates} (MPL-2.0 AND MIT) [upgradable from: ca-certificates-bundle-20250619-r0]\n"},
			"apk ok updates=1 security=<nil> known=no\nca-certificates-bundle normal 20250619-r0>20250911-r0"},
		"apk: no list": {map[string]string{"apk_lists": "", "apk": ""}, "apk missing updates=<nil> security=<nil> known=<nil>"},
		"pacman": {map[string]string{"pacman_lists": "1700000000 /var/lib/pacman/sync/core.db", "pacman": "linux 6.12.1-1 -> 6.12.4-1\nglibc 2.40-1 -> 2.41-1 [ignored]\n"},
			"pacman ok updates=2 security=<nil> known=no\nglibc held 2.40-1>2.41-1\nlinux normal 6.12.1-1>6.12.4-1"},
		"other system": {map[string]string{"os_release": "ID=gentoo"}, "<nil> unsupported updates=<nil> security=<nil> known=<nil>"},
	} {
		if got := short(updates(t, x.out)); got != x.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, x.want)
		}
	}
	if at := updates(t, apt)["lists_at"]; at != int64(1700000500) {
		t.Errorf("date of the list: %v", at)
	}
	if at := updates(t, with(apt, map[string]string{"apt_stamp": "1700009999\n"}))["lists_at"]; at != int64(1700009999) {
		t.Errorf("date of the last update: %v", at)
	}
}

func TestReboot(t *testing.T) {
	for name, x := range map[string]struct {
		out  map[string]string
		want string
	}{
		"file":            {map[string]string{"reboot_file": "*** System restart required ***", "reboot_packages": "libc6\nlinux-base\nlibc6\n"}, "yes libc6, linux-base"},
		"newer kernel":    {map[string]string{"uname": "Linux 6.12.9-amd64", "kernels": "6.12.10-amd64\n6.12.9-amd64\n"}, "yes 6.12.10-amd64"},
		"newest runs":     {map[string]string{"uname": "Linux 6.12.10-amd64", "kernels": "6.12.10-amd64\n6.12.9-amd64\n6.13.1-rt-arm64\n", "container": "none\n"}, "no <nil>"},
		"other flavour":   {map[string]string{"uname": "Linux 6.6.31+rpt-rpi-v7", "kernels": "6.6.31+rpt-rpi-v7\n6.6.31+rpt-rpi-v8\n"}, "no <nil>"},
		"fedora":          {map[string]string{"uname": "Linux 6.17.1-300.fc43.x86_64", "kernels": "6.17.1-300.fc43.x86_64\n6.17.10-300.fc43.x86_64\n"}, "yes 6.17.10-300.fc43.x86_64"},
		"replaced":        {map[string]string{"uname": "Linux 6.17.1-arch1-1", "kernels": "6.17.2-arch1-1\n"}, "yes 6.17.2-arch1-1"},
		"container":       {map[string]string{"uname": "Linux 6.17.1-1-pve", "kernels": "6.18.2-1-pve\n", "container": "lxc\n"}, "<nil> <nil>"},
		"nothing known":   {map[string]string{"uname": "Linux 6.17.1"}, "<nil> <nil>"},
		"rpm: yes":        {map[string]string{"rpm_restart": "Core libraries or services have been updated since boot-up:\n  * glibc\n\nReboot is required to fully utilize these updates.\n"}, "yes <nil>"},
		"rpm: no":         {map[string]string{"rpm_restart": "No core libraries or services have been updated since boot-up.\nReboot should not be necessary.\n"}, "no <nil>"},
		"rpm: but kernel": {map[string]string{"rpm_restart": "Reboot should not be necessary.", "uname": "Linux 5.14.0-1.el9.x86_64", "kernels": "5.14.0-1.el9.x86_64 5.14.0-2.el9.x86_64"}, "yes 5.14.0-2.el9.x86_64"},
		"zypper":          {map[string]string{"zypper_restart": "Core libraries or services have been updated.\nReboot is suggested to ensure that your system benefits from these updates."}, "yes <nil>"},
	} {
		v := Values{}
		parseReboot(x.out, v)
		if got := fmt.Sprint(v["reboot"], " ", v["reboot_for"]); got != x.want {
			t.Errorf("%s: %s, want %s", name, got, x.want)
		}
	}
}

func TestUpdatesHostile(t *testing.T) {
	junk := strings.Repeat("Inst [ ] ( \x1b[2J\n / [upgradable from: \n -> \n", 500)
	out := map[string]string{}
	i := slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "updates" })
	for _, c := range modules[i].Commands {
		out[c.ID] = junk
	}
	for _, skip := range []string{"", "apt_lists", "dnf_version", "yum_version", "zypper_lists", "apk_lists", "pacman_lists"} {
		delete(out, skip)
		if v := updates(t, out); v["updates"] != nil && v["updates"] != int64(0) {
			t.Errorf("%s: %v", skip, v["updates"])
		}
	}
}
