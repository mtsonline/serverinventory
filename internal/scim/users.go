package scim

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
)

// user is a person as the provider knows it. The app keeps one mail address.
type user struct {
	uid         int64
	ID          string
	ExternalID  string
	UserName    string
	DisplayName string
	Formatted   string
	Given       string
	Family      string
	Email       string
	EmailType   string // empty: the address comes from the user name
	Active      bool
	Created     time.Time
	Updated     time.Time
	Groups      []ref

	said     bool // the provider sent active, also if it is so already
	primary  bool // Email was sent as the primary one
	disabled bool // the account is disabled (by whomever)
}

// ref is a group of a person, or a member of a group.
type ref struct {
	Value   string `json:"value"`
	Ref     string `json:"$ref,omitempty"`
	Display string `json:"display,omitempty"`
	Type    string `json:"type,omitempty"`
}

const userFrom = ` FROM scim_users x JOIN users u ON u.id=x.user_id WHERE x.deleted_at IS NULL AND u.kind='user'`

const userSelect = `SELECT u.id, x.id::text, x.external_id, x.user_name, x.display_name, x.formatted, x.given_name, x.family_name, u.email, x.email_type,
	u.disabled_at IS NOT NULL, x.created_at, x.updated_at,
	coalesce((SELECT jsonb_agg(jsonb_build_object('value', sg.id, 'display', g.name) ORDER BY g.id) FROM user_groups ug JOIN scim_groups sg ON sg.group_id=ug.group_id AND sg.deleted_at IS NULL
		JOIN groups g ON g.id=ug.group_id WHERE ug.user_id=u.id), '[]')` + userFrom

func scanUser(r pgx.CollectableRow) (user, error) {
	var u user
	err := r.Scan(&u.uid, &u.ID, &u.ExternalID, &u.UserName, &u.DisplayName, &u.Formatted, &u.Given, &u.Family, &u.Email, &u.EmailType,
		&u.disabled, &u.Created, &u.Updated, &u.Groups)
	u.Active = !u.disabled
	return u, err
}

var userColumns = map[string]column{
	"id": {sql: "x.id::text", kind: 'x'}, "externalid": {sql: "x.external_id", kind: 'x'}, "username": {sql: "x.user_name", kind: 's'},
	"displayname": {sql: "x.display_name", kind: 's'}, "name.formatted": {sql: "x.formatted", kind: 's'}, "name.givenname": {sql: "x.given_name", kind: 's'},
	"name.familyname": {sql: "x.family_name", kind: 's'}, "emails": {sql: "u.email", kind: 's'}, "emails.value": {sql: "u.email", kind: 's'},
	"emails.type": {sql: "coalesce(nullif(x.email_type, ''), 'work')", kind: 's'}, "emails.primary": {sql: "true", kind: 'b'}, "active": {sql: "(u.disabled_at IS NULL)", kind: 'b'},
	"meta.resourcetype": {sql: "'User'", kind: 's'}, "meta.created": {sql: "x.created_at", kind: 't'}, "meta.lastmodified": {sql: "x.updated_at", kind: 't'},
	"groups": inGroup("sg.id::text", 'x'), "groups.value": inGroup("sg.id::text", 'x'), "groups.display": inGroup("g.name", 's'),
}

func inGroup(sql string, kind byte) column {
	return column{sql: sql, kind: kind, in: `EXISTS (SELECT 1 FROM user_groups ug JOIN groups g ON g.id=ug.group_id JOIN scim_groups sg ON sg.group_id=g.id AND sg.deleted_at IS NULL WHERE ug.user_id=u.id AND %s)`}
}

func getUser(ctx context.Context, q db.Querier, id string) (user, error) {
	l, err := db.List(ctx, q, scanUser, userSelect+` AND x.id::text=$1`, strings.ToLower(id))
	if err != nil {
		return user{}, err
	}
	if len(l) == 0 {
		return user{}, errNoUser
	}
	return l[0], nil
}

// ---- what the provider sends

