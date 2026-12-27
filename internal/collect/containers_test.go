package collect

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func moduleOf(id string) *Module {
	return modules[slices.IndexFunc(modules, func(m *Module) bool { return m.ID == id })]
}

// TestRealContainers reads the containers tests/containers/run.sh has started,
// with exactly the commands of the manifests. SI_REAL_CONTAINERS is the engine.
func TestRealContainers(t *testing.T) {
	engine := os.Getenv("SI_REAL_CONTAINERS")
	if engine == "" {
		t.Skip("needs the containers of tests/containers/run.sh")
	}
	env := Env{Found: map[string]Values{}}
	answers := []string{}
	for _, m := range []*Module{moduleOf("containers"), moduleOf("container_web")} {
		out := map[string]string{}
		run := func(line string) (string, bool) {
			b, err := exec.CommandContext(t.Context(), "sh", "-c", line).Output() // #nosec G204 -- commands of the manifest
			return string(b), err == nil
		}
		for _, c := range m.Commands {
			if _, there := out[c.With]; c.Root && !strings.HasPrefix(c.ID, "podman") || c.With != "" && !there || strings.HasPrefix(c.Run, "docker") && engine != "docker" || strings.HasPrefix(c.Run, "podman") && engine != "podman" {
				continue
			}
			if c.Each == "" {
				if s, ok := run(c.Run); ok {
					out[c.ID] = s
				}
				continue
			}
			values := m.lists[c.Each](out, env)
			if !c.Single {
				if len(values) > 0 {
					out[c.ID], _ = run(fill(c.Run, values))
				}
				continue
			}
			for _, v := range values {
				if s, ok := run(fill(c.Run, []string{v})); ok {
					if m.digest[c.ID] != nil {
						s = m.digest[c.ID](out, env, v, s, true)
					}
					out[c.ID] += mark + v + "\n" + s + "\n"
				}
			}
		}
		env.Found[m.ID] = m.check(m.parse(out, env))
		answers = append(answers, fmt.Sprint(out))
	}
	v := env.Found["containers"]
	has := func(what, got string, want ...string) {
		t.Log(what + ":\n" + got)
		for _, w := range want {
			if engine == "podman" {
				w = strings.ReplaceAll(strings.ReplaceAll(w, " docker ", " podman "), "~", " (Podman)")
			}
			if !strings.Contains(got, strings.ReplaceAll(w, "~", "")) {
				t.Errorf("%s, missing: %s", what, w)
			}
		}
	}
	has("containers", lines(v["containers"], "name", "engine", "state", "health", "restart_policy", "project", "risks", "os_id", "os_version"),
		"si-distroless docker created no debian 12", "si-loop docker ", " always", "si-plain docker running no shop debian ", "si-risky docker running no privileged, host_network, host_processes, socket alpine 3",
		"si-sick docker running unhealthy no alpine 3", "si-stopped docker exited no alpine 3")
	has("programs", lines(v["programs"], "container", "name", "version", "source"), "si-plain~ nginx 1.29", "si-wordpress~ Apache HTTP Server 2.4", "si-httpd~ Apache HTTP Server 2.4 other")
	has("digests", lines(v["containers"], "name", "image_digests"), "nginx@sha256:")
	has("websites", lines(env.Found["container_web"]["sites"], "container", "server", "name", "kind", "version", "ports", "directory", "target"),
		"si-plain~ nginx localhost ", "si-wordpress~ apache *:80 wordpress 6.", "si-httpd~ apache *:80 ", "/usr/local/apache2/htdocs", "si-proxy~ nginx shop.example.com proxy 8080 http://127.0.0.1:9000")
	restarts := int64(0)
	for _, r := range v["containers"].([]Row) {
		if r["name"] == "si-loop" {
			restarts = r["restarts"].(int64)
		}
		if r["name"] == "si-built" && r["image_digests"] != nil && !strings.HasPrefix(r["image_digests"].(string), "localhost/") {
			t.Errorf("an own image has the name of one from a registry: %v", r["image_digests"])
		}
	}
	if restarts < 3 {
		t.Errorf("si-loop: %d restarts", restarts)
	}
	if strings.Contains(fmt.Sprint(env.Found, answers), "geheim") {
		t.Error("read something that may be secret")
	}
}

