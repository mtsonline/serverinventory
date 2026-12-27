package sources

import (
	"context"
	_ "embed"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/privacy"
	"github.com/mtsonline/serverinventory/internal/probe"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

//go:embed plugin.json
var manifest []byte

func init() { plugin.Register(manifest, nil) }

// PermEdit of plugin.json.
const PermEdit = "sources.edit"

// Service is the part for the web.
type Service struct {
	Pool      *pgxpool.Pool
	Inventory *inventory.Service
	Privacy   *privacy.Service
}

func need(p *auth.Principal) error {
	switch {
	case p == nil:
		return apperr.Unauthorized("err.login_needed")
	case !p.Has(PermEdit):
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

// Ref names something a source belongs to.
type Ref struct {
	Kind string `json:"kind"` // hosts, lists, networks, sites
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Source as a person sees it, without its secret.
type Source struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // git, folder, server
	URL        string     `json:"url"`
	Branch     string     `json:"branch"`
	Path       string     `json:"path"`
	On         *Ref       `json:"on"`    // the server with the folder
	About      *Ref       `json:"about"` // null: everything
	Login      string     `json:"login"` // none, password, key
	Username   string     `json:"username"`
	PublicKey  string     `json:"public_key"`
	Readable   bool       `json:"readable"`    // the secret was encrypted for the current key of the collector
	HostKey    string     `json:"host_key"`    // fingerprint of the confirmed key of the Git server
	OfferedKey string     `json:"offered_key"` // fingerprint of the key it showed, which waits for a decision
	Hours      int        `json:"every_hours"`
	Enabled    bool       `json:"enabled"`
	State      string     `json:"state"`
	Reading    bool       `json:"reading"`
	Revision   string     `json:"revision"`
	Files      int        `json:"files"`
	Skipped    int        `json:"skipped"`
	Waiting    int        `json:"waiting"` // passages the language model has not read yet
	Unasked    int        `json:"unasked"` // passages it does not get or could not read
	Open       int        `json:"open"`    // suggestions nobody has decided about
	Tried      *time.Time `json:"tried_at"`
	Read       *time.Time `json:"read_at"`
	Next       time.Time  `json:"next_at"`
}

const sourceCols = `q.id, q.name, q.kind, q.url, q.branch, q.path,
	(SELECT json_build_object('kind', 'hosts', 'id', x.id, 'name', x.name) FROM hosts x WHERE x.id=q.on_host_id),
	CASE WHEN q.host_id IS NOT NULL THEN (SELECT json_build_object('kind', 'hosts', 'id', x.id, 'name', x.name) FROM hosts x WHERE x.id=q.host_id)
		WHEN q.list_id IS NOT NULL THEN (SELECT json_build_object('kind', 'lists', 'id', x.id, 'name', x.name) FROM host_lists x WHERE x.id=q.list_id)
		WHEN q.network_id IS NOT NULL THEN (SELECT json_build_object('kind', 'networks', 'id', x.id, 'name', x.name) FROM networks x WHERE x.id=q.network_id)
		WHEN q.site_id IS NOT NULL THEN (SELECT json_build_object('kind', 'sites', 'id', x.id, 'name', x.name) FROM sites x WHERE x.id=q.site_id) END,
	q.login, q.username, q.public_key, q.sealed IS NULL OR q.sealed_for = coalesce((SELECT fingerprint FROM collector), ''), q.host_key, q.offered_key, q.every_hours, q.enabled, q.state,
	coalesce(q.lease_until > now(), false), q.revision, q.files, q.skipped,
	(SELECT count(*) FROM model_questions m WHERE m.source_id=q.id AND m.answers IS NULL), q.unasked + (SELECT count(*) FROM model_questions m WHERE m.source_id=q.id AND m.failed),
	(SELECT count(DISTINCT g.id) FROM suggestion_places p JOIN suggestions g ON g.id=p.suggestion_id WHERE p.source_id=q.id AND g.state='open'), q.tried_at, q.read_at, q.next_at`

func scanSource(r pgx.CollectableRow) (Source, error) {
	var s Source
	err := r.Scan(&s.ID, &s.Name, &s.Kind, &s.URL, &s.Branch, &s.Path, &s.On, &s.About, &s.Login, &s.Username, &s.PublicKey, &s.Readable, &s.HostKey, &s.OfferedKey, &s.Hours, &s.Enabled, &s.State,
		&s.Reading, &s.Revision, &s.Files, &s.Skipped, &s.Waiting, &s.Unasked, &s.Open, &s.Tried, &s.Read, &s.Next)
	s.HostKey, s.OfferedKey = fingerprint(s.HostKey), fingerprint(s.OfferedKey)
	return s, err
}

func fingerprint(line string) string {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// Sources lists all sources.
func (s *Service) Sources(ctx context.Context, p *auth.Principal) ([]Source, error) {
	if err := need(p); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+sourceCols+` FROM sources q ORDER BY lower(q.name)`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanSource)
	if out == nil {
		out = []Source{}
	}
	return out, err
}

func one(ctx context.Context, q db.Querier, id int64) (*Source, error) {
	rows, err := q.Query(ctx, `SELECT `+sourceCols+` FROM sources q WHERE q.id=$1`, id)
	if err != nil {
		return nil, err
	}
	s, err := pgx.CollectExactlyOneRow(rows, scanSource)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &s, err
}

// Input is what a person sends for a source. A password only goes in.
type Input struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Branch   string `json:"branch"`
	Path     string `json:"path"`
	OnHost   *int64 `json:"on_host_id"`
	About    *Ref   `json:"about"`
	Login    string `json:"login"`
	Username string `json:"username"`
	Password string `json:"password"`
	NewKey   bool   `json:"new_key"` // replace the key pair
	Hours    int    `json:"every_hours"`
	Enabled  bool   `json:"enabled"`
}

func (in *Input) clean() error {
	var err error
	if in.Name, err = inventory.Line(in.Name, 200, false, "err.source_name"); err != nil {
		return err
	}
	ok := slices.Contains([]string{"git", "folder", "server"}, in.Kind) && slices.Contains([]string{"none", "password", "key"}, in.Login) && in.Hours >= 1 && in.Hours <= 720 &&
		(in.Kind == "server") == (in.OnHost != nil) && (in.Kind == "git" || in.Login == "none" && in.URL == "" && in.Branch == "")
	if !ok {
		return apperr.BadRequest("err.source")
	}
	if in.Branch, err = inventory.Line(in.Branch, 200, true, "err.source_branch"); err != nil {
		return err
	}
	if strings.ContainsAny(in.Branch, " ~^:?*[\\") || strings.Contains(in.Branch, "..") {
		return apperr.BadRequest("err.source_branch")
	}
	if in.Username, err = inventory.Line(in.Username, 100, true, "err.credential_user"); err != nil {
		return err
	}
	if len(in.Password) > 1000 || strings.ContainsAny(in.Password, "\r\n\x00") {
		return apperr.BadRequest("err.credential_password")
	}
	if in.Kind == "server" {
		if in.Path = strings.TrimSpace(in.Path); !probe.GoodTextFolder(in.Path) {
			return apperr.BadRequest("err.source_server_path")
		}
	} else if in.Path, ok = CleanFolder(in.Path); !ok || in.Kind == "folder" && in.Path == "" {
		return apperr.BadRequest("err.source_path")
	}
	if in.Kind == "git" {
		if in.URL, ok = CleanURL(in.URL); !ok {
			return apperr.BadRequest("err.source_url")
		}
		if strings.HasPrefix(in.URL, "ssh:") && in.Login == "none" || strings.HasPrefix(in.URL, "https:") && in.Login == "key" {
			return apperr.BadRequest("err.source_login")
		}
	}
	return nil
}

// Save creates (id 0) or changes a source. The password stays only with the
// same address and user name: it was entered for exactly these.
func (s *Service) Save(ctx context.Context, p *auth.Principal, id int64, in Input) (*Source, error) {
	if err := need(p); err != nil {
		return nil, err
	}
	if err := in.clean(); err != nil {
		return nil, err
	}
	var out *Source
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		about := map[string]*int64{"hosts": nil, "lists": nil, "networks": nil, "sites": nil}
		if in.About != nil {
			if _, known := about[in.About.Kind]; !known {
				return apperr.BadRequest("err.source")
			}
			if err := inventory.May(ctx, tx, p, in.About.Kind, in.About.ID, inventory.PermView); err != nil {
				return err
			}
			about[in.About.Kind] = &in.About.ID
		}
		if in.OnHost != nil {
			// reading files with the rights of the check is more than looking at the inventory
			if err := inventory.May(ctx, tx, p, "hosts", *in.OnHost, inventory.PermEdit); err != nil {
				return err
			}
		}
		var before *Source
		var sealed []byte
		public, hostKey := "", ""
		if id == 0 {
			if err := tx.QueryRow(ctx, `SELECT nextval(pg_get_serial_sequence('sources', 'id'))`).Scan(&id); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRow(ctx, `SELECT sealed, host_key FROM sources WHERE id=$1 FOR UPDATE`, id).Scan(&sealed, &hostKey); errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("err.not_found")
			} else if err != nil {
				return err
			}
			var err error
			if before, err = one(ctx, tx, id); err != nil {
				return err
			}
			if public = before.PublicKey; before.Login != in.Login || !before.Readable || in.Login == "password" && (before.URL != in.URL || before.Username != in.Username) {
				sealed, public = nil, ""
			}
			if host(before.URL) != host(in.URL) {
				hostKey = ""
			}
		}
		sealedFor := ""
		if in.Login != "none" {
			pub, err := connect.CollectorKey(ctx, tx)
			if err != nil {
				return err
			}
			sealedFor = pub.Fingerprint()
			switch {
			case in.Login == "key" && (sealed == nil || in.NewKey):
				private, line, err := connect.NewKey()
				if err != nil {
					return err
				}
				if sealed, err = pub.Seal(vault.SourceID(id), vault.Secret{Value: private}); err != nil {
					return err
				}
				public = line
			case in.Login == "password" && in.Password != "":
				if sealed, err = pub.Seal(vault.SourceID(id), vault.Secret{Value: in.Password, Bound: true, Username: in.Username, URL: in.URL}); err != nil {
					return err
				}
			case sealed == nil:
				return apperr.BadRequest("err.credential_password_needed")
			}
		} else {
			sealed, public = nil, ""
		}
		// what was read before counts until it is read again; a new start for the plan
		_, err := tx.Exec(ctx, `INSERT INTO sources (id, name, kind, url, branch, path, on_host_id, host_id, list_id, network_id, site_id, login, username, public_key, sealed, sealed_for, host_key, every_hours, enabled)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
			ON CONFLICT (id) DO UPDATE SET name=$2, kind=$3, url=$4, branch=$5, path=$6, on_host_id=$7, host_id=$8, list_id=$9, network_id=$10, site_id=$11, login=$12, username=$13, public_key=$14, sealed=$15,
			sealed_for=$16, host_key=$17, offered_key='', every_hours=$18, enabled=$19, next_at=now(), lease_until=NULL, updated_at=now()`,
			id, in.Name, in.Kind, in.URL, in.Branch, in.Path, in.OnHost, about["hosts"], about["lists"], about["networks"], about["sites"], in.Login, in.Username, public, sealed, sealedFor, hostKey, in.Hours, in.Enabled)
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("err.source_exists")
		}
		if err != nil {
			return err
		}
		if out, err = one(ctx, tx, id); err != nil {
			return err
		}
		var old any
		if before != nil {
			old = before.audited()
		}
		return audit.Log(ctx, tx, p.UserID, "source.save", "source", id, old, out.audited())
	})
	return out, err
}

