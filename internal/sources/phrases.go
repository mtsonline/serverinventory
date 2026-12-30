package sources

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/mtsonline/serverinventory/internal/plaintext"
)

// What stands in a line without a colon: dates, "betreut von Max Muster", a
// mail address alone.

const months = `(?:jan(?:uar|uary)?|jän(?:ner)?|feb(?:ruar|ruary)?|märz?|mar(?:ch)?|mrz|apr(?:il)?|mai|may|june?|juni|july?|juli|aug(?:ust)?|sept?(?:ember)?|okt(?:ober)?|oct(?:ober)?|nov(?:ember)?|dez(?:ember)?|dec(?:ember)?)`

const day = `(?:(?:19|20)\d\d-\d\d?(?:-\d\d?)?|(?:19|20)\d\d/\d\d?/\d\d?|\d\d?\. ?\d\d?\. ?(?:(?:19|20)\d\d|\d\d)|\d\d?/\d\d?/(?:(?:19|20)\d\d|\d\d)|\d\d?[./](?:19|20)\d\d|(?:\d\d?(?:\.|st|nd|rd|th)? ?(?:of )?)?` + months + `\.? (?:\d\d?(?:st|nd|rd|th)?,? )?(?:19|20)\d\d|(?:19|20)\d\d)`

var (
	date      = regexp.MustCompile(`(?i)` + day)
	dateLabel = starting(wordsOf(dated), `((?:\s*\([^)]*\))?)[*_\x60"' ]*(?:[:=|]|-|–)?[*_\x60"' ]*(?i:(?:am|on|at|seit|since|im|in|vom|from|of|ist|is|was|wurde)\s+)*["']?((?i:`+day+`))(?:$|[^\pL\pN])`)
)

// dates finds when something was set up or changed.
func (t *text) dates(i int) []said {
	l := unmarked(t.lines[i])
	if strings.Count(l, "|") > 1 || !strings.ContainsAny(l, "0123456789") { // see table
		return nil
	}
	var out []said
	for _, m := range dateLabel.all(l) {
		if k := which(l[m[0]:m[3]]); (k.what == "created" || k.what == "changed") && !denied.MatchString(l[:m[0]]) {
			out = append(out, said{k, strings.TrimSpace(l[m[0]:m[5]]), i, 0})
		}
	}
	return out
}

var numbers = regexp.MustCompile(`\d+`)
var month = regexp.MustCompile(`(?i)` + months)

// dayOf makes a date that can be compared, "" if there is none.
func dayOf(s string) string {
	d := date.FindAllString(s, -1)
	if len(d) == 0 {
		return ""
	}
	last := strings.ToLower(d[len(d)-1])
	var n []int
	for _, x := range numbers.FindAllString(last, -1) {
		v, err := strconv.Atoi(x)
		if err != nil {
			return ""
		}
		n = append(n, v)
	}
	var year, mon, dd int
	if w := month.FindString(last); w != "" {
		year = n[len(n)-1]
		if len(n) > 1 {
			dd = n[0]
		}
		for i, short := range []string{"ja jä", "fe", "mär mar mrz", "ap", "mai may", "jun", "jul", "au", "se", "ok oc", "no", "de"} {
			if slices.ContainsFunc(strings.Fields(short), func(p string) bool { return strings.HasPrefix(w, p) }) {
				mon = i + 1
			}
		}
	} else if n[0] >= 1900 {
		year = n[0]
		if len(n) > 1 {
			mon = n[1]
		}
		if len(n) > 2 {
			dd = n[2]
		}
	} else {
		year = n[len(n)-1]
		if len(n) == 3 {
			dd, mon = n[0], n[1]
			if mon > 12 { // as Americans write it
				dd, mon = mon, dd
			}
		} else {
			mon = n[0]
		}
	}
	if year < 100 {
		year += 2000
	}
	if mon > 12 || dd > 31 {
		return ""
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, mon, dd)
}

