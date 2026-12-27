package inventory

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Import is a list of hosts as text: one per line, "address; name; tags".
// Name and tags are optional, tags are separated by commas. Empty lines and
// lines starting with # are skipped.
type Import struct {
	Text   string   `json:"text"`
	Tags   []string `json:"tags"`  // for all new hosts
	Lists  []int64  `json:"lists"` // for all new hosts
	DryRun bool     `json:"dry_run"`
}

// Imported is the result for one line.
type Imported struct {
	Line    int      `json:"line"`
	Address string   `json:"address"`
	Name    string   `json:"name"`
	Tags    []string `json:"tags"`
	Status  string   `json:"status"` // new, exists, error
	Error   string   `json:"error"`  // key of the message
}

const maxImport = 5000

// ImportHosts adds many hosts. Hosts that exist stay as they are; with any
// faulty line nothing is saved, so the text can be corrected as a whole.
func (s *Service) ImportHosts(ctx context.Context, p *auth.Principal, in Import) ([]Imported, error) {
	if err := needSomewhere(p, PermEdit); err != nil {
		return nil, err
	}
	common, err := CleanTags(in.Tags)
	if err != nil {
		return nil, err
	}
	if in.Lists == nil {
		in.Lists = []int64{}
	}
	out := []Imported{}
	seen := map[string]bool{}
	faulty := false
	for i, l := range strings.Split(strings.ReplaceAll(in.Text, "\r", ""), "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(l, "\ufeff"))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if len(out) == maxImport {
			return nil, apperr.BadRequest("err.import_size")
		}
		col := strings.SplitN(l, ";", 4)
		for len(col) < 3 {
			col = append(col, "")
		}
		h := HostInput{Address: col[0], Name: col[1], Tags: append(strings.Split(col[2], ","), common...)}
		r := Imported{Line: i + 1, Status: "new"}
		err := h.clean()
		if len(col) > 3 {
			err = apperr.BadRequest("err.import_line")
		}
		r.Address, r.Name, r.Tags = h.Address, h.Name, h.Tags
		switch {
		case err != nil:
			r.Status, r.Error, r.Tags, faulty = "error", apperr.As(err).Message, []string{}, true
			r.Address = strings.TrimSpace(col[0]) // as typed, so the mistake can be seen
		case seen[h.Address]:
			r.Status, r.Error, faulty = "error", "err.import_twice", true
		}
		seen[h.Address] = true
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, apperr.BadRequest("err.import_empty")
	}
	addresses := make([]string, 0, len(out))
	for _, r := range out {
		addresses = append(addresses, r.Address)
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		// "exists" also for a host the person may not see: the address cannot be added twice
		rows, err := tx.Query(ctx, `SELECT address FROM hosts WHERE deleted_at IS NULL AND address = ANY($1)`, addresses)
		if err != nil {
			return err
		}
		known, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		have := map[string]bool{}
		for _, a := range known {
			have[a] = true
		}
		for i := range out {
			r := &out[i]
			if r.Status != "new" {
				continue
			}
			if have[r.Address] {
				r.Status = "exists"
				continue
			}
			if in.DryRun || faulty {
				continue
			}
			var id int64
			// names are resolved afterwards (Run), an IP address is known at once
			err := tx.QueryRow(ctx, `INSERT INTO hosts (name, address, ip, tags) VALUES ($1,$2,CASE WHEN $4 THEN $2::text::inet END,$3) RETURNING id`,
				r.Name, r.Address, r.Tags, isIP(r.Address)).Scan(&id)
			if db.IsUniqueViolation(err) {
				return apperr.Conflict("err.host_exists")
			}
			if err != nil {
				return err
			}
			if err := setLists(ctx, tx, p, id, in.Lists); err != nil {
				return err
			}
			if !p.Has(PermEdit) { // only into the own part
				if h, err := s.host(ctx, tx, p, id); err != nil || !h.CanEdit {
					return apperr.Forbidden("err.host_scope")
				}
			}
			if err := audit.Log(ctx, tx, p.UserID, "host.import", "host", id, nil, map[string]any{"name": r.Name, "address": r.Address, "tags": r.Tags}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !in.DryRun && !faulty {
		s.Wake()
	}
	return out, nil
}