// host of an address, with the port: a confirmed key belongs to it.
func host(address string) string {
	_, rest, _ := strings.Cut(address, "://")
	h, _, _ := strings.Cut(rest, "/")
	return h[strings.LastIndexByte(h, '@')+1:]
}

func (s *Source) audited() map[string]any {
	return map[string]any{"name": s.Name, "kind": s.Kind, "url": s.URL, "branch": s.Branch, "path": s.Path, "on": s.On, "about": s.About, "login": s.Login, "username": s.Username,
		"fingerprint": fingerprint(s.PublicKey), "every_hours": s.Hours, "enabled": s.Enabled}
}

// Delete deletes a source with the open suggestions that stand only there.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id int64) error {
	if err := need(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('suggestions', 0))`); err != nil {
			return err
		}
		before, err := one(ctx, tx, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM suggestion_places WHERE source_id=$1 RETURNING suggestion_id`, id)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if err := Tidy(ctx, tx, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sources WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "source.delete", "source", id, before.audited(), nil)
	})
}

// ReadNow reads a source as soon as the collector has time; a folder on a
// server with the next check of the server, which starts now.
func (s *Service) ReadNow(ctx context.Context, p *auth.Principal, id int64) error {
	if err := need(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var on *int64
		var enabled bool
		err := tx.QueryRow(ctx, `UPDATE sources SET next_at=now() WHERE id=$1 RETURNING on_host_id, enabled`, id).Scan(&on, &enabled)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err == nil && !enabled {
			return apperr.Conflict("err.source_off")
		}
		if err == nil && on != nil {
			_, err = tx.Exec(ctx, `UPDATE host_checks SET next_at=clock_timestamp(), asked_at=clock_timestamp() WHERE host_id=$1`, *on)
		}
		return err
	})
}

// TrustKey confirms the key a Git server showed. given is its fingerprint:
// what the person saw, not what may have come since.
func (s *Service) TrustKey(ctx context.Context, p *auth.Principal, id int64, given string) error {
	if err := need(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var known, offered string
		err := tx.QueryRow(ctx, `SELECT host_key, offered_key FROM sources WHERE id=$1 FOR UPDATE`, id).Scan(&known, &offered)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if offered == "" || fingerprint(offered) != given {
			return apperr.Conflict("err.source_key")
		}
		if _, err := tx.Exec(ctx, `UPDATE sources SET host_key=offered_key, offered_key='', next_at=now() WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "source.trust", "source", id, map[string]string{"fingerprint": fingerprint(known)}, map[string]string{"fingerprint": given})
	})
}
