package inventory

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// TestSystem is the condition that a row counts as a test system: what is said
// for itself, else for the container it runs in, else for its server. The sets
// are read once and not again for each row; there are few of them.
func TestSystem(kind, alias string) string {
	const onHost = `.host_id IN (SELECT id FROM hosts WHERE test)`
	switch kind {
	case "hosts":
		return alias + `.test`
	case "containers":
		return `coalesce(` + alias + `.test, ` + alias + onHost + `)`
	}
	in := alias + `.container_id IN (SELECT id FROM containers WHERE `
	return `coalesce(` + alias + `.test, CASE WHEN ` + in + `test) THEN true WHEN ` + in + `NOT test) THEN false END, ` + alias + onHost + `)`
}

// testWhere is the filter for test systems: yes, no or both.
func testWhere(value, kind, alias string) (string, error) {
	switch value {
	case "":
		return "", nil
	case "yes":
		return TestSystem(kind, alias), nil
	case "no":
		return `NOT ` + TestSystem(kind, alias), nil
	}
	return "", apperr.BadRequest("err.filter")
}

// testProperty divides by it.
func testProperty(kind, alias string) property {
	return property{value: `CASE WHEN ` + TestSystem(kind, alias) + ` THEN 'yes' ELSE 'no' END`}
}

// TestChange says for several servers, websites, applications or containers whether they are tests.
type TestChange struct {
	IDs  []int64 `json:"ids"`
	Test *bool   `json:"test"` // null: like the container or server it is on, not for servers
}

// ChangeTests marks several as test systems or takes that back: all or none.
func (s *Service) ChangeTests(ctx context.Context, p *auth.Principal, kind string, in TestChange) error {
	if err := needSomewhere(p, PermEdit); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	if kind == "hosts" && in.Test == nil {
		return apperr.BadRequest("err.test")
	}
	k := Kinds[kind]
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs))) // always in the same order: no deadlocks
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range ids {
			if err := k.may(ctx, tx, p, id, PermEdit); err != nil {
				return err
			}
			var name string
			var before *bool
			if err := tx.QueryRow(ctx, `SELECT name::text, test FROM `+k.table+` WHERE id=$1 FOR UPDATE`, id).Scan(&name, &before); err != nil {
				return err
			}
			if before == in.Test || before != nil && in.Test != nil && *before == *in.Test {
				continue
			}
			if _, err := tx.Exec(ctx, `UPDATE `+k.table+` SET test=$2 WHERE id=$1`, id, in.Test); err != nil {
				return err
			}
			if err := audit.Log(ctx, tx, p.UserID, "test.save", k.entity, id, map[string]any{"name": name, "test": before}, map[string]any{"name": name, "test": in.Test}); err != nil {
				return err
			}
		}
		return nil
	})
}
