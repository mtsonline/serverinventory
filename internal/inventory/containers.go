package inventory

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/auth"
)

// Container is one of Docker or Podman. Its version is that of the image,
// its support that of the operating system inside.
type Container struct {
	Item
	Engine        string     `json:"engine"` // docker, podman
	State         string     `json:"state"`
	Health        string     `json:"health"` // healthy, unhealthy, starting, '' = no health check
	Image         string     `json:"image"`
	ImageID       string     `json:"image_id"`
	ImageState    string     `json:"image_state"` // current, newer, pinned, unknown
	Project       string     `json:"project"`     // of Compose
	Service       string     `json:"service"`
	Started       *time.Time `json:"started_at"`
	Finished      *time.Time `json:"finished_at"`
	ExitCode      *int64     `json:"exit_code"`
	MemoryKill    bool       `json:"memory_kill"`
	Restarts      int64      `json:"restarts"` // in the last 24 hours
	RestartPolicy string     `json:"restart_policy"`
	Ports         string     `json:"ports"`
	Mounts        string     `json:"mounts"`
	Network       string     `json:"network"`
	Risks         string     `json:"risks"` // privileged, host_network, host_processes, socket
	OS            string     `json:"os"`
	Packages      *int64     `json:"packages"` // null: could not be read
	Flaws         *int64     `json:"flaws"`    // known ones with a correction; null: not compared
	FlawsOpen     *int64     `json:"flaws_open"`
	Compared      *time.Time `json:"compared_at"`
}

// compared: there is a list of flaws for the system, and the packages were compared with it.
const compared = `(ct.packages IS NOT NULL AND ct.compared_at IS NOT NULL)`

const (
	flawsFixed = `CASE WHEN ` + compared + ` THEN (SELECT count(DISTINCT x.flaw) FROM container_flaws x WHERE x.container_id=ct.id AND x.fixed <> '') END`
	flawsOpen  = `CASE WHEN ` + compared + ` THEN (SELECT count(DISTINCT x.flaw) FROM container_flaws x WHERE x.container_id=ct.id AND x.fixed = '') END`
	imageState = `image_state(ct.image, ct.image_digests, (SELECT i.digest FROM images i WHERE i.name=ct.image))`
)

var containerQuery = itemQuery{
	kind:    "containers",
	from:    `containers ct JOIN hosts h ON h.id=ct.host_id`,
	release: ` LEFT JOIN LATERAL release_of(ct.product, ct.os_version) r ON true`,
	version: "ct.image_version",
	cols: `ct.name, ct.image_version, ` + support(`''`) + `, r.ends_on::text, coalesce(r.latest, ''), ct.state IN ('running', 'paused'), ct.first_seen, ct.last_seen, ct.gone_at,
		ct.engine, ct.state, ct.health, ct.image, ct.image_id, ` + imageState + `, ct.project, ct.service, ct.started_at, ct.finished_at, ct.exit_code, ct.memory_kill,
		coalesce((ct.restart_marks->-1->>1)::bigint - (ct.restart_marks->0->>1)::bigint, 0), ct.restart_policy, ct.ports, ct.mounts, ct.network, ct.risks, ct.os_name, ct.packages,
		` + flawsFixed + `, ` + flawsOpen + `, ct.compared_at`,
	search: `concat_ws(' ', ct.name, ct.image, ct.image_version, ct.project, ct.service, ct.os_name, h.name::text, h.address)`,
	sorts: map[string]string{"name": "lower(ct.name)", "image": "ct.image", "state": "ct.state", "host": "h.name", "project": "ct.project", "os": "ct.os_name",
		"flaws": `(` + flawsFixed + `) %s NULLS LAST, ct.id`},
}

