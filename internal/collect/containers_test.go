package collect

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// TestRealContainers reads the containers tests/containers/run.sh has started,
// with exactly the commands of the manifest.
func TestRealContainers(t *testing.T) {
	if os.Getenv("SI_REAL_CONTAINERS") == "" {
		t.Skip("needs the containers of tests/containers/run.sh")
	}
	m := modules[slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "containers" })]
	out := map[string]string{}
	run := func(line string) (string, bool) {
		b, err := exec.CommandContext(t.Context(), "sh", "-c", line).Output() // #nosec G204 -- commands of the manifest
		return string(b), err == nil
	}
	for _, c := range m.Commands {
		if _, there := out[c.With]; c.Root && !strings.HasPrefix(c.ID, "podman") || c.With != "" && !there {
			continue
		}
		if c.Each == "" {
			if s, ok := run(c.Run); ok {
				out[c.ID] = s
			}
			continue
		}
		values := m.lists[c.Each](out, Env{})
		if !c.Single {
			if len(values) > 0 {
				out[c.ID], _ = run(fill(c.Run, values))
			}
			continue
		}
		for _, v := range values {
			if s, ok := run(fill(c.Run, []string{v})); ok {
				if m.digest[c.ID] != nil {
					s = m.digest[c.ID](out, Env{}, v, s, true)
				}
				out[c.ID] += mark + v + "\n" + s + "\n"
			}
		}
	}
	v := m.check(m.parse(out, Env{}))
	got := lines(v["containers"], "name", "engine", "state", "health", "restart_policy", "project", "risks", "os_id", "os_version")
	t.Log(fmt.Sprint(v["containers"]))
	t.Log(lines(v["programs"], "container", "name", "version", "source"))
	t.Log(got)
	for _, want := range []string{
		"si-distroless docker created no debian 12", "si-loop docker restarting always alpine 3", "si-plain docker running no shop debian ", "si-risky docker running no privileged, host_network, host_processes, socket alpine 3",
		"si-sick docker running unhealthy no alpine 3", "si-stopped docker exited no alpine 3",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing: %s", want)
		}
	}
	if got := lines(v["programs"], "container", "name", "version", "source"); !strings.Contains(got, "si-plain nginx 1.29") {
		t.Errorf("programs: %s", got)
	}
	if got := lines(v["containers"], "name", "image_digests"); !strings.Contains(got, "si-plain nginx@sha256:") || strings.Contains(got, "si-own-image") {
		t.Errorf("digests: %s", got)
	}
	if strings.Contains(fmt.Sprint(v, out), "geheim") {
		t.Error("a password was read")
	}
}

// Nothing a container answers gets into a command but its number, and nothing
// is executed inside one or read that often has passwords in it.
func TestContainerCommands(t *testing.T) {
	m := modules[slices.IndexFunc(modules, func(m *Module) bool { return m.ID == "containers" })]
	for _, c := range m.Commands {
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
	if v := m.check(m.parse(out, Env{})); len(v["containers"].([]Row)) != 0 {
		t.Errorf("%v", v)
	}
	delete(out, "docker") // not readable is not none
	if v := m.parse(out, Env{}); v["containers"] != nil {
		t.Errorf("not readable, but: %v", v)
	}
	if v := m.parse(map[string]string{}, Env{}); len(v["containers"].([]Row)) != 0 {
		t.Errorf("no engine: %v", v)
	}
}
