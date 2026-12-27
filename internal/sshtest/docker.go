package sshtest

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Box is a container of the played Docker.
type Box struct {
	Number, Name, Image, State, Health string
	Policy                             string
	Restarts, Exit                     int
	Privileged                         bool
	Project                            string
	Pinned                             string            // digest the image was loaded with
	Files                              map[string]string // by path; none: an image nobody can look into
}

// Docker plays the command of the same name; set Answer as Host.More.
type Docker struct {
	Boxes  []Box
	Denied *Host // there only root may use it
}

// ImageNow is the digest the played registry delivers for shop/web:2.
var ImageNow = "sha256:" + strings.Repeat("ab", 32)

const (
	debian = "PRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\nVERSION_ID=\"13\"\nID=debian\n"
	dpkg   = "Package: libssl3t64\nStatus: install ok installed\nMaintainer: Debian OpenSSL Team <pkg-openssl-devel@alioth-lists.debian.net>\nSource: openssl\nVersion: 3.5.1-1\n\n" +
		"Package: nginx\nStatus: install ok installed\nMaintainer: NGINX Packaging <nginx-packaging@f5.com>\nVersion: 1.29.8-1~trixie\n"
)

// NewDocker has a website whose image is out of date, a container that
// keeps restarting, and one that nobody can look into.
func NewDocker() *Docker {
	return &Docker{Boxes: []Box{
		{Number: strings.Repeat("a1", 32), Name: "web", Image: "shop/web:2", State: "running", Health: "healthy", Policy: "unless-stopped", Project: "shop", Pinned: "sha256:" + strings.Repeat("cd", 32),
			Files: map[string]string{"/etc/os-release": debian, "/var/lib/dpkg/status": dpkg, "/etc/nginx/nginx.conf": "http {\n  include /etc/nginx/conf.d/*.conf;\n  # secret\n  server {\n    listen 8080;\n    server_name inside.example.com;\n    root /srv;\n  }\n}\n"}},
		{Number: strings.Repeat("b2", 32), Name: "worker", Image: "shop/worker:1", State: "restarting", Policy: "always", Restarts: 12, Exit: 1, Project: "shop",
			Files: map[string]string{"/etc/os-release": "ID=alpine\nPRETTY_NAME=\"Alpine Linux v3.25\"\nVERSION_ID=3.25.1\n", "/lib/apk/db/installed": "P:openssl\nV:3.5.6-r0\no:openssl\n\n"}},
		{Number: strings.Repeat("c3", 32), Name: "tool", Image: "registry.example.com/tool:7", State: "running", Policy: "no", Privileged: true, Pinned: "sha256:" + strings.Repeat("ef", 32)},
	}}
}

// Answer finds the answer to a command about containers.
func (d *Docker) Answer(line string) (Answer, bool) {
	if line == "docker --version" {
		return Answer{Out: "Docker version 29.1.0, build abc\n"}, true
	}
	if !strings.HasPrefix(line, "docker ") {
		return Answer{}, false
	}
	if d.Denied != nil && !d.Denied.AsRoot {
		return Answer{Err: "permission denied while trying to connect to the docker API\n", Exit: 1}, true
	}
	out := strings.Builder{}
	for _, b := range d.Boxes {
		image := strings.Repeat(b.Number[1:2]+b.Number[:1], 32)
		switch {
		case strings.HasPrefix(line, "docker ps "):
			status := map[string]string{"running": "Up 2 hours", "restarting": "Restarting (1) 5 seconds ago", "exited": "Exited (1) 2 hours ago"}[b.State]
			if b.Health != "" {
				status += " (" + b.Health + ")"
			}
			out.WriteString(b.Number + "/" + status + "\n")
		case strings.HasPrefix(line, "docker inspect ") && strings.Contains(line, b.Number) && strings.Contains(line, ".State.Status"):
			ended := "0001-01-01T00:00:00Z"
			if b.State != "running" {
				ended = time.Now().Add(-time.Minute).Format(time.RFC3339)
			}
			row, _ := json.Marshal([]any{b.Number, "/" + b.Name, b.Image, "sha256:" + image, b.State, time.Now().Add(-2 * time.Hour).Format(time.RFC3339), ended, b.Exit, false, b.Restarts, b.Policy, b.Privileged, "bridge", "",
				[]any{map[string]any{"Type": "volume", "Name": b.Name + "-data", "Destination": "/data", "RW": true}}, map[string]any{"8080/tcp": []any{map[string]string{"HostIp": "127.0.0.1", "HostPort": "8080"}}}})
			out.Write(append(row, '\n'))
		case strings.HasPrefix(line, "docker inspect ") && strings.Contains(line, b.Number):
			_, _ = fmt.Fprintf(&out, "%q %q %q \"\"\n", b.Number, b.Project, b.Name)
		case strings.HasPrefix(line, "docker image inspect ") && strings.Contains(line, ".Identity"): // older than that
			return Answer{Err: "template: :1:22: map has no entry for key Identity\n", Exit: 1}, true
		case strings.HasPrefix(line, "docker image inspect ") && strings.Contains(line, image):
			name, _, _ := strings.Cut(b.Image, ":")
			if b.Pinned == "" {
				_, _ = fmt.Fprintf(&out, "%q []\n", "sha256:"+image)
			} else {
				_, _ = fmt.Fprintf(&out, "%q [%q]\n", "sha256:"+image, name+"@"+b.Pinned)
			}
		case strings.HasPrefix(line, "docker cp -L "+b.Number+":"):
			path, _, _ := strings.Cut(strings.TrimPrefix(line, "docker cp -L "+b.Number+":"), " ")
			text, there := b.Files[path]
			if !there {
				return Answer{Err: "Error response from daemon: Could not find the file " + path + " in container " + b.Number + "\n", Exit: 1}, true
			}
			t := tar.NewWriter(&out)
			_ = t.WriteHeader(&tar.Header{Name: path[strings.LastIndexByte(path, '/')+1:], Mode: 0o644, Size: int64(len(text))})
			_, _ = t.Write([]byte(text))
			_ = t.Close()
		}
	}
	return Answer{Out: out.String()}, true
}

