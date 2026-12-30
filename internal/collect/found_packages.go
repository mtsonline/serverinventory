package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/probe"
)

func digest(v any) (data []byte, hash string, err error) {
	if data, err = json.Marshal(v); err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(data)
	return data, hex.EncodeToString(h[:]), nil
}

// foundPackages keeps what is installed on a server. If it is something
// else than before, it is compared with the known flaws anew. What could not
// be read stays as it was.
func foundPackages(ctx context.Context, tx pgx.Tx, host int64, v probe.Values) error {
	rows, ok := v["installed"].([]probe.Row)
	if !ok || len(rows) == 0 {
		return nil
	}
	list := make([][5]string, 0, len(rows))
	for _, r := range rows {
		var p [5]string
		for i, c := range []string{"name", "version", "source", "source_version", "module"} {
			p[i], _ = r[c].(string)
		}
		list = append(list, p)
	}
	slices.SortFunc(list, func(a, b [5]string) int { return strings.Compare(strings.Join(a[:], " "), strings.Join(b[:], " ")) })
	id, _ := v["os_id"].(string)
	version, _ := v["os_version"].(string)
	data, hash, err := digest(list)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO host_packages AS p (host_id, system, packages, hash) VALUES ($1, flaw_system($2, $3), $4, $5)
		ON CONFLICT (host_id) DO UPDATE SET system=EXCLUDED.system, packages=EXCLUDED.packages, hash=EXCLUDED.hash, compared_at=NULL WHERE (p.system, p.hash) IS DISTINCT FROM (EXCLUDED.system, EXCLUDED.hash)`, host, id, version, data, hash)
	return err
}

// foundExtensions keeps the plugins and themes of every WordPress to compare
// them with the known flaws.
func foundExtensions(b *pgx.Batch, host int64, v probe.Values, unread map[string]string, text func(probe.Row, string) string) error {
	installs, ok := v["installs"].([]probe.Row)
	if !ok {
		return nil
	}
	at := map[string][][4]string{}
	for _, r := range installs {
		at[text(r, "directory")] = [][4]string{}
	}
	extensions, known := v["extensions"].([]probe.Row)
	for _, r := range extensions {
		if dir := text(r, "directory"); at[dir] != nil {
			at[dir] = append(at[dir], [4]string{text(r, "kind"), text(r, "slug"), text(r, "name"), text(r, "version")})
		}
	}
	directories := []string{}
	for dir, list := range at {
		directories = append(directories, dir)
		if !known || unread["extensions"] != "" && len(list) == 0 {
			continue
		}
		slices.SortFunc(list, func(a, b [4]string) int { return strings.Compare(strings.Join(a[:], " "), strings.Join(b[:], " ")) })
		data, hash, err := digest(list)
		if err != nil {
			return err
		}
		b.Queue(`INSERT INTO wordpress_installs AS w (host_id, directory, extensions, hash) VALUES ($1,$2,$3,$4)
			ON CONFLICT (host_id, directory) DO UPDATE SET extensions=$3, hash=$4, compared_at=NULL WHERE w.hash <> $4`, host, dir, data, hash)
	}
	if unread["installs"] == "" {
		b.Queue(`DELETE FROM wordpress_installs WHERE host_id=$1 AND directory <> ALL($2)`, host, directories)
	}
	return nil
}
