package remote

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/connect"
	"github.com/mtsonline/serverinventory/internal/db"
	"golang.org/x/crypto/ssh"
)

const (
	outpostCode  = "soc_"
	outpostToken = "sio_"

	maxRanges = 200 // networks and ports an outpost may name
)

// Outpost as people see it. From networks on it is what the outpost says about itself.
type Outpost struct {
	ID        int64          `json:"id"`
	Name      string         `json:"name"`
	State     string         `json:"state"`     // new: not set up yet, blocked, on, off
	Address   string         `json:"address"`   // where its connection comes from
	Joined    *time.Time     `json:"joined_at"` // last set up
	Seen      *time.Time     `json:"seen_at"`
	CodeUntil *time.Time     `json:"code_expires_at"` // there is a code that nobody has used yet
	Uses      int            `json:"uses"`            // places whose connection settings name it
	Networks  []netip.Prefix `json:"networks"`
	Ports     []int32        `json:"ports"`
	Hostname  string         `json:"hostname"`
	System    string         `json:"system"`
	Version   string         `json:"version"`
}

// Outposts lists all of them.
func (s *Service) Outposts(ctx context.Context, p *auth.Principal) ([]Outpost, error) {
	if !p.HasSomewhere(connect.PermView) && !p.Has(connect.PermEdit) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	rows, err := s.Pool.Query(ctx, `SELECT o.id, o.name, CASE WHEN o.token_hash IS NOT NULL THEN 'off' WHEN o.joined_at IS NULL THEN 'new' ELSE 'blocked' END, o.address, o.joined_at, o.seen_at,
		CASE WHEN o.code_expires_at > now() THEN o.code_expires_at END, (SELECT count(*) FROM connections WHERE outpost_id=o.id), o.networks, o.ports, o.hostname, o.system, o.version
		FROM outposts o ORDER BY lower(o.name)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Outpost, error) {
		var o Outpost
		err := r.Scan(&o.ID, &o.Name, &o.State, &o.Address, &o.Joined, &o.Seen, &o.CodeUntil, &o.Uses, &o.Networks, &o.Ports, &o.Hostname, &o.System, &o.Version)
		if o.State == "off" && s.lines.connected(o.ID) {
			o.State = "on"
		}
		return o, err
	})
}

func outpostName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 200 {
		return "", apperr.BadRequest("err.outpost_name")
	}
	return name, nil
}

func taken(err error) error {
	if db.IsUniqueViolation(err) {
		return apperr.Conflict("err.outpost_taken")
	}
	return err
}

// AddOutpost makes a new one; it is set up with a code afterwards.
func (s *Service) AddOutpost(ctx context.Context, p *auth.Principal, name string) (int64, error) {
	if err := need(p, connect.PermEdit); err != nil {
		return 0, err
	}
	name, err := outpostName(name)
	if err != nil {
		return 0, err
	}
	var id int64
	return id, db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO outposts (name) VALUES ($1) RETURNING id`, name).Scan(&id); err != nil {
			return taken(err)
		}
		return audit.Log(ctx, tx, p.UserID, "outpost.add", "outpost", id, nil, map[string]string{"name": name})
	})
}

// RenameOutpost changes the name people see.
func (s *Service) RenameOutpost(ctx context.Context, p *auth.Principal, id int64, name string) error {
	name, err := outpostName(name)
	if err != nil {
		return err
	}
	return s.changeOutpost(ctx, p, id, "outpost.rename", func(tx pgx.Tx, before string) (any, error) {
		_, err := tx.Exec(ctx, `UPDATE outposts SET name=$2 WHERE id=$1`, id, name)
		return map[string]string{"name": name}, taken(err)
	})
}

// changeOutpost checks the right, does something with an outpost and notes it.
func (s *Service) changeOutpost(ctx context.Context, p *auth.Principal, id int64, action string, fn func(tx pgx.Tx, name string) (after any, err error)) error {
	if err := need(p, connect.PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(ctx, `SELECT name FROM outposts WHERE id=$1 FOR UPDATE`, id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		after, err := fn(tx, name)
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, action, "outpost", id, map[string]string{"name": name}, after)
	})
}

// OutpostCode makes a code to set the outpost up. One that is set up already
// goes on until the code is used.
func (s *Service) OutpostCode(ctx context.Context, p *auth.Principal, id int64) (*MadeCode, error) {
	code, hash := auth.NewToken(outpostCode)
	out := &MadeCode{Code: code}
	return out, s.changeOutpost(ctx, p, id, "outpost.code", func(tx pgx.Tx, name string) (any, error) {
		err := tx.QueryRow(ctx, `UPDATE outposts SET code_hash=$2, code_expires_at=now() + $3::interval WHERE id=$1 RETURNING code_expires_at`, id, hash, hostCodeTime).Scan(&out.Expires)
		return map[string]any{"name": name, "expires_at": out.Expires}, err
	})
}

// BlockOutpost takes its access away at once. The settings that name it stay.
func (s *Service) BlockOutpost(ctx context.Context, p *auth.Principal, id int64) error {
	err := s.changeOutpost(ctx, p, id, "outpost.block", func(tx pgx.Tx, name string) (any, error) {
		_, err := tx.Exec(ctx, `UPDATE outposts SET token_hash=NULL, code_hash=NULL, code_expires_at=NULL, host_key=NULL WHERE id=$1`, id)
		return map[string]string{"name": name}, err
	})
	if err == nil {
		s.lines.cut(id)
	}
	return err
}

