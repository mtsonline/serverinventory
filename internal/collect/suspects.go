package collect

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// suspicious keeps the files of WordPress that somebody may have smuggled in,
// until they are gone or a person says that they belong there. Another
// content needs a new look, also when the file had been accepted before.
func suspicious(b *pgx.Batch, host int64, v probe.Values, text func(probe.Row, string) string) {
	rows, ok := v["suspects"].([]probe.Row)
	if !ok {
		return
	}
	num := func(r probe.Row, id string) int64 { n, _ := r[id].(int64); return n }
	at := func(r probe.Row, id string) *time.Time {
		n := num(r, id)
		if n == 0 {
			return nil
		}
		t := time.Unix(n, 0)
		return &t
	}
	type other struct {
		Name string `json:"name"`
		At   int64  `json:"at"`
	}
	key := func(r probe.Row) string { return text(r, "directory") + "/" + text(r, "file") }
	near := map[string][]other{}
	others, _ := v["near"].([]probe.Row)
	for _, r := range others {
		near[key(r)] = append(near[key(r)], other{text(r, "name"), num(r, "at")})
	}
	paths := []string{}
	for _, r := range rows {
		paths = append(paths, key(r))
		files := near[key(r)]
		if files == nil {
			files = []other{}
		}
		list, err := json.Marshal(files)
		if err != nil {
			continue
		}
		var size *int64
		if n, ok := r["size"].(int64); ok {
			size = &n
		}
		// what is as before keeps its place; what could not be read this time stays known
		b.Queue(`INSERT INTO wordpress_suspects AS s (host_id, directory, file, reasons, sum, size, owner, written_at, placed_at, near, near_files) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (host_id, directory, file) DO UPDATE SET reasons=$4, sum=CASE WHEN $5='' THEN s.sum ELSE $5 END, size=coalesce($6, s.size), owner=CASE WHEN $7='' THEN s.owner ELSE $7 END,
			written_at=coalesce($8, s.written_at), placed_at=coalesce($9, s.placed_at), near=CASE WHEN $10::int > 0 THEN $10 WHEN $9 IS DISTINCT FROM s.placed_at AND $9 IS NOT NULL THEN 0 ELSE s.near END,
			near_files=CASE WHEN $10::int > 0 THEN $11::jsonb WHEN $9 IS DISTINCT FROM s.placed_at AND $9 IS NOT NULL THEN '[]' ELSE s.near_files END, last_seen=now(), gone_at=NULL,
			first_seen=CASE WHEN s.gone_at IS NOT NULL THEN now() ELSE s.first_seen END,
			seq=CASE WHEN s.gone_at IS NOT NULL AND s.accepted_at IS NULL OR $5 <> '' AND $5 <> s.sum THEN nextval('folder_seq') ELSE s.seq END,
			accepted_at=CASE WHEN $5 <> '' AND $5 <> s.sum THEN NULL ELSE s.accepted_at END, accepted_by=CASE WHEN $5 <> '' AND $5 <> s.sum THEN NULL ELSE s.accepted_by END,
			note=CASE WHEN s.gone_at IS NOT NULL AND s.accepted_at IS NULL OR $5 <> '' AND $5 <> s.sum THEN '' ELSE s.note END`,
			host, text(r, "directory"), text(r, "file"), strings.Fields(text(r, "reasons")), text(r, "sum"), size, text(r, "owner"), at(r, "written"), at(r, "placed"), num(r, "near"), list)
	}
	whole := []string{}
	scans, _ := v["scans"].([]probe.Row)
	for _, r := range scans {
		if text(r, "whole") == "yes" {
			whole = append(whole, text(r, "directory"))
		}
	}
	open := []string{}
	parts, _ := v["open"].([]probe.Row)
	for _, r := range parts {
		open = append(open, text(r, "directory")+"/"+text(r, "part"))
	}
	// that a file is no longer different counts only where it was compared
	b.Queue(`UPDATE wordpress_suspects SET gone_at=now() WHERE host_id=$1 AND gone_at IS NULL AND directory = ANY($2) AND directory || '/' || file <> ALL($3)
		AND NOT (reasons <@ '{plugin_changed,plugin_extra}' AND directory || '/plugins/' || split_part(file, '/', 3) = ANY($4)) AND NOT (reasons <@ '{core_changed,core_extra}' AND directory || '/core' = ANY($4))`, host, whole, paths, open)
	traces, _ := v["traces"].([]probe.Row)
	for _, r := range traces {
		b.Queue(`INSERT INTO wordpress_traces AS t (suspect_id, kind, address, what, log, first_at, last_at, count)
			SELECT s.id, $4, $5, $6, $7, $8::timestamptz, $9::timestamptz, $10 FROM wordpress_suspects s, settings c WHERE s.host_id=$1 AND s.directory=$2 AND s.file=$3 AND s.accepted_at IS NULL AND $9::timestamptz > now() - make_interval(days => c.trace_days)
			ON CONFLICT (suspect_id, kind, address, what, log) DO UPDATE SET first_at=least(t.first_at, excluded.first_at), last_at=greatest(t.last_at, excluded.last_at), count=greatest(t.count, excluded.count)`,
			host, text(r, "directory"), text(r, "file"), text(r, "kind"), text(r, "address"), text(r, "what"), text(r, "log"), at(r, "first"), at(r, "last"), num(r, "count"))
	}
}
