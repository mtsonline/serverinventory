package collect

import (
	"archive/tar"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed modules/containers.json
var containersManifest []byte

// The module never starts a container and executes nothing inside one: "cp"
// reads files from outside, also of a container that is stopped or has no
// shell. Variables, command lines and labels in general are not read, there
// are often passwords in them.

var containerLine = regexp.MustCompile(`^([0-9a-f]{64})/(.*)$`)

// listed are the containers of the first command that worked, with their status in words.
func listed(out map[string]string, commands ...string) (ids []string, status map[string]string, ok bool) {
	status = map[string]string{}
	for _, id := range commands {
		s, worked := out[id]
		if !worked {
			continue
		}
		for l := range strings.Lines(s) {
			if f := containerLine.FindStringSubmatch(strings.TrimSpace(l)); f != nil && status[f[1]] == "" {
				ids, status[f[1]] = append(ids, f[1]), f[2]+" "
			}
		}
		return ids, status, true
	}
	return nil, status, false
}

var containerLists = Lists{
	"docker": func(out map[string]string, _ Env) []string {
		ids, _, _ := listed(out, "docker", "docker_root")
		return ids
	},
	"podman": func(out map[string]string, _ Env) []string {
		ids, _, _ := listed(out, "podman_root")
		return ids
	},
}

type digest = func(out map[string]string, env Env, value, text string, complete bool) string

// containerDigests keep of a file only what is needed of it.
func containerDigests() map[string]digest {
	list := map[string]digest{}
	for id, short := range map[string]func(string) string{"os": untar, "dpkg": dpkgStatus, "dpkg_parts": dpkgStatus, "apk": apkInstalled} {
		for _, name := range []string{id, id + "_root", "podman_" + id + "_root"} {
			list[name] = func(_ map[string]string, _ Env, _, text string, _ bool) string { return short(text) }
		}
	}
	return list
}

// untar returns the regular files of an archive, one after the other.
func untar(archive string) string {
	b := strings.Builder{}
	r := tar.NewReader(strings.NewReader(archive))
	for {
		h, err := r.Next()
		if err != nil { // io.EOF or a broken archive: what was read until then counts
			return b.String()
		}
		if h.Typeflag != tar.TypeReg || strings.HasSuffix(h.Name, ".md5sums") {
			continue
		}
		if _, err := io.Copy(&b, r); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) { // #nosec G110 -- not compressed, and limited before
			return b.String()
		}
		b.WriteString("\n\n")
	}
}

// stanzas reads "Key: value" blocks between empty lines.
func stanzas(text string, each func(map[string]string)) {
	at := map[string]string{}
	for l := range strings.Lines(text + "\n\n") {
		l = strings.TrimRight(l, "\r\n")
		if l == "" {
			if len(at) > 0 {
				each(at)
			}
			at = map[string]string{}
		} else if k, v, ok := strings.Cut(l, ":"); ok && k != "" && k[0] != ' ' && at[k] == "" {
			at[k] = strings.TrimSpace(v)
		}
	}
}

// dpkgStatus shortens the database of dpkg to "name version" for what is installed.
func dpkgStatus(archive string) string {
	b := strings.Builder{}
	stanzas(untar(archive), func(p map[string]string) {
		if s, ok := p["Status"]; p["Package"] != "" && p["Version"] != "" && (!ok || strings.HasSuffix(s, " installed")) {
			b.WriteString(p["Package"] + " " + p["Version"] + "\n")
		}
	})
	return b.String()
}

func apkInstalled(archive string) string {
	b := strings.Builder{}
	stanzas(untar(archive), func(p map[string]string) {
		if p["P"] != "" && p["V"] != "" {
			b.WriteString(p["P"] + " " + p["V"] + "\n")
		}
	})
	return b.String()
}

// details is one line of "inspect", in the order of the format in the manifest.
type details struct {
	id, name, image, imageID, state, started, finished string
	exit, restarts                                     int64
	memory, privileged                                 bool
	policy, network, pid                               string
	mounts                                             []struct {
		Type, Name, Source, Destination string
		RW                              bool
	}
	ports map[string][]struct{ HostIP, HostPort string }
}

func readDetails(line string) (d details, ok bool) {
	var raw []json.RawMessage
	to := []any{&d.id, &d.name, &d.image, &d.imageID, &d.state, &d.started, &d.finished, &d.exit, &d.memory, &d.restarts, &d.policy, &d.privileged, &d.network, &d.pid, &d.mounts, &d.ports}
	if json.Unmarshal([]byte(line), &raw) != nil || len(raw) != len(to) {
		return d, false
	}
	for i, r := range raw {
		if json.Unmarshal(r, to[i]) != nil && i < 5 {
			return d, false
		}
	}
	return d, containerValue.MatchString(d.id)
}

func moment(s string) (int64, bool) {
	t, err := time.Parse(time.RFC3339Nano, s)
	return t.Unix(), err == nil && t.Year() > 1970
}

// portList: "127.0.0.1:8080 → 80/tcp"; one that is not published only by its number.
func (d details) portList() string {
	list := []string{}
	for inside, open := range d.ports {
		if len(open) == 0 {
			list = append(list, inside)
		}
		for _, o := range open {
			from := o.HostPort
			if o.HostIP != "" && o.HostIP != "0.0.0.0" && o.HostIP != "::" {
				if strings.Contains(o.HostIP, ":") {
					o.HostIP = "[" + o.HostIP + "]"
				}
				from = o.HostIP + ":" + from
			}
			list = append(list, from+" → "+inside)
		}
	}
	slices.Sort(list)
	return strings.Join(slices.Compact(list), ", ")
}

