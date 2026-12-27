package connect

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/auth"
	"github.com/mtsonline/serverinventory/internal/db"
	"github.com/mtsonline/serverinventory/internal/inventory"
	"github.com/mtsonline/serverinventory/internal/vault"
	"golang.org/x/crypto/ssh"
)

// Privileges: how the collector gets the rights of root, if at all.
var Privileges = []string{"none", "sudo", "sudo_password", "doas", "root"}

// Credential is a login for hosts, without its secrets.
type Credential struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Kind        string     `json:"kind"` // key, password
	Username    string     `json:"username"`
	Privilege   string     `json:"privilege"`
	Networks    []string   `json:"networks"`   // only for hosts in these address ranges; empty: for all
	PublicKey   string     `json:"public_key"` // line for authorized_keys, without options
	Fingerprint string     `json:"fingerprint"`
	SudoSecret  bool       `json:"sudo_secret"` // a password for sudo is stored
	Outpost     *int64     `json:"outpost_id"`  // it belongs to this outpost, which logs in itself; nil: to the collector
	OutpostName string     `json:"outpost"`
	Readable    bool       `json:"readable"` // encrypted for the current key of who logs in with it
	Enabled     bool       `json:"enabled"`
	Used        *time.Time `json:"used_at"` // last successful login
	Hosts       int        `json:"hosts"`   // hosts whose last login used it
	Places      []Source   `json:"places"`  // where it is entered
	Updated     time.Time  `json:"updated_at"`
}

// #nosec G101 -- column names, no secret
const credentialCols = `c.id, c.name, c.description, c.kind, c.username, c.privilege, c.networks::text[], c.public_key, c.fingerprint, c.sealed_sudo IS NOT NULL,
	c.outpost_id, coalesce((SELECT name FROM outposts WHERE id=c.outpost_id), ''),
	c.sealed_for = coalesce(CASE WHEN c.outpost_id IS NULL THEN (SELECT fingerprint FROM collector) ELSE (SELECT seal_fingerprint FROM outposts WHERE id=c.outpost_id) END, ''), c.enabled, c.used_at, (SELECT count(*) FROM host_checks k WHERE k.credential_id=c.id),
	coalesce((SELECT json_agg(json_build_object('kind', CASE WHEN n.host_id IS NOT NULL THEN 'host' WHEN n.list_id IS NOT NULL THEN 'list' WHEN n.network_id IS NOT NULL THEN 'network' ELSE 'global' END,
		'id', coalesce(n.host_id, n.list_id, n.network_id, 0), 'name', coalesce(h.name::text, l.name, w.name, ''), 'cidr', coalesce(w.cidr::text, '')) ORDER BY n.id)
		FROM connection_credentials cc JOIN connections n ON n.id=cc.connection_id AND n.own_credentials
		LEFT JOIN hosts h ON h.id=n.host_id LEFT JOIN host_lists l ON l.id=n.list_id LEFT JOIN networks w ON w.id=n.network_id WHERE cc.credential_id=c.id), '[]'), c.updated_at`

func scanCredential(r pgx.CollectableRow) (Credential, error) {
	var c Credential
	err := r.Scan(&c.ID, &c.Name, &c.Description, &c.Kind, &c.Username, &c.Privilege, &c.Networks, &c.PublicKey, &c.Fingerprint, &c.SudoSecret,
		&c.Outpost, &c.OutpostName, &c.Readable, &c.Enabled, &c.Used, &c.Hosts, &c.Places, &c.Updated)
	return c, err
}

