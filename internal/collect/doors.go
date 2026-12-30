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

type door struct {
	Ident   string   `json:"ident"`
	Account string   `json:"account"`
	Name    string   `json:"name"`
	What    string   `json:"what"`
	Type    string   `json:"type"`
	Reasons []string `json:"reasons"`
	File    string   `json:"file"`
	Package string   `json:"package"`
}

// foundDoors keeps the accounts with the rights of an administrator, the SSH
// keys and the scheduled jobs of a server. What is there when they are read
// for the first time counts as known; what comes later is open until a person
// says that it belongs there. So is what was gone and is back, and an account
// that got more rights.
func foundDoors(ctx context.Context, tx pgx.Tx, host int64, v probe.Values, text func(probe.Row, string) string) error {
	whole := strings.Fields(text(probe.Row(v), "whole"))
	for _, k := range []struct {
		kind, table string
		door        func(probe.Row) (door, string)
	}{
		{"admin", "admins", func(r probe.Row) (door, string) {
			return door{Reasons: strings.Fields(text(r, "reasons"))}, ""
		}},
		{"key", "keys", func(r probe.Row) (door, string) {
			return door{Name: text(r, "comment"), What: text(r, "fingerprint"), Type: text(r, "type"), File: text(r, "file")}, text(r, "fingerprint")
		}},
		{"job", "jobs", func(r probe.Row) (door, string) {
			d := door{Name: text(r, "command"), What: text(r, "schedule"), File: text(r, "file"), Package: text(r, "package")}
			return d, d.File + "\x00" + d.What + "\x00" + d.Name + "\x00" + text(r, "mark")
		}},
	} {
		rows, ok := v[k.table].([]probe.Row)
		if !ok { // what is known stays, but nobody has seen it this time
			if _, err := tx.Exec(ctx, `UPDATE door_reads SET whole=false WHERE host_id=$1 AND kind=$2 AND whole`, host, k.kind); err != nil {
				return err
			}
			continue
		}
		list, idents := []door{}, []string{}
		for _, r := range rows {
			d, own := k.door(r)
			d.Account = text(r, "account")
			if d.Reasons == nil {
				d.Reasons = []string{}
			}
			sum := sha256.Sum256([]byte(d.Account + "\x00" + own))
			if d.Ident = hex.EncodeToString(sum[:]); !slices.Contains(idents, d.Ident) {
				list, idents = append(list, d), append(idents, d.Ident)
			}
		}
		data, err := json.Marshal(list)
		if err != nil {
			return err
		}
		all := slices.Contains(whole, k.kind)
		// Without the rules of sudo the usual groups stand in for them: neither that nor the way back is a new right of an account that is known.
		if _, err := tx.Exec(ctx, `WITH base AS (SELECT NOT EXISTS (SELECT 1 FROM door_reads WHERE host_id=$1 AND kind=$2 AND (whole_at IS NOT NULL OR NOT $4)) AS first)
			INSERT INTO host_doors AS d (host_id, kind, ident, account, name, what, type, reasons, file, package, origin, accepted_at)
			SELECT $1, $2, n.ident, n.account, n.name, n.what, n.type, n.reasons, n.file, n.package, o.origin, CASE WHEN o.origin <> 'new' THEN now() END
			FROM base, jsonb_to_recordset($3) AS n(ident text, account text, name text, what text, type text, reasons text[], file text, package text),
			LATERAL (SELECT CASE WHEN base.first THEN 'first' WHEN $2 = 'key' AND EXISTS (SELECT 1 FROM credentials c WHERE c.fingerprint=n.what) THEN 'own'
				WHEN $2 = 'job' AND n.package <> '' AND NOT EXISTS (SELECT 1 FROM host_doors x WHERE x.host_id=$1 AND x.kind='job' AND x.file=n.file) THEN 'package' ELSE 'new' END AS origin) o
			ON CONFLICT (host_id, kind, ident) DO UPDATE SET (name, type, file, package, reasons, gone_at, origin, first_seen, seq, accepted_at, accepted_by, note) = (
				SELECT excluded.name, excluded.type, excluded.file, excluded.package, CASE WHEN $4 OR d.gone_at IS NOT NULL THEN excluded.reasons ELSE d.reasons || g.more END, NULL::timestamptz,
					CASE WHEN again THEN excluded.origin ELSE d.origin END, CASE WHEN again THEN now() ELSE d.first_seen END, CASE WHEN again THEN nextval('door_seq') ELSE d.seq END,
					CASE WHEN again THEN excluded.accepted_at ELSE d.accepted_at END, CASE WHEN again THEN NULL ELSE d.accepted_by END, CASE WHEN again THEN '' ELSE d.note END
				FROM (SELECT ARRAY(SELECT unnest(excluded.reasons) EXCEPT SELECT unnest(d.reasons)
					EXCEPT SELECT u.x FROM unnest('{sudo,wheel,admin}'::text[]) n(name), LATERAL (VALUES ('group:' || n.name, NOT $4), ('sudo:' || n.name, 'group:' || n.name = ANY(d.reasons))) u(x, same) WHERE u.same) AS more) g,
				LATERAL (SELECT d.gone_at IS NOT NULL OR excluded.origin <> 'first' AND g.more <> '{}' AS again) a)
			WHERE d.gone_at IS NOT NULL OR (d.name, d.type, d.file, d.package) IS DISTINCT FROM (excluded.name, excluded.type, excluded.file, excluded.package) OR d.reasons <> excluded.reasons`, host, k.kind, data, all); err != nil {
			return err
		}
		if all {
			if _, err := tx.Exec(ctx, `UPDATE host_doors SET gone_at=now() WHERE host_id=$1 AND kind=$2 AND gone_at IS NULL AND ident <> ALL($3)`, host, k.kind, idents); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO door_reads AS r (host_id, kind, whole, whole_at) VALUES ($1,$2,$3,CASE WHEN $3 THEN now() END)
			ON CONFLICT (host_id, kind) DO UPDATE SET read_at=now(), whole=$3, whole_at=coalesce(r.whole_at, excluded.whole_at)`, host, k.kind, all); err != nil {
			return err
		}
	}
	return nil
}
