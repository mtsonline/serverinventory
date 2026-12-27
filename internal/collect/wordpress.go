package collect

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"math/rand/v2"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

//go:embed modules/wordpress.json
var wordpressManifest []byte

// installs are the folders with WordPress, in a new order every time: should
// the time not be enough for all, it is the turn of others the next day.
func installs(env Env) []string {
	list := []string{}
	rows, _ := env.Found["web"]["sites"].([]Row)
	for _, r := range rows {
		if dir, _ := r["directory"].(string); r["kind"] == "wordpress" && !slices.Contains(list, dir) {
			list = append(list, dir)
		}
	}
	return list
}

var wordpressLists = Lists{"installs": func(_ map[string]string, env Env) []string {
	list := installs(env)
	rand.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] }) // #nosec G404 -- no secret
	return list
}}

// edition is version and language of an installation.
type edition struct{ version, locale string }

func editions(out map[string]string) map[string]edition {
	_, lines := files(out["versions_root"], out["versions"])
	list := map[string]edition{}
	for f, ll := range lines {
		e := edition{locale: "en_US"}
		for _, l := range ll {
			q := quoted.FindStringSubmatch(l)
			if q == nil {
				continue
			}
			if strings.HasPrefix(l, "wp_version") {
				e.version = q[1]
			} else {
				e.locale = q[1]
			}
		}
		if dir, ok := strings.CutSuffix(f, "/wp-includes/version.php"); ok && wpVersion.MatchString(e.version) && wpLocale.MatchString(e.locale) {
			list[dir] = e
		}
	}
	return list
}

var (
	wpVersion = regexp.MustCompile(`^\d+(\.\d+){1,3}$`) // a release; for others there are no checksums
	wpLocale  = regexp.MustCompile(`^[a-z]{2,3}(_[A-Z]{2})?(_[a-z0-9]+)?$`)
	md5Line   = regexp.MustCompile(`^\\?([0-9a-f]{32}) [ *](/.+)$`)
)

// wordpressDigest compares the core files while they come in: only what is
// different has to be kept.
var wordpressDigest = map[string]func(map[string]string, Env, string, string, bool) string{"core": compareCore, "core_root": compareCore}

func compareCore(out map[string]string, env Env, dir, text string, complete bool) string {
	e, ok := editions(out)[dir]
	if !ok {
		return ""
	}
	sums := env.Sums(e.version, e.locale)
	if len(sums) == 0 {
		return ""
	}
	seen, b := map[string]bool{}, strings.Builder{}
	for l := range strings.Lines(text) {
		f := md5Line.FindStringSubmatch(strings.TrimRight(l, "\r\n"))
		if f == nil {
			continue
		}
		name, ok := strings.CutPrefix(f[2], dir+"/")
		if !ok || !coreFile(name) {
			continue
		}
		seen[name] = true
		switch want := sums[name]; {
		case want == "":
			b.WriteString("extra " + name + "\n")
		case want != f[1]:
			b.WriteString("changed " + name + "\n")
		}
	}
	if !complete { // what could not be read is not missing, and the rest proves nothing
		return "partly " + strconv.Itoa(len(seen)) + "\n" + b.String()
	}
	for name := range sums {
		if coreFile(name) && !seen[name] {
			b.WriteString("missing " + name + "\n")
		}
	}
	return "compared " + strconv.Itoa(len(seen)) + "\n" + b.String()
}

// coreFile: one of those that are compared. Everything in wp-content belongs
// to the website.
func coreFile(name string) bool {
	return strings.HasPrefix(name, "wp-admin/") || strings.HasPrefix(name, "wp-includes/") || slices.Contains(rootFiles, name)
}

// rootFiles of WordPress, as they stand in the command. wp-config.php is not
// among them: it has passwords.
var rootFiles = []string{"index.php", "wp-activate.php", "wp-blog-header.php", "wp-comments-post.php", "wp-cron.php", "wp-links-opml.php", "wp-load.php",
	"wp-login.php", "wp-mail.php", "wp-settings.php", "wp-signup.php", "wp-trackback.php", "xmlrpc.php"}

const maxFindings = 100 // changed files listed for one installation

