package connect

import (
	"context"
	"net/netip"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/ownnet"
)

// OwnNet is the list of what may be asked at all.
type OwnNet struct {
	Entries []string `json:"entries"` // names, *.names, addresses, networks; none: no limit
}

// OutsideHost is a server the list does not have.
type OutsideHost struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// OutsideNet is a network the list does not have, or only a part of it.
type OutsideNet struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	CIDR string `json:"cidr"`
	Part bool   `json:"part"`
}

// OwnNetEffect says what a list leaves out.
type OwnNetEffect struct {
	OwnNet
	Hosts    int           `json:"hosts"`    // servers outside
	Examples []OutsideHost `json:"examples"` // the first of them
	Networks []OutsideNet  `json:"networks"`
}

const outsideShown = 50 // of each kind

func (in *OwnNet) clean() error {
	out := []string{}
	for _, e := range in.Entries {
		x, ok := ownnet.Clean(e)
		if !ok {
			return apperr.BadRequest("err.own_net")
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) > ownnet.Max {
		return apperr.BadRequest("err.own_net_many")
	}
	in.Entries = out
	return nil
}

// outside returns the hosts and networks a list leaves out.
func outside(ctx context.Context, q db.Querier, l ownnet.List) ([]OutsideHost, []OutsideNet, error) {
	hosts, nets := []OutsideHost{}, []OutsideNet{}
	if !l.On() {
		return hosts, nets, nil
	}
	rows, err := q.Query(ctx, `SELECT id, name::text, address, ip FROM hosts WHERE deleted_at IS NULL ORDER BY name, id`)
	if err != nil {
		return nil, nil, err
	}
	var h OutsideHost
	var ip *netip.Addr
	if _, err := pgx.ForEachRow(rows, []any{&h.ID, &h.Name, &h.Address, &ip}, func() error {
		if !l.Host(h.Address, ip) {
			hosts = append(hosts, h)
		}
		return nil
	}); err != nil {
		return nil, nil, err
	}
	if rows, err = q.Query(ctx, `SELECT id, name, cidr FROM networks ORDER BY cidr`); err != nil {
		return nil, nil, err
	}
	var n OutsideNet
	var cidr netip.Prefix
	_, err = pgx.ForEachRow(rows, []any{&n.ID, &n.Name, &cidr}, func() error {
		if c := l.Covers(cidr); c != "all" {
			nets = append(nets, OutsideNet{n.ID, n.Name, cidr.String(), c == "part"})
		}
		return nil
	})
	return hosts, nets, err
}

func effect(ctx context.Context, q db.Querier, in OwnNet) (*OwnNetEffect, error) {
	hosts, nets, err := outside(ctx, q, ownnet.New(in.Entries))
	if err != nil {
		return nil, err
	}
	return &OwnNetEffect{OwnNet: in, Hosts: len(hosts), Examples: hosts[:min(len(hosts), outsideShown)], Networks: nets[:min(len(nets), outsideShown)]}, nil
}

// OwnNet returns the list and what is outside of it now. Only
// for admins: they see every server.
func (s *Service) OwnNet(ctx context.Context, p *auth.Principal) (*OwnNetEffect, error) {
	if !p.Admin() {
		return nil, apperr.Forbidden("err.forbidden")
	}
	e, err := ownnet.Entries(ctx, s.Pool, "")
	if err != nil {
		return nil, err
	}
	return effect(ctx, s.Pool, OwnNet{e})
}

// TryOwnNet says what a list would leave out, without saving it (admin).
func (s *Service) TryOwnNet(ctx context.Context, p *auth.Principal, in OwnNet) (*OwnNetEffect, error) {
	if !p.Admin() {
		return nil, apperr.Forbidden("err.forbidden")
	}
	if err := in.clean(); err != nil {
		return nil, err
	}
	return effect(ctx, s.Pool, in)
}

// SaveOwnNet replaces the list (admin). It counts from the next connection on.
func (s *Service) SaveOwnNet(ctx context.Context, p *auth.Principal, in OwnNet) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	if err := in.clean(); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		before, err := ownnet.Entries(ctx, tx, ` FOR UPDATE`)
		if err != nil {
			return err
		}
		if slices.Equal(before, in.Entries) {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET own_net=$1`, in.Entries); err != nil {
			return err
		}
		// what is outside now says so soon, and what was gets its turn; the same for the way through a jump host
		hosts, _, err := outside(ctx, tx, ownnet.New(in.Entries))
		if err != nil {
			return err
		}
		ids := make([]int64, 0, len(hosts))
		for _, h := range hosts {
			ids = append(ids, h.ID)
		}
		if _, err := tx.Exec(ctx, `UPDATE host_checks SET next_at=clock_timestamp() WHERE (next_at > now() OR lease_until IS NOT NULL)
			AND (host_id = ANY($1) AND (state <> 'outside' OR lease_until IS NOT NULL) OR state IN ('outside', 'jump') AND NOT host_id = ANY($1))`, ids); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site_visits SET next_at=now(), lease_until=NULL WHERE state='outside' OR lease_until IS NOT NULL`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site_targets SET next_at=now(), lease_until=NULL`); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "own_net.save", "settings", 0, OwnNet{before}, in)
	})
}