var (
	name2  = `(?:(?:Univ|Dr|Mag|DI|Ing|Prof|Dipl)\.?(?:-Ing|-Prof)?\.?\s+)*\p{Lu}[\pL'’-]+(?:\s+(?:von|van|de|der|zu|da|di))*(?:\s+\p{Lu}[\pL'’-]+){1,3}`
	small  = `\s*:?\s+(?:(?:der|die|das|dem|den|the|our|unser(?:e[rnm]?)?|herrn?|frau|hr\.|fr\.|mr\.?|mrs\.?|ms\.?|firma|fa\.)\s+)*`
	saidOf = []struct {
		kindOfLabel
		form *starts
	}{
		{kindOfLabel{what: "contact", duty: "technical"}, sentence(`(?:betreut|gewartet|gepflegt|administriert|verwaltet|betrieben|gemanagt|betreuung|wartung|administration)(?:\s+(?:wird|ist|technisch|laufend|aktuell|derzeit))?\s+(?:von|durch)|um (?:den server|das system|die (?:seite|webseite|technik|wartung|administration)) kümmert sich|` +
			`(?:maintained|administered|administrated|operated|managed|looked after|supported|serviced|taken care of)(?:\s+(?:currently|now|technically))?\s+by|(?:admin(?:istrator(?:in)?)?|sysadmin|webmaster|maintainer|betreuer(?:in)?)\s+(?:ist|is)(?:\s+(?:jetzt|nun|aktuell|derzeit|momentan|now|currently))?|(?:betreuung|wartung|administration)\s+(?:liegt|ist)\s+(?:bei|beim)|bei (?:problemen|störungen|ausfall|ausfällen|fehlern|notfällen)\s+(?:bitte\s+)?(?:an|bei)|in case of (?:problems|trouble|emergency|failure),?\s+(?:please\s+)?(?:contact|call|ask)|(?:report )?(?:problems|faults|issues) to`)},
		{kindOfLabel{what: "contact", duty: "business"}, sentence(`(?:zuständig|verantwortlich|ansprechpartner(?:in)?|ansprechperson|kontaktperson|zuständige person|inhaber(?:in)?|eigentümer(?:in)?|betreiber(?:in)?)(?:\s+(?:dafür|hierfür|für \S+(?: \S+)?))?\s+(?:ist|sind)(?:\s+(?:jetzt|nun|aktuell|derzeit|momentan))?|(?:verantwortung|zuständigkeit)\s+(?:liegt|ist)\s+(?:bei|beim)|(?:fragen|rückfragen|anfragen)\s+(?:bitte\s+)?an|(?:wende dich|wenden sie sich)\s+(?:bitte\s+)?an|` +
			`(?:contact(?: person)?|responsible(?: person)?|owner)(?:\s+for \S+(?: \S+)?)?\s+(?:is|are)(?:\s+(?:now|currently))?|responsibility lies with|contact|questions to|owned by|belongs to|gehört(?:\s+zu)?`)},
	}
	// what was, or is not so
	past = regexp.MustCompile(`(?i)(?:^|[^\pL])(?:nicht|kein[ens]?|nie|früher|ehemals|ehemalige[rnms]?|vormals|damals|bis (?:zu|ende|anfang|mitte|\d|` + months + `)[^\s]*|war|waren|wurden?|not|never|former|formerly|previous|previously|until|was|were|used to|no longer|old|ob|whether|\w+n't)(?:$|[^\pL])|\?`)
)

// sentence finds a name or an address after these words.
func sentence(words string) *starts {
	return starting(words, `(?i:`+small+`)(`+name2+`|`+email.String()+`)`)
}

var directive = regexp.MustCompile(`(?i)^\s*(?:ServerAdmin|email)\s+["']?([^\s"';]+@[^\s"';]+\.\pL+)["']?;?\s*$`) // Apache, Caddy

// phrases finds who is named in a sentence. Only plain sentences: what sounds
// like the past or a question is left to the model.
func (t *text) phrases(i int) []said {
	l := t.lines[i]
	if t.kind == "config" {
		if m := directive.FindStringSubmatch(l); m != nil {
			return []said{{kindOfLabel{what: "contact", duty: "technical"}, m[1], i, 0}}
		}
		if comment.FindString(l) == "" {
			return nil
		}
	}
	if l == plaintext.Gap || strings.Count(l, "|") > 1 || t.read(i) {
		return nil
	}
	out := whoIn(l)
	if len(out) == 0 || past.MatchString(l) {
		return nil
	}
	for n := range out {
		out[n].to = i
	}
	return out
}

// whoIn finds the names after the words of a sentence.
func whoIn(l string) []said {
	l = unmarked(l)
	var out []said
	for _, p := range saidOf {
		for _, m := range p.form.all(l) {
			who := l[m[2]:m[3]]
			if words := strings.Fields(who); !email.MatchString(who) { // "Max Muster Montag bis Freitag"
				for n := 2; n < len(words); n++ {
					if noName.MatchString(words[n]) {
						who = strings.Join(words[:n], " ")
						break
					}
				}
				if !isPerson(who) && !isUnit(who) {
					who = ""
				}
			}
			if who != "" {
				out = append(out, said{kindOfLabel: p.kindOfLabel, value: who})
			}
		}
	}
	return out
}

var bareMail = regexp.MustCompile(`(?i)^[\s*_+#/>-]*(?:e-?mail|mail)(?:[ -]?ad(?:resse|dress))?[\s*_]*[:=]\s*[<\[*_]*(` + email.String() + `)`)

// bare finds a mail address with no other label. It only counts where nobody is named.
func (t *text) bare(i int) (Value, bool) {
	m := bareMail.FindStringSubmatch(t.lines[i])
	if m == nil {
		return Value{}, false
	}
	a := strings.ToLower(m[1])
	duty := mailbox(a)
	if duty == "" {
		duty = "business"
	}
	return Value{Duty: duty, Name: a, Email: a}, true
}

var (
	techBox  = regexp.MustCompile(`^(?:web-?master|web-?admin|admins?|administrator|sys-?admin|host-?master|support|helpdesk|servicedesk|it|edv|technik|it-?(?:support|service|team|admin)|web-?team|noc|ops|operations)$`)
	usualBox = regexp.MustCompile(`^(?:info|infos|information|office|kontakt|contact|mail|e?-?mail|post|poststelle|hello|hallo|team|zentrale|empfang|service|sekretariat[\w.-]*|sekr[\w.-]*|secretary[\w.-]*|secretariat[\w.-]*|institut[\w.-]*|abteilung[\w.-]*|department|dept[\w.-]*|dekanat[\w.-]*|direktion|leitung|vorstand|verein|verwaltung|redaktion|editor|editorial|buero|büro|anfrage|anfragen|enquiries|inquiries|gemeinde|stadt|kanzlei|schule|bibliothek|library)$`)
)

// mailbox: the address of an office, not of a person, and for which duty.
func mailbox(address string) string {
	local, _, _ := strings.Cut(strings.ToLower(address), "@")
	switch {
	case techBox.MatchString(local):
		return "technical"
	case usualBox.MatchString(local):
		return "business"
	}
	return ""
}
