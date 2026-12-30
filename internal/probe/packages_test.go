package probe

import (
	"fmt"
	"strings"
	"testing"
)

// TestPackages: what each package manager says, also about packages of others.
func TestPackages(t *testing.T) {
	const release = "ID=%s\nVERSION_ID=\"%s\"\n"
	for name, c := range map[string]struct {
		out  map[string]string
		want string
	}{
		"dpkg": {map[string]string{"os_release": fmt.Sprintf(release, "debian", "13"), "dpkg": "Package: libssl3t64\nStatus: install ok installed\nSource: openssl (3.5.1-0)\nVersion: 3.5.1-1\nMaintainer: Debian <x@lists.debian.net>\n\n" +
			"Package: gone\nStatus: deinstall ok config-files\nVersion: 1\n\nPackage: nginx\nStatus: install ok installed\nMaintainer: NGINX Packaging <nginx-packaging@f5.com>\nVersion: 1.29.8-1\n\nPackage: held\nStatus: hold ok installed\nVersion: 2\n"},
			"debian 13 3: libssl3t64 3.5.1-1 openssl 3.5.1-0 ; nginx 1.29.8-1  1.29.8-1 ; held 2 held 2 "},
		"apk": {map[string]string{"os_release": fmt.Sprintf(release, "alpine", "3.25.1"), "apk": "P:libssl3\nV:3.5.4-r0\no:openssl\nm:A <a@example.com>\n\nP:nginx\nV:1.29.8-r1\nm:NGINX Packaging <nginx-packaging@f5.com>\n\n"},
			"alpine 3.25.1 2: libssl3 3.5.4-r0 openssl 3.5.4-r0 ; nginx 1.29.8-r1  1.29.8-r1 "},
		"rpm": {map[string]string{"os_release": fmt.Sprintf(release, "rocky", "9.6"), "rpm": "openssl-libs 1:3.5.1-4.el9_7 openssl-3.5.1-4.el9_7.src.rpm Rocky Enterprise Software Foundation|gpg-pubkey 0:350d275d-6279464b (none) (none)|" +
			"nodejs 1:20.19.5-1.module+el9 nodejs-20.19.5-1.module+el9.src.rpm Rocky Enterprise Software Foundation|nodejs 2:24.1.0-1nodesource nodejs-24.1.0-1nodesource.src.rpm NodeSource|own 0:1-1 (none) (none)|",
			"rpm_modules": "openssl-libs 1:3.5.1-4.el9_7 (none)|nodejs 1:20.19.5-1.module+el9 nodejs:20:9060020250912:rhel9|"},
			"rocky 9.6 4: openssl-libs 1:3.5.1-4.el9_7 openssl 3.5.1-4.el9_7 ; nodejs 1:20.19.5-1.module+el9 nodejs 20.19.5-1.module+el9 nodejs:20; nodejs 2:24.1.0-1nodesource  24.1.0-1nodesource ; own 0:1-1 own 0:1-1 "},
		"no package manager": {map[string]string{"os_release": fmt.Sprintf(release, "slackware", "15")}, "slackware 15 <nil>: "},
		"garbage":            {map[string]string{"dpkg": "\x00\xff:\n\n::", "rpm": "||| a|", "apk": "P:\nV:\n"}, "<nil> <nil> <nil>: "},
	} {
		v := parsePackages(c.out, Env{})
		list := []string{}
		rows, _ := v["installed"].([]Row)
		for _, r := range rows {
			list = append(list, fmt.Sprintf("%v %v %v %v %v", r["name"], r["version"], r["source"], r["source_version"], r["module"]))
		}
		if got := fmt.Sprintf("%v %v %v: %s", v["os_id"], v["os_version"], v["count"], strings.Join(list, "; ")); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}
