package probe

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

// notDocker: the command only passes on to Podman, which is asked itself.
func notDocker(version string) bool { return strings.Contains(strings.ToLower(version), "podman") }

var containerLists = Lists{
	"docker": func(out map[string]string, _ Env) []string {
		if notDocker(out["docker_there"]) {
			return nil
		}
		ids, _, _ := listed(out, "docker", "docker_root")
		return ids
	},
	"podman": func(out map[string]string, _ Env) []string {
		ids, _, _ := listed(out, "podman_root")
		return ids
	},
	"docker_images": func(out map[string]string, _ Env) []string {
		return imagesOf(out["details"] + "\n" + out["details_root"])
	},
	"podman_images": func(out map[string]string, _ Env) []string { return imagesOf(out["podman_details_root"]) },
}

// imagesOf are the images the containers were made from.
func imagesOf(text string) []string {
	list := []string{}
	for l := range strings.Lines(text) {
		if d, ok := readDetails(l); ok {
			if id := strings.TrimPrefix(d.imageID, "sha256:"); containerValue.MatchString(id) && !slices.Contains(list, id) {
				list = append(list, id)
			}
		}
	}
	return list
}

// digestsOf are the names an image has at registries, "nginx@sha256:…".
// Newer versions of Docker also give images that were built there such a
// name. Then only a note that it was pulled proves that a registry knows it:
// the name of an own image is not to be asked for anywhere.
func digestsOf(text, pulled string) map[string]string {
	out, known := map[string]string{}, map[string]bool{}
	for l := range strings.Lines(pulled) {
		dec := json.NewDecoder(strings.NewReader(l))
		var id string
		var from []json.RawMessage
		if dec.Decode(&id) == nil && dec.Decode(&from) == nil && len(from) > 0 {
			known[id] = true
		}
	}
	for l := range strings.Lines(text) {
		dec := json.NewDecoder(strings.NewReader(l))
		var id string
		var names []string
		if dec.Decode(&id) == nil && dec.Decode(&names) == nil {
			if !known[id] {
				names = slices.DeleteFunc(names, func(n string) bool { return strings.HasSuffix(n, "@"+id) })
			}
			slices.Sort(names)
			out[strings.TrimPrefix(id, "sha256:")] = strings.Join(names, " ")
		}
	}
	return out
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

// content is one installed package. Lists of flaws name the source it was
// built from. foreign: not made by the distribution itself, so its support
// does not cover it.
type content struct {
	name, version, source, sourceVersion string
	foreign                              bool
}

func (c content) line() string {
	s := c.name + " " + c.version + " " + c.source + " " + c.sourceVersion
	if c.foreign {
		s += " foreign"
	}
	return s + "\n"
}

func readContents(text string) []content {
	list := []content{}
	for l := range strings.Lines(text) {
		if f := strings.Fields(l); len(f) >= 4 {
			list = append(list, content{f[0], f[1], f[2], f[3], len(f) > 4})
		}
	}
	return list
}

var (
	// "openssl" or "gcc-14 (14.2.0-19)"
	dpkgSource = regexp.MustCompile(`^(\S+)(?: \((\S+)\))?$`)
	// Rebuilt or made by somebody else: seen in the version or by the maker.
	// Private addresses of maintainers are common in Debian, so everything
	// else counts as from there: a flaw too many is better than one missing.
	dpkgOthers = regexp.MustCompile(`pgdg|sury|nodesource|~(trixie|bookworm|bullseye|noble|jammy|resolute)`)
	dpkgMakers = regexp.MustCompile(`(?i)@(?:[a-z0-9.-]+\.)?(f5|nginx|mongodb|oracle|mariadb|percona|redis|elastic|docker|grafana|microsoft|gitlab|nodesource|haproxy|varnish-software|rabbitmq|broadcom|jenkins-ci|zabbix)\.(com|org|co|io)>`)
)

// dpkgPackage reads one entry of the database of dpkg; false: it is not installed.
func dpkgPackage(p map[string]string) (c content, ok bool) {
	if s, ok := p["Status"]; p["Package"] == "" || p["Version"] == "" || ok && !strings.HasSuffix(s, " installed") {
		return c, false
	}
	c = content{name: p["Package"], version: p["Version"], source: p["Package"], sourceVersion: p["Version"]}
	if f := dpkgSource.FindStringSubmatch(p["Source"]); f != nil {
		if c.source = f[1]; f[2] != "" {
			c.sourceVersion = f[2]
		}
	}
	c.foreign = dpkgOthers.MatchString(c.version) || dpkgMakers.MatchString(p["Maintainer"])
	return c, true
}

// dpkgStatus shortens the database of dpkg to what is installed.
func dpkgStatus(archive string) string {
	b := strings.Builder{}
	stanzas(untar(archive), func(p map[string]string) {
		if c, ok := dpkgPackage(p); ok {
			b.WriteString(c.line())
		}
	})
	return b.String()
}

func apkPackage(p map[string]string) (c content, ok bool) {
	if p["P"] == "" || p["V"] == "" {
		return c, false
	}
	c = content{name: p["P"], version: p["V"], source: p["P"], sourceVersion: p["V"], foreign: strings.Contains(p["m"], "nginx-packaging@")}
	if p["o"] != "" {
		c.source = p["o"]
	}
	return c, true
}

func apkInstalled(archive string) string {
	b := strings.Builder{}
	stanzas(untar(archive), func(p map[string]string) {
		if c, ok := apkPackage(p); ok {
			b.WriteString(c.line())
		}
	})
	return b.String()
}

// officialImage: images of Docker Hub without a person or company in front
// say in their name which program they are for, and which version.
var officialImage = regexp.MustCompile(`^(?:docker\.io/)?(?:library/)?([a-z0-9-]+)(?::(\d+(?:\.\d+)*)?[^@]*)?(?:@.*)?$`)

var officialPrograms = map[string]string{"httpd": "Apache HTTP Server", "nginx": "nginx", "tomcat": "Apache Tomcat", "caddy": "Caddy", "haproxy": "HAProxy", "varnish": "Varnish", "traefik": "Traefik",
	"php": "PHP", "mariadb": "MariaDB", "mysql": "MySQL", "postgres": "PostgreSQL", "redis": "Redis", "valkey": "Valkey", "memcached": "Memcached", "mongo": "MongoDB",
	"elasticsearch": "Elasticsearch", "rabbitmq": "RabbitMQ", "node": "Node.js"}

func official(image string) (name, version string) {
	if f := officialImage.FindStringSubmatch(image); f != nil {
		return officialPrograms[f[1]], f[2]
	}
	return "", ""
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
	if d.policy == "" { // Podman
		r["restart_policy"] = "no"
	}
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
	rows, programs, inside := []Row{}, []Row{}, []Row{}
	complete := true
	for _, e := range []struct {
		engine, pre string
		lists       []string
	}{{"docker", "", []string{"docker", "docker_root"}}, {"podman", "podman_", []string{"podman_root"}}} {
		there, exists := out[e.engine+"_there"]
		if !exists || e.engine == "docker" && notDocker(there) {
			continue
		}
		ids, status, ok := listed(out, e.lists...)
		if !ok {
			complete = false
			continue
		}
		both := func(id string) string { return out[e.pre+id] + "\n" + out[e.pre+id+"_root"] }
		about, digests, seen := labels(both("labels")), digestsOf(both("images"), both("pulled")), map[string]Row{}
		for l := range strings.Lines(both("details")) {
			if d, ok := readDetails(l); ok && seen[d.id] == nil && status[d.id] != "" {
				r := d.row(e.engine, status[d.id])
				r["project"], r["service"], r["image_version"] = about[d.id][0], about[d.id][1], about[d.id][2]
				r["image_digests"] = digests[r["image_id"].(string)]
				seen[d.id] = r
			}
		}
		if len(ids) > 0 && len(seen) == 0 { // e.g. sudo allows the list and nothing else
			complete = false
			continue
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
			rows = append(rows, r)
			os := keyValues(file["os"][id])
			r["os_name"], r["os_id"], r["os_version"] = os["PRETTY_NAME"], os["ID"], os["VERSION_ID"]
			label := boxLabel(r)
			packages, foreign := []installed{}, map[string]bool{}
			for _, f := range []string{"dpkg", "dpkg_parts", "apk"} {
				for _, p := range readContents(file[f][id]) {
					packages = append(packages, installed{p.name, p.version})
					foreign[p.version] = foreign[p.version] || p.foreign
					if p.foreign { // the lists of the distribution say nothing about it
						p.source = ""
					}
					inside = append(inside, Row{"container": label, "name": p.name, "version": p.version, "source": p.source, "source_version": p.sourceVersion})
				}
			}
			has := map[string]bool{}
			for _, p := range known(packages, true, nil, false, nil) {
				from := "package"
				for _, version := range strings.Split(p["version"].(string), ", ") {
					if foreign[version] {
						from = "other"
					}
				}
				has[p["name"].(string)] = true
				programs = append(programs, Row{"container": label, "name": p["name"], "version": p["version"], "source": from})
			}
			if name, version := official(r["image"].(string)); name != "" && !has[name] {
				programs = append(programs, Row{"container": label, "name": name, "version": version, "source": "other"})
			}
			if len(packages) > 0 { // e.g. an image with rpm or without packages: not known, not none
				r["packages"] = int64(len(packages))
			}
		}
	}
	if complete {
		slices.SortFunc(rows, func(a, b Row) int { return strings.Compare(a["name"].(string), b["name"].(string)) })
		v["containers"], v["programs"], v["contents"] = rows, programs, inside
	}
	return v
}