func parseWordPress(out map[string]string, env Env) Values {
	v := Values{}
	dirs := installs(env)
	slices.Sort(dirs)
	known := editions(out)
	core, extensions := blocks(out["core"]), blocks(out["extensions"])
	for dir, text := range blocks(out["core_root"]) {
		core[dir] = text
	}
	for dir, text := range blocks(out["extensions_root"]) {
		extensions[dir] = text
	}
	list, changed, plugins := []Row{}, []Row{}, []Row{}
	for _, dir := range dirs {
		e := known[dir]
		row := Row{"directory": dir, "version": e.version, "locale": e.locale, "core": "unknown"}
		found := []Row{}
		for l := range strings.Lines(core[dir]) {
			what, name, _ := strings.Cut(strings.TrimSpace(l), " ")
			if what == "compared" || what == "partly" {
				if n, ok := number(name); ok && n > 0 {
					row["compared"] = n
					if what == "compared" {
						row["core"] = "ok"
					}
				}
				continue
			}
			found = append(found, Row{"directory": dir, "file": name, "change": what})
		}
		if len(found) > 0 {
			row["core"] = "changed"
			slices.SortFunc(found, func(a, b Row) int { return strings.Compare(a["file"].(string), b["file"].(string)) })
			changed = append(changed, found[:min(len(found), maxFindings)]...)
		}
		list = append(list, row)
		plugins = append(plugins, extensionsOf(dir, extensions[dir])...)
	}
	if _, ok := env.Found["web"]["sites"]; ok {
		v["installs"], v["files"], v["extensions"] = list, changed, plugins
	}
	return v
}

var header = regexp.MustCompile(`(?i)^[^:]*?(Plugin Name|Theme Name|Version):\s*(.*)$`)

// extensionsOf reads the headers of plugins and themes as WordPress does:
// the first of each kind in a file counts.
func extensionsOf(dir, text string) []Row {
	order, lines := files(text)
	slices.Sort(order)
	rows, seen := []Row{}, map[string]bool{}
	for _, f := range order {
		head := map[string]string{}
		for _, l := range lines[f] {
			if h := header.FindStringSubmatch(l); h != nil {
				if k := strings.ToLower(h[1]); head[k] == "" {
					head[k] = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(h[2]), "*/"))
				}
			}
		}
		rest, ok := strings.CutPrefix(f, dir+"/wp-content/")
		if !ok {
			continue
		}
		kind, rest, _ := strings.Cut(rest, "/")
		name, slug := head["plugin name"], path.Dir(rest)
		if kind = strings.TrimSuffix(kind, "s"); kind == "theme" {
			name = head["theme name"]
			if path.Base(rest) != "style.css" {
				continue
			}
		} else if !strings.HasSuffix(f, ".php") {
			continue
		}
		if slug == "." {
			slug = strings.TrimSuffix(rest, ".php")
		}
		if name == "" || seen[kind+slug] {
			continue
		}
		seen[kind+slug] = true
		rows = append(rows, Row{"directory": dir, "kind": kind, "name": name, "slug": slug, "version": head["version"]})
	}
	return rows
}

// checksums returns the official checksums of a WordPress version. The
// collector does not go to the internet: it asks the web part for them and
// waits a moment.
func (c *Collector) checksums(ctx context.Context, version, locale string) map[string]string {
	if !wpVersion.MatchString(version) || !wpLocale.MatchString(locale) {
		return nil
	}
	key := version + " " + locale
	c.sumsMu.Lock()
	defer c.sumsMu.Unlock()
	if s, ok := c.sums[key]; ok {
		return s
	}
	if at, ok := c.noSums[key]; ok && time.Since(at) < 10*time.Minute {
		return nil
	}
	end := time.Now().Add(sumsTime)
	for {
		var raw []byte
		var failed, on bool
		err := c.Pool.QueryRow(ctx, `WITH new AS (INSERT INTO wordpress_checksums (version, locale) SELECT $1, $2 WHERE (SELECT online_versions FROM settings) ON CONFLICT DO NOTHING)
			SELECT w.files, w.tried_at IS NOT NULL AND w.files IS NULL, s.online_versions FROM settings s LEFT JOIN wordpress_checksums w ON w.version=$1 AND w.locale=$2`, version, locale).Scan(&raw, &failed, &on)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			if ctx.Err() == nil {
				slog.Error("read WordPress checksums", "err", err)
			}
			return nil
		}
		if raw != nil {
			sums := map[string]string{}
			if err := json.Unmarshal(raw, &sums); err != nil {
				return nil
			}
			if len(c.sums) >= 20 || c.sums == nil {
				c.sums = map[string]map[string]string{}
			}
			c.sums[key] = sums
			return sums
		}
		if failed || !on || time.Now().After(end) {
			if c.noSums == nil {
				c.noSums = map[string]time.Time{}
			}
			c.noSums[key] = time.Now()
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(500 * time.Millisecond):
		}
	}
}

const sumsTime = 20 * time.Second
