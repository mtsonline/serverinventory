package inventory

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Duties are the kinds of responsibility.
var Duties = []string{"technical", "business", "privacy"}

// Contact is a person or unit that can be responsible; it needs no account.
type Contact struct {
	ID      int64     `json:"id"`
	Kind    string    `json:"kind"` // person, unit
	Name    string    `json:"name"`
	Email   string    `json:"email"`
	Phone   string    `json:"phone"`
	Note    string    `json:"note"`
	Created time.Time `json:"created_at"`
	Updated time.Time `json:"updated_at"`
	Used    int       `json:"used"` // places where it is entered as responsible
	Mail    MailTo    `json:"mail"`
}

// MailTo says whether warnings go to the contact by mail, also without an account.
type MailTo struct {
	Level int        `json:"level"` // from this level on; 0: none
	Lang  string     `json:"lang"`
	State string     `json:"state"` // off, ask (the question goes out in a moment), asked, on, stopped (by the contact)
	Since *time.Time `json:"since"` // it has been so since then
}

// ContactInput is what a person sends for a contact.
type ContactInput struct {
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`
	Note  string `json:"note"`
}

const contactCols = `c.id, c.kind, c.name, c.email, c.phone, c.note, c.created_at, c.updated_at, (SELECT count(*) FROM duties d WHERE d.contact_id=c.id), c.mail_level, c.mail_lang, c.mail_state, c.mail_since`

// fields are where contactCols go.
func (c *Contact) fields() []any {
	return []any{&c.ID, &c.Kind, &c.Name, &c.Email, &c.Phone, &c.Note, &c.Created, &c.Updated, &c.Used, &c.Mail.Level, &c.Mail.Lang, &c.Mail.State, &c.Mail.Since}
}

// Contacts lists all contacts. With the permission for some areas only, a
// person sees contacts next to their hosts, not the whole list.
func (s *Service) Contacts(ctx context.Context, p *auth.Principal) ([]Contact, error) {
	if p == nil {
		return nil, apperr.Unauthorized("err.login_needed")
	}
	if !p.Has(PermContactsRead) && !p.Has(PermContactsEdit) {
		return nil, apperr.Forbidden("err.forbidden")
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+contactCols+` FROM contacts c ORDER BY lower(c.name), c.id`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Contact, error) {
		var c Contact
		return c, r.Scan(c.fields()...)
	})
	if out == nil {
		out = []Contact{}
	}
	return out, err
}

// SaveContact creates (id 0) or changes a contact.
func (s *Service) SaveContact(ctx context.Context, p *auth.Principal, id int64, in ContactInput) (int64, error) {
	if err := need(p, PermContactsEdit); err != nil {
		return 0, err
	}
	var err error
	if in.Kind != "person" && in.Kind != "unit" {
		return 0, apperr.BadRequest("err.contact")
	}
	if in.Name, err = line(in.Name, 200, false, "err.contact_name"); err != nil {
		return 0, err
	}
	if in.Email != "" {
		if in.Email, err = auth.NormEmail(in.Email); err != nil {
			return 0, err
		}
	}
	if in.Phone, err = line(in.Phone, 100, true, "err.contact"); err != nil {
		return 0, err
	}
	if in.Note, err = text(in.Note, 2000, true, "err.description"); err != nil {
		return 0, err
	}
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before any
		if id == 0 {
			err = tx.QueryRow(ctx, `INSERT INTO contacts (kind, name, email, phone, note) VALUES ($1,$2,$3,$4,$5) RETURNING id`, in.Kind, in.Name, in.Email, in.Phone, in.Note).Scan(&id)
		} else {
			var old ContactInput
			var mail string
			err := tx.QueryRow(ctx, `SELECT kind, name, email, phone, note, mail_state FROM contacts WHERE id=$1 FOR UPDATE`, id).Scan(&old.Kind, &old.Name, &old.Email, &old.Phone, &old.Note, &mail)
			if errors.Is(err, pgx.ErrNoRows) {
				return apperr.NotFound("err.not_found")
			}
			if err != nil {
				return err
			}
			before = old
			if mail != "off" && in.Email != old.Email {
				if err := newAddress(ctx, tx, p, id, in.Email); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE contacts SET kind=$2, name=$3, email=$4, phone=$5, note=$6, updated_at=now() WHERE id=$1`, id, in.Kind, in.Name, in.Email, in.Phone, in.Note)
			if err != nil {
				return err
			}
		}
		if err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "contact.save", "contact", id, before, in)
	})
	return id, err
}

