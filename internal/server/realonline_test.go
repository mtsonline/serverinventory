package server_test

import (
	"os"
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
	real := versions.New(e.pool)
	start := time.Now()
	if err := real.Work(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s, %d flaws, %d in Debian 13", time.Since(start), e.count(`SELECT count(*)::int FROM flaws`), e.count(`SELECT count(*)::int FROM flaws WHERE system='Debian:13'`))
	if n := e.count(`SELECT count(*)::int FROM version_lists WHERE error <> '' AND id <> 'endoflife'`); n != 0 {
		t.Error("a list could not be loaded")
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
