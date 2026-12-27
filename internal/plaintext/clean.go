// Package plaintext prepares texts about servers and websites (documentation,
// configurations, pages) for reading: which files count, and what has to go
// before anything else sees them. It also runs in the helper.
package plaintext

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

// Gap stands where something was left out.
const Gap = "[…]"

var (
	// a line with one of these words may tell how to log in: it goes as a whole
	secretWord = regexp.MustCompile(`(?i)pass(wor[dt]|phrase|wd|code)?s?\b|passw|\bpw[ds]?\b|kennw[oö]rt|losung|secret|geheim|token|api[-_ ]?key|access[-_ ]?key|private[-_ ]?key|credential|bearer|authori[sz]ation|basic[-_ ]?auth|htpasswd|` +
		`\bzug(ang|änge|angsdaten)\b|\blogins?\b|anmelde(name|daten)|benutzer(name)?\b|\buser(name|id)?\b|\bpin\b|\btan\b|recovery[-_ ]?code|\bseed\b|community[-_ ]?string|connection[-_ ]?string|\bdsn\b|\bsalt\b|encryption|\bpsk\b|\bcookie`)
	// what looks like a secret by itself
	secretForm = regexp.MustCompile(`://[^/\s:@]*:[^/\s@]+@|\$(2[abxy]|5|6|y|argon2\w*|apr1|1)\$|\{S?SHA\d*\}|\beyJ[\w-]{8,}|\b(gh[pousr]_|github_pat_|glpat-|xox[abprs]-|sk[-_]|pk_live|rk_live|AKIA|ASIA|AIza|ya29\.|npm_|dop_v1_|hf_)\w*|` +
		`(?i)\b(root|sudo|sa|postgres|mysql|ftp|test)\s*[:/|]\s*\S|(?i)\b(root|admin)\s+\S*(\pL\S*\d|\d\S*\pL)|(?i)\badmin(istrator(in)?)?\s*[:/|]\s*[^\s@]+\s*([,;|]|$)`)
	keyBegin = regexp.MustCompile(`-----BEGIN |PuTTY-User-Key-File|BEGIN OPENVPN|AGE-SECRET-KEY`)
	keyEnd   = regexp.MustCompile(`-----END `)
	word     = regexp.MustCompile(`[A-Za-z0-9+/_=.~!@#$%^&*-]{12,}`)
	harmless = regexp.MustCompile(`^[a-z0-9]+([-._/@][a-z0-9]+)*\.?$|^[A-ZÄÖÜ]?[a-zäöüß]+([-/.][A-ZÄÖÜ]?[a-zäöüß]+)*[.]?$|^[-=_*#~.+]+$|^\d+([-./]\d+)*$`)
)

// random: a long word mixing letters, digits and signs as only machines do.
func random(w string) bool {
	if harmless.MatchString(w) && len(w) < 32 {
		return false
	}
	for _, part := range strings.FieldsFunc(w, func(r rune) bool { return r == '/' || r == '.' || r == '@' || r == '=' }) {
		var lower, upper, digit, turns int
		last := 0
		for _, r := range part {
			kind := 0
			switch {
			case unicode.IsLower(r):
				lower, kind = lower+1, 1
			case unicode.IsUpper(r):
				upper, kind = upper+1, 2
			case unicode.IsDigit(r):
				digit, kind = digit+1, 3
			}
			if kind != 0 && kind != last {
				turns++
				last = kind
			}
		}
		if n := lower + upper + digit; n >= 12 && turns >= 5 || n >= 32 && digit > 0 {
			return true
		}
	}
	return false
}

func secret(line string) bool {
	if secretWord.MatchString(line) || secretForm.MatchString(line) {
		return true
	}
	for _, w := range word.FindAllString(line, -1) {
		if random(w) {
			return true
		}
	}
	return false
}

// Indent is how far a line is indented.
func Indent(line string) int { return len(line) - len(strings.TrimLeft(line, " \t")) }

// separator: the sign between the columns of a table, or "".
func separator(line string) string {
	for _, s := range []string{"|", ";", "\t", ","} {
		if strings.Count(line, s) >= 2 {
			return s
		}
	}
	return ""
}

