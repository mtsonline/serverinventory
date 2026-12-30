package server_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/collect"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/versions"
)

// packages keeps what is installed on a server, each as "name version", or
// with its source and its module: "name version source version module".
func (e *env) packages(host int64, id, version string, list ...string) {
	e.t.Helper()
	rows := []probe.Row{}
	for _, l := range list {
		f := strings.Fields(l)
		if len(f) < 4 {
			f = []string{f[0], f[1], f[0], f[1]}
		}
		f = append(f, "")
		rows = append(rows, probe.Row{"name": f[0], "version": f[1], "source": f[2], "source_version": f[3], "module": f[4]})
	}
	v := probe.Values{"os_id": id, "os_version": version}
	if len(rows) > 0 {
		v["installed"], v["count"] = rows, int64(len(rows))
	}
	if err := collect.Store(e.t.Context(), e.pool, host, probe.Result{Module: "packages", Values: v, Unread: map[string]string{}}); err != nil {
		e.t.Fatal(err)
	}
}

// flaws of a server as "state fixed+open: flaw source [packages] version fixed ...".
func (c *client) flaws(host int64) string {
	c.e.t.Helper()
	var f inventory.HostFlaws
	c.must("GET", fmt.Sprintf("/hosts/%d/flaws", host), nil, &f, 200)
	if f.State != "compared" {
		return f.State
	}
	out := []string{}
	for _, x := range f.List {
		s := strings.Join(strings.Fields(fmt.Sprintf("%s [%s] %s < %s %s", strings.TrimPrefix(x.Flaw.Flaw, "CVE-2099-"), x.Packages, x.Version, x.Fixed, x.Advisory)), " ")
		if x.Paid {
			s += " paid"
		}
		if x.Offered {
			s += " offered"
		}
		out = append(out, s)
	}
	return fmt.Sprintf("%d+%d: %s", f.Fixed, f.Open, strings.Join(out, "; "))
}

