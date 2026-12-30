package collect

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/probe"
)

const sumsTime = 20 * time.Second

// checksums returns the official checksums of a WordPress version. The
// collector does not go to the internet: it asks the web part for them and
// waits a moment.
func (c *Collector) checksums(ctx context.Context, version, locale string) map[string]string {
	if !probe.WordPressRelease(version, locale) {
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
		sums, wait, err := Checksums(ctx, c.Pool, version, locale)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("read WordPress checksums", "err", err)
			}
			return nil
		}
		if sums != nil {
			if len(c.sums) >= 20 || c.sums == nil {
				c.sums = map[string]map[string]string{}
			}
			c.sums[key] = sums
			return sums
		}
		if !wait || time.Now().After(end) {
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

// Checksums reads them from the database, or asks the part that gets them
// from the internet. wait: they may come soon.
func Checksums(ctx context.Context, pool *pgxpool.Pool, version, locale string) (sums map[string]string, wait bool, err error) {
	var raw []byte
	var failed, on bool
	err = pool.QueryRow(ctx, `WITH new AS (INSERT INTO wordpress_checksums (version, locale) SELECT $1, $2 WHERE (SELECT online_versions FROM settings) ON CONFLICT DO NOTHING)
		SELECT w.files, coalesce(w.failed, false), s.online_versions FROM settings s LEFT JOIN wordpress_checksums w ON w.version=$1 AND w.locale=$2`, version, locale).Scan(&raw, &failed, &on)
	if err != nil {
		return nil, false, err
	}
	if raw != nil {
		return sums, false, json.Unmarshal(raw, &sums)
	}
	return nil, !failed && on, nil
}

// plugins is the same for the checksums of plugins of wordpress.org.
func (c *Collector) plugins(ctx context.Context) func([]probe.Plugin) map[probe.Plugin]probe.PluginFiles {
	most := c.PluginTime
	if most == 0 {
		most = sumsTime
	}
	return probe.WaitForPlugins(ctx, most, func(p probe.Plugin) (probe.PluginFiles, bool, error) {
		files, wait, err := PluginChecksums(ctx, c.Pool, p)
		if err != nil && ctx.Err() == nil {
			slog.Error("read checksums of a WordPress plugin", "err", err)
		}
		return files, wait, err
	})
}

// PluginChecksums reads them from the database, or asks the part that gets
// them from the internet. wait: they may come soon.
func PluginChecksums(ctx context.Context, pool *pgxpool.Pool, p probe.Plugin) (files probe.PluginFiles, wait bool, err error) {
	if !p.Released() {
		return nil, false, nil
	}
	var raw []byte
	var settled, on bool
	err = pool.QueryRow(ctx, `WITH new AS (INSERT INTO wordpress_plugin_sums (slug, version) SELECT $1, $2 WHERE (SELECT online_plugins FROM settings) ON CONFLICT DO NOTHING)
		SELECT w.files, coalesce(w.failed OR w.known IS NOT NULL, false), s.online_plugins FROM settings s LEFT JOIN wordpress_plugin_sums w ON w.slug=$1 AND w.version=$2`, p.Slug, p.Version).Scan(&raw, &settled, &on)
	if err != nil {
		return nil, false, err
	}
	if raw != nil {
		return files, false, json.Unmarshal(raw, &files)
	}
	return nil, !settled && on, nil
}