// Split makes lines of a text.
func Split(text string) []string {
	return strings.Split(strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\r\n", "\n"), "\n")
}

var (
	hashes = regexp.MustCompile(`^ {0,3}(#{1,6})(\s|$)`)
	// Underline makes a heading of the line before it.
	Underline = regexp.MustCompile(`^(=+|-+)\s*$`)
	// Fence is around code in Markdown.
	Fence     = regexp.MustCompile("^\\s*(```|~~~)")
	hasValue  = regexp.MustCompile(`[:=]\s*\S`)
	openLabel = regexp.MustCompile(`[:=|>\\*_]$`)
)

// Heading returns the level of a heading at this line, or 0.
func Heading(lines []string, i int) int {
	if m := hashes.FindStringSubmatch(lines[i]); m != nil {
		return len(m[1])
	}
	if i+1 < len(lines) && strings.TrimSpace(lines[i]) != "" && Indent(lines[i]) < 4 && Underline.MatchString(lines[i+1]) && !strings.Contains(lines[i], "|") && !Underline.MatchString(lines[i]) {
		if lines[i+1][0] == '=' {
			return 1
		}
		return 2
	}
	return 0
}

// Clean takes out every line that may tell how to log in somewhere, with what
// belongs to it: the section below such a heading (kind doc), the lines below
// that are indented further, the value on the next line, all rows of a table
// with such a column and whole keys. When in doubt a line goes. The number of
// lines stays, so places keep their number.
func Clean(text, kind string) string {
	lines := Split(text)
	out := make([]string, len(lines))
	var (
		inKey, fenced bool
		next          bool   // the value comes on the next line
		table         string // sign between the columns of a table with secrets
		section       int    // level of the heading whose section goes
		below         = -1   // everything indented further goes
	)
	for i, l := range lines {
		bare := strings.TrimSpace(l)
		if inKey || keyBegin.MatchString(l) {
			inKey = !keyEnd.MatchString(l) && (!inKey || bare != "")
			out[i] = Gap
			continue
		}
		if bare == "" {
			table = ""
			continue
		}
		if Fence.MatchString(l) { // says nothing itself
			fenced = !fenced
			continue
		}
		bad := secret(l)
		level := 0
		if kind == "doc" && !fenced {
			level = Heading(lines, i)
		}
		if level > 0 {
			next = next && lines[i-1] != "" // a new section, not the value that was announced
			if level <= section {
				section = 0
			}
			if bad && section == 0 {
				section = level
			}
		}
		if below >= 0 && Indent(l) <= below {
			below = -1
		}
		if table != "" && !strings.Contains(l, table) {
			table = ""
		}
		out[i] = l
		if bad || section > 0 || below >= 0 || next || table != "" {
			out[i] = Gap
			if level > 0 { // what stands below belongs to something nobody knows
				out[i] = strings.Repeat("#", level) + " " + Gap
			}
		}
		next = bad && (openLabel.MatchString(bare) || strings.HasPrefix(bare, "#") || len(strings.Fields(bare)) <= 3 && !hasValue.MatchString(bare))
		if bad {
			if table == "" && secretWord.MatchString(l) {
				table = separator(l)
			}
			if below < 0 {
				below = Indent(l)
			}
		}
	}
	return strings.Join(out, "\n")
}

// never lists files that hold keys and passwords by their purpose.
var never = regexp.MustCompile(`(?i)(^|/)(\.env(\..*)?|id_(rsa|dsa|ecdsa|ed25519).*|.*\.(key|pem|p12|pfx|jks|keystore|kdbx?|ppk|gpg|asc|age|ovpn|sql|dump|bak|log)|\.?htpasswd|shadow|\.netrc|\.pgpass|\.npmrc|\.git-credentials|wp-config.*\.php|.*(secret|credential|passw|kennw|vault).*)$`)

// Endings of the files that are read, and what is in them.
var Endings = map[string]string{
	".md": "doc", ".markdown": "doc", ".txt": "doc", ".rst": "doc", ".adoc": "doc", ".org": "doc", ".html": "html", ".htm": "html", "": "doc",
	".conf": "config", ".cfg": "config", ".ini": "config", ".toml": "config", ".yml": "config", ".yaml": "config", ".vhost": "config", ".caddy": "config", ".tf": "config", ".zone": "config",
}

const (
	MaxFile  = 256 << 10 // bytes of one file
	MaxFiles = 5000      // of one source
	MaxAll   = 64 << 20  // bytes of all files of a source
)

// Wanted tells whether a file is read, by its name alone.
func Wanted(name string) bool {
	if never.MatchString(name) {
		return false
	}
	for _, dir := range strings.Split(path.Dir(name), "/") {
		if dir == ".git" || dir == "node_modules" || dir == "vendor" {
			return false
		}
	}
	base := path.Base(name)
	ext := strings.ToLower(path.Ext(base))
	if ext == base { // .gitignore
		return false
	}
	if ext == "" {
		return strings.HasPrefix(strings.ToUpper(base), "README") || base == "Caddyfile" || base == "CODEOWNERS" || !strings.ContainsAny(base, "0123456789") && strings.ToUpper(base) == base && len(base) > 3
	}
	if _, ok := Endings[ext]; ok {
		return true
	}
	return ext == ".com" || ext == ".at" || ext == ".de" || ext == ".org" || ext == ".net" || ext == ".eu" // sites-available/shop.example.com
}

// KindOf says how a file is read: doc, config or html.
func KindOf(name string) string {
	base := path.Base(name)
	if base == "Caddyfile" {
		return "config"
	}
	if k, ok := Endings[strings.ToLower(path.Ext(base))]; ok {
		return k
	}
	return "config"
}

// Text returns what is in a file if it is text of a usual size.
func Text(b []byte) (string, bool) {
	if len(b) == 0 || len(b) > MaxFile || strings.IndexByte(string(b[:min(len(b), 8000)]), 0) >= 0 {
		return "", false
	}
	if !utf8.Valid(b) { // Windows-1252, as older files have it
		if b, err := charmap.Windows1252.NewDecoder().Bytes(b); err == nil {
			return string(b), true
		}
		return "", false
	}
	return string(b), true
}
