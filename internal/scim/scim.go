// Package scim lets an identity provider (Microsoft Entra ID, Okta, …) keep
// people and groups up to date through SCIM 2.0 (RFC 7643, RFC 7644). Unlike
// the sync with LDAP, the provider calls us. It never logs anybody in, and it
// gives no rights by itself: admins give roles to the groups it creates.
//
// The provider sees only what it created or what was linked to it, never the
// other accounts and groups.
package scim

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Path is where the provider finds the interface.
const Path = "/scim/v2"

const (
	// TokenPrefix marks the tokens of the provider.
	TokenPrefix = "si_scim_"
	maxTokens   = 10
	maxDays     = 3650
)

// Service is the interface for the provider and its settings.
type Service struct {
	Pool    *pgxpool.Pool
	BaseURL *url.URL
}

// Token is a token of the provider, without the token itself.
type Token struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Created  time.Time  `json:"created_at"`
	Expires  *time.Time `json:"expires_at"` // null: never
	LastUsed *time.Time `json:"last_used"`
	Expired  bool       `json:"expired"`
	Soon     bool       `json:"expires_soon"` // within 30 days
}

// Settings are what admins see.
type Settings struct {
	Enabled      bool       `json:"enabled"`
	LinkExisting bool       `json:"link_existing"`
	URL          string     `json:"url"` // to enter at the provider
	Users        int        `json:"users"`
	Groups       int        `json:"groups"`
	LastRequest  *time.Time `json:"last_request_at"`
	Tokens       []Token    `json:"tokens"`
}

// Input is what admins change.
type Input struct {
	Enabled      bool `json:"enabled"`
	LinkExisting bool `json:"link_existing"`
}

// TokenInput describes a new token.
type TokenInput struct {
	Name string `json:"name"`
	Days int    `json:"days"` // valid for so many days; 0: without end
}

// NewToken is a new token; it is shown only once.
type NewToken struct {
	ID    int64  `json:"id"`
	Token string `json:"token"`
}

func needAdmin(p *auth.Principal) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	return nil
}

func (s *Service) base() string { return strings.TrimRight(s.BaseURL.String(), "/") + Path }

// Get returns the settings (admin).
func (s *Service) Get(ctx context.Context, p *auth.Principal) (Settings, error) {
	if err := needAdmin(p); err != nil {
		return Settings{}, err
	}
	st := Settings{URL: s.base()}
	err := s.Pool.QueryRow(ctx, `SELECT enabled, link_existing, last_request_at, (SELECT count(*) FROM scim_users WHERE deleted_at IS NULL),
		(SELECT count(*) FROM scim_groups WHERE deleted_at IS NULL) FROM scim_settings`).Scan(&st.Enabled, &st.LinkExisting, &st.LastRequest, &st.Users, &st.Groups)
	if err != nil {
		return st, err
	}
	st.Tokens, err = db.List(ctx, s.Pool, pgx.RowToStructByPos[Token], `SELECT id, name, created_at, expires_at, last_used,
		coalesce(expires_at <= now(), false), coalesce(expires_at > now() AND expires_at < now() + interval '30 days', false) FROM scim_tokens ORDER BY id`)
	return st, err
}

// Save changes the settings (admin).
func (s *Service) Save(ctx context.Context, p *auth.Principal, in Input) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before Input
		if err := tx.QueryRow(ctx, `SELECT enabled, link_existing FROM scim_settings FOR UPDATE`).Scan(&before.Enabled, &before.LinkExisting); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE scim_settings SET enabled=$1, link_existing=$2`, in.Enabled, in.LinkExisting); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scim.settings", "scim_settings", 0, before, in)
	})
}

// AddToken makes a token for the provider (admin).
func (s *Service) AddToken(ctx context.Context, p *auth.Principal, in TokenInput) (NewToken, error) {
	var out NewToken
	if err := needAdmin(p); err != nil {
		return out, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || !line(in.Name, 100) {
		return out, apperr.BadRequest("err.name")
	}
	if in.Days < 0 || in.Days > maxDays {
		return out, apperr.BadRequest("err.scim_days")
	}
	token, hash := auth.NewToken(TokenPrefix)
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM scim_settings FOR UPDATE) l, scim_tokens`).Scan(&n); err != nil {
			return err
		}
		if n >= maxTokens {
			return apperr.Conflict("err.scim_tokens")
		}
		if err := tx.QueryRow(ctx, `INSERT INTO scim_tokens (name, token_hash, expires_at) VALUES ($1, $2, CASE WHEN $3::int > 0 THEN now() + make_interval(days => $3::int) END) RETURNING id`,
			in.Name, hash, in.Days).Scan(&out.ID); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scim.token_create", "scim_token", out.ID, nil, in)
	})
	if err == nil {
		out.Token = token
	}
	return out, err
}

// DeleteToken removes a token (admin); it is refused at once.
func (s *Service) DeleteToken(ctx context.Context, p *auth.Principal, id int64) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(ctx, `DELETE FROM scim_tokens WHERE id=$1 RETURNING name`, id).Scan(&name)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "scim.token_delete", "scim_token", id, map[string]any{"name": name}, nil)
	})
}

// allowed checks the token of a request and whether the interface is on.
func (s *Service) allowed(ctx context.Context, token string) error {
	if !strings.HasPrefix(token, TokenPrefix) {
		return errToken
	}
	var id int64
	err := s.Pool.QueryRow(ctx, `SELECT id FROM scim_tokens WHERE token_hash=$1 AND (expires_at IS NULL OR expires_at > now())`, auth.Hash(token)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return errToken
	}
	if err != nil {
		return err
	}
	var on bool
	if err := s.Pool.QueryRow(ctx, `SELECT enabled FROM scim_settings`).Scan(&on); err != nil {
		return err
	}
	if !on {
		return errOff
	}
	// once a minute is enough to see that it is in use
	if _, err := s.Pool.Exec(ctx, `UPDATE scim_tokens SET last_used=now() WHERE id=$1 AND (last_used IS NULL OR last_used < now() - interval '1 minute')`, id); err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `UPDATE scim_settings SET last_request_at=now() WHERE last_request_at IS NULL OR last_request_at < now() - interval '1 minute'`)
	return err
}
