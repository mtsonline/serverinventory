// Package mailtpl holds the texts of all mails the app sends. Admins can
// replace each text per language; without a replacement the built-in text
// is used. Texts are plain text with placeholders like {{title}}.
package mailtpl

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // zone names also where the system has none
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/mtsonline/serverinventory/internal/apperr"
	"github.com/mtsonline/serverinventory/internal/db"
)

// Text is the subject and body of one mail in one language.
type Text struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// Kind describes one mail: its placeholders and built-in texts.
type Kind struct {
	Key     string          `json:"key"`
	Vars    []string        `json:"vars"`
	Default map[string]Text `json:"-"`
}

// Langs are the languages of the mails.
var Langs = []string{"de", "en"}

// Limits for edited texts.
const (
	MaxSubject = 200
	MaxBody    = 5000
)

// Kinds lists every mail in a fixed order. Every mail contains {{link}}.
var Kinds = []Kind{
	{Key: "login", Vars: []string{"expires", "link"}, Default: map[string]Text{
		"de": {"Dein Anmelde-Link für Serverinventar", "Hallo,\n\nmit diesem Link meldest du dich bei Serverinventar an:\n\n{{link}}\n\nDer Link gilt einmal und 15 Minuten lang. Bestätige auf der Seite mit „Anmelden“.\nWenn du ihn nicht angefordert hast, kannst du diese Mail ignorieren.\n"},
		"en": {"Your login link for Serverinventar", "Hello,\n\nopen this link to log in to Serverinventar:\n\n{{link}}\n\nThe link works once and for 15 minutes. On the page, confirm with the button \"Log in\".\nIf you did not ask for it, you can ignore this mail.\n"},
	}},
	{Key: "welcome", Vars: []string{"expires", "link"}, Default: map[string]Text{
		"de": {"Willkommen bei {{site}}", "Hallo {{name}},\n\nfür dich wurde ein Konto bei {{site}} angelegt, mit der Adresse {{email}}. Mit diesem Link meldest du dich zum ersten Mal an:\n\n{{link}}\n\nDer Link gilt einmal und bis {{expires}}. Danach kannst du dich jederzeit auf der Anmeldeseite einen neuen Link schicken lassen oder einen Passkey einrichten.\nWenn du kein Konto willst, kannst du diese Mail ignorieren.\n"},
		"en": {"Welcome to {{site}}", "Hello {{name}},\n\nan account at {{site}} was created for you, with the address {{email}}. Open this link to log in for the first time:\n\n{{link}}\n\nThe link works once and until {{expires}}. After that you can always ask for a new link on the login page or set up a passkey.\nIf you do not want an account, you can ignore this mail.\n"},
	}},
	{Key: "warnings", Vars: []string{"title", "list", "open", "link"}, Default: map[string]Text{
		"de": {"{{site}}: {{title}}", "Hallo,\n\n{{list}}\n\nAnsehen: {{link}}\n\nOffene Warnungen: {{open}}.\n\nWelche Meldungen du bekommst, stellst du in der App im Profil unter „Mitteilungen“ ein.\n"},
		"en": {"{{site}}: {{title}}", "Hello,\n\n{{list}}\n\nHave a look: {{link}}\n\nOpen warnings: {{open}}.\n\nYou choose in the app which messages you get: in the profile, under \"Notifications\".\n"},
	}},
	{Key: "digest", Vars: []string{"title", "list", "open", "link"}, Default: map[string]Text{
		"de": {"{{site}}, Tagesübersicht: {{title}}", "Hallo,\n\nseit der letzten Übersicht:\n\n{{list}}\n\nAnsehen: {{link}}\n\nOffene Warnungen: {{open}}.\n\nWelche Meldungen du bekommst, stellst du in der App im Profil unter „Mitteilungen“ ein.\n"},
		"en": {"{{site}}, daily summary: {{title}}", "Hello,\n\nsince the last summary:\n\n{{list}}\n\nHave a look: {{link}}\n\nOpen warnings: {{open}}.\n\nYou choose in the app which messages you get: in the profile, under \"Notifications\".\n"},
	}},
	{Key: "duty_ask", Vars: []string{"contact", "level", "expires", "link"}, Default: map[string]Text{
		"de": {"{{site}}: Warnungen per Mail an {{email}}?", "Hallo,\n\n{{contact}} ist bei {{site}} als zuständig eingetragen, mit der Adresse {{email}}. Dorthin sollen in Zukunft Warnungen zu den Servern und Webseiten kommen, ab der Stufe {{level}}.\n\nDas beginnt erst, wenn du auf dieser Seite zustimmst:\n\n{{link}}\n\nDort kannst du es auch ablehnen. Der Link gilt bis {{expires}}. Du brauchst dafür kein Konto. Wenn du nichts tust, kommt nichts.\n"},
		"en": {"{{site}}: warnings by mail to {{email}}?", "Hello,\n\n{{contact}} is entered at {{site}} as responsible, with the address {{email}}. Warnings about the servers and websites are to be sent there from now on, starting at the level {{level}}.\n\nThis only begins once you agree on this page:\n\n{{link}}\n\nYou can decline there as well. The link works until {{expires}}. You need no account for it. If you do nothing, nothing will come.\n"},
	}},
	{Key: "duty", Vars: []string{"contact", "title", "list", "link"}, Default: map[string]Text{
		"de": {"{{site}}: {{title}}", "Hallo,\n\n{{list}}\n\nDu bekommst diese Mail, weil {{contact}} bei {{site}} als zuständig eingetragen ist und zugestimmt hat. Hier bestellst du sie ab, ein Konto brauchst du dafür nicht:\n\n{{link}}\n"},
		"en": {"{{site}}: {{title}}", "Hello,\n\n{{list}}\n\nYou get this mail because {{contact}} is entered at {{site}} as responsible and has agreed. Here you unsubscribe, you need no account for it:\n\n{{link}}\n"},
	}},
	{Key: "report", Vars: []string{"title", "count", "list", "time", "link"}, Default: map[string]Text{
		"de": {"{{site}}: {{title}} ({{count}})", "Hallo,\n\n„{{title}}“, Stand {{time}}. Einträge: {{count}}.\n\n{{list}}\n\nIn der App ansehen: {{link}}\n\nWann dieser Bericht kommt, stellst du in der App unter „Berichte“ ein.\n"},
		"en": {"{{site}}: {{title}} ({{count}})", "Hello,\n\n“{{title}}” as of {{time}}. Entries: {{count}}.\n\n{{list}}\n\nHave a look in the app: {{link}}\n\nYou choose in the app when this report comes: under “Reports”.\n"},
	}},
}