// DeleteOutpost removes it. Not while settings name it: the hosts there would be out of reach without a word.
func (s *Service) DeleteOutpost(ctx context.Context, p *auth.Principal, id int64) error {
	err := s.changeOutpost(ctx, p, id, "outpost.delete", func(tx pgx.Tx, _ string) (any, error) {
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM connections WHERE outpost_id=$1)`, id).Scan(&used); err != nil {
			return nil, err
		}
		if used {
			return nil, apperr.Conflict("err.outpost_used")
		}
		_, err := tx.Exec(ctx, `DELETE FROM outposts WHERE id=$1`, id)
		return nil, err
	})
	if err == nil {
		s.lines.cut(id)
	}
	return err
}

// ---- What the outposts themselves call ----

// OutpostAbout is what an outpost says about itself.
type OutpostAbout struct {
	About
	Networks []netip.Prefix `json:"networks"`
	Ports    []int32        `json:"ports"`
}

// NewOutpost is an outpost that is being set up.
type NewOutpost struct {
	Code string `json:"code"`
	Key  string `json:"public_key"` // as in authorized_keys; the collector talks only to who has it
	OutpostAbout
}

// Access is what an outpost gets.
type Access struct {
	Name         string `json:"name"`
	Token        string `json:"token"`
	CollectorKey string `json:"collector_key"` // the only one it lets in
}

func (a *OutpostAbout) check() error {
	a.clean()
	bad := len(a.Networks) == 0 || len(a.Networks) > maxRanges || len(a.Ports) == 0 || len(a.Ports) > maxRanges ||
		slices.ContainsFunc(a.Networks, func(n netip.Prefix) bool { return !n.IsValid() || n != n.Masked() }) ||
		slices.ContainsFunc(a.Ports, func(p int32) bool { return p < 1 || p > 65535 })
	if bad {
		return apperr.BadRequest("err.outpost_ranges")
	}
	return nil
}

// JoinOutpost trades the code for a token. Whoever was this outpost before is out.
func (s *Service) JoinOutpost(ctx context.Context, in NewOutpost, address string) (*Access, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(in.Key))
	if err != nil || key.Type() != ssh.KeyAlgoED25519 {
		return nil, apperr.BadRequest("err.outpost_ranges")
	}
	token, hash := auth.NewToken(outpostToken)
	out := &Access{Token: token}
	var id int64
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE outposts SET token_hash=$2, host_key=$3, networks=$4, ports=$5, hostname=$6, system=$7, version=$8, address=$9, joined_at=now(), code_hash=NULL, code_expires_at=NULL
			WHERE code_hash=$1 AND code_expires_at > now() RETURNING id, name`,
			auth.Hash(in.Code), hash, key.Marshal(), in.Networks, in.Ports, in.Hostname, in.System, in.Version, address).Scan(&id, &out.Name)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Unauthorized("err.helper_code_used")
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT login_key FROM collector), '')`).Scan(&out.CollectorKey); err != nil {
			return err
		}
		if out.CollectorKey == "" {
			return apperr.Conflict("err.outpost_no_collector")
		}
		return audit.Log(ctx, tx, 0, "outpost.join", "outpost", id, nil, map[string]any{"name": out.Name, "hostname": in.Hostname, "address": address, "networks": in.Networks, "ports": in.Ports})
	})
	if err != nil {
		return nil, err
	}
	s.lines.cut(id)
	return out, nil
}

// TellOutpost notes what an outpost says about itself when it starts.
func (s *Service) TellOutpost(ctx context.Context, token string, about OutpostAbout) error {
	id, err := s.OutpostCaller(ctx, token)
	if err != nil {
		return err
	}
	if err := about.check(); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var name string
		var before, after struct {
			Networks []netip.Prefix `json:"networks"`
			Ports    []int32        `json:"ports"`
		}
		if err := tx.QueryRow(ctx, `SELECT name, networks, ports FROM outposts WHERE id=$1 FOR UPDATE`, id).Scan(&name, &before.Networks, &before.Ports); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE outposts SET networks=$2, ports=$3, hostname=$4, system=$5, version=$6 WHERE id=$1`, id, about.Networks, about.Ports, about.Hostname, about.System, about.Version); err != nil {
			return err
		}
		if after.Networks, after.Ports = about.Networks, about.Ports; slices.Equal(before.Networks, after.Networks) && slices.Equal(before.Ports, after.Ports) {
			return nil
		}
		return audit.Log(ctx, tx, 0, "outpost.ranges", "outpost", id, before, after)
	})
}

// LeaveOutpost: it is being uninstalled.
func (s *Service) LeaveOutpost(ctx context.Context, token string) error {
	id, err := s.OutpostCaller(ctx, token)
	if err != nil {
		return err
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE outposts SET token_hash=NULL, host_key=NULL WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, 0, "outpost.leave", "outpost", id, nil, nil)
	})
	if err == nil {
		s.lines.cut(id)
	}
	return err
}
