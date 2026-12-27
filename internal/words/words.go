// Package words has the texts of the interface for what the server writes
// itself: mails and tables.
package words

import (
	"encoding/json"
	"io/fs"
	"strconv"
	"strings"
	"time"

	"github.com/mtsonline/serverinventory/internal/mailtpl"
	"github.com/mtsonline/serverinventory/web"
)

// texts are the texts of the interface, so that mails, tables and the app say the same.
var texts = map[string]map[string]string{}

func init() {
	for _, l := range mailtpl.Langs {
		b, err := fs.ReadFile(web.Public(), "i18n/"+l+".json")
		if err != nil {
			panic(err)
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			panic(err)
		}
		texts[l] = m
	}
}

// Speaker writes in a language and a time zone.
type Speaker struct{ Lang, Zone string }

// For returns the speaker for a person.
func For(lang, zone string) Speaker {
	if _, ok := texts[lang]; !ok {
		lang = mailtpl.Langs[0]
	}
	return Speaker{lang, zone}
}

// T is a text; vars are pairs of name and value.
func (s Speaker) T(key string, vars ...string) string {
	pairs := make([]string, len(vars))
	for i := range vars {
		if pairs[i] = vars[i]; i%2 == 0 {
			pairs[i] = "{" + vars[i] + "}"
		}
	}
	return strings.NewReplacer(pairs...).Replace(texts[s.Lang][key])
}

// Num writes a number with the separators of the language.
func (s Speaker) Num(n float64, digits int) string {
	out := strconv.FormatFloat(n, 'f', digits, 64)
	whole, part, _ := strings.Cut(out, ".")
	if digits > 0 {
		part = strings.TrimRight(part, "0")
	}
	sign := ""
	if strings.HasPrefix(whole, "-") {
		sign, whole = "-", whole[1:]
	}
	thousand, point := ".", ","
	if s.Lang == "en" {
		thousand, point = ",", "."
	}
	for i := len(whole) - 3; i > 0; i -= 3 {
		whole = whole[:i] + thousand + whole[i:]
	}
	if part != "" {
		part = point + part
	}
	return sign + whole + part
}

// Bytes writes a size.
func (s Speaker) Bytes(n float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for ; n >= 1024 && i < len(units)-1; i++ {
		n /= 1024
	}
	digits := 0
	if n < 10 {
		digits = 1
	}
	return s.Num(n, digits) + " " + units[i]
}

// Day writes a date.
func (s Speaker) Day(t time.Time) string {
	if zone, err := time.LoadLocation(s.Zone); err == nil {
		t = t.In(zone)
	}
	if s.Lang == "de" {
		return t.Format("02.01.2006")
	}
	return t.Format("2 Jan 2006")
}

// Clean makes one short line of what a server told: it must not be able to
// write its own paragraphs into a mail.
func Clean(v string) string {
	r := []rune(strings.Join(strings.FieldsFunc(v, func(r rune) bool {
		return r <= ' ' || r == 0x7f || r >= 0x80 && r <= 0xa0 || r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069
	}), " "))
	if len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return string(r)
}