// TestHostFlaws: every distribution is compared in its own way, and nothing
// that was not compared looks as if it were in order.
func TestHostFlaws(t *testing.T) {
	e := newEnv(t)
	a := e.admin()
	var asked []string
	status := 0
	e.internet(&asked, &status)
	expect := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	add := func(name string) int64 { return a.add("/hosts", host(name, name+".example.com")) }

	debian := add("debian")
	expect("never read", a.flaws(debian), "unread")
	e.packages(debian, "debian", "13", "openssl 3.5.1-1", "libssl3t64 3.5.1-1 openssl 3.5.1-1", "nginx 1.26.3-3+deb13u1")
	expect("without a list", a.flaws(debian), "waiting")
	off, on := false, true
	a.must("PUT", "/online", versions.Choice{Flaws: &off}, nil, 200)
	expect("switched off", a.flaws(debian), "off")
	asked = nil
	if e.fetch(); strings.Contains(strings.Join(asked, " "), "all.zip") {
		t.Fatalf("asked although switched off: %v", asked)
	}
	a.must("PUT", "/online", versions.Choice{Flaws: &on}, nil, 200)
	e.exec(`INSERT INTO host_updates (host_id, name, installed, available, kind) VALUES ($1, 'libssl3t64', '3.5.1-1', '3.5.1-1+deb13u1', 'security')`, debian)
	e.fetch()
	const inDebian = "2+1: 0004 [nginx] 1.26.3-3+deb13u1 < 9:1; 0001 [libssl3t64, openssl] 3.5.1-1 < 3.5.1-1+deb13u1 offered; 0002 [libssl3t64, openssl] 3.5.1-1 <"
	expect("Debian", a.flaws(debian), inDebian)

	ubuntu := add("ubuntu")
	e.packages(ubuntu, "ubuntu", "24.04", "libssl3t64 3.0.13-0ubuntu3.4 openssl 3.0.13-0ubuntu3.4", "imagemagick 8:6.9.12.98+dfsg1-5.2build2",
		"linux-image-6.8.0-80-generic 6.8.0-80.80 linux-signed 6.8.0-80.80", "linux-image-6.8.0-90-generic 6.8.0-90.90 linux-signed 6.8.0-90.90", "linux-headers-6.8.0-80 6.8.0-80.80 linux 6.8.0-80.80")
	headers := add("headers")
	e.packages(headers, "ubuntu", "24.04", "linux-libc-dev 6.8.0-80.80 linux 6.8.0-80.80")
	rocky := add("rocky")
	e.packages(rocky, "rocky", "9.6", "openssl 1:3.5.1-3.el9 openssl 3.5.1-3.el9", "nodejs 1:20.11.1-1.module+el9.6.0+1+cc nodejs 20.11.1-1.module+el9.6.0+1+cc nodejs:20")
	unknown := add("unknown") // which module it is from nobody says
	e.packages(unknown, "rocky", "9.6", "openssl 1:3.5.1-4.el9_7 openssl 3.5.1-4.el9_7", "nodejs 1:22.11.1-1.module+el9.6.0+1+cc nodejs 22.11.1-1.module+el9.6.0+1+cc")
	plain := add("plain") // the same package, but not from a module
	e.packages(plain, "rocky", "9.6", "nodejs 1:16.20.2-8.el9 nodejs 16.20.2-8.el9")
	alma := add("alma")
	e.packages(alma, "almalinux", "10.1", "openssl-libs 1:3.5.1-3.el10 openssl 3.5.1-3.el10", "openssl-devel 1:3.5.1-3.el10 openssl 3.5.1-3.el10")
	suse := add("suse")
	e.packages(suse, "opensuse-leap", "15.6", "bash 0:4.4-150600.1.1 bash 4.4-150600.1.1", "libreadline7 0:7.0-150600.0.9 bash 4.4-150600.0.9")
	redhat := add("redhat")
	e.packages(redhat, "rhel", "10.1", "openssl 1:3.5.1-3.el10")
	old := add("old") // the list does not say anything about this version
	e.packages(old, "debian", "8", "openssl 1.0.1t-1")
	alpine := add("alpine")
	e.packages(alpine, "alpine", "3.25.1", "libssl3 3.5.3-r0 openssl 3.5.3-r0")
	asked = nil
	e.fetch()
	if len(asked) != 0 {
		t.Fatalf("asked again at once: %v", asked)
	}
	for id, want := range map[int64]string{
		ubuntu:  "3+1: 0007 [linux-image-6.8.0-90-generic] 6.8.0-90.90 < 6.8.0-90.91 USN-9903-1; 0005 [libssl3t64] 3.0.13-0ubuntu3.4 < 3.0.13-0ubuntu3.5 USN-9901-1; 0001 [libssl3t64] 3.0.13-0ubuntu3.4 < 3.0.13-0ubuntu3.5 USN-9901-1; 0006 [imagemagick] 8:6.9.12.98+dfsg1-5.2build2 < 8:6.9.12.98+dfsg1-5.2ubuntu0.1~esm1 USN-9902-1 paid",
		headers: "0+0: ",
		rocky:   "2+0: 0009 [nodejs] 1:20.11.1-1.module+el9.6.0+1+cc < 1:20.19.5-1.module+el9.6.0+1+aa RLSA-2099:2; 0001 [openssl] 1:3.5.1-3.el9 < 2:3.5.1-4.el9_7 RLSA-2099:1",
		unknown: "1+0: 0010 [nodejs] 1:22.11.1-1.module+el9.6.0+1+cc < 1:22.19.0-1.module+el9.6.0+2+bb RLSA-2099:3",
		plain:   "0+0: ",
		alma:    "1+0: 0001 [openssl-libs] 1:3.5.1-3.el10 < 1:3.5.1-4.el10_1 ALSA-2099:1",
		suse:    "1+0: 0011 [libreadline7] 0:7.0-150600.0.9 < 7.0-150600.1.1 SUSE-SU-2099:1-1",
		redhat:  "unsupported",
		old:     "unsupported",
		alpine:  "1+0: 0001 [libssl3] 3.5.3-r0 < 3.5.4-r0",
	} {
		expect(a.host(id).Name, a.flaws(id), want)
	}

	// the list of servers
	names := func(q string) string {
		l := strings.Fields(a.names(q))
		slices.Sort(l)
		return strings.Join(l, " ")
	}
	expect("fixed", names("?flaws=fixed"), "alma alpine debian rocky suse ubuntu unknown")
	expect("none", names("?flaws=none"), "headers plain")
	expect("not compared", names("?flaws=unknown"), "old redhat")
	expect("one flaw", names("?flaw=CVE-2099-0001"), "alma alpine debian rocky ubuntu")
	expect("in the search", names("?q=cve-2099-0009"), "rocky")
	expect("most first", strings.Fields(a.names("?sort=-flaws"))[0], "ubuntu")
	a.must("GET", "/hosts?flaws=x", nil, nil, 400)
	if h := a.host(debian); *h.Flaws != 2 || *h.FlawsOpen != 1 || a.host(redhat).Flaws != nil {
		t.Errorf("%+v", h)
	}

	// who may not see the server learns nothing, not even from the search
	olga := e.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", plain), "inventory.view")
	olga.must("GET", fmt.Sprintf("/hosts/%d/flaws", debian), nil, nil, 404)
	e.client().must("GET", fmt.Sprintf("/hosts/%d/flaws", debian), nil, nil, 401)
	expect("somebody else's", olga.names("?flaw=CVE-2099-0001")+olga.names("?q=CVE-2099-0001"), "")

	// only what has no update waiting counts, and only after some days
	system, updates := fine()
	for _, id := range []int64{debian, headers, redhat} {
		e.checked(id, "ok", system, updates)
	}
	e.exec(`INSERT INTO host_updates (host_id, name, installed, available, kind) VALUES ($1, 'libssl3t64', '3.5.1-1', '3.5.1-1+deb13u1', 'security') ON CONFLICT DO NOTHING`, debian)
	later := func(days int) {
		e.exec(`UPDATE host_health SET due_at=now()`)
		e.judge()
		e.exec(`UPDATE warnings SET since=now() - $1 * interval '1 day', seen=(SELECT coalesce(jsonb_object_agg(k, extract(epoch FROM now() - $1 * interval '1 day')::bigint), '{}') FROM jsonb_object_keys(seen) k) WHERE rule='flaws'`, days)
		e.exec(`UPDATE host_health SET due_at=now()`)
		e.judge()
	}
	later(1)
	expect("after one day", a.warnings("?rule=flaws"), "")
	later(8)
	list := strings.Split(a.warnings("?rule=flaws"), ", ")
	if !slices.Contains(list, "debian flaws 1") || strings.Contains(strings.Join(list, " "), "headers") || strings.Contains(strings.Join(list, " "), "redhat") {
		t.Errorf("after 8 days: %v", list)
	}
	if n := e.count(`SELECT (detail->>'count')::int FROM warnings WHERE rule='flaws' AND host_id=$1`, debian); n != 1 {
		t.Errorf("%d flaws count", n)
	}
	later(31)
	if s := a.warnings("?rule=flaws"); !strings.Contains(s, "debian flaws 2") {
		t.Error(s)
	}

	// what could not be read stays; what is new is compared again
	e.packages(debian, "debian", "13")
	expect("not readable", a.flaws(debian), inDebian)
	e.packages(debian, "debian", "13", "openssl 3.5.1-1+deb13u1", "nginx 1.26.3-3+deb13u1")
	expect("something new", a.flaws(debian), "waiting")
	if h := a.host(debian); h.Flaws != nil {
		t.Errorf("claims %d", *h.Flaws)
	}
	e.exec(`UPDATE host_health SET due_at=now()`)
	e.judge()
	if s := a.warnings("?rule=flaws"); !strings.Contains(s, "debian flaws 2") {
		t.Errorf("resolved without comparison: %s", s)
	}
	e.fetch()
	expect("after the update", a.flaws(debian), "1+1: 0004 [nginx] 1.26.3-3+deb13u1 < 9:1; 0002 [openssl] 3.5.1-1+deb13u1 <")
}