// DeleteContact deletes a contact. One that is still responsible somewhere
// needs a replacement (0 = none: those places then have nobody).
func (s *Service) DeleteContact(ctx context.Context, p *auth.Principal, id int64, replace int64, force bool) error {
	if err := need(p, PermContactsEdit); err != nil {
		return err
	}
	if replace == id {
		return apperr.BadRequest("err.contact_replace")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before map[string]any
		err := tx.QueryRow(ctx, `SELECT to_jsonb(c) || jsonb_build_object('duties', (SELECT jsonb_agg(to_jsonb(d) - 'id' - 'contact_id') FROM duties d WHERE d.contact_id=c.id))
			FROM contacts c WHERE c.id=$1 FOR UPDATE`, id).Scan(&before)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("err.not_found")
		}
		if err != nil {
			return err
		}
		if before["duties"] != nil {
			switch {
			case replace != 0:
				_, err := tx.Exec(ctx, `INSERT INTO duties (contact_id, duty, host_id, list_id, network_id, site_id, app_id, container_id) SELECT $2, duty, host_id, list_id, network_id, site_id, app_id, container_id FROM duties WHERE contact_id=$1 ON CONFLICT DO NOTHING`, id, replace)
				if db.IsForeignKeyViolation(err) {
					return apperr.BadRequest("err.contact_replace")
				}
				if err != nil {
					return err
				}
			case !force:
				return apperr.Conflict("err.contact_used")
			}
			if _, err := tx.Exec(ctx, `DELETE FROM duties WHERE contact_id=$1`, id); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM contacts WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "contact.delete", "contact", id, before, map[string]any{"replaced_by": replace})
	})
}

