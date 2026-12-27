package collect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/versions"
)

// restartMarks are pairs of time and counter of the last 24 hours: engines
// only count, and a counter says nothing about whether it still goes on.
type restartMarks [][2]int64

const day = 24 * 60 * 60

// next adds what the engine counts now. same: still the container of the
// last check, not one with the same name. recent: all restarts until now were
// not long ago, if there are no marks. When somebody starts a container by
// hand its counter begins anew.
func (m restartMarks) next(count int64, now time.Time, same, recent bool) restartMarks {
	at := now.Unix()
	if len(m) > 0 && (!same || m[len(m)-1][1] > count) {
		m, recent = nil, true // counted since the last check
	}
	if len(m) == 0 {
		if recent {
			return restartMarks{{at, 0}, {at, count}}
		}
		return restartMarks{{at, count}}
	}
	// the last mark before the 24 hours is the one to compare with
	for len(m) > 1 && m[1][0] <= at-day {
		m = m[1:]
	}
	if last := len(m) - 1; last > 0 && m[last][0] > at-60*60 && m[last-1][0] > at-60*60 {
		m = m[:last] // one for every hour is enough
	}
	return append(slices.Clone(m), [2]int64{at, count})
}

func foundContainers(ctx context.Context, tx pgx.Tx, host int64, v probe.Values, unread map[string]string) error {
	rows, ok := v["containers"].([]probe.Row)
	if !ok {
		return nil
	}
	text := func(r probe.Row, id string) string { s, _ := r[id].(string); return s }
	number := func(r probe.Row, id string) *int64 {
		if n, ok := r[id].(int64); ok {
			return &n
		}
		return nil
	}
	moment := func(r probe.Row, id string) *time.Time {
		n := number(r, id)
		if n == nil {
			return nil
		}
		t := time.Unix(*n, 0)
		return &t
	}
	programs, _ := v["programs"].([]probe.Row)
	contents, _ := v["contents"].([]probe.Row)
	inside, apps := map[string][]probe.Row{}, map[string][]probe.Row{}
	for _, c := range contents {
		inside[text(c, "container")] = append(inside[text(c, "container")], c)
	}
	for _, p := range programs {
		apps[text(p, "container")] = append(apps[text(p, "container")], p)
	}
	now := time.Now()
	ids := []int64{}
	for _, r := range rows {
		var before struct {
			number, hash string
			marks        restartMarks
			packages     *int64
		}
		err := tx.QueryRow(ctx, `SELECT number, packages_hash, restart_marks, packages FROM containers WHERE host_id=$1 AND engine=$2 AND name=$3 FOR UPDATE`, host, text(r, "engine"), text(r, "name")).
			Scan(&before.number, &before.hash, &before.marks, &before.packages)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		same := before.number == text(r, "id")
		count := int64(0)
		if n := number(r, "restarts"); n != nil {
			count = *n
		}
		packages := number(r, "packages")
		if packages == nil && same { // could not be read this time
			packages = before.packages
		}
		var id int64
		var label string
		err = tx.QueryRow(ctx, `INSERT INTO containers AS c (host_id, engine, name, number, state, health, image, image_id, image_version, image_digests, project, service, started_at, finished_at, exit_code, memory_kill,
			restarts, restart_marks, restart_policy, ports, mounts, network, risks, os_name, os_id, os_version, product, packages)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28)
			ON CONFLICT (host_id, engine, name) DO UPDATE SET number=$4, state=$5, health=$6, image=$7, image_id=$8, image_version=$9, image_digests=$10, project=$11, service=$12, started_at=$13, finished_at=$14, exit_code=$15,
			memory_kill=$16, restarts=$17, restart_marks=$18, restart_policy=$19, ports=$20, mounts=$21, network=$22, risks=$23, os_name=CASE WHEN $24='' AND c.number=$4 THEN c.os_name ELSE $24 END,
			os_id=CASE WHEN $24='' AND c.number=$4 THEN c.os_id ELSE $25 END, os_version=CASE WHEN $24='' AND c.number=$4 THEN c.os_version ELSE $26 END, product=CASE WHEN $24='' AND c.number=$4 THEN c.product ELSE $27 END,
			packages=$28, last_seen=now(), gone_at=NULL RETURNING id, label`,
			host, text(r, "engine"), text(r, "name"), text(r, "id"), text(r, "state"), text(r, "health"), text(r, "image"), text(r, "image_id"), text(r, "image_version"), strings.Fields(text(r, "image_digests")),
			text(r, "project"), text(r, "service"), moment(r, "started"), moment(r, "finished"), number(r, "exit_code"), text(r, "memory_kill") == "yes", count,
			before.marks.next(count, now, same, text(r, "state") == "restarting"), text(r, "restart_policy"), text(r, "ports"), text(r, "mounts"), text(r, "network"), text(r, "risks"),
			text(r, "os_name"), text(r, "os_id"), text(r, "os_version"), versions.System(text(r, "os_id"), text(r, "os_name")), packages).Scan(&id, &label)
		if err != nil {
			return err
		}
		ids = append(ids, id)
		b := &pgx.Batch{}
		if number(r, "packages") != nil || !same {
			keepPackages(b, id, before.hash, inside[label])
			names := column(apps[label], "name")
			b.Queue(`UPDATE apps SET gone_at=now() WHERE container_id=$1 AND gone_at IS NULL AND name <> ALL($2) AND name <> ALL($3)`, id, names, slices.Collect(maps.Values(systems)))
		}
		running := text(r, "state") == "running" || text(r, "state") == "paused"
		for _, p := range apps[label] {
			var runs *bool // whether it is the program that runs in there is not known
			if !running {
				runs = &running
			}
			b.Queue(`INSERT INTO apps (host_id, container_id, name, place, version, source, running, product) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
				ON CONFLICT (host_id, name, place) DO UPDATE SET container_id=$2, version=$5, source=$6, running=$7, product=$8, last_seen=now(), gone_at=NULL`,
				host, id, text(p, "name"), label, text(p, "version"), text(p, "source"), runs, versions.Products[text(p, "name")])
		}
		if image := text(r, "image"); image != "" {
			b.Queue(`INSERT INTO images (name) VALUES ($1) ON CONFLICT (name) DO UPDATE SET asked_at=now()`, image)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return err
		}
	}
	if unread["containers"] != "" {
		return nil
	}
	b := &pgx.Batch{}
	for _, table := range []string{"apps", "sites"} {
		b.Queue(`UPDATE `+table+` SET gone_at=now() WHERE host_id=$1 AND container_id IS NOT NULL AND gone_at IS NULL AND container_id <> ALL($2)`, host, ids)
	}
	b.Queue(`UPDATE sites s SET running=c.state='running' FROM containers c WHERE c.id=s.container_id AND s.host_id=$1`, host) // their module runs less often
	b.Queue(`UPDATE containers SET gone_at=now() WHERE host_id=$1 AND gone_at IS NULL AND id <> ALL($2)`, host, ids)
	return tx.SendBatch(ctx, b).Close()
}

