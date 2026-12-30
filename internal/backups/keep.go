package backups

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/probe"
)

const maxDue = 100 // places for one check

// Due are the places of a host to look into with the check that starts now,
// those that waited longest first: all when somebody asked for the check,
// none while backups are switched off.
func Due(ctx context.Context, q db.Querier, host int64) ([]probe.Backup, error) {
	rows, err := q.Query(ctx, `SELECT b.kind, b.path, b.pattern, b.hours, b.bytes FROM host_backups b JOIN host_checks k ON k.host_id=b.host_id
		WHERE b.host_id=$1 AND b.kind IN ('files', 'folders') AND (SELECT backups FROM settings) AND (b.due_at <= now() OR k.asked_at IS NOT NULL)
		GROUP BY 1, 2, 3, 4, 5 ORDER BY min(b.tried_at) NULLS FIRST, b.path, b.pattern LIMIT $2`, host, maxDue)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[probe.Backup])
	if out == nil {
		out = []probe.Backup{}
	}
	return out, err
}

// Keep writes down what was found in a place, if it is still wanted in
// exactly this way. What could not be read keeps the last backup that was
// seen, but it does not count as in order.
func Keep(ctx context.Context, pool *pgxpool.Pool, host int64, b probe.Backed) error {
	_, err := pool.Exec(ctx, `UPDATE host_backups b SET state=$7, reason=$8, tried_at=now(), read_at=CASE WHEN $7 <> 'unread' THEN now() ELSE b.read_at END,
			last_at=CASE WHEN n.at IS NOT NULL OR $7 <> 'unread' THEN n.at ELSE b.last_at END, last_name=CASE WHEN n.at IS NOT NULL OR $7 <> 'unread' THEN $10 ELSE b.last_name END,
			last_size=CASE WHEN n.at IS NOT NULL THEN $11::bigint WHEN $7 = 'unread' THEN b.last_size END,
			since=CASE WHEN $7 = 'late' AND n.at IS NOT NULL THEN n.at + make_interval(hours => b.hours) WHEN b.state = $7 THEN b.since ELSE now() END,
			due_at=now() + interval '54 minutes' * CASE WHEN $7 = 'ok' THEN least(greatest(b.hours / 12, 1), 6) ELSE 1 END
		FROM (SELECT CASE WHEN $9::bigint > 0 THEN to_timestamp($9::bigint) END AS at) n
		WHERE b.host_id=$1 AND b.kind=$2 AND b.path=$3 AND b.pattern=$4 AND b.hours=$5 AND b.bytes=$6 AND (SELECT backups FROM settings)`,
		host, b.Kind, b.Path, b.Pattern, b.Hours, b.Bytes, b.State, b.Reason, b.Time, b.Name, b.Size)
	return err
}

type job struct {
	Unit    string `json:"unit"`
	About   string `json:"about"`
	Result  string `json:"result"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
	Running bool   `json:"running"`
}

// Jobs keeps the services of systemd that make backups. After a restart of
// the server systemd has forgotten when they ran last, so what is known stays.
// One that is not there any more is a reason to look: nobody would notice it.
func Jobs(ctx context.Context, tx pgx.Tx, host int64, rows []probe.Row) error {
	list := []job{}
	for _, r := range rows {
		j := job{}
		j.Unit, _ = r["unit"].(string)
		j.About, _ = r["description"].(string)
		j.Result, _ = r["result"].(string)
		j.Started, _ = r["started"].(int64)
		j.Ended, _ = r["ended"].(int64)
		n, _ := r["running"].(int64)
		if j.Running = n != 0; j.Unit != "" {
			list = append(list, j)
		}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO host_backups AS b (host_id, covers_id, kind, path, note, state, reason, since, last_at, running, read_at, tried_at)
		SELECT $1, $1, 'job', n.unit, left(n.about, 500), s.state, CASE WHEN s.state = 'failed' THEN left(n.result, 100) ELSE '' END, coalesce(n.at, now()), CASE WHEN s.state = 'ok' THEN n.at END,
			CASE WHEN n.running THEN coalesce(to_timestamp(nullif(n.started, 0)), now()) END, now(), now()
		FROM (SELECT DISTINCT ON (x.unit) x.*, CASE WHEN x.ended > 0 THEN least(to_timestamp(x.ended), now()) END AS at FROM jsonb_to_recordset($2) x(unit text, about text, result text, started bigint, ended bigint, running boolean) ORDER BY x.unit) n,
		LATERAL (SELECT CASE WHEN n.running THEN 'new' WHEN n.result NOT IN ('', 'success') THEN 'failed' WHEN n.at IS NULL THEN 'new' ELSE 'ok' END AS state) s
		ON CONFLICT (host_id, kind, path, pattern, covers_id) DO UPDATE SET note=excluded.note, running=excluded.running, read_at=now(), tried_at=now(),
			(state, reason, since, last_at) = (SELECT CASE WHEN keep THEN b.state ELSE excluded.state END, CASE WHEN keep THEN b.reason ELSE excluded.reason END,
				CASE WHEN keep OR excluded.state = b.state THEN b.since ELSE excluded.since END, coalesce(excluded.last_at, b.last_at) FROM (SELECT excluded.state = 'new' AND b.state <> 'gone' AS keep) k)`, host, data); err != nil {
		return err
	}
	units := []string{}
	for _, j := range list {
		units = append(units, j.Unit)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM host_backups WHERE host_id=$1 AND kind='job' AND state='new' AND last_at IS NULL AND path <> ALL($2)`, host, units); err != nil { // it never ran
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE host_backups SET state='gone', reason='', since=now(), running=NULL, read_at=now(), tried_at=now() WHERE host_id=$1 AND kind='job' AND state <> 'gone' AND path <> ALL($2)`, host, units)
	return err
}