// PurgeContacts deletes contacts that have been responsible for nothing as
// long as set (0: never). The log says that, but no longer who it was.
func (s *Service) PurgeContacts(ctx context.Context) error {
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE contacts c SET unused_since = CASE WHEN c.unused_since IS NULL THEN now() END
			WHERE (c.unused_since IS NULL) <> EXISTS (SELECT 1 FROM duties d WHERE d.contact_id=c.id)`); err != nil {
			return err
		}
		var days int
		if err := tx.QueryRow(ctx, `SELECT contact_days FROM settings`).Scan(&days); err != nil || days == 0 {
			return err
		}
		rows, err := tx.Query(ctx, `DELETE FROM contacts c WHERE unused_since < now() - make_interval(days => $1) AND NOT EXISTS (SELECT 1 FROM duties d WHERE d.contact_id=c.id) RETURNING id`, days)
		if err != nil {
			return err
		}
		gone, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, id := range gone {
			if err := audit.Log(ctx, tx, 0, "contact.purge", "contact", id, nil, map[string]any{"days": days}); err != nil {
				return err
			}
		}
		return nil
	})
}

// Duty is who is responsible for something, and where that is entered.
type Duty struct {
	Duty    string   `json:"duty"`
	Contact *Contact `json:"contact"` // null: entered, but the person may not see who
	From    string   `json:"from"`    // site, app, host, list, network
	Source  *Ref     `json:"source"`  // the list or network (null: here, or the person may not see it)
}

// duties returns who is responsible for the hosts matching where: per kind
// of responsibility the most precise entry: host, then list, then the
// smallest network that has one. own is "", or "site_id", "app_id" or "container_id" for the
// website or application @own of the host, which comes before all others.
func (s *Service) duties(ctx context.Context, p *auth.Principal, where, own string, a pgx.NamedArgs) (map[int64][]Duty, error) {
	mine, rank, from := "", "", ""
	if own != "" {
		mine, rank, from = ` OR d.`+own+`=@own`, `WHEN d.`+own+` IS NOT NULL THEN 2000 `, `WHEN 2000 THEN '`+strings.TrimSuffix(own, "_id")+`' `
	}
	rows, err := s.Pool.Query(ctx, `
		WITH d AS (
			SELECT h.id AS host, d.duty, d.contact_id, d.list_id, d.network_id, `+hostsWith(p, PermContactsRead)+` AS readable,
				CASE `+rank+`WHEN d.host_id IS NOT NULL THEN 1000 WHEN d.list_id IS NOT NULL THEN 500 ELSE masklen(dn.cidr) END AS prec
			FROM hosts h JOIN duties d ON d.host_id=h.id OR d.list_id IN (SELECT list_id FROM host_list_members WHERE host_id=h.id)
				OR d.network_id IN (SELECT id FROM networks x WHERE h.ip <<= x.cidr)`+mine+`
			LEFT JOIN networks dn ON dn.id=d.network_id
			WHERE `+where+`),
		best AS (SELECT *, rank() OVER (PARTITION BY host, duty ORDER BY prec DESC) AS r FROM d)
		SELECT b.host, b.duty, b.readable, CASE b.prec `+from+`WHEN 1000 THEN 'host' WHEN 500 THEN 'list' ELSE 'network' END,
			(SELECT json_build_object('id', l.id, 'name', l.name) FROM host_lists l WHERE l.id=b.list_id AND `+listsWith(p, PermView)+`),
			(SELECT json_build_object('id', n.id, 'name', n.name, 'cidr', n.cidr::text) FROM networks n WHERE n.id=b.network_id AND `+networksWith(p, PermView)+`),
			`+contactCols+`
		FROM best b JOIN contacts c ON c.id=b.contact_id WHERE b.r=1 ORDER BY b.host, b.duty, lower(c.name), c.id`, a)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Duty{}
	for rows.Next() {
		var host int64
		var readable bool
		var list, network *Ref
		var d Duty
		var c Contact
		if err := rows.Scan(append([]any{&host, &d.Duty, &readable, &d.From, &list, &network}, c.fields()...)...); err != nil {
			return nil, err
		}
		if d.Source = list; list == nil {
			d.Source = network
		}
		if readable {
			d.Contact = &c
		}
		// several people nobody may see are one line
		if n := len(out[host]); !readable && n > 0 && out[host][n-1].Duty == d.Duty && out[host][n-1].Contact == nil {
			continue
		}
		out[host] = append(out[host], d)
	}
	return out, rows.Err()
}

// HostDuties returns who is responsible for a host.
func (s *Service) HostDuties(ctx context.Context, p *auth.Principal, id int64) ([]Duty, error) {
	if err := needSomewhere(p, PermView); err != nil {
		return nil, err
	}
	if err := Kinds["hosts"].may(ctx, s.Pool, p, id, PermView); err != nil {
		return nil, err
	}
	d, err := s.duties(ctx, p, `h.id=@id`, "", args(p, pgx.NamedArgs{"id": id}))
	if err != nil {
		return nil, err
	}
	if d[id] == nil {
		return []Duty{}, nil
	}
	return d[id], nil
}

// Assigned is an entry of who is responsible, set at the object itself.
type Assigned struct {
	Duty      string `json:"duty"`
	ContactID int64  `json:"contact_id"`
}

// Entry is Assigned with the contact itself.
type Entry struct {
	Assigned
	Contact Contact `json:"contact"`
}

// ObjectDuties lists what is entered at the object itself. A list or
// network does not take entries from elsewhere.
func (s *Service) ObjectDuties(ctx context.Context, p *auth.Principal, kind string, id int64) ([]Entry, error) {
	if err := needSomewhere(p, PermContactsRead); err != nil {
		return nil, err
	}
	k := Kinds[kind]
	if err := k.may(ctx, s.Pool, p, id, PermContactsRead); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT o.duty, o.contact_id, `+contactCols+` FROM duties o JOIN contacts c ON c.id=o.contact_id
		WHERE o.`+k.column+`=$1 ORDER BY o.duty, lower(c.name), c.id`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Entry, error) {
		var e Entry
		c := &e.Contact
		err := r.Scan(append([]any{&e.Duty, &e.ContactID}, c.fields()...)...)
		return e, err
	})
	if out == nil {
		out = []Entry{}
	}
	return out, err
}

