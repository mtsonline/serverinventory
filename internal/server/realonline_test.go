package server_test

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mtsonline/serverinventory/internal/versions"
)

// TestRealLists loads the real lists of OSV and asks the real Docker Hub.
// Only with SI_ONLINE=1.
func TestRealLists(t *testing.T) {
	if os.Getenv("SI_ONLINE") == "" {
		t.Skip("SI_ONLINE is not set")
	}
	e := newEnv(t)
	a := e.admin()
	id := a.add("/hosts", host("web", "10.1.0.1"))
	e.exec(`INSERT INTO containers (host_id, engine, name, number, state, image, image_digests, os_id, os_version, packages) VALUES
		($1, 'docker', 'old', '1', 'running', 'alpine:3.21', ARRAY['alpine@sha256:' || repeat('0', 64)], 'alpine', '3.21.0', 1), ($1, 'docker', 'debian', '2', 'running', 'debian:13', ARRAY['debian@sha256:' || repeat('0', 64)], 'debian', '13', 1)`, id)
	e.exec(`INSERT INTO container_packages SELECT id, 'openssl', '3.0.0-1', 'openssl', '3.0.0-1' FROM containers`)
	e.exec(`INSERT INTO images (name) SELECT image FROM containers`)
	// one old and one very new package on a server of each distribution; the old kernel of Debian comes with a signature of its own
	servers := map[string]string{"Debian:13": "openssl 3.0.0-1", "Ubuntu:24.04": "openssl 3.0.13-0ubuntu3", "Alpine:v3.21": "openssl 3.0.0-r0", "Rocky Linux:9": "openssl 3.0.1-41.el9_0", "AlmaLinux:9": "openssl 1:3.0.1-41.el9_0", "openSUSE:Leap 15.6": "openssl-3 3.1.4-150600.3.1"}
	for system, old := range servers {
		name, version, _ := strings.Cut(old, " ")
		h := a.add("/hosts", host(strings.NewReplacer(" ", "", ":", "").Replace(system), "10.1.1."+strconv.Itoa(1+e.count(`SELECT count(*)::int FROM hosts`))))
		packages := fmt.Sprintf(`[["%s","%s","%s","%s",""],["bash","99:99-1","bash","99:99-1",""]]`, name, version, name, version)
		e.exec(`INSERT INTO host_packages (host_id, system, packages, hash) VALUES ($1, $2, $3::jsonb, '')`, h, system, packages)
	}
	e.exec(`INSERT INTO wordpress_installs (host_id, directory, extensions, hash) VALUES ($1, '/srv/www', '[["plugin","elementor","Elementor","3.0.0"],["plugin","akismet","Akismet","99.0"]]', '')`, id)
	real := versions.New(e.pool)
	start := time.Now()
	if err := real.Work(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, %d flaws, %d in Debian 13", time.Since(start), e.count(`SELECT count(*)::int FROM flaws`), e.count(`SELECT count(*)::int FROM flaws WHERE system='Debian:13'`))
	if n := e.count(`SELECT count(*)::int FROM version_lists WHERE error <> '' AND id <> 'endoflife'`); n != 0 {
		t.Error("a list could not be loaded")
	}
	for system := range servers {
		for id, want := range map[string]bool{"bash": false, "openssl": true} {
			if n := e.count(`SELECT count(*)::int FROM host_flaws f JOIN host_packages p USING (host_id) WHERE p.system=$1 AND starts_with(f.source, $2) AND f.flaw LIKE 'CVE-%' AND f.fixed <> ''`, system, id); n > 3 != want {
				t.Errorf("%s: %d flaws in %s", system, n, id)
			}
		}
		t.Logf("%s: %d entries, %d flaws found", system, e.count(`SELECT count(*)::int FROM flaws WHERE system=$1`, system), e.count(`SELECT flaws_fixed::int FROM host_packages WHERE system=$1`, system))
	}
	if n, m := e.count(`SELECT count(*)::int FROM wordpress_flaws WHERE slug='elementor'`), e.count(`SELECT count(*)::int FROM wordpress_flaws WHERE slug<>'elementor'`); n < 10 || m != 0 {
		t.Errorf("%d and %d flaws in plugins", n, m)
	}
	var all []string
	rows, _ := e.pool.Query(t.Context(), `SELECT concat_ws(' ', c.name, image_state(c.image, c.image_digests, i.digest), i.error, (SELECT count(*) > 10 FROM container_flaws f WHERE f.container_id=c.id AND f.fixed <> '')) FROM containers c JOIN images i ON i.name=c.image ORDER BY c.name`)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		all = append(all, s)
	}
	if got := strings.Join(all, ", "); got != "debian newer  t, old newer  t" {
		t.Errorf("%s", got)
	}
}
