// Package auth: login by e-mail link and passkey, sessions, API keys and
// permission checks. There are no passwords.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/audit"
	"github.com/mtsonline/serverinventory/internal/db"
	imail "github.com/mtsonline/serverinventory/internal/mail"
	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/internal/plugin"
	"github.com/mtsonline/serverinventory/internal/push"
)

const (
	LinkTTL      = 15 * time.Minute
	WelcomeTTL   = 7 * 24 * time.Hour
	linksPerHour = 5
)

// Principal is the person behind a request.
type Principal struct {
	UserID int64  `json:"id"`
	Email  string `json:"email"`
	Name   string `json:"name"`
	// Username: optional, set by an admin, the directory or an external login ('' = none)
	Username string `json:"username"`
	Lang     string `json:"lang"`
	// TimeZone: IANA name; '' = automatic (device in the app, default zone in mails)
	TimeZone  string          `json:"time_zone"`
	Groups    []int64         `json:"groups"`
	PushAsked bool            `json:"push_asked"` // the one offer to allow notifications was shown
	perms     map[string]bool // for everything
	scoped    map[string]bool // for at least one network, list or host
	admin     bool
	fresh     bool
}

// FreshFor is how long after logging in a person may make changes that would
// give an attacker with a stolen session lasting access (accounts, roles,
// ways to log in, tokens). After that the app asks to log in once more.
const FreshFor = 15 * time.Minute

// Fresh reports a session with a login not longer ago than FreshFor. API
// keys are never fresh.
func (p *Principal) Fresh() bool { return p != nil && p.fresh }

// Admin reports the permission core.admin.
func (p *Principal) Admin() bool { return p != nil && p.admin }

// Has checks a permission. Keys that no manifest declares are refused.
func (p *Principal) Has(key string) bool {
	if _, ok := plugin.PermissionDef(key); !ok {
		slog.Error("undeclared permission checked", "key", key)
		return false
	}
	if p == nil {
		return false
	}
	return p.admin || p.perms[key]
}

// HasSomewhere checks a permission that may also come from a role for one
// network, list or host. What exactly it covers, the queries decide.
func (p *Principal) HasSomewhere(key string) bool {
	return p.Has(key) || p != nil && p.scoped[key]
}

// Scoped lists the permissions the person has only for some networks, lists or hosts.
func (p *Principal) Scoped() []string {
	out := []string{}
	for _, d := range plugin.Permissions() {
		if !p.Has(d.Key) && p.HasSomewhere(d.Key) {
			out = append(out, d.Key)
		}
	}
	return out
}

// Perms lists the permissions the person has (for the frontend).
func (p *Principal) Perms() []string {
	out := []string{}
	for _, d := range plugin.Permissions() {
		if p.Has(d.Key) {
			out = append(out, d.Key)
		}
	}
	return out
}

type Service struct {
	Pool    *pgxpool.Pool
	Sender  *imail.Sender
	BaseURL *url.URL
	WA      *webauthn.WebAuthn
	// OIDCSecret (SI_OIDC_CLIENT_SECRET) wins over the secret stored in the settings.
	OIDCSecret string
	// HTTPClient for the calls to the OIDC provider (nil: default with time limit).
	HTTPClient *http.Client
	oidcCache  oidcCache
}

func New(pool *pgxpool.Pool, sender *imail.Sender, base *url.URL) (*Service, error) {
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          base.Hostname(),
		RPDisplayName: "Serverinventar",
		RPOrigins:     []string{base.Scheme + "://" + base.Host},
	})
	if err != nil {
		return nil, err
	}
	return &Service{Pool: pool, Sender: sender, BaseURL: base, WA: wa}, nil
}

// NewToken returns a random token and its SHA-256 (only the hash is stored).
func NewToken(prefix string) (string, []byte) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	t := prefix + base64.RawURLEncoding.EncodeToString(b)
	return t, Hash(t)
}

func Hash(t string) []byte {
	h := sha256.Sum256([]byte(t))
	return h[:]
}

// NormEmail checks and lower-cases an address.
func NormEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 {
		return "", apperr.BadRequest("err.email")
	}
	return s, nil
}

// SafeNext keeps only local paths as return target.
func SafeNext(n string) string {
	if n == "" || !strings.HasPrefix(n, "/") || strings.HasPrefix(n, "//") || strings.ContainsAny(n, "\\\r\n") {
		return "/"
	}
	return n
}