func objectDuties(ctx context.Context, q db.Querier, k Kind, id int64) ([]Assigned, error) {
	rows, err := q.Query(ctx, `SELECT duty, contact_id FROM duties WHERE `+k.column+`=$1 ORDER BY duty, contact_id`, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Assigned])
	if out == nil {
		out = []Assigned{}
	}
	return out, err
}

// SaveDuties replaces what is entered at the object itself.
func (s *Service) SaveDuties(ctx context.Context, p *auth.Principal, kind string, id int64, in []Assigned) error {
	if err := needSomewhere(p, PermEdit); err != nil {
		return err
	}
	if len(in) > 50 || slices.ContainsFunc(in, func(a Assigned) bool { return !slices.Contains(Duties, a.Duty) }) {
		return apperr.BadRequest("err.duty")
	}
	k := Kinds[kind]
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		// nobody replaces entries they cannot see
		for _, perm := range []string{PermEdit, PermContactsRead} {
			if err := k.may(ctx, tx, p, id, perm); err != nil {
				return err
			}
		}
		before, err := objectDuties(ctx, tx, k, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM duties WHERE `+k.column+`=$1`, id); err != nil {
			return err
		}
		for _, a := range in {
			_, err := tx.Exec(ctx, `INSERT INTO duties (`+k.column+`, duty, contact_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, a.Duty, a.ContactID)
			if db.IsForeignKeyViolation(err) {
				return apperr.BadRequest("err.contact_unknown")
			}
			if err != nil {
				return err
			}
		}
		return audit.Log(ctx, tx, p.UserID, "duty.save", k.entity, id, before, in)
	})
}

// DutyChange enters or removes one responsibility on several objects.
type DutyChange struct {
	IDs       []int64 `json:"ids"`
	Duty      string  `json:"duty"`
	ContactID int64   `json:"contact_id"`
	Remove    bool    `json:"remove"`
}

// ChangeDuties changes one responsibility of several websites, applications
// or containers; the others stay. All or none.
func (s *Service) ChangeDuties(ctx context.Context, p *auth.Principal, kind string, in DutyChange) error {
	if err := needSomewhere(p, PermEdit); err != nil {
		return err
	}
	if len(in.IDs) == 0 || len(in.IDs) > 1000 {
		return apperr.BadRequest("err.bulk")
	}
	if !slices.Contains(Duties, in.Duty) {
		return apperr.BadRequest("err.duty")
	}
	k := Kinds[kind]
	ids := slices.Compact(slices.Sorted(slices.Values(in.IDs))) // always in the same order: no deadlocks
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		for _, id := range ids {
			for _, perm := range []string{PermEdit, PermContactsRead} {
				if err := k.may(ctx, tx, p, id, perm); err != nil {
					return err
				}
			}
			before, err := objectDuties(ctx, tx, k, id)
			if err != nil {
				return err
			}
			if in.Remove {
				_, err = tx.Exec(ctx, `DELETE FROM duties WHERE `+k.column+`=$1 AND duty=$2 AND contact_id=$3`, id, in.Duty, in.ContactID)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO duties (`+k.column+`, duty, contact_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, id, in.Duty, in.ContactID)
			}
			if db.IsForeignKeyViolation(err) {
				return apperr.BadRequest("err.contact_unknown")
			}
			if err != nil {
				return err
			}
			after, err := objectDuties(ctx, tx, k, id)
			if err != nil {
				return err
			}
			if len(after) > 50 {
				return apperr.BadRequest("err.duty")
			}
			if len(after) != len(before) {
				if err := audit.Log(ctx, tx, p.UserID, "duty.save", k.entity, id, before, after); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