// Credentials lists all credentials.
func (s *Service) Credentials(ctx context.Context, p *auth.Principal) ([]Credential, error) {
	if err := need(p, PermView, PermEdit); err != nil {
		return nil, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT `+credentialCols+` FROM credentials c ORDER BY lower(c.name)`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, scanCredential)
	if out == nil {
		out = []Credential{}
	}
	return out, err
}

// CredentialInput is what a person sends. Secrets only go in: an answer
// never contains one.
type CredentialInput struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Kind         string   `json:"kind"`
	Username     string   `json:"username"`
	Privilege    string   `json:"privilege"`
	Networks     []string `json:"networks"`
	Enabled      bool     `json:"enabled"`
	Outpost      *int64   `json:"outpost_id"`    // only this outpost can open it; a change needs the secrets anew
	Generate     string   `json:"generate"`      // make a new key: "ed25519" or "rsa"
	PrivateKey   string   `json:"private_key"`   // or use this one
	Passphrase   string   `json:"passphrase"`    // opens private_key; not kept
	Password     string   `json:"password"`      // for kind password
	SudoPassword string   `json:"sudo_password"` // for privilege sudo_password; empty with kind password: the same
}

func (in *CredentialInput) clean() error {
	var err error
	if in.Name, err = inventory.Line(in.Name, 200, false, "err.credential_name"); err != nil {
		return err
	}
	if in.Description, err = inventory.Text(in.Description, 2000, true, "err.description"); err != nil {
		return err
	}
	if in.Username, err = inventory.Line(in.Username, 100, false, "err.credential_user"); err != nil {
		return err
	}
	if strings.IndexFunc(in.Username, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return apperr.BadRequest("err.credential_user")
	}
	if in.Kind != "key" && in.Kind != "password" || !slices.Contains(Privileges, in.Privilege) || len(in.Networks) > 100 {
		return apperr.BadRequest("err.credential")
	}
	nets := []string{}
	for _, n := range in.Networks {
		cidr, err := inventory.CleanCIDR(n)
		if err != nil {
			return err
		}
		if !slices.Contains(nets, cidr) {
			nets = append(nets, cidr)
		}
	}
	slices.Sort(nets)
	in.Networks = nets
	for _, secret := range []string{in.Password, in.SudoPassword} {
		if len(secret) > 1000 || strings.ContainsAny(secret, "\r\n\x00") {
			return apperr.BadRequest("err.credential_password")
		}
	}
	return nil
}

// newKey makes or reads the private key: in the OpenSSH format without a passphrase.
func (in *CredentialInput) newKey() (private string, public ssh.PublicKey, err error) {
	var key any
	switch {
	case in.Generate == "ed25519":
		_, key, err = ed25519.GenerateKey(rand.Reader)
	case in.Generate == "rsa":
		key, err = rsa.GenerateKey(rand.Reader, 4096)
	case in.Generate != "" || in.PrivateKey == "":
		return "", nil, apperr.BadRequest("err.credential_key")
	default:
		if key, err = parseKey(in.PrivateKey, in.Passphrase); err != nil {
			return "", nil, err
		}
	}
	if err != nil {
		return "", nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil || signer.PublicKey().Type() == ssh.InsecureKeyAlgoDSA {
		return "", nil, apperr.BadRequest("err.credential_key")
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return "", nil, apperr.BadRequest("err.credential_key")
	}
	return string(pem.EncodeToMemory(block)), signer.PublicKey(), nil
}

// NewKey makes a key pair for a login: the private key in the OpenSSH format
// and the line for the other side.
func NewKey() (private, public string, err error) {
	in := CredentialInput{Generate: "ed25519"}
	private, key, err := in.newKey()
	if err != nil {
		return "", "", err
	}
	return private, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

func parseKey(text, passphrase string) (any, error) {
	if len(text) > 32<<10 {
		return nil, apperr.BadRequest("err.credential_key")
	}
	raw := []byte(strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n")) + "\n")
	key, err := ssh.ParseRawPrivateKey(raw)
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		if passphrase == "" {
			return nil, apperr.BadRequest("err.credential_passphrase_needed")
		}
		if key, err = ssh.ParseRawPrivateKeyWithPassphrase(raw, []byte(passphrase)); err != nil {
			return nil, apperr.BadRequest("err.credential_passphrase")
		}
	}
	if err != nil {
		return nil, apperr.BadRequest("err.credential_key")
	}
	if k, ok := key.(*rsa.PrivateKey); ok && k.N.BitLen() < 2048 {
		return nil, apperr.BadRequest("err.credential_weak")
	}
	return key, nil
}

func (c *Credential) audited() map[string]any {
	return map[string]any{"name": c.Name, "description": c.Description, "kind": c.Kind, "username": c.Username, "privilege": c.Privilege,
		"networks": c.Networks, "fingerprint": c.Fingerprint, "enabled": c.Enabled, "outpost": c.OutpostName}
}

func credential(ctx context.Context, q db.Querier, id int64) (*Credential, error) {
	rows, err := q.Query(ctx, `SELECT `+credentialCols+` FROM credentials c WHERE c.id=$1`, id)
	if err != nil {
		return nil, err
	}
	c, err := pgx.CollectExactlyOneRow(rows, scanCredential)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.NotFound("err.not_found")
	}
	return &c, err
}

// SaveCredential creates (id 0) or changes a credential. A change keeps the
// secrets that are not sent again, but a password only with the same user
// name and address ranges: it was entered for exactly these.
func (s *Service) SaveCredential(ctx context.Context, p *auth.Principal, id int64, in CredentialInput) (*Credential, error) {
	if err := need(p, PermEdit); err != nil {
		return nil, err
	}
	if err := in.clean(); err != nil {
		return nil, err
	}
	var private string
	var public ssh.PublicKey
	if in.Kind == "key" && (id == 0 || in.Generate != "" || in.PrivateKey != "") {
		var err error
		if private, public, err = in.newKey(); err != nil { // before the transaction: takes a while for RSA
			return nil, err
		}
	}
	var out *Credential
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		pub, err := keyOf(ctx, tx, in.Outpost)
		if err != nil {
			return err
		}
		var before *Credential
		var login, sudo []byte
		publicKey, fingerprint := "", ""
		same := false // user name and address ranges as before
		if id == 0 {
			if err := tx.QueryRow(ctx, `SELECT nextval(pg_get_serial_sequence('credentials', 'id'))`).Scan(&id); err != nil {
				return err
			}
		} else {
			if err := tx.QueryRow(ctx, `SELECT sealed_login, sealed_sudo FROM credentials WHERE id=$1 FOR UPDATE`, id).Scan(&login, &sudo); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return apperr.NotFound("err.not_found")
				}
				return err
			}
			if before, err = credential(ctx, tx, id); err != nil {
				return err
			}
			same = before.Username == in.Username && slices.Equal(before.Networks, in.Networks)
			publicKey, fingerprint = before.PublicKey, before.Fingerprint
			if before.Kind != in.Kind {
				login, publicKey, fingerprint = nil, "", ""
			}
			if !before.Readable || !sameOutpost(before.Outpost, in.Outpost) { // nobody who logs in from now on can open the old values
				login, sudo = nil, nil
			}
		}
		bound := func(value string) vault.Secret {
			return vault.Secret{Value: value, Bound: true, Username: in.Username, Networks: in.Networks}
		}
		switch {
		case in.Kind == "key" && public != nil:
			if login, err = pub.Seal(vault.LoginID(id), vault.Secret{Value: private}); err != nil {
				return err
			}
			publicKey, fingerprint = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(public))), ssh.FingerprintSHA256(public)
		case in.Kind == "password" && in.Password != "":
			if login, err = pub.Seal(vault.LoginID(id), bound(in.Password)); err != nil {
				return err
			}
		case login == nil && in.Kind == "key":
			return apperr.BadRequest("err.credential_key")
		case login == nil || in.Kind == "password" && !same:
			return apperr.BadRequest("err.credential_password_needed")
		}
		switch {
		case in.Privilege != "sudo_password":
			sudo = nil
		case in.SudoPassword != "" || in.Kind == "password" && in.Password != "":
			value := in.SudoPassword
			if value == "" {
				value = in.Password
			}
			if sudo, err = pub.Seal(vault.SudoID(id), bound(value)); err != nil {
				return err
			}
		case sudo == nil || !same:
			return apperr.BadRequest("err.credential_sudo_needed")
		}
		_, err = tx.Exec(ctx, `INSERT INTO credentials (id, name, description, kind, username, privilege, networks, public_key, fingerprint, sealed_login, sealed_sudo, sealed_for, enabled, outpost_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7::text[]::cidr[],$8,$9,$10,$11,$12,$13,$14)
			ON CONFLICT (id) DO UPDATE SET name=$2, description=$3, kind=$4, username=$5, privilege=$6, networks=$7::text[]::cidr[], public_key=$8, fingerprint=$9,
			sealed_login=$10, sealed_sudo=$11, sealed_for=$12, enabled=$13, outpost_id=$14, updated_at=now()`,
			id, in.Name, in.Description, in.Kind, in.Username, in.Privilege, in.Networks, publicKey, fingerprint, login, sudo, pub.Fingerprint(), in.Enabled, in.Outpost)
		if db.IsUniqueViolation(err) {
			return apperr.Conflict("err.credential_exists")
		}
		if err != nil {
			return err
		}
		if out, err = credential(ctx, tx, id); err != nil {
			return err
		}
		var old any
		if before != nil {
			old = before.audited()
		}
		if err := retry(ctx, tx, `true`); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "credential.save", "credential", id, old, out.audited())
	})
	return out, err
}

func sameOutpost(a, b *int64) bool { return a == b || a != nil && b != nil && *a == *b }

// DeleteCredential deletes a credential for good, wherever it is entered.
func (s *Service) DeleteCredential(ctx context.Context, p *auth.Principal, id int64) error {
	if err := need(p, PermEdit); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		c, err := credential(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM credentials WHERE id=$1`, id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "credential.delete", "credential", id, c.audited(), nil)
	})
}
