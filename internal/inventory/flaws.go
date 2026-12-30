package inventory

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/auth"
)

var flawID = regexp.MustCompile(`^cve-[0-9]{4}-[0-9]{4,}$`)

// withFlaw: the host has this flaw somewhere.
func withFlaw(arg string) string {
	return `h.id IN (SELECT host_id FROM host_flaws WHERE flaw=` + arg + ` UNION ALL SELECT ct.host_id FROM container_flaws cf JOIN containers ct ON ct.id=cf.container_id WHERE cf.flaw=` + arg + ` AND ct.gone_at IS NULL
		UNION ALL SELECT host_id FROM wordpress_flaws WHERE flaw=` + arg + `)`
}

// HostFlaw is a known one in the packages of a server.
type HostFlaw struct {
	Flaw
	Advisory string `json:"advisory"` // the notice of the distribution, '' = none
	Paid     bool   `json:"paid"`     // the correction needs a subscription (Ubuntu Pro)
	Offered  bool   `json:"offered"`  // the server has the update in its list
}

// HostFlaws is what is known about the packages of a server.
type HostFlaws struct {
	// compared; waiting: for the list or the comparison; unsupported: there is
	// no list for its system; unread: its packages are not known; off: nobody wants the lists
	State    string     `json:"state"`
	Compared *time.Time `json:"compared_at"`
	Fixed    int64      `json:"fixed"`
	Open     int64      `json:"open"`
	List     []HostFlaw `json:"flaws"`
	More     int        `json:"more"` // not in the list
}

// HostFlaws returns the known flaws of a server, those with a correction first.
func (s *Service) HostFlaws(ctx context.Context, p *auth.Principal, id int64) (*HostFlaws, error) {
	if _, err := s.Host(ctx, p, id); err != nil {
		return nil, err
	}
	out := &HostFlaws{List: []HostFlaw{}, State: "unread"}
	var wanted, listed bool
	err := s.Pool.QueryRow(ctx, `SELECT (SELECT online_flaws FROM settings), p.system IS NOT NULL AND (NOT EXISTS (SELECT 1 FROM version_lists l WHERE l.id=flaw_list(p.system) AND l.loaded_at IS NOT NULL) OR EXISTS (SELECT 1 FROM flaws f WHERE f.system=p.system)), p.compared_at, p.flaws_fixed, p.flaws_open FROM host_packages p WHERE p.host_id=$1`, id).
		Scan(&wanted, &listed, &out.Compared, &out.Fixed, &out.Open)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return out, nil
	case err != nil:
		return nil, err
	case !listed:
		out.State = "unsupported"
		return out, nil
	case out.Compared == nil:
		if out.State = "waiting"; !wanted {
			out.State = "off"
		}
		return out, nil
	}
	out.State = "compared"
	rows, err := s.Pool.Query(ctx, `SELECT f.flaw, array_to_string(f.packages, ', '), f.version, f.fixed, f.advisory, f.paid, `+offered+`, count(*) OVER ()
		FROM host_flaws f WHERE f.host_id=$1 ORDER BY f.fixed <> '' AND NOT f.paid DESC, f.fixed <> '' DESC, f.flaw DESC, f.source LIMIT $2`, id, maxFlaws)
	if err != nil {
		return nil, err
	}
	var f HostFlaw
	var total int
	_, err = pgx.ForEachRow(rows, []any{&f.Flaw.Flaw, &f.Packages, &f.Version, &f.Fixed, &f.Advisory, &f.Paid, &f.Offered, &total}, func() error {
		out.List = append(out.List, f)
		return nil
	})
	out.More = max(0, total-len(out.List))
	return out, err
}

// offered: an update for the packages of flaw f is in the list of the server. A new kernel is a package of its own.
const offered = `f.fixed <> '' AND NOT f.paid AND EXISTS (SELECT 1 FROM host_updates u WHERE u.host_id=f.host_id AND (u.name = ANY(f.packages) OR f.source LIKE 'linux%' AND u.name LIKE 'linux-image%' OR f.source LIKE 'kernel%' AND u.name LIKE 'kernel%'))`

// ExtensionFlaw is a known one in a plugin or theme.
type ExtensionFlaw struct {
	Flaw  string `json:"flaw"`
	Fixed string `json:"fixed"` // in this version
	UpTo  string `json:"up_to"` // the last version with it, if nobody says in which it is corrected
}

// siteFlaws counts the known flaws in the plugins and themes of a WordPress; NULL: not compared.
const siteFlaws = `CASE WHEN w.kind='wordpress' AND w.container_id IS NULL THEN (SELECT (SELECT count(DISTINCT y.flaw) FROM wordpress_flaws y WHERE y.host_id=x.host_id AND y.directory=x.directory)
	FROM wordpress_installs x WHERE x.host_id=w.host_id AND x.directory=w.directory AND x.compared_at IS NOT NULL) END`