// RequestLink sends a login link if the address may log in. The answer is
// always the same, so nobody learns which addresses have an account.
func (s *Service) RequestLink(ctx context.Context, email, next string) error {
	email, err := NormEmail(email)
	if err != nil {
		return err
	}
	next = SafeNext(next)
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM login_links WHERE email=$1 AND created_at > now() - interval '1 hour'`, email).Scan(&n); err != nil {
			return err
		}
		if n >= linksPerHour {
			return nil // silently: same answer as always
		}
		var disabled *time.Time
		var lang, tz string
		err := tx.QueryRow(ctx, `SELECT disabled_at, lang, time_zone FROM users WHERE email=$1`, email).Scan(&disabled, &lang, &tz)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && disabled != nil {
			return nil
		}
		if err != nil {
			return err
		}
		token, hash := NewToken("")
		expires := time.Now().Add(LinkTTL)
		if _, err := tx.Exec(ctx, `INSERT INTO login_links (token_hash, email, next, expires_at) VALUES ($1,$2,$3,$4)`,
			hash, email, next, expires); err != nil {
			return err
		}
		link := s.BaseURL.String() + "/#/login/" + token
		subj, body, err := mailtpl.Render(ctx, tx, "login", lang, email, map[string]string{"link": link, "expires": mailtpl.FmtTime(expires, lang, tz)})
		if err != nil {
			return err
		}
		return imail.Enqueue(ctx, tx, email, subj, body)
	})
}

// sendWelcome mails a new account its first login link: valid for
// WelcomeTTL and once. A link sent before is no longer valid.
func (s *Service) sendWelcome(ctx context.Context, tx pgx.Tx, uid int64) error {
	var email, lang, tz string
	var confirmed, disabled *time.Time
	err := tx.QueryRow(ctx, `SELECT email, lang, time_zone, confirmed_at, disabled_at FROM users WHERE id=$1 AND kind='user'`, uid).Scan(&email, &lang, &tz, &confirmed, &disabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound("err.not_found")
	}
	if err != nil {
		return err
	}
	if confirmed != nil || disabled != nil {
		return apperr.Conflict("err.welcome_not_needed")
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM login_links WHERE email=$1 AND created_at > now() - interval '1 hour'`, email).Scan(&n); err != nil {
		return err
	}
	if n >= linksPerHour {
		return apperr.RateLimited("err.welcome_wait")
	}
	if _, err := tx.Exec(ctx, `UPDATE login_links SET expires_at = least(expires_at, now()) WHERE email=$1 AND welcome AND used_at IS NULL`, email); err != nil {
		return err
	}
	token, hash := NewToken("")
	expires := time.Now().Add(WelcomeTTL)
	if _, err := tx.Exec(ctx, `INSERT INTO login_links (token_hash, email, next, expires_at, welcome) VALUES ($1,$2,'/',$3,true)`, hash, email, expires); err != nil {
		return err
	}
	link := s.BaseURL.String() + "/#/login/" + token
	subj, body, err := mailtpl.Render(ctx, tx, "welcome", lang, email, map[string]string{"link": link, "expires": mailtpl.FmtTime(expires, lang, tz)})
	if err != nil {
		return err
	}
	return imail.Enqueue(ctx, tx, email, subj, body)
}

// EmergencyLink makes a login link on the command line, for when no mail can
// be sent. It works once and for LinkTTL, like one sent by mail.
func (s *Service) EmergencyLink(ctx context.Context, email string) (string, error) {
	email, err := NormEmail(email)
	if err != nil {
		return "", errors.New("invalid e-mail address")
	}
	token, hash := NewToken("")
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var uid int64
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE email=$1 AND kind='user' AND disabled_at IS NULL`, email).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("no active account with this address (create one with: serverinventory admin EMAIL)")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO login_links (token_hash, email, expires_at) VALUES ($1,$2,$3)`, hash, email, time.Now().Add(LinkTTL)); err != nil {
			return err
		}
		return audit.Log(ctx, tx, 0, "user.emergency_link", "user", uid, nil, nil)
	})
	if err != nil {
		return "", err
	}
	return s.BaseURL.String() + "/#/login/" + token, nil
}

// SendWelcome sends the welcome mail again (admin), for accounts that
// have not logged in yet.
func (s *Service) SendWelcome(ctx context.Context, p *Principal, uid int64) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := s.sendWelcome(ctx, tx, uid); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "user.welcome", "user", uid, nil, nil)
	})
}

