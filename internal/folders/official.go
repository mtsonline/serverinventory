package folders

import (
	"context"
	"encoding/json"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/probe"
)

const pluginFolder = "wp-content/plugins/"

// Official looks again at the folder of a WordPress when more is known about
// its plugins: the check has just read their versions.
func Official(ctx context.Context, pool *pgxpool.Pool, host int64) error {
	return db.Tx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, path, excludes, base, latest FROM host_folders WHERE host_id=$1 AND watched AND automatic AND added + changed + gone > 0 ORDER BY id FOR UPDATE`, host)
		if err != nil {
			return err
		}
		type folder struct {
			id           int64
			watch        probe.Watch
			base, latest []byte
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (folder, error) {
			var f folder
			return f, r.Scan(&f.id, &f.watch.Path, &f.watch.Excludes, &f.base, &f.latest)
		})
		if err != nil {
			return err
		}
		for _, f := range list {
			base, err := unpack(f.base)
			if err != nil {
				return err
			}
			now, err := unpack(f.latest)
			if err != nil {
				return err
			}
			rest, taken, err := official(ctx, tx, host, f.id, f.watch.Path, base, compare(base.without(f.watch), now.without(f.watch)))
			if err != nil {
				return err
			}
			if !taken {
				continue
			}
			raw, err := base.pack()
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE host_folders SET base=$2 WHERE id=$1`, f.id, raw); err != nil {
				return err
			}
			if err := write(ctx, tx, f.id, rest, false); err != nil {
				return err
			}
		}
		return nil
	})
}

// official takes over what an update of a plugin has changed: files that are
// exactly as wordpress.org published them for the installed version, and the
// end of files that version does not have. Everything else stays open. It
// returns what is left and whether base is another one now.
func official(ctx context.Context, tx pgx.Tx, host, id int64, dir string, base state, diff []difference) ([]difference, bool, error) {
	if !slices.ContainsFunc(diff, func(d difference) bool { return strings.HasPrefix(d.Path, pluginFolder) }) {
		return diff, false, nil
	}
	type release struct {
		version string
		files   probe.PluginFiles
		folders map[string]bool
		taken   int
	}
	rows, err := tx.Query(ctx, `SELECT s.slug, s.version, s.files FROM host_results r, jsonb_array_elements(r.data->'extensions') e, wordpress_plugin_sums s
		WHERE r.host_id=$1 AND r.module='wordpress' AND e->>'directory'=$2 AND e->>'kind'='plugin' AND s.slug=e->>'slug' AND s.version=e->>'version' AND s.files IS NOT NULL`, host, dir)
	if err != nil {
		return nil, false, err
	}
	releases := map[string]*release{}
	var slug, version string
	var raw []byte
	if _, err := pgx.ForEachRow(rows, []any{&slug, &version, &raw}, func() error {
		r := &release{version: version, folders: map[string]bool{"": true}}
		if err := json.Unmarshal(raw, &r.files); err != nil {
			return err
		}
		for name := range r.files {
			for d := path.Dir(name); d != "."; d = path.Dir(d) {
				r.folders[d] = true
			}
		}
		releases[slug] = r
		return nil
	}); err != nil {
		return nil, false, err
	}
	rest, paths := []difference{}, []string{}
	for _, d := range diff {
		inside, ok := strings.CutPrefix(d.Path, pluginFolder)
		slug, name, _ := strings.Cut(inside, "/")
		r := releases[slug]
		if !ok || r == nil || !published(d, name, r.files, r.folders) {
			rest = append(rest, d)
			continue
		}
		if d.New != nil {
			base[d.Path] = *d.New
		} else {
			delete(base, d.Path)
		}
		r.taken++
		paths = append(paths, d.Path)
	}
	if len(paths) == 0 {
		return diff, false, nil
	}
	// what a person may have seen already keeps its line; for the rest one for the update is enough
	rows, err = tx.Query(ctx, `UPDATE folder_changes SET settled_at=now(), settled_as='official' WHERE folder_id=$1 AND settled_at IS NULL AND path = ANY($2) RETURNING path`, id, paths)
	if err != nil {
		return nil, false, err
	}
	seen, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, false, err
	}
	for _, p := range seen {
		slug, _, _ := strings.Cut(strings.TrimPrefix(p, pluginFolder), "/")
		releases[slug].taken--
	}
	b := &pgx.Batch{}
	for slug, r := range releases {
		if r.taken > 0 {
			b.Queue(`INSERT INTO folder_changes (folder_id, path, kind, what, settled_at, settled_as, note) VALUES ($1,$2,'changed','{content}',now(),'official',$3)`, id, pluginFolder+slug, r.version+": "+strconv.Itoa(r.taken))
		}
	}
	if b.Len() == 0 {
		return rest, true, nil
	}
	return rest, true, tx.SendBatch(ctx, b).Close()
}

// published: the difference is what the version of the plugin brings along.
func published(d difference, name string, files probe.PluginFiles, dirs map[string]bool) bool {
	is := d.New
	if is == nil {
		is = d.Old
	}
	if is == nil || d.Kind == "changed" && !slices.Equal(d.What, []string{"content"}) {
		return false
	}
	switch is.Kind {
	case "dir":
		return dirs[name] == (d.Kind == "new") && d.Kind != "changed"
	case "file":
		sums, known := files[name]
		if d.Kind == "gone" {
			return !known
		}
		// wordpress.org changes the description without a new version
		return known && is.Sum != "" && (slices.Contains(sums, is.Sum) || slices.Contains([]string{"readme.txt", "readme.md"}, strings.ToLower(name)))
	}
	return false
}