// Common are the placeholders every mail has: the recipient's name and
// address and the name of the app (Admin, Aussehen).
var Common = []string{"name", "email", "site"}

func init() {
	for i := range Kinds {
		for _, v := range Common {
			if !slices.Contains(Kinds[i].Vars, v) {
				Kinds[i].Vars = append(Kinds[i].Vars, v)
			}
		}
	}
}

// DefaultZone is the time zone of mails for people who chose none.
const DefaultZone = "Europe/Vienna"

// ValidZone reports whether tz may be stored as a person's time zone:
// ” (automatic) or an IANA name such as "Europe/Vienna" or "UTC".
func ValidZone(tz string) bool {
	if tz == "" {
		return true
	}
	if len(tz) > 64 || tz == "Local" {
		return false
	}
	_, err := time.LoadLocation(tz) // refuses paths and ".."
	return err == nil
}

// Location gives the zone of a person; ” or an unknown name means the default zone.
func Location(tz string) *time.Location {
	if tz != "" && tz != "Local" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation(DefaultZone); err == nil {
		return loc
	}
	return time.UTC
}

// FmtTime writes a time for mails, in the person's time zone (tz, ” = default zone).
func FmtTime(t time.Time, lang, tz string) string {
	t = t.In(Location(tz))
	if lang == "en" {
		return t.Format("2 January 2006, 15:04 MST")
	}
	return t.Format("02.01.2006, 15:04 Uhr (MST)")
}