// ConsumeLink redeems a login link (POST from the page, never on GET, so
// mail scanners that open links do not use it up) and starts a session.
func (s *Service) ConsumeLink(ctx context.Context, token string) (session string, next string, err error) {
	err = db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var email string
		e := tx.QueryRow(ctx, `UPDATE login_links SET used_at = now() WHERE token_hash=$1 AND used_at IS NULL AND expires_at > now()
			RETURNING email, next`, Hash(token)).Scan(&email, &next)
		if errors.Is(e, pgx.ErrNoRows) {
			return apperr.BadRequest("err.link_invalid")
		}
		if e != nil {
			return e
		}
		var uid int64
		var disabled *time.Time
		e = tx.QueryRow(ctx, `SELECT id, disabled_at FROM users WHERE email=$1 AND kind='user'`, email).Scan(&uid, &disabled)
		switch {
		case errors.Is(e, pgx.ErrNoRows): // the account is gone or has another address since
			return apperr.BadRequest("err.link_invalid")
		case e != nil:
			return e
		case disabled != nil:
			return apperr.Forbidden("err.disabled")
		}
		session, e = s.newSession(ctx, tx, uid, false)
		return e
	})
	return session, next, err
}

// newSession starts a session. How long it lasts is set by admins, per way
// of login (passkey or mail link); 0 days = until logout.
func (s *Service) newSession(ctx context.Context, q db.Querier, uid int64, passkey bool) (string, error) {
	col := "session_link_days"
	if passkey {
		col = "session_passkey_days"
	}
	var days int
	if err := q.QueryRow(ctx, `SELECT `+col+` FROM settings`).Scan(&days); err != nil {
		return "", err
	}
	exp := time.Now().Add(unlimitedSession)
	if days > 0 {
		exp = time.Now().Add(time.Duration(days) * 24 * time.Hour)
	}
	if _, err := q.Exec(ctx, `UPDATE users SET confirmed_at = coalesce(confirmed_at, now()) WHERE id=$1`, uid); err != nil {
		return "", err
	}
	t, h := NewToken("")
	_, err := q.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1,$2,$3)`, h, uid, exp)
	return t, err
}

// unlimitedSession stands for "until logout".
const unlimitedSession = 100 * 365 * 24 * time.Hour

// SessionExpiry returns when a session ends.
func (s *Service) SessionExpiry(ctx context.Context, token string) (time.Time, error) {
	var t time.Time
	err := s.Pool.QueryRow(ctx, `SELECT expires_at FROM sessions WHERE token_hash=$1`, Hash(token)).Scan(&t)
	return t, err
}

// LogoutAll ends every session of the person (API keys stay).
func (s *Service) LogoutAll(ctx context.Context, p *Principal) error {
	if p == nil {
		return apperr.Unauthorized("err.login_needed")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, p.UserID); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "user.logout_all", "user", p.UserID, nil, nil)
	})
}

// SessionDays are the session lengths in days (0 = until logout).
type SessionDays struct {
	Passkey int `json:"passkey_days"`
	Link    int `json:"link_days"`
}

// GetSessionDays returns the session lengths (admin).
func (s *Service) GetSessionDays(ctx context.Context, p *Principal) (SessionDays, error) {
	var d SessionDays
	if err := needAdmin(p); err != nil {
		return d, err
	}
	err := s.Pool.QueryRow(ctx, `SELECT session_passkey_days, session_link_days FROM settings`).Scan(&d.Passkey, &d.Link)
	return d, err
}

// SaveSessionDays changes the session lengths for new logins (admin).
func (s *Service) SaveSessionDays(ctx context.Context, p *Principal, d SessionDays) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	if d.Passkey < 0 || d.Passkey > 3650 || d.Link < 0 || d.Link > 3650 {
		return apperr.BadRequest("err.session_days")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before SessionDays
		if err := tx.QueryRow(ctx, `SELECT session_passkey_days, session_link_days FROM settings FOR UPDATE`).Scan(&before.Passkey, &before.Link); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET session_passkey_days=$1, session_link_days=$2`, d.Passkey, d.Link); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "session_days.save", "settings", 0, before, d)
	})
}

// PushUrgency is the default urgency of notifications for all devices (admin).
type PushUrgency struct {
	Urgency string `json:"urgency"` // "high" or "normal"
}

// GetPushUrgency returns the default urgency of notifications (admin).
func (s *Service) GetPushUrgency(ctx context.Context, p *Principal) (PushUrgency, error) {
	var d PushUrgency
	if err := needAdmin(p); err != nil {
		return d, err
	}
	err := s.Pool.QueryRow(ctx, `SELECT push_urgency FROM settings`).Scan(&d.Urgency)
	return d, err
}

// SavePushUrgency changes the default urgency of notifications (admin).
func (s *Service) SavePushUrgency(ctx context.Context, p *Principal, d PushUrgency) error {
	if err := needAdmin(p); err != nil {
		return err
	}
	if !push.ValidUrgency(d.Urgency) {
		return apperr.BadRequest("err.push_urgency")
	}
	return db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		var before PushUrgency
		if err := tx.QueryRow(ctx, `SELECT push_urgency FROM settings FOR UPDATE`).Scan(&before.Urgency); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE settings SET push_urgency=$1`, d.Urgency); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "push_urgency.save", "settings", 0, before, d)
	})
}

// Logout ends a session.
func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash=$1`, Hash(token))
	return err
}