// flawed plays the lists of OSV: one flaw with a correction, one without,
// and one that is corrected already.
func flawed(distribution string) []byte {
	entry := func(id string, affected ...any) map[string]any { return map[string]any{"id": id, "affected": affected} }
	in := func(system, pkg string, events ...any) map[string]any {
		return map[string]any{"package": map[string]string{"name": pkg, "ecosystem": system}, "ranges": []any{map[string]any{"type": "ECOSYSTEM", "events": events}}}
	}
	from, to := map[string]string{"introduced": "0"}, func(v string) map[string]string { return map[string]string{"fixed": v} }
	list := []map[string]any{
		entry("DEBIAN-CVE-2099-0001", in("Debian:13", "openssl", from, to("3.5.1-1+deb13u1")), in("Debian:12", "openssl", from, to("9"))),
		entry("DEBIAN-CVE-2099-0002", in("Debian:13", "openssl", from)),
		entry("DEBIAN-CVE-2099-0003", in("Debian:13", "openssl", from, to("3.0.0-1"))),
		entry("DEBIAN-CVE-2099-0004", in("Debian:13", "nginx", from, to("9:1"))), // the one inside is not from Debian
	}
	if distribution == "Alpine" {
		list = []map[string]any{entry("ALPINE-CVE-2099-0001", in("Alpine:v3.25", "openssl", from, to("3.5.4-r0")))}
	}
	b := bytes.Buffer{}
	z := zip.NewWriter(&b)
	for _, e := range list {
		w, _ := z.Create(e["id"].(string) + ".json")
		_ = json.NewEncoder(w).Encode(e)
	}
	_ = z.Close()
	return b.Bytes()
}

// registry plays OSV and Docker Hub.
func registry(mux *http.ServeMux) {
	for _, d := range []string{"Debian", "Alpine"} {
		list := flawed(d)
		mux.HandleFunc("GET /"+d+"/all.zip", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("ETag", `"1"`)
			http.ServeContent(w, r, "all.zip", time.Time{}, bytes.NewReader(list))
		})
	}
	mux.HandleFunc("GET /token", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "for " + r.FormValue("scope")})
	})
	mux.HandleFunc("GET /v2/{owner}/{name}/manifests/{tag}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("owner") + "/" + r.PathValue("name")
		switch {
		case r.Header.Get("Authorization") != "Bearer for repository:"+name+":pull":
			w.Header().Set("WWW-Authenticate", `Bearer realm="http://`+r.Host+`/token",service="registry"`)
			w.WriteHeader(http.StatusUnauthorized)
		case name+":"+r.PathValue("tag") == "shop/web:2":
			w.Header().Set("Docker-Content-Digest", ImageNow)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}
