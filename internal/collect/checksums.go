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