// ErrNoLogin says that a session or key does not count (unknown, expired, or
// the account is disabled or gone). Any other error means that it could not
// be checked: that must never look like being logged out.
var ErrNoLogin = errors.New("no valid login")

// noLogin turns "there is none" into ErrNoLogin and keeps every other error.
func noLogin(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNoLogin
	}
	return err
}

// FromSession resolves a session cookie; ErrNoLogin when it does not count.
func (s *Service) FromSession(ctx context.Context, token string) (*Principal, error) {
	var uid int64
	var age time.Duration
	err := s.Pool.QueryRow(ctx, `SELECT user_id, now() - created_at FROM sessions WHERE token_hash=$1 AND expires_at > now()`, Hash(token)).Scan(&uid, &age)
	if err != nil {
		return nil, noLogin(err)
	}
	p, err := s.Load(ctx, uid)
	if err != nil {
		return nil, err
	}
	p.fresh = age <= FreshFor
	return p, nil
}

// FromAPIKey resolves a bearer token; ErrNoLogin when it does not count.
func (s *Service) FromAPIKey(ctx context.Context, token string) (*Principal, error) {
	var uid int64
	err := s.Pool.QueryRow(ctx, `UPDATE api_keys SET last_used = now() WHERE token_hash=$1 RETURNING user_id`, Hash(token)).Scan(&uid)
	if err != nil {
		return nil, noLogin(err)
	}
	return s.Load(ctx, uid)
}

// Load reads a person with groups and permissions; ErrNoLogin when
// the account is disabled or gone.
func (s *Service) Load(ctx context.Context, uid int64) (*Principal, error) {
	p := &Principal{UserID: uid, perms: map[string]bool{}, scoped: map[string]bool{}, Groups: []int64{}}
	var disabled *time.Time
	if err := s.Pool.QueryRow(ctx, `SELECT email, name, coalesce(username, ''), lang, time_zone, push_asked, disabled_at FROM users WHERE id=$1 AND kind='user'`, uid).
		Scan(&p.Email, &p.Name, &p.Username, &p.Lang, &p.TimeZone, &p.PushAsked, &disabled); err != nil {
		return nil, noLogin(err)
	}
	if disabled != nil {
		return nil, ErrNoLogin
	}
	rows, err := s.Pool.Query(ctx, `SELECT group_id FROM user_groups WHERE user_id=$1 ORDER BY group_id`, uid)
	if err != nil {
		return nil, err
	}
	if p.Groups, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		return nil, err
	}
	rows, err = s.Pool.Query(ctx, `SELECT DISTINCT unnest(r.perms), false FROM roles r WHERE r.builtin='everyone'
		UNION SELECT unnest(r.perms), num_nonnulls(m.network_id, m.list_id, m.host_id) > 0
		FROM role_members m JOIN roles r ON r.id=m.role_id WHERE m.user_id=$1 OR m.group_id = ANY($2)`, uid, p.Groups)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		Key    string
		Scoped bool
	}])
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if !k.Scoped {
			p.perms[k.Key] = true
		} else if d, ok := plugin.PermissionDef(k.Key); ok && d.Scoped {
			p.scoped[k.Key] = true // others (e.g. core.admin) never apply through a role for one area
		}
	}
	p.admin = p.perms["core.admin"]
	return p, nil
}

// NewAPIKey creates a key for scripts and other tools; the token is shown once.
func (s *Service) NewAPIKey(ctx context.Context, p *Principal, name string) (int64, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return 0, "", apperr.BadRequest("err.name")
	}
	t, h := NewToken("si_")
	var id int64
	err := db.Tx(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO api_keys (user_id, name, token_hash) VALUES ($1,$2,$3) RETURNING id`, p.UserID, name, h).Scan(&id); err != nil {
			return err
		}
		return audit.Log(ctx, tx, p.UserID, "apikey.create", "api_key", id, nil, map[string]any{"name": name})
	})
	return id, t, err
}

// Cleanup removes expired sessions, links and challenges.
func (s *Service) Cleanup(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now();
		DELETE FROM login_links WHERE expires_at < now() - interval '1 day';
		DELETE FROM webauthn_challenges WHERE expires_at < now();
		DELETE FROM oidc_states WHERE expires_at < now();
		DELETE FROM oidc_logout_tokens WHERE expires_at < now()`)
	return err
}
