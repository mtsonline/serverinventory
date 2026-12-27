package sshtest

import (
	"crypto/ed25519"
	"crypto/md5" // #nosec G501 -- wordpress.org publishes MD5
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"maps"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
)

// Shop is what a played host has behind its nginx: a WordPress with a
// certificate at shop.example.com and an application at app.example.com.
type Shop struct {
	Until time.Time         // end of the certificate
	Files map[string]string // of WordPress, by name
	Gone  bool              // app.example.com is no longer there
	Lock  bool              // a part of the configuration is not readable
}

// NewShop has everything in order for a year.
func NewShop() *Shop {
	return &Shop{Until: time.Now().AddDate(1, 0, 0), Files: Published()}
}

// Published are the files of the played WordPress 6.8.1.
func Published() map[string]string {
	return map[string]string{"wp-login.php": "login", "index.php": "index", "wp-includes/version.php": "version", "wp-admin/about.php": "about"}
}

const root = "/srv/www/shop"

// Answer finds the answer to a command about websites; set it as Host.More.
func (s *Shop) Answer(line string) (Answer, bool) {
	has := func(l ...string) bool {
		return !slices.ContainsFunc(l, func(x string) bool { return !strings.Contains(line, x) })
	}
	switch {
	case line == "ps -eo pid=,comm=":
		return Answer{Out: "  1 systemd\n 20 nginx\n 21 sshd\n"}, true
	case has("grep -RHE", "/etc/nginx"):
		out := ""
		conf := "server {\n  listen 80;\n  server_name shop.example.com;\n  return 301 https://$host$request_uri;\n}\nserver {\n  listen 443 ssl;\n  server_name shop.example.com www.shop.example.com;\n" +
			"  root " + root + ";\n  ssl_certificate /etc/ssl/shop.pem;\n}\n"
		if !s.Gone {
			conf += "server {\n  listen 80;\n  server_name app.example.com;\n  proxy_pass http://127.0.0.1:3000;\n}\n"
		}
		for l := range strings.Lines("include /etc/nginx/conf.d/*.conf;\n") {
			out += "/etc/nginx/nginx.conf:" + l
		}
		for l := range strings.Lines(conf) {
			out += "/etc/nginx/conf.d/shop.conf:" + l
		}
		if s.Lock {
			return Answer{Out: out, Err: "grep: /etc/nginx/conf.d/app.conf: Permission denied\n", Exit: 2}, true
		}
		return Answer{Out: out}, true
	case has("ls -1pa /dev/null", root):
		return Answer{Out: "/dev/null\n\n" + root + ":\n./\n../\nindex.php\nwp-admin/\nwp-content/\nwp-includes/\nwp-login.php\n"}, true
	case has("grep -HoE", root+"/wp-includes/version.php"):
		return Answer{Out: root + "/wp-includes/version.php:wp_version = '6.8.1'\n"}, true
	case has("BEGIN CERT", "/etc/ssl/shop.pem"):
		return Answer{Out: s.certificate()}, true
	case has("md5sum", root):
		out := ""
		for _, f := range slices.Sorted(maps.Keys(s.Files)) {
			out += sum(s.Files[f]) + "  " + root + "/" + f + "\n"
		}
		return Answer{Out: out}, true
	case has("Plugin Name", root):
		return Answer{Out: root + "/wp-content/plugins/akismet/akismet.php: * Plugin Name: Akismet\n" + root + "/wp-content/plugins/akismet/akismet.php: * Version: 5.4\n" +
			root + "/wp-content/plugins/own-shop/own-shop.php: * Plugin Name: Own shop\n" + root + "/wp-content/plugins/own-shop/own-shop.php: * Version: 1.0\n"}, true
	}
	return Answer{}, false
}

func sum(s string) string {
	b := md5.Sum([]byte(s)) // #nosec G401 -- wordpress.org publishes MD5
	return hex.EncodeToString(b[:])
}

func (s *Shop) certificate() string {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Example CA", Organization: []string{"Example"}}, NotAfter: s.Until, DNSNames: []string{"shop.example.com", "www.shop.example.com"}}
	der, err := x509.CreateCertificate(rand.Reader, c, c, pub, key)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// Internet plays endoflife.date, api.wordpress.org, OSV and Docker Hub.
func Internet() http.Handler {
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	type o = map[string]any
	mux.HandleFunc("GET /api/v1/products/full/", func(w http.ResponseWriter, _ *http.Request) {
		day := func(days int) string { return time.Now().AddDate(0, 0, days).Format(time.DateOnly) }
		answer(w, o{"result": []o{
			{"name": "wordpress", "releases": []o{{"name": "6.9", "isEol": false, "eolFrom": nil, "latest": o{"name": "6.9.1"}}, {"name": "6.8", "isEol": true, "eolFrom": day(-30), "latest": o{"name": "6.8.3"}}}},
			{"name": "debian", "releases": []o{{"name": "13", "isEol": false, "eolFrom": day(900), "latest": o{"name": "13.2"}}}},
			{"name": "of-no-interest", "releases": []o{{"name": "1"}}},
		}})
	})
	mux.HandleFunc("GET /core/checksums/1.0/", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("version") != "6.8.1" || r.FormValue("locale") != "en_US" {
			answer(w, o{"checksums": false})
			return
		}
		sums := map[string]string{}
		for f, s := range Published() {
			sums[f] = sum(s)
		}
		answer(w, o{"checksums": sums})
	})
	mux.HandleFunc("GET /plugins/info/1.2/", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("request[slug]") != "akismet" {
			w.WriteHeader(http.StatusNotFound)
			answer(w, o{"error": "Plugin not found."})
			return
		}
		answer(w, o{"slug": "akismet", "version": "5.5"})
	})
	registry(mux)
	return mux
}
