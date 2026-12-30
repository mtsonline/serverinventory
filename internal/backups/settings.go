package backups

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/probe"
)

// Settings say whether the app looks after backups at all. Many servers are
// backed up centrally, where that is watched too, so it is off by itself.
type Settings struct {
	On bool `json:"on"`
}

// On says whether it does. While it does not, nothing is read, shown or
// warned about; what was entered stays.
func On(ctx context.Context, q db.Querier) (bool, error) {
	var on bool
	err := q.QueryRow(ctx, `SELECT backups FROM settings`).Scan(&on)
	return on, err
}

// Needed is On as an error for whoever asks about backups.
func (s *Service) Needed(ctx context.Context) error { return needed(ctx, s.Pool) }

func needed(ctx context.Context, q db.Querier) error {
	on, err := On(ctx, q)
	if err == nil && !on {
		return apperr.NotFound("err.backups_off")
	}
	return err
}

// Modules leaves out what reads backups while they are switched off, also
// from the rights that sudo is to give.
func Modules(ctx context.Context, q db.Querier) ([]probe.Manifest, error) {
	on, err := On(ctx, q)
	out := []probe.Manifest{}
	for _, m := range probe.Manifests() {
		if on || !Reads(m.ID) {
			out = append(out, m)
		}
	}
	return out, err
}

// Reads says whether a module is only there for backups.
func Reads(module string) bool { return module == "backups" || module == "backup_files" }

// Settings returns them (admin).
func (s *Service) Settings(ctx context.Context, p *auth.Principal) (Settings, error) {
	if !p.Admin() {
		return Settings{}, apperr.Forbidden("err.forbidden")
	}
	on, err := On(ctx, s.Pool)
	return Settings{on}, err
}

// SaveSettings changes them (admin). Switching off deletes nothing; the
// database takes care of the warnings and of what is no longer known.
func (s *Service) SaveSettings(ctx context.Context, p *auth.Principal, in Settings) error {
	if !p.Admin() {
		return apperr.Forbidden("err.forbidden")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before Settings
		if err := tx.QueryRow(ctx, `SELECT backups FROM settings FOR UPDATE`).Scan(&before.On); err != nil {
			return err
		}
		if before == in {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET backups=$1`, in.On); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "backup.settings", "settings", 0, before, in)
	})
}