// TestWordPressFlaws: plugins with known flaws are found, warned about and
// gone after the update.
func TestWordPressFlaws(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	var asked []string
	status := 0
	e.internet(&asked, &status)
	e.exec(`INSERT INTO wordpress_checksums (version, locale) VALUES ('6.8.1', 'en_US'); INSERT INTO wordpress_plugin_sums (slug, version) VALUES ('akismet', '5.4'), ('own-shop', '1.0')`)
	e.fetch()
	f.start()
	cred := f.credential("k", "inventar", "none", nil)
	f.everywhere(cred.ID)
	id, h := f.played("web", "10.1.0.1")
	shop := sshtest.NewShop()
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, shop.Answer
	h.Unlock()
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)
	expect := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	expect("not compared", a.itemNames("sites", "?flaws=unknown")+"|"+a.itemNames("sites", "?flaws=none"), "shop.example.com|")
	e.fetch()
	expect("compared", a.itemNames("sites", "?flaws=any")+"|"+a.itemNames("sites", "?flaws=none")+a.itemNames("sites", "?flaws=unknown"), "shop.example.com|")
	a.must("GET", "/sites?flaws=x", nil, nil, 400)
	if s := strings.Join(asked, " "); strings.Contains(s, "shop.example") {
		t.Errorf("asked: %s", s)
	}
	site := e.count(`SELECT id::int FROM sites WHERE kind='wordpress'`)
	var one inventory.SiteDetail
	a.must("GET", fmt.Sprintf("/sites/%d", site), nil, &one, 200)
	expect("plugins", fmt.Sprint(*one.Flaws, one.Extensions[0].Flaws, one.Extensions[1].Flaws), "2 [{CVE-2099-0021  5.4} {CVE-2099-0020 5.4.1 }] []")
	expect("which server", a.names("?flaw=CVE-2099-0021"), "web")
	expect("packages of the server, read over SSH", a.flaws(id), "2+1: 0004 [nginx] 1.26.3-3+deb13u1 < 9:1; 0001 [libssl3t64, openssl] 3.5.1-1 < 3.5.1-1+deb13u1 offered; 0002 [libssl3t64, openssl] 3.5.1-1 <")
	e.judge()
	expect("warning", a.warnings("?rule=wordpress_flaws"), "web wordpress_flaws /srv/www/shop 2")

	h.Lock()
	shop.Version = "5.5"
	h.Unlock()
	f.check(id)
	f.settled(id)
	e.fetch()
	e.exec(`UPDATE host_health SET due_at=now()`)
	e.judge()
	expect("updated", a.itemNames("sites", "?flaws=none")+a.warnings("?rule=wordpress_flaws"), "shop.example.com")
}
