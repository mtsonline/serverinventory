// Package versions gets from the internet what is known about versions: how
// long they are supported (endoflife.date), what the files of a WordPress
// version look like and which versions of its plugins and themes are current
// (wordpress.org). It asks for whole lists and never tells anybody the name
// or address of a server. For containers it also gets the lists of known flaws
// (OSV) and asks the registries for the current images. Without an answer a version is "unknown", never
// "up to date".
package versions

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Products are the names endoflife.date has for the applications.
var Products = map[string]string{
	"Apache HTTP Server": "apache-http-server", "nginx": "nginx", "Apache Tomcat": "tomcat", "Caddy": "caddy", "HAProxy": "haproxy", "Varnish": "varnish", "Squid": "squid",
	"Traefik": "traefik", "PHP-FPM": "php", "PHP": "php", "MariaDB": "mariadb", "MySQL": "mysql", "PostgreSQL": "postgresql", "Redis": "redis", "Valkey": "valkey", "Memcached": "memcached",
	"MongoDB": "mongodb", "Elasticsearch": "elasticsearch", "OpenSearch": "opensearch", "RabbitMQ": "rabbitmq", "Node.js": "nodejs", "Docker": "docker-engine", "containerd": "containerd",
	"Kubernetes (kubelet)": "kubernetes", "Postfix": "postfix", "Exim": "exim", "Dovecot": "dovecot", "Samba": "samba", "OpenVPN": "openvpn", "Grafana": "grafana",
	"Prometheus": "prometheus", "Zabbix-Agent": "zabbix", "Zabbix-Server": "zabbix", "GitLab": "gitlab", "Jenkins": "jenkins",
	"WordPress": "wordpress", "Joomla": "joomla", "Drupal": "drupal", "TYPO3": "typo3", "Nextcloud": "nextcloud", "MediaWiki": "mediawiki", "Moodle": "moodle",
}

// Systems are its names for operating systems, by the ID of /etc/os-release.
var Systems = map[string]string{
	"debian": "debian", "ubuntu": "ubuntu", "rocky": "rocky-linux", "almalinux": "almalinux", "rhel": "rhel", "fedora": "fedora", "ol": "oracle-linux", "amzn": "amazon-linux",
	"opensuse-leap": "opensuse", "sles": "sles", "alpine": "alpine-linux", "devuan": "devuan", "raspbian": "debian", "linuxmint": "linuxmint", "freebsd": "freebsd",
	"openbsd": "openbsd", "windows-server": "windows-server", "netbsd": "netbsd", "nixos": "nixos",
}

// System finds the product of an operating system.
func System(id, name string) string {
	if id == "centos" {
		if regexp.MustCompile(`(?i)stream`).MatchString(name) {
			return "centos-stream"
		}
		return "centos"
	}
	return Systems[id]
}

// Service gets the lists.
type Service struct {
	Pool   *pgxpool.Pool
	Client *http.Client
	// EndOfLife and WordPress are the addresses of the sources.
	EndOfLife, WordPress, OSV string
	// Downloads is where wordpress.org has the checksums of the plugins.
	Downloads string
	// DockerHub is a mirror to ask instead; "": none.
	DockerHub string
	// Every is the pause between two looks for work; 0: 2 seconds.
	Every time.Duration
}

// New returns the service with the real sources.
func New(pool *pgxpool.Pool) *Service {
	return &Service{Pool: pool, Client: &http.Client{Timeout: time.Minute}, EndOfLife: "https://endoflife.date", WordPress: "https://api.wordpress.org", Downloads: "https://downloads.wordpress.org", OSV: "https://osv-vulnerabilities.storage.googleapis.com"}
}