func text(attr string, v any, max int) (string, error) {
	if v == nil {
		return "", nil
	}
	t, ok := v.(string)
	if !ok || !line(t, max) {
		return "", badValue(attr + " must be a short text in one line.")
	}
	return strings.TrimSpace(t), nil
}

// set takes over one attribute (nil: remove it). Attributes this app has no
// use for are left out; /Schemas tells which ones it keeps.
func (u *user) set(attr string, v any) error {
	var err error
	switch attr = attrName(attr); attr {
	case "externalid":
		u.ExternalID, err = text(attr, v, 500)
	case "username":
		u.UserName, err = text(attr, v, 254)
	case "displayname":
		u.DisplayName, err = text(attr, v, 200)
	case "name.formatted":
		u.Formatted, err = text(attr, v, 200)
	case "name.givenname":
		u.Given, err = text(attr, v, 200)
	case "name.familyname":
		u.Family, err = text(attr, v, 200)
	case "name":
		if v == nil {
			u.Formatted, u.Given, u.Family = "", "", ""
			return nil
		}
		m, ok := v.(map[string]any)
		if !ok {
			return badValue("name must be an object.")
		}
		for k, x := range m {
			if err := u.set("name."+k, x); err != nil {
				return err
			}
		}
	case "active":
		b, ok := truth(v)
		if !ok {
			return badValue("active must be true or false.")
		}
		u.Active, u.said = b, true
	case "emails":
		return u.setEmails(v)
	case "emails.value":
		if u.Email, err = text(attr, v, 254); u.EmailType == "" {
			u.EmailType = "work"
		}
	}
	return err
}

// setEmails picks one address of the list: the primary one, else the one for
// work, else the first. Without any the user name has to be one.
func (u *user) setEmails(v any) error {
	list, ok := v.([]any)
	if v != nil && !ok {
		list = []any{v}
	}
	best := 0
	u.Email, u.EmailType, u.primary = "", "", false
	for _, e := range list {
		m := map[string]any{}
		switch e := e.(type) {
		case string:
			m["value"] = e
		case map[string]any:
			for k, x := range e {
				m[strings.ToLower(k)] = x
			}
		default:
			return badValue("emails must be a list of objects with value and type.")
		}
		addr, err := text("emails.value", m["value"], 254)
		if err != nil {
			return err
		}
		kind, err := text("emails.type", m["type"], 50)
		if err != nil {
			return err
		}
		if addr == "" {
			continue
		}
		if kind == "" {
			kind = "work"
		}
		rank := 1
		if strings.EqualFold(kind, "work") {
			rank = 2
		}
		if p, _ := truth(m["primary"]); p {
			rank = 3
		}
		if rank > best {
			best, u.Email, u.EmailType, u.primary = rank, addr, kind, rank == 3
		}
	}
	return nil
}

// email gives an attribute of the one address, for paths such as emails[type eq "work"].
func (u *user) email(attr string) any {
	switch attr {
	case "emails.type":
		if u.EmailType == "" {
			return "work"
		}
		return u.EmailType
	case "emails.primary":
		return true
	case "emails.value", "emails":
		return u.Email
	}
	return ""
}

// check completes and validates a person before it is saved.
func (u *user) check() error {
	if u.UserName == "" {
		return badValue("userName is required.")
	}
	if u.EmailType == "" {
		// no address of its own: the user name, if it is one, else the one the account has
		if e, err := auth.NormEmail(u.UserName); err == nil {
			u.Email = e
		}
	}
	e, err := auth.NormEmail(u.Email)
	if err != nil {
		return badValue("A valid e-mail address is required, in emails or as userName.")
	}
	u.Email = e
	return nil
}

// name is what the app shows for the person.
func (u *user) name() string {
	for _, n := range []string{u.DisplayName, u.Formatted, strings.TrimSpace(u.Given + " " + u.Family)} {
		if r := []rune(n); len(r) > 200 {
			return string(r[:200])
		} else if n != "" {
			return n
		}
	}
	return ""
}

func readUser(u *user, body map[string]any) error {
	for k, v := range body {
		if v == nil {
			continue // the same as left out (RFC 7643, 2.5)
		}
		if err := u.set(k, v); err != nil {
			return err
		}
	}
	return u.check()
}

