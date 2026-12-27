package server_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/sshtest"
	"github.com/mtsonline/serverinventory/internal/versions"
)

// TestContainers: from the engine to the list, with known flaws, newer
// images, warnings, comments, people, and what happens when one goes.
func TestContainers(t *testing.T) {
	f := newField(t)
	e, a := f.e, f.a
	var asked []string
	status := 0
	e.internet(&asked, &status)
	e.fetch()

	f.start()
	cred := f.credential("k", "inventar", "sudo", nil)
	f.everywhere(cred.ID)
	id, h := f.played("web", "10.1.0.1")
	docker := sshtest.NewDocker()
	h.Lock()
	h.Keys["inventar"], h.More = []string{cred.PublicKey}, docker.Answer
	h.Unlock()
	f.state(id, "key_new")
	f.trust(id)
	f.settled(id)

	list := func(query string) string {
		t.Helper()
		var p inventory.ItemPage[inventory.Container]
		a.must("GET", "/containers"+query, nil, &p, 200)
		out := []string{}
		for _, c := range p.Items {
			flaws := "?"
			if c.Flaws != nil {
				flaws = fmt.Sprintf("%d+%d", *c.Flaws, *c.FlawsOpen)
			}
			out = append(out, fmt.Sprintf("%s %s %s %d %s", c.Name, c.State, c.ImageState, c.Restarts, flaws))
		}
		return strings.Join(out, ", ")
	}
	expect := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	expect("not asked yet", list(""), "tool running unknown 0 ?, web running unknown 0 ?, worker restarting unknown 12 ?")
	expect("nothing is claimed before", a.warnings("?rule=container_flaws")+a.warnings("?rule=container_image"), "")

	// switched off nobody is asked
	off, on := false, true
	a.must("PUT", "/online", versions.Choice{Images: &off, Flaws: &off}, nil, 200)
	asked = nil
	if e.fetch(); len(asked) != 0 {
		t.Fatalf("asked although switched off: %v", asked)
	}
	a.must("PUT", "/online", versions.Choice{Images: &on, Flaws: &on}, nil, 200)

	// only the name of the image from a public registry goes out
	e.fetch()
	if s := strings.Join(asked, " "); !strings.Contains(s, "/v2/shop/web/manifests/2") || strings.Contains(s, "tool") || strings.Contains(s, "worker") {
		t.Fatalf("asked: %s", s)
	}
	expect("compared", list(""), "tool running unknown 0 ?, web running newer 0 1+1, worker restarting unknown 12 0+0")
	if n := e.count(`SELECT count(*)::int FROM images WHERE name='registry.example.com/tool:7' AND error='private'`); n != 1 {
		t.Error("a registry that is not in the list was asked")
	}
	asked = nil
	if e.fetch(); len(asked) != 0 {
		t.Fatalf("asked again at once: %v", asked)
	}
	for q, want := range map[string]string{"?state=restarting": "worker", "?state=unhealthy": "", "?image_state=newer": "web", "?flaws=fixed": "web", "?flaws=none": "worker", "?flaws=unknown": "tool", "?risk=any": "tool", "?project=shop": "web worker",
		"?q=alpine": "worker", "?sort=-flaws": "web worker tool", "?support=ok": "web", "?support=unknown": "tool worker", "?gone=true": "", fmt.Sprintf("?host=%d", id): "tool web worker"} {
		expect("containers"+q, a.itemNames("containers", q), want)
	}
	for _, q := range []string{"?state=x", "?image_state=x", "?flaws=x", "?risk=x", "?sort=x"} {
		a.must("GET", "/containers"+q, nil, nil, 400)
	}

	// what is inside belongs to it, and not to the server
	web := e.count(`SELECT id::int FROM containers WHERE name='web'`)
	path := fmt.Sprintf("/containers/%d", web)
	var one inventory.ContainerDetail
	a.must("GET", path, nil, &one, 200)
	expect("flaws", fmt.Sprint(one.List), "[{CVE-2099-0001 libssl3t64 3.5.1-1 3.5.1-1+deb13u1} {CVE-2099-0002 libssl3t64 3.5.1-1 }]")
	if one.OS != "Debian GNU/Linux 13 (trixie)" || *one.Packages != 2 || one.Mounts != "web-data → /data" || one.Ports != "127.0.0.1:8080 → 8080/tcp" || one.Health != "healthy" || one.Risks != "" {
		t.Errorf("%+v", one)
	}
	var apps inventory.ItemPage[inventory.App]
	a.must("GET", fmt.Sprintf("/apps?container=%d", web), nil, &apps, 200)
	if len(apps.Items) != 1 || apps.Items[0].Name != "nginx" || apps.Items[0].Version != "1.29.8-1~trixie" || apps.Items[0].Source != "other" || apps.Items[0].Container == nil || apps.Items[0].Container.ID != int64(web) {
		t.Fatalf("%+v", apps.Items)
	}

	expect("website inside", a.itemNames("sites", fmt.Sprintf("?container=%d", web)), "inside.example.com")

	// the warnings
	e.judge()
	got := a.warnings("")
	for _, want := range []string{"web container_restarts worker 2"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
	for _, r := range []string{"container_flaws", "container_image"} { // they only count after some days
		if strings.Contains(got, r) {
			t.Errorf("%s at once: %s", r, got)
		}
		e.exec(`UPDATE warnings SET since=now() - interval '8 days', seen=(SELECT coalesce(jsonb_object_agg(k, extract(epoch FROM now() - interval '8 days')::bigint), '{}') FROM jsonb_object_keys(seen) k) WHERE rule=$1`, r)
	}
	e.exec(`UPDATE host_health SET due_at=now()`)
	e.judge()
	expect("after 8 days", a.warnings("?rule=container_flaws")+", "+a.warnings("?rule=container_image"), "web container_flaws web 1, web container_image web 1")

	// comments and people, and who may see it
	a.add(path+"/comments", map[string]string{"body": "Shop, siehe Wiki"})
	olga := e.member(a, "olga@example.com", fmt.Sprintf("/hosts/%d", a.add("/hosts", host("db", "10.2.0.1"))), "inventory.view")
	olga.must("GET", path, nil, nil, 404)
	a.must("DELETE", path, nil, nil, 409)

	// the engine may not be readable: nothing is gone, and the server is not in order
	h.Lock()
	docker.Denied, h.Sudo = h, "no"
	h.Unlock()
	f.check(id)
	f.settled(id)
	expect("not readable", a.itemNames("containers", ""), "tool web worker")

	// with root it works; a new container with the same name keeps the comments
	h.Lock()
	h.Sudo = ""
	docker.Boxes[0].Number, docker.Boxes[0].Pinned = strings.Repeat("d4", 32), sshtest.ImageNow
	docker.Boxes[0].Files["/var/lib/dpkg/status"] = strings.ReplaceAll(docker.Boxes[0].Files["/var/lib/dpkg/status"], "3.5.1-1\n", "3.5.1-1+deb13u1\n")
	docker.Boxes[1].State, docker.Boxes[1].Exit = "exited", 1
	h.Unlock()
	f.check(id)
	f.settled(id)
	e.fetch()
	e.judge()
	expect("renewed", list(""), "tool running unknown 0 ?, web running current 0 0+1, worker exited unknown 12 0+0")
	if a.must("GET", path, nil, &one, 200); one.Comments != 1 {
		t.Errorf("%+v", one)
	}
	got = a.warnings("")
	if strings.Contains(got, "container_flaws") || strings.Contains(got, "container_image") || !strings.Contains(got, "web container_stopped worker 2") {
		t.Errorf("warnings: %s", got)
	}

	// one goes, with what was in it
	h.Lock()
	docker.Boxes = docker.Boxes[1:]
	h.Unlock()
	f.check(id)
	f.settled(id)
	expect("gone", a.itemNames("containers", "?gone=true")+" | "+a.itemNames("containers", "")+" | "+a.itemNames("apps", "?gone=true")+" | "+a.itemNames("sites", "?gone=true"), "web | tool worker | nginx | inside.example.com")
	app := e.count(`SELECT id::int FROM apps WHERE name='nginx' AND container_id IS NOT NULL`)
	a.add(fmt.Sprintf("/apps/%d/comments", app), map[string]string{"body": "eigene Module"})
	a.must("DELETE", path, nil, nil, 200)
	if n := e.count(`SELECT count(*)::int FROM audit_log WHERE action='container.delete' AND before->'comments'->0->>'body'='Shop, siehe Wiki' AND before->'inside' @> '[{"comments":[{"body":"eigene Module"}]}]'`); n != 1 {
		t.Error("the change log has lost comments")
	}
}
