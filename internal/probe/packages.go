package probe

import (
	_ "embed"
	"regexp"
	"strings"
)

//go:embed modules/packages.json
var packagesManifest []byte

// sourceRPM is the name of a source package: name-version-release.src.rpm
var sourceRPM = regexp.MustCompile(`^(.+)-([^-]+-[^-]+)\.(?:no)?src\.rpm$`)

// rpmOthers also make packages with names of the distribution. An unknown
// maker counts as the distribution: a flaw too many is better than one missing.
var rpmOthers = regexp.MustCompile(`(?i)nodesource|nginx|\bf5\b|mongodb|oracle|mysql|mariadb|percona|redis|elastic|docker|grafana|microsoft|gitlab|haproxy|varnish|rabbitmq|broadcom|vmware|zabbix|postgresql|pgdg|\bremi\b|sury|elrepo`)

// parsePackages lists all installed packages. Lists of flaws name either
// the package or the source it was built from.
func parsePackages(out map[string]string, _ Env) Values {
	v := Values{}
	kv := keyValues(out["os_release"])
	if kv["ID"] != "" {
		v["os_id"], v["os_version"] = kv["ID"], kv["VERSION_ID"]
	}
	rows := []Row{}
	add := func(c content, module string) {
		if c.foreign { // the lists of the distribution say nothing about it
			c.source = ""
		}
		rows = append(rows, Row{"name": c.name, "version": c.version, "source": c.source, "source_version": c.sourceVersion, "module": module})
	}
	if s, ok := out["dpkg"]; ok {
		stanzas(s, func(p map[string]string) {
			if c, ok := dpkgPackage(p); ok {
				add(c, "")
			}
		})
	}
	if s, ok := out["apk"]; ok {
		stanzas(s, func(p map[string]string) {
			if c, ok := apkPackage(p); ok {
				add(c, "")
			}
		})
	}
	modules := map[string]string{} // older programs do not know the label
	for p := range strings.SplitSeq(out["rpm_modules"], "|") {
		if f := strings.Fields(p); len(f) == 3 {
			if m := strings.Split(f[2], ":"); len(m) >= 2 { // name:stream:version:context
				modules[f[0]+" "+f[1]] = m[0] + ":" + m[1]
			}
		}
	}
	for p := range strings.SplitSeq(out["rpm"], "|") {
		f := strings.Fields(p)
		if len(f) < 3 || f[0] == "gpg-pubkey" { // keys are listed like packages
			continue
		}
		maker := strings.Join(f[3:], " ")
		c := content{name: f[0], version: f[1], source: f[0], sourceVersion: f[1], foreign: rpmOthers.MatchString(maker)}
		if m := sourceRPM.FindStringSubmatch(f[2]); m != nil {
			c.source, c.sourceVersion = m[1], m[2] // the epoch of the source is not known
		}
		add(c, modules[f[0]+" "+f[1]])
	}
	if len(rows) > 0 { // no known package manager: not known, not none
		v["count"], v["installed"] = int64(len(rows)), rows
	}
	return v
}