// keepPackages replaces the packages of a container if they are others; then
// they are compared with the known flaws anew.
func keepPackages(b *pgx.Batch, id int64, was string, rows []probe.Row) {
	columns := [4][]string{}
	h := sha256.New()
	for _, r := range rows {
		for i, c := range []string{"name", "version", "source", "source_version"} {
			s, _ := r[c].(string)
			columns[i] = append(columns[i], s)
			h.Write([]byte(s + "\n"))
		}
	}
	hash := hex.EncodeToString(h.Sum(nil))
	if hash == was {
		return
	}
	b.Queue(`DELETE FROM container_packages WHERE container_id=$1`, id)
	b.Queue(`INSERT INTO container_packages (container_id, name, version, source, source_version) SELECT $1, * FROM unnest($2::text[], $3::text[], $4::text[], $5::text[]) ON CONFLICT DO NOTHING`, id, columns[0], columns[1], columns[2], columns[3])
	b.Queue(`UPDATE containers SET packages_hash=$2, compared_at=NULL WHERE id=$1`, id, hash)
}

// foundContainerSites keeps the websites inside of containers, and those
// that are applications with a version, like WordPress.
func foundContainerSites(ctx context.Context, tx pgx.Tx, host int64, v probe.Values, unread map[string]string) error {
	rows, ok := v["sites"].([]probe.Row)
	if !ok {
		return nil
	}
	list, err := tx.Query(ctx, `SELECT label, id FROM containers WHERE host_id=$1 AND gone_at IS NULL`, host)
	if err != nil {
		return err
	}
	ids := map[string]int64{}
	var label string
	var id int64
	if _, err := pgx.ForEachRow(list, []any{&label, &id}, func() error { ids[label] = id; return nil }); err != nil {
		return err
	}
	b := &pgx.Batch{}
	sites, apps := []string{}, []string{}
	for _, r := range rows {
		text := func(id string) string { s, _ := r[id].(string); return s }
		box, there := ids[text("container")]
		if !there {
			continue
		}
		kind := text("kind")
		sites = append(sites, text("container")+" "+text("server")+" "+text("name"))
		b.Queue(`INSERT INTO sites (host_id, container_id, server, name, aliases, kind, version, running, ports, directory, target, tls, config)
			VALUES ($1,$2,$3,$4,$5,$6,$7,(SELECT state='running' FROM containers WHERE id=$2),$8,$9,$10,$11,$12)
			ON CONFLICT (host_id, server, name, container_id) DO UPDATE SET aliases=$5, kind=$6, version=$7, running=excluded.running, ports=$8, directory=$9, target=$10, tls=$11, config=$12, last_seen=now(), gone_at=NULL`,
			host, box, text("server"), text("name"), text("aliases"), kind, text("version"), text("ports"), text("directory"), text("target"), text("tls") == "yes", text("config"))
		if name := systems[kind]; name != "" {
			apps = append(apps, text("container")+" "+name)
			b.Queue(`INSERT INTO apps (host_id, container_id, name, place, version, source, running, product) VALUES ($1,$2,$3,$4,$5,'other',(SELECT state='running' FROM containers WHERE id=$2),$6)
				ON CONFLICT (host_id, name, place) DO UPDATE SET container_id=$2, version=$5, source='other', running=excluded.running, product=$6, last_seen=now(), gone_at=NULL`,
				host, box, name, text("container"), text("version"), versions.Products[name])
		}
	}
	if unread["sites"] == "" { // of a stopped one Podman cannot show everything
		b.Queue(`UPDATE sites s SET gone_at=now() FROM containers c WHERE c.id=s.container_id AND s.host_id=$1 AND s.gone_at IS NULL AND (c.engine='docker' OR c.state='running') AND c.label || ' ' || s.server || ' ' || s.name <> ALL($2)`, host, sites)
		b.Queue(`UPDATE apps a SET gone_at=now() FROM containers c WHERE c.id=a.container_id AND a.host_id=$1 AND a.gone_at IS NULL AND a.name = ANY($3) AND c.label || ' ' || a.name <> ALL($2)`, host, apps, slices.Collect(maps.Values(systems)))
	}
	if b.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, b).Close()
}