// Get returns the kind with the key.
func Get(key string) (Kind, bool) {
	i := slices.IndexFunc(Kinds, func(k Kind) bool { return k.Key == key })
	if i < 0 {
		return Kind{}, false
	}
	return Kinds[i], true
}

var placeholder = regexp.MustCompile(`\{\{\s*([a-z_]+)\s*\}\}`)

// Fill replaces the placeholders in one pass, so values that look like
// placeholders stay as they are.
func Fill(s string, vars map[string]string) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		return vars[placeholder.FindStringSubmatch(m)[1]]
	})
}

var blankLines = regexp.MustCompile(`\n[ \t]*\n([ \t]*\n)+`)

func lang(l string) string {
	if l == "en" {
		return "en"
	}
	return "de"
}

// Render builds the mail of the kind in the language for the address to,
// with the admin's text if there is one. The common placeholders are
// filled here. Lines left empty by empty values are dropped, and the
// subject never contains line breaks.
func Render(ctx context.Context, q db.Querier, key, l, to string, vars map[string]string) (subject, body string, err error) {
	k, ok := Get(key)
	if !ok {
		return "", "", errors.New("mailtpl: unknown mail " + key)
	}
	l = lang(l)
	t := k.Default[l]
	err = q.QueryRow(ctx, `SELECT subject, body FROM mail_templates WHERE key=$1 AND lang=$2`, key, l).Scan(&t.Subject, &t.Body)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", "", err
	}
	var name, site string
	if err := q.QueryRow(ctx, `SELECT coalesce((SELECT name FROM users WHERE email=lower($1)), ''),
		coalesce((SELECT nullif(name, '') FROM branding LIMIT 1), 'Serverinventar')`, to).Scan(&name, &site); err != nil {
		return "", "", err
	}
	all := map[string]string{"name": name, "email": to, "site": site}
	for k, v := range vars {
		all[k] = v
	}
	vars = all
	subject = strings.Join(strings.Fields(Fill(t.Subject, vars)), " ")
	body = blankLines.ReplaceAllString(Fill(t.Body, vars), "\n\n")
	return subject, body, nil
}

// Check validates an edited text: limits, only known placeholders, and
// {{link}} in the body (a mail without its link is useless).
func Check(k Kind, t Text) error {
	if strings.TrimSpace(t.Subject) == "" || strings.TrimSpace(t.Body) == "" {
		return apperr.BadRequest("err.mailtpl_empty")
	}
	if utf8.RuneCountInString(t.Subject) > MaxSubject || utf8.RuneCountInString(t.Body) > MaxBody || strings.ContainsAny(t.Subject, "\r\n") {
		return apperr.BadRequest("err.mailtpl_size")
	}
	if !utf8.ValidString(t.Subject) || !utf8.ValidString(t.Body) {
		return apperr.BadRequest("err.mailtpl_size")
	}
	for _, s := range []string{t.Subject, t.Body} {
		if strings.Contains(placeholder.ReplaceAllString(s, ""), "{{") {
			return apperr.BadRequest("err.mailtpl_unknown_var")
		}
		for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
			if !slices.Contains(k.Vars, m[1]) {
				return apperr.BadRequest("err.mailtpl_unknown_var")
			}
		}
	}
	hasLink := false
	for _, m := range placeholder.FindAllStringSubmatch(t.Body, -1) {
		hasLink = hasLink || m[1] == "link"
	}
	if !hasLink {
		return apperr.BadRequest("err.mailtpl_link")
	}
	return nil
}