func TestRestartMarks(t *testing.T) {
	at := func(hours int) time.Time { return time.Unix(int64(hours)*3600+1_800_000_000, 0) }
	recent := func(m restartMarks) int64 { return m[len(m)-1][1] - m[0][1] }
	var m restartMarks
	step := func(what string, hours int, count int64, same, restarting bool, want int64) {
		t.Helper()
		if m = m.next(count, at(hours), same, restarting); recent(m) != want {
			t.Errorf("%s: %d restarts, want %d (%v)", what, recent(m), want, m)
		}
	}
	step("counted before anybody looked, and calm", 0, 40, false, false, 0)
	step("one more", 5, 41, true, false, 1)
	step("the first look is a day ago", 28, 43, true, false, 3)
	step("calm for a day", 60, 43, true, false, 0)
	step("started by hand, the counter begins anew", 61, 2, true, false, 2)
	step("another container with the name", 62, 9, false, false, 9)
	m = nil
	step("found in a loop", 0, 12, false, true, 12)
	for h := 1; h < 200; h++ {
		want := int64(24)
		if h < 24 { // with those from before it was found
			want = int64(12 + h)
		}
		step("once an hour", h, int64(12+h), true, true, want)
	}
	if len(m) > 30 {
		t.Errorf("%d marks are kept", len(m))
	}
}

// Podman shows of a stopped container the file of the image and not the one mounted over it.
func TestStoppedPodman(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, x := range []struct {
		engine, state, mounts string
		want                  int
	}{{"podman", "running", "/srv/x → /etc/nginx/conf.d/default.conf", 1}, {"podman", "exited", "/srv/x → /etc/nginx/conf.d/default.conf (ro)", 0}, {"podman", "exited", "/srv/x → /etc/nginx", 0},
		{"podman", "exited", "/srv/x → /data", 1}, {"docker", "exited", "/srv/x → /etc/nginx/conf.d/default.conf", 1}} {
		box := Row{"id": id, "engine": x.engine, "name": "web", "state": x.state, "mounts": x.mounts}
		env := Env{Found: map[string]Values{"containers": {"containers": []Row{box}, "programs": []Row{{"container": boxLabel(box), "name": "nginx", "version": "1"}}}}}
		pre := map[string]string{"docker": "nginx_main", "podman": "podman_nginx_main_root"}[x.engine]
		v := parseContainerWeb(map[string]string{pre: mark + id + "\n/etc/nginx/nginx.conf:http {\n/etc/nginx/nginx.conf:server {\n/etc/nginx/nginx.conf:  listen 80;\n/etc/nginx/nginx.conf:  server_name a.example.com;\n/etc/nginx/nginx.conf:}\n/etc/nginx/nginx.conf:}\n"}, env)
		if got, _ := v["sites"].([]Row); len(got) != x.want {
			t.Errorf("%+v: %v", x, v)
		}
	}
}

// Nothing a container answers gets into a command but its number, and nothing
// is executed inside one or read that often has passwords in it.
func TestContainerCommands(t *testing.T) {
	m := moduleOf("containers")
	for _, c := range append(slices.Clone(m.Commands), moduleOf("container_web").Commands...) {
		for _, bad := range []string{" exec", " start", " run", ".Env", ".Cmd", ".Args", ".Entrypoint", "json .Config.Labels}", "json .State}", ".Command"} {
			if strings.Contains(c.Run, bad) {
				t.Errorf("%s contains %q", c.ID, bad)
			}
		}
	}
	for _, s := range []string{strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("A", 64), strings.Repeat("a", 63) + ";", "-" + strings.Repeat("a", 63)} {
		if goodValue(s) {
			t.Errorf("accepted: %s", s)
		}
	}
	id := strings.Repeat("a", 64)
	out := map[string]string{"docker_there": "Docker version 29\n", "docker": id + "/Up 2 hours (health: starting)\nWARNING x\n", "details": "garbage\n[1,2]\n"}
	if v := m.parse(out, Env{}); v["containers"] != nil {
		t.Errorf("there is one and nothing is known about it, but: %v", v)
	}
	delete(out, "docker") // not readable is not none
	if v := m.parse(out, Env{}); v["containers"] != nil {
		t.Errorf("not readable, but: %v", v)
	}
	if v := m.parse(map[string]string{}, Env{}); len(v["containers"].([]Row)) != 0 {
		t.Errorf("no engine: %v", v)
	}
}