// Run keeps the lists up to date until ctx ends.
func (s *Service) Run(ctx context.Context) {
	every := s.Every
	if every == 0 {
		every = 2 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := s.Work(ctx); err != nil && ctx.Err() == nil {
			slog.Error("version lists", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Work does what is due. An error is one of the database: what goes wrong
// outside is written down and tried again later.
func (s *Service) Work(ctx context.Context) error {
	var versions, plugins, images, flaws bool
	if err := s.Pool.QueryRow(ctx, `SELECT online_versions, online_plugins, online_images, online_flaws FROM settings`).Scan(&versions, &plugins, &images, &flaws); err != nil {
		return err
	}
	if versions {
		if err := s.checksums(ctx); err != nil {
			return err
		}
		if err := s.list(ctx, "endoflife", s.releases); err != nil {
			return err
		}
	}
	if plugins {
		if err := s.pluginSums(ctx); err != nil {
			return err
		}
		if err := s.extensions(ctx); err != nil {
			return err
		}
	}
	if images {
		if err := s.images(ctx); err != nil {
			return err
		}
	}
	if flaws {
		if err := s.list(ctx, wordpressList, s.wordpressFlaws); err != nil {
			return err
		}
		for _, id := range lists {
			if err := s.list(ctx, id, func(ctx context.Context) error { return s.flaws(ctx, id) }); err != nil {
				return err
			}
		}
		return s.match(ctx)
	}
	return nil
}

const (
	fresh = "interval '24 hours'"
	again = "interval '1 hour'" // after a failure
)

// list runs get when the list is due and notes how it went.
func (s *Service) list(ctx context.Context, id string, get func(ctx context.Context) error) error {
	var due bool
	err := s.Pool.QueryRow(ctx, `UPDATE version_lists SET tried_at=now() WHERE id=$1 AND (tried_at IS NULL OR tried_at < now() - CASE WHEN error='' THEN `+fresh+` ELSE `+again+` END) RETURNING true`, id).Scan(&due)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	text := ""
	if err := get(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		slog.Warn("version list", "list", id, "err", err)
		text = "failed"
	}
	_, err = s.Pool.Exec(ctx, `UPDATE version_lists SET error=$2, fetched_at=CASE WHEN $2='' THEN now() ELSE fetched_at END WHERE id=$1`, id, text)
	return err
}

var errUnknown = errors.New("not known there")

// get reads JSON from a source.
func (s *Service) get(ctx context.Context, address string, limit int64, v any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "serverinventory")
	req.Header.Set("Accept", "application/json")
	res, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode == http.StatusNotFound {
		return errUnknown
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(b)) > limit {
		return errors.New("the answer is too large")
	}
	return json.Unmarshal(b, v)
}

type release struct {
	Name   string `json:"name"`
	IsEOL  *bool  `json:"isEol"`
	From   string `json:"eolFrom"`
	Latest *struct {
		Name string `json:"name"`
	} `json:"latest"`
}

// releases loads how long everything is supported.
func (s *Service) releases(ctx context.Context) error {
	var in struct {
		Result []struct {
			Name     string    `json:"name"`
			Releases []release `json:"releases"`
		} `json:"result"`
	}
	if err := s.get(ctx, s.EndOfLife+"/api/v1/products/full/", 50<<20, &in); err != nil {
		return err
	}
	wanted := map[string]bool{"centos": true, "centos-stream": true}
	for _, m := range []map[string]string{Products, Systems} {
		for _, p := range m {
			wanted[p] = true
		}
	}
	rows := [][]any{}
	have := map[string]bool{}
	for _, p := range in.Result {
		if !wanted[p.Name] {
			continue
		}
		for i, r := range p.Releases {
			if r.Name == "" || len(r.Name) > 100 || have[p.Name+" "+r.Name] {
				continue
			}
			have[p.Name+" "+r.Name] = true
			var ends *time.Time
			if t, err := time.Parse(time.DateOnly, r.From); err == nil {
				ends = &t
			}
			latest := ""
			if r.Latest != nil && len(r.Latest.Name) <= 100 {
				latest = r.Latest.Name
			}
			rows = append(rows, []any{p.Name, r.Name, i, r.IsEOL, ends, latest})
		}
	}
	if len(rows) == 0 { // an empty answer must not wipe what is known
		return errors.New("no releases in the answer")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM product_releases`); err != nil {
			return err
		}
		_, err := tx.CopyFrom(ctx, pgx.Identifier{"product_releases"}, []string{"product", "release", "position", "ended", "ends_on", "latest"}, pgx.CopyFromRows(rows))
		return err
	})
}

var md5 = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checksums gets the checksums the collector has asked for.
func (s *Service) checksums(ctx context.Context) error {
	for {
		var version, locale string
		err := s.Pool.QueryRow(ctx, `UPDATE wordpress_checksums SET tried_at=now(), failed=false WHERE (version, locale) = (SELECT version, locale FROM wordpress_checksums
			WHERE files IS NULL AND (tried_at IS NULL OR tried_at < now() - `+again+`) ORDER BY asked_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING version, locale`).Scan(&version, &locale)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		files, err := s.sums(ctx, version, locale)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			slog.Warn("WordPress checksums", "version", version, "locale", locale, "err", err)
			if _, err := s.Pool.Exec(ctx, `UPDATE wordpress_checksums SET failed=true WHERE version=$1 AND locale=$2`, version, locale); err != nil {
				return err
			}
			continue
		}
		if _, err := s.Pool.Exec(ctx, `UPDATE wordpress_checksums SET files=$3 WHERE version=$1 AND locale=$2`, version, locale, files); err != nil {
			return err
		}
	}
}

func (s *Service) sums(ctx context.Context, version, locale string) (map[string]string, error) {
	var in struct {
		Checksums json.RawMessage `json:"checksums"` // false: not known
	}
	if err := s.get(ctx, s.WordPress+"/core/checksums/1.0/?"+url.Values{"version": {version}, "locale": {locale}}.Encode(), 5<<20, &in); err != nil {
		return nil, err
	}
	files := map[string]string{}
	if json.Unmarshal(in.Checksums, &files) != nil || files["wp-includes/version.php"] == "" || files["wp-login.php"] == "" {
		return nil, errUnknown
	}
	for name, sum := range files {
		if !md5.MatchString(sum) || len(name) > 500 {
			return nil, errors.New("unexpected answer")
		}
	}
	return files, nil
}

// pluginSums gets the checksums of plugins the checks have asked for. Those
// that wordpress.org does not have are asked for again after a week.
func (s *Service) pluginSums(ctx context.Context) error {
	for range 100 {
		var slug, version string
		err := s.Pool.QueryRow(ctx, `UPDATE wordpress_plugin_sums SET tried_at=now(), failed=false WHERE (slug, version) = (SELECT slug, version FROM wordpress_plugin_sums
			WHERE files IS NULL AND (tried_at IS NULL OR tried_at < now() - CASE WHEN known IS NULL THEN `+again+` ELSE interval '7 days' END) ORDER BY asked_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING slug, version`).Scan(&slug, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		files, err := s.pluginFiles(ctx, slug, version)
		switch {
		case err == nil:
			_, err = s.Pool.Exec(ctx, `UPDATE wordpress_plugin_sums SET files=$3, known=true WHERE slug=$1 AND version=$2`, slug, version, files)
		case errors.Is(err, errUnknown):
			_, err = s.Pool.Exec(ctx, `UPDATE wordpress_plugin_sums SET known=false WHERE slug=$1 AND version=$2`, slug, version)
		case ctx.Err() != nil:
			return nil
		default:
			slog.Warn("checksums of a WordPress plugin", "plugin", slug, "version", version, "err", err)
			// all others would fail, too: they come again in an hour
			_, err = s.Pool.Exec(ctx, `UPDATE wordpress_plugin_sums SET tried_at=now(), failed=true WHERE files IS NULL AND known IS NULL`)
			return err
		}
		if err != nil {
			return err
		}
	}
	return nil
}

var sha256Sum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// oneOrMore is a text or a list of them: a file may have been published twice under one version.
type oneOrMore []string

func (o *oneOrMore) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*o = oneOrMore{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(o))
}

func (s *Service) pluginFiles(ctx context.Context, slug, version string) (map[string][]string, error) {
	var in struct {
		Files map[string]struct {
			SHA256 oneOrMore `json:"sha256"`
		} `json:"files"`
	}
	if err := s.get(ctx, s.Downloads+"/plugin-checksums/"+url.PathEscape(slug)+"/"+url.PathEscape(version)+".json", 20<<20, &in); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for name, f := range in.Files {
		if len(name) > 500 || len(f.SHA256) == 0 || len(f.SHA256) > 20 {
			return nil, errors.New("unexpected answer")
		}
		for _, sum := range f.SHA256 {
			if !sha256Sum.MatchString(sum) {
				return nil, errors.New("unexpected answer")
			}
		}
		out[name] = f.SHA256
	}
	if len(out) == 0 {
		return nil, errUnknown
	}
	return out, nil
}

// extensions asks for the current version of plugins and themes that were
// found, one after the other, each once a day.
func (s *Service) extensions(ctx context.Context) error {
	for range 20 {
		var kind, slug string
		err := s.Pool.QueryRow(ctx, `UPDATE wordpress_extensions SET tried_at=now() WHERE (kind, slug) = (SELECT kind, slug FROM wordpress_extensions
			WHERE tried_at IS NULL OR tried_at < now() - `+fresh+` ORDER BY tried_at NULLS FIRST LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING kind, slug`).Scan(&kind, &slug)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var in struct {
			Slug    string `json:"slug"`
			Version string `json:"version"`
		}
		q := url.Values{"action": {kind + "_information"}, "request[slug]": {slug}, "request[fields][sections]": {"0"}, "request[fields][versions]": {"0"}, "request[fields][reviews]": {"0"}}
		var raw json.RawMessage
		err = s.get(ctx, s.WordPress+"/"+kind+"s/info/1.2/?"+q.Encode(), 5<<20, &raw)
		known := err == nil && json.Unmarshal(raw, &in) == nil && in.Slug == slug && in.Version != "" && len(in.Version) <= 100
		failed := ""
		if err != nil && !errors.Is(err, errUnknown) {
			if ctx.Err() != nil {
				return nil
			}
			failed = "failed"
		}
		if _, err := s.Pool.Exec(ctx, `UPDATE version_lists SET tried_at=now(), error=$1, fetched_at=CASE WHEN $1='' THEN now() ELSE fetched_at END WHERE id='extensions'`, failed); err != nil {
			return err
		}
		if failed != "" { // all others would fail, too: this one again in an hour
			slog.Warn("WordPress extensions", "err", err)
			_, err := s.Pool.Exec(ctx, `UPDATE wordpress_extensions SET tried_at=now() - `+fresh+` + `+again+` WHERE (kind, slug) = ($1, $2) OR tried_at IS NULL OR tried_at < now() - `+fresh, kind, slug)
			return err
		}
		if _, err := s.Pool.Exec(ctx, `UPDATE wordpress_extensions SET known=$3, latest=CASE WHEN $3 THEN $4 ELSE '' END WHERE kind=$1 AND slug=$2`, kind, slug, known, in.Version); err != nil {
			return err
		}
	}
	return nil
}

// Online says what is fetched, and how that goes.
type Online struct {
	Versions   bool       `json:"versions"`
	Plugins    bool       `json:"plugins"`
	Images     bool       `json:"images"`
	Flaws      bool       `json:"flaws"`
	VersionsAt *time.Time `json:"versions_at"`
	PluginsAt  *time.Time `json:"plugins_at"`
	ImagesAt   *time.Time `json:"images_at"`
	FlawsAt    *time.Time `json:"flaws_at"` // when the older of the lists was fetched
	// the last try did not work
	VersionsFailed bool `json:"versions_failed"`
	PluginsFailed  bool `json:"plugins_failed"`
	ImagesFailed   bool `json:"images_failed"`
	FlawsFailed    bool `json:"flaws_failed"`
}

// Permissions of the settings, declared by package connect.
const (
	permView = "connect.view"
	permEdit = "connect.edit"
)

// Online returns the settings.
func (s *Service) Online(ctx context.Context, p *auth.Principal) (*Online, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	if !p.Has(permView) && !p.Has(permEdit) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	var o Online
	err := s.Pool.QueryRow(ctx, `SELECT s.online_versions, s.online_plugins, s.online_images, s.online_flaws, e.fetched_at, w.fetched_at, i.fetched_at, f.fetched_at, e.error <> '', w.error <> '', i.error <> '', f.failed
		FROM settings s, version_lists e, version_lists w, version_lists i,
		(SELECT CASE WHEN count(fetched_at) = count(*) THEN min(fetched_at) END AS fetched_at, bool_or(error <> '') AS failed FROM version_lists WHERE starts_with(id, 'flaws-')) f
		WHERE e.id='endoflife' AND w.id='extensions' AND i.id='images'`).
		Scan(&o.Versions, &o.Plugins, &o.Images, &o.Flaws, &o.VersionsAt, &o.PluginsAt, &o.ImagesAt, &o.FlawsAt, &o.VersionsFailed, &o.PluginsFailed, &o.ImagesFailed, &o.FlawsFailed)
	return &o, err
}

// Choice is what may be fetched.
type Choice struct {
	Versions bool  `json:"versions"`
	Plugins  bool  `json:"plugins"`
	Images   *bool `json:"images,omitempty"` // null: as it is
	Flaws    *bool `json:"flaws,omitempty"`
}

// SaveOnline changes what may be fetched. What is known already stays.
func (s *Service) SaveOnline(ctx context.Context, p *auth.Principal, in Choice) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	if !p.Has(permEdit) {
		return apperr.Forbidden("err.forbidden")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before Choice
		if err := tx.QueryRow(ctx, `SELECT online_versions, online_plugins, online_images, online_flaws FROM settings FOR UPDATE`).Scan(&before.Versions, &before.Plugins, &before.Images, &before.Flaws); err != nil {
			return err
		}
		in.Images, in.Flaws = cmp.Or(in.Images, before.Images), cmp.Or(in.Flaws, before.Flaws)
		if _, err := tx.Exec(ctx, `UPDATE settings SET online_versions=$1, online_plugins=$2, online_images=$3, online_flaws=$4`, in.Versions, in.Plugins, in.Images, in.Flaws); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "online.save", "settings", 0, before, in)
	})
}