// socket: whoever has the socket of the engine is root on the host.
func socket(source string) bool {
	return slices.Contains([]string{"/", "/run", "/var/run"}, path.Clean(source)) || strings.HasSuffix(source, "/docker.sock") || strings.HasSuffix(source, "/podman.sock") || strings.HasSuffix(source, "/containerd.sock")
}

func (d details) row(engine, status string) Row {
	r := Row{"id": d.id, "engine": engine, "name": strings.TrimPrefix(d.name, "/"), "image": d.image, "image_id": strings.TrimPrefix(d.imageID, "sha256:"), "state": d.state, "restarts": d.restarts,
		"restart_policy": d.policy, "network": d.network, "ports": d.portList()}
	switch d.state {
	case "running", "restarting", "paused", "exited", "created", "removing", "dead":
	case "stopped": // Podman
		r["state"] = "exited"
	case "configured", "initialized":
		r["state"] = "created"
	default:
		r["state"] = "other"
	}
	for _, h := range []string{"unhealthy", "healthy", "starting"} {
		if strings.Contains(status, "("+h+")") || strings.Contains(status, "(health: "+h+")") {
			r["health"] = h
			break
		}
	}
	if n, ok := moment(d.started); ok {
		r["started"] = n
	}
	if n, ok := moment(d.finished); ok && r["state"] != "running" {
		r["finished"], r["exit_code"], r["memory_kill"] = n, d.exit, "no"
		if d.memory {
			r["memory_kill"] = "yes"
		}
	}
	mounts, risks := []string{}, []string{}
	if d.privileged {
		risks = append(risks, "privileged")
	}
	if d.network == "host" {
		risks = append(risks, "host_network")
	}
	if d.pid == "host" {
		risks = append(risks, "host_processes")
	}
	for _, m := range d.mounts {
		from := m.Source
		if m.Type == "volume" {
			from = m.Name
		} else if socket(from) && !slices.Contains(risks, "socket") {
			risks = append(risks, "socket")
		}
		s := from + " → " + m.Destination
		if !m.RW {
			s += " (ro)"
		}
		mounts = append(mounts, s)
	}
	slices.Sort(mounts)
	r["mounts"], r["risks"] = strings.Join(mounts, ", "), strings.Join(risks, ", ")
	return r
}

// labels are the few with a fixed meaning.
func labels(text string) map[string][3]string {
	out := map[string][3]string{}
	for l := range strings.Lines(text) {
		dec, v := json.NewDecoder(strings.NewReader(l)), [4]string{}
		ok := true
		for i := range v {
			ok = ok && dec.Decode(&v[i]) == nil
		}
		if ok {
			out[v[0]] = [3]string{v[1], v[2], v[3]}
		}
	}
	return out
}

func parseContainers(out map[string]string, _ Env) Values {
	v := Values{}
	rows, programs := []Row{}, []Row{}
	complete := true
	for _, e := range []struct {
		engine, pre string
		lists       []string
	}{{"docker", "", []string{"docker", "docker_root"}}, {"podman", "podman_", []string{"podman_root"}}} {
		there, exists := out[e.engine+"_there"]
		if !exists {
			continue
		}
		ids, status, ok := listed(out, e.lists...)
		if !ok {
			complete = false
			continue
		}
		if e.engine == "docker" && strings.Contains(strings.ToLower(there), "podman") {
			e.engine = "podman"
		}
		both := func(id string) string { return out[e.pre+id] + "\n" + out[e.pre+id+"_root"] }
		about, seen := labels(both("labels")), map[string]Row{}
		for l := range strings.Lines(both("details")) {
			if d, ok := readDetails(l); ok && seen[d.id] == nil && status[d.id] != "" {
				r := d.row(e.engine, status[d.id])
				r["project"], r["service"], r["image_version"] = about[d.id][0], about[d.id][1], about[d.id][2]
				seen[d.id] = r
			}
		}
		file := map[string]map[string]string{}
		for _, id := range []string{"os", "dpkg", "dpkg_parts", "apk"} {
			file[id] = blocks(both(id))
		}
		for _, id := range ids {
			r := seen[id]
			if r == nil { // removed in the meantime
				continue
			}
			if slices.ContainsFunc(rows, func(o Row) bool { return o["id"] == id }) {
				continue // "docker" is Podman there
			}
			rows = append(rows, r)
			os := keyValues(file["os"][id])
			r["os_name"], r["os_id"], r["os_version"] = os["PRETTY_NAME"], os["ID"], os["VERSION_ID"]
			packages := []installed{}
			for _, f := range []string{"dpkg", "dpkg_parts", "apk"} {
				for l := range strings.Lines(file[f][id]) {
					if name, version, ok := strings.Cut(strings.TrimSpace(l), " "); ok {
						packages = append(packages, installed{name, version})
					}
				}
			}
			if len(packages) == 0 {
				continue // e.g. an image with rpm or without packages: not known, not none
			}
			r["packages"] = int64(len(packages))
			for _, p := range known(packages, true, nil, false, nil) {
				programs = append(programs, Row{"container": r["name"], "name": p["name"], "version": p["version"]})
			}
		}
	}
	if complete {
		slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
		v["containers"], v["programs"] = rows, programs
	}
	return v
}