func scanContainer(r pgx.CollectableRow) (Container, error) {
	var c Container
	err := r.Scan(c.into(&c.Engine, &c.State, &c.Health, &c.Image, &c.ImageID, &c.ImageState, &c.Project, &c.Service, &c.Started, &c.Finished, &c.ExitCode, &c.MemoryKill, &c.Restarts, &c.RestartPolicy,
		&c.Ports, &c.Mounts, &c.Network, &c.Risks, &c.OS, &c.Packages, &c.Flaws, &c.FlawsOpen, &c.Compared)...)
	return c, err
}

// Containers lists the containers the person may see.
func (s *Service) Containers(ctx context.Context, p *auth.Principal, f ItemFilter) (*ItemPage[Container], error) {
	return items(ctx, s, p, containerQuery, f, scanContainer)
}

// Flaw is a known one in the packages of a container.
type Flaw struct {
	Flaw     string `json:"flaw"`
	Packages string `json:"packages"`
	Version  string `json:"version"`
	Fixed    string `json:"fixed"` // in this version, '' = there is no correction yet
}

// ContainerDetail is a container with its known flaws, the ones with a correction first.
type ContainerDetail struct {
	Container
	List []Flaw `json:"flaw_list"`
	More int    `json:"flaws_more"` // not in the list
}

const maxFlaws = 500

// Container returns one container.
func (s *Service) Container(ctx context.Context, p *auth.Principal, id int64) (*ContainerDetail, error) {
	c, err := item(ctx, s.Pool, p, containerQuery, id, scanContainer)
	if err != nil {
		return nil, err
	}
	out := &ContainerDetail{Container: *c, List: []Flaw{}}
	if c.Flaws == nil {
		return out, nil
	}
	rows, err := s.Pool.Query(ctx, `SELECT flaw, string_agg(DISTINCT package, ', ' ORDER BY package), string_agg(DISTINCT version, ', ' ORDER BY version), coalesce(string_agg(DISTINCT nullif(fixed, ''), ', '), ''), count(*) OVER ()
		FROM container_flaws WHERE container_id=$1 GROUP BY flaw ORDER BY bool_or(fixed <> '') DESC, flaw DESC LIMIT $2`, id, maxFlaws)
	if err != nil {
		return nil, err
	}
	var f Flaw
	var total int
	_, err = pgx.ForEachRow(rows, []any{&f.Flaw, &f.Packages, &f.Version, &f.Fixed, &total}, func() error {
		out.List = append(out.List, f)
		return nil
	})
	out.More = max(0, total-len(out.List))
	return out, err
}

// containerWhere are the filters only containers have.
func containerWhere(f ItemFilter, a pgx.NamedArgs) (c []string, ok bool) {
	pick := func(value string, list map[string]string) {
		if value == "" {
			return
		}
		cond, known := list[value]
		ok = ok && known
		c = append(c, cond)
	}
	ok = true
	pick(f.State, map[string]string{"running": `ct.state='running'`, "restarting": `ct.state='restarting'`, "paused": `ct.state='paused'`, "exited": `ct.state='exited'`, "created": `ct.state='created'`, "unhealthy": `ct.health='unhealthy'`,
		"other": `ct.state NOT IN ('running', 'restarting', 'paused', 'exited', 'created')`})
	pick(f.ImageState, map[string]string{"current": imageState + `='current'`, "newer": imageState + `='newer'`, "pinned": imageState + `='pinned'`, "unknown": imageState + `='unknown'`})
	pick(f.Flaws, map[string]string{"fixed": `EXISTS (SELECT 1 FROM container_flaws x WHERE x.container_id=ct.id AND x.fixed <> '')`,
		"none": compared + ` AND NOT EXISTS (SELECT 1 FROM container_flaws x WHERE x.container_id=ct.id AND x.fixed <> '')`, "unknown": `NOT ` + compared})
	pick(f.Risk, map[string]string{"any": `ct.risks <> ''`, "none": `ct.risks = ''`})
	if f.Project != "" {
		a["project"] = f.Project
		c = append(c, `ct.project=@project`)
	}
	return c, ok
}