// ---- changes

// writeLock lets the requests of the provider change things one after the
// other: the checks for names already taken and for the last administrator
// then hold.
const writeLock = 7_420_515_002

func (s *Service) change(ctx context.Context, do func(tx pgx.Tx) error) error {
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(writeLock)); err != nil {
			return err
		}
		had := auth.HasAdmin(ctx, tx)
		if err := do(tx); err != nil {
			return err
		}
		if had && !auth.HasAdmin(ctx, tx) {
			return errLastAdmin
		}
		return nil
	})
	if db.IsUniqueViolation(err) { // somebody in the administration was faster
		return conflict("The name or the address is already in use.")
	}
	return err
}

// create makes an account, or takes the one with the same address or user name.
func (s *Service) create(ctx context.Context, body map[string]any) (user, error) {
	u := user{Active: true}
	if err := readUser(&u, body); err != nil {
		return u, err
	}
	err := s.change(ctx, func(tx pgx.Tx) error {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM scim_users WHERE deleted_at IS NULL AND lower(user_name)=lower($1))`, u.UserName).Scan(&live); err != nil {
			return err
		}
		if live {
			return conflict("There is already a user with this userName.")
		}
		var link, known bool
		if err := tx.QueryRow(ctx, `SELECT link_existing FROM scim_settings`).Scan(&link); err != nil {
			return err
		}
		uname, _ := auth.ValidUsername(u.UserName)
		err := tx.QueryRow(ctx, `SELECT u.id, u.disabled_at IS NOT NULL, x.user_id IS NOT NULL, x.user_id IS NOT NULL AND x.deleted_at IS NULL
			FROM users u LEFT JOIN scim_users x ON x.user_id=u.id WHERE u.kind='user' AND (u.email=$1 OR $2 <> '' AND lower(u.username)=lower($2))
			ORDER BY u.email=$1 DESC LIMIT 1`, u.Email, uname).Scan(&u.uid, &u.disabled, &known, &live)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if err := tx.QueryRow(ctx, `INSERT INTO users (email, name) VALUES ($1,$2) RETURNING id`, u.Email, u.name()).Scan(&u.uid); err != nil {
				return err
			}
			if err := audit.Log(ctx, tx, 0, "user.create", "user", u.uid, nil, map[string]any{"email": u.Email, "via": "scim"}); err != nil {
				return err
			}
		case err != nil:
			return err
		case live:
			return conflict("There is already a user with this e-mail address.")
		case !known && !link:
			return conflict("An account with this e-mail address or user name exists, and linking existing accounts is switched off in the administration.")
		default:
			if err := audit.Log(ctx, tx, 0, "user.identity_link", "user", u.uid, nil, map[string]any{"provider": "scim", "via": "scim"}); err != nil {
				return err
			}
		}
		if err := auth.LockAccount(ctx, tx, u.uid); err != nil {
			return err
		}
		// back after it was removed: the same account with a new id
		if err := tx.QueryRow(ctx, `INSERT INTO scim_users (user_id, user_name) VALUES ($1,$2) ON CONFLICT (user_id) DO UPDATE SET id=gen_random_uuid(), user_name=$2,
			created_at=now(), deleted_at=NULL RETURNING id::text`, u.uid, u.UserName).Scan(&u.ID); err != nil {
			return err
		}
		if err := store(ctx, tx, &u); err != nil {
			return err
		}
		u, err = getUser(ctx, tx, u.ID)
		return err
	})
	return u, err
}

// update changes a person: edit gets it as it is now.
func (s *Service) update(ctx context.Context, id string, edit func(*user) error) (user, error) {
	var u user
	err := s.change(ctx, func(tx pgx.Tx) error {
		var err error
		if u, err = getUser(ctx, tx, id); err != nil {
			return err
		}
		before := u
		if err := edit(&u); err != nil {
			return err
		}
		if err := u.check(); err != nil {
			return err
		}
		if u.same(before) {
			return nil
		}
		if err := store(ctx, tx, &u); err != nil {
			return err
		}
		u, err = getUser(ctx, tx, id)
		return err
	})
	return u, err
}

func (u *user) same(o user) bool {
	return u.ExternalID == o.ExternalID && u.UserName == o.UserName && u.DisplayName == o.DisplayName && u.Formatted == o.Formatted &&
		u.Given == o.Given && u.Family == o.Family && u.Email == o.Email && u.EmailType == o.EmailType && u.Active == o.Active && (u.Active || !u.said)
}

// replace is PUT: what is left out is removed, except active and the mail
// address, which an account cannot be without.
func replace(body map[string]any) func(*user) error {
	return func(u *user) error {
		// the old address counts if neither emails nor userName brings one (check)
		u.ExternalID, u.UserName, u.DisplayName, u.Formatted, u.Given, u.Family, u.EmailType = "", "", "", "", "", "", ""
		return readUser(u, body)
	}
}

// store writes a person to the account.
func store(ctx context.Context, tx pgx.Tx, u *user) error {
	if err := auth.LockAccount(ctx, tx, u.uid); err != nil { // first, like everybody else: otherwise two could wait for each other
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE scim_users SET external_id=$2, user_name=$3, display_name=$4, formatted=$5, given_name=$6, family_name=$7, email_type=$8,
		updated_at=now() WHERE user_id=$1`, u.uid, u.ExternalID, u.UserName, u.DisplayName, u.Formatted, u.Given, u.Family, u.EmailType); err != nil {
		if db.IsUniqueViolation(err) {
			return conflict("There is already a user with this userName.")
		}
		return err
	}
	var email, name, username string
	if err := tx.QueryRow(ctx, `SELECT email, name, coalesce(username, '') FROM users WHERE id=$1 FOR UPDATE`, u.uid).Scan(&email, &name, &username); err != nil {
		return err
	}
	if email != u.Email {
		if _, err := tx.Exec(ctx, `UPDATE users SET email=$2 WHERE id=$1`, u.uid, u.Email); err != nil {
			if db.IsUniqueViolation(err) {
				return conflict("Another account already has this e-mail address.")
			}
			return err
		}
		if err := audit.Log(ctx, tx, 0, "user.email", "user", u.uid, map[string]any{"email": email}, map[string]any{"email": u.Email, "via": "scim"}); err != nil {
			return err
		}
	}
	before, after := map[string]any{}, map[string]any{"via": "scim"}
	if n := u.name(); n != "" && n != name {
		before["name"], after["name"] = name, n
		if _, err := tx.Exec(ctx, `UPDATE users SET name=$2 WHERE id=$1`, u.uid, n); err != nil {
			return err
		}
	}
	// a name with other characters stays at the provider; the account then has none of it
	if n, ok := auth.ValidUsername(u.UserName); ok && n != username {
		before["username"], after["username"] = username, n
		if _, err := tx.Exec(ctx, `UPDATE users SET username=$2 WHERE id=$1`, u.uid, n); err != nil {
			if db.IsUniqueViolation(err) {
				return conflict("Another account already has this user name.")
			}
			return err
		}
	}
	if len(before) > 0 {
		if err := audit.Log(ctx, tx, 0, "user.save", "user", u.uid, before, after); err != nil {
			return err
		}
	}
	if u.Active == u.disabled || u.said { // the second: a lock of the sync with LDAP is now one of the provider, too
		return setActive(ctx, tx, u.uid, u.Active)
	}
	return nil
}

// setActive enables or disables an account. What an administrator or the sync
// with LDAP has disabled stays disabled: the provider only takes back its own.
func setActive(ctx context.Context, tx pgx.Tx, uid int64, on bool) error {
	if err := auth.LockAccount(ctx, tx, uid); err != nil {
		return err
	}
	action := "user.enable"
	if on {
		var free bool
		err := tx.QueryRow(ctx, `UPDATE scim_users SET sync_disabled=false WHERE user_id=$1 AND sync_disabled
			RETURNING NOT EXISTS (SELECT 1 FROM user_identities WHERE user_id=$1 AND sync_disabled)`, uid).Scan(&free)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !free {
			return nil
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE users SET disabled_at=NULL WHERE id=$1 AND disabled_at IS NOT NULL`, uid)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
	} else {
		action = "user.disable"
		tag, err := tx.Exec(ctx, `UPDATE users SET disabled_at=now() WHERE id=$1 AND disabled_at IS NULL`, uid)
		if err != nil {
			return err
		}
		// disabled already: note it only if that was a sync, not an administrator
		if _, err := tx.Exec(ctx, `UPDATE scim_users SET sync_disabled=true WHERE user_id=$1
			AND ($2 OR EXISTS (SELECT 1 FROM user_identities WHERE user_id=$1 AND sync_disabled))`, uid, tag.RowsAffected() > 0); err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, uid); err != nil {
			return err
		}
	}
	return audit.Log(ctx, tx, 0, action, "user", uid, nil, map[string]any{"via": "scim"})
}

// remove is DELETE: the account is disabled and leaves the groups of the
// provider, but nothing it did or wrote is lost.
func (s *Service) remove(ctx context.Context, id string) error {
	return s.change(ctx, func(tx pgx.Tx) error {
		u, err := getUser(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := setActive(ctx, tx, u.uid, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE scim_users SET deleted_at=now() WHERE user_id=$1`, u.uid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_groups WHERE user_id=$1 AND group_id IN (SELECT group_id FROM scim_groups WHERE deleted_at IS NULL)`, u.uid); err != nil {
			return err
		}
		return audit.Log(ctx, tx, 0, "scim.user_delete", "user", u.uid, nil, nil)
	})
}

// patch changes single attributes (RFC 7644, 3.5.2).
func (u *user) patch(ops []operation) error {
	for _, o := range ops {
		if o.path != nil {
			if err := u.apply(o); err != nil {
				return err
			}
			continue
		}
		m, ok := o.value.(map[string]any)
		if !ok {
			return badValue("Without a path the value must be an object.")
		}
		for k, v := range m {
			p, err := parsePath(k) // the names may be paths, too (Microsoft Entra ID)
			if err != nil {
				return err
			}
			if readOnly(p.attr) {
				continue // sent along
			}
			if err := u.apply(operation{op: o.op, path: p, value: v}); err != nil {
				return err
			}
		}
	}
	return nil
}

func readOnly(attr string) bool {
	return slices.Contains([]string{"id", "meta", "groups", "schemas"}, attr)
}

func (u *user) apply(o operation) error {
	attr, remove := o.path.attr, o.op == "remove" || o.value == nil
	if readOnly(attr) {
		return bad("mutability", attr+" cannot be changed here.")
	}
	if o.path.filter != nil {
		if attr != "emails" {
			if keeps(attr) {
				return bad("invalidPath", "Only emails can be chosen with a filter.")
			}
			return nil // e.g. phoneNumbers[type eq "work"]: not kept
		}
		ours, err := o.path.filter.match(u.email)
		if err != nil {
			return err
		}
		if !ours && u.EmailType != "" {
			return nil // another address: the app keeps only one
		}
	}
	if o.path.sub != "" {
		attr += "." + o.path.sub
	}
	switch {
	case attr == "emails.type" || attr == "emails.primary":
		return nil
	case remove && (attr == "username" || attr == "active"):
		return badValue(attr + " cannot be removed.")
	case remove && attr == "emails.value":
		return u.setEmails(nil)
	case remove:
		return u.set(attr, nil)
	case attr == "emails" && o.path.filter == nil && o.op == "add" && u.EmailType != "":
		// one more address: it counts only if it takes the place of the one we have
		more := *u
		if err := more.setEmails(o.value); err != nil {
			return err
		}
		if more.Email != "" && (strings.EqualFold(more.EmailType, u.EmailType) || more.primary) {
			u.Email, u.EmailType = more.Email, more.EmailType
		}
		return nil
	}
	return u.set(attr, o.value)
}

// keeps: attributes of a person this app stores.
func keeps(attr string) bool {
	return slices.Contains([]string{"externalid", "username", "displayname", "name", "active", "emails"}, attr)
}
