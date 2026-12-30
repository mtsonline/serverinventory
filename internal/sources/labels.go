package sources

import (
	"regexp"
	"strings"
)

// Every administrator writes it differently. So the words are many, German and
// English, and what they are followed by decides: a contact has to look like a
// name or an address, a date like a date.

// kindOfLabel is a group of labels that mean the same.
type kindOfLabel struct {
	what, duty string
	weak       bool // only counts where nothing better stands: a department, the head of something
	unit       bool // the value may be the name of a department alone: "Abteilung: Einkauf"
	words      string
	form       *regexp.Regexp
	label      string // as it stands in the text
}

// Parts of labels.
const (
	by      = `(?:von|durch|by)`
	partner = `(?:ansprech(?:partner(?:in|innen)?|person(?:en)?|stelle)|kontakt(?:person(?:en)?|stelle|e)?|betreu(?:er(?:in)?|ung)|verantwortliche[rnms]?|verantwortung|zuständige[rnms]?|zuständigkeit(?:en)?|leit(?:ung|er(?:in)?))`
	office  = `(?:institut|abteilung|fachabteilung|fachbereich|fachgruppe|arbeitsgruppe|referat|dezernat|fakultät|lehrstuhl|dienststelle|organisationseinheit|department|institute|division|faculty|organi[sz]ational unit|business unit)`
	mailTo  = `[ _-]?(?:e-?mail|mail)(?:[ _-]?ad(?:resse|dress))?`
)

// labels before a value. The first group that fits counts.
var labels = []kindOfLabel{
	{what: "contact", duty: "privacy", words: `(?:betriebliche[rn]? |behördliche[rn]? |externe[rn]? )?datenschutz(?:beauftragte[rn]?|koordinat(?:or|orin|ion)|kontakt|verantwortliche[rn]?|ansprechpartner(?:in)?|ansprechperson|stelle|team|anfragen)|(?:kontakt|ansprechpartner(?:in)?|fragen) (?:für|zum) (?:den )?datenschutz|` +
		`datenschutz|data protection|privacy|dsb|dsbeauftragte[rn]?|dpo|gdpr contact|data[ -]protection(?: (?:officer|contact|team|coordinator|enquiries|inquiries))|data privacy (?:officer|contact)|privacy (?:officer|contact|team|enquiries|inquiries)`},
	{what: "contact", duty: "technical", words: `technische[rns]?[ -]?(?:` + partner + `|betrieb|support|administration)|technisch (?:zuständig|verantwortlich|betreut(?: ` + by + `)?)|(?:zuständig|verantwortlich|kontakt|ansprechpartner(?:in)?|ansprechperson) (?:für (?:die |den )?)?(?:technik|technisches|betrieb|server|system|it|edv)|technik(?:er(?:in)?|kontakt|team)?|` +
		`(?:haupt|server|system|sys|web|webseiten|website|site|netz|netzwerk|network|linux|unix|windows|datenbank|db|it|edv|local|lokale[rn]?|zuständige[rn]?|verantwortliche[rn]?)?[ _-]?admin(?:s|istrator(?:in|innen|en|s)?|istration)?(?:` + mailTo + `|[ _-](?:kontakt|contact|team|person))?|` +
		`(?:server|system|anwendungs|applikations|app|web|webseiten|website|it|edv)[ -]?(?:` + partner + `|pflege|wartung|techniker(?:in)?|manager(?:in)?|support|team)|(?:it|edv)[ -]?abteilung|` +
		`betreuer(?:in|innen)?|betreuung|betreuende (?:person|stelle|firma)|verwalter(?:in)?|pflege|wartung|wartungs(?:firma|kontakt|team)|supporter|(?:betreut|gewartet|gepflegt|verwaltet|administriert|betrieben|gemanagt) ` + by + `|` +
		`(?:first[ -]level[ -]|second[ -]level[ -]|1st[ -]level[ -]|2nd[ -]level[ -])?support(?:[ -]?(?:kontakt|contact|team|adresse|address)|` + mailTo + `)?|helpdesk|service[ -]?desk|hotline|störungsmeldung(?:en)?(?: an)?|störungen(?: (?:bitte )?(?:an|melden(?: an| bei)?))?|bei (?:störungen|problemen|ausfall|ausfällen|fehlern|notfällen)(?: (?:bitte )?(?:an|melden(?: an| bei)?|anrufen|kontaktieren))?|` +
		`(?:ruf)?bereitschaft(?:sdienst)?|notfall(?:kontakt|nummer|telefon)?|eskalation(?:skontakt)?|on[ -]?call|emergency(?: contact)?|escalation(?: contact)?|in case of (?:problems|trouble|emergency|failure)(?: contact| call)?|(?:report )?(?:problems|issues|faults)(?: to)?|` +
		`web[ _-]?master(?:in)?(?:` + mailTo + `)?|host[ _-]?master(?:` + mailTo + `)?|maintainers?(?:` + mailTo + `)?|(?:maintained|administered|administrated|operated|managed|supported|run|serviced|looked after|cared for) by|(?:technical|tech|it|system|server|operations|ops)[ _-](?:contact|owner|lead|support|manager|team|responsible|responsibility|person)|operators?|operations|caretaker|custodian|sysop|devops|sre`},
	{what: "contact", duty: "business", words: `(?:fachliche[rns]?|inhaltliche[rns]?|organisatorische[rns]?|redaktionelle[rns]?|kaufmännische[rns]?)[ -]?` + partner + `|(?:fachlich|inhaltlich|organisatorisch|redaktionell) (?:zuständig|verantwortlich|betreut(?: ` + by + `)?)|fach(?:verantwortliche[rn]?|verantwortung|ansprechpartner(?:in)?|kontakt|seite)|` +
		`(?:haupt|erst)?ansprech(?:partner(?:in|innen)?|person(?:en)?|stelle)|(?:haupt)?kontakt(?:person(?:en)?|stelle|daten|adresse|info(?:s|rmation(?:en)?)?|e)?|kontakt` + mailTo + `|zuständige?[rnms]?|zuständigkeit(?:en|sbereich)?|zuständige (?:person|stelle|abteilung)|zust\.?|(?:haupt|gesamt|letzt)?verantwortliche[rnms]?|verantwortliche (?:person|stelle|abteilung)|(?:haupt|gesamt)?verantwortung|verantw\.?|` +
		`verantwortlich(?: (?:für|im sinne|i\. ?s\.|gemäß|gem\.|nach|laut|lt\.|iSd|ist|sind) ?[^:=|–—]{0,80}?)?|v\.? ?i\.? ?s\.? ?d\.? ?p\.?|(?:für den )?inhalt(?:lich|e)? verantwortlich(?:e[rn]?)?(?: [^:=|–—]{0,60}?)?|` +
		`(?:daten|system|service|server|dienst|anwendungs|produkt|prozess|seiten|website|domain)?[ -]?(?:eigentümer(?:in)?|eigner(?:in)?|besitzer(?:in)?|inhaber(?:in)?|owner)|gehört(?: zu)?|im besitz von|` +
		`auftraggeber(?:in)?|kund(?:e|in)|medieninhaber(?:in)?(?: und [\pL ]{3,40}| ?[&,/] ?[\pL ]{3,40})?|medieninhaberschaft|herausgeber(?:in)?|(?:seiten|webseiten|website|plattform|portal)?-?betreiber(?:in|gesellschaft|firma)?|(?:dienste)?anbieter(?:in)?(?: der (?:seite|webseite|website))?|(?:angaben|informationen?) (?:gemäß|gem\.|nach|laut|lt\.|zum anbieter) ?[^:=|–—]{0,80}?|` +
		`projekt(?:leit(?:ung|er(?:in)?)|verantwortliche[rn]?|kontakt)|produkt(?:verantwortliche[rn]?|manager(?:in)?)|(?:rück)?fragen(?: (?:bitte )?an)?|bei (?:rück)?fragen(?: (?:bitte )?(?:an|melden(?: an| bei)?|kontaktieren))?|auskunft(?: bei| gibt| erteilt)?|` +
		`(?:business|product|service|system|server|site|website|page|data|content|process|application|app|project|domain)?[ _-]?owner(?:s|ship)?(?:` + mailTo + `)?|owned by|belongs to|property of|(?:main |primary |key )?contacts?(?:[ _-](?:person|persons|point|info|information|details|address|name))?(?:` + mailTo + `)?|(?:point|person) of contact|poc|` +
		`(?:person |persons )?responsible(?: (?:person|persons|party|department|for [^:=|–—]{2,60}?))?|responsibility|accountable(?: person)?|(?:project|product|business|service|content)[ -](?:lead|leader|manager|responsible|contact)|customer|publisher|published by|media owner|site operator|website operator|provider of this (?:site|website)|questions(?: to)?|(?:general )?(?:enquiries|inquiries)`},
	{what: "contact", duty: "business", weak: true, unit: true, words: office + `|team`},
	{what: "contact", duty: "business", weak: true, words: `(?:` + office + `s?)?-?(?:leit(?:ung|er(?:in)?)|vorst(?:and|ändin)|vorstehung)(?: (?:der|des|von|für) [\pL -]{2,60})?|(?:schul|team|amts|gruppen|büro|bereichs|standort|stellvertretende )leit(?:ung|er(?:in)?)|` +
		`geschäftsführ(?:ung|er(?:in|innen)?|ende[rn]?)|geschäftsleitung|(?:gesetzlich )?vertreten durch|vertretungsberechtigte?[rn]?(?: [\pL ]{3,40})?|vorstandsvorsitz(?:ende[rn]?)?|vorsitz(?:ende[rn]?)?|obmann|obfrau|obperson|präsident(?:in)?|präsidium|direkt(?:or(?:in)?|ion)|dekan(?:in|at)?|rektor(?:in|at)?|lehrstuhlinhaber(?:in)?|bürgermeister(?:in)?|` +
		`sekretariat|geschäftsstelle|redaktion(?:sleitung)?|chefredakt(?:eur(?:in)?|ion)|impressum|imprint|legal notice|offenlegung(?: [^:=|–—]{2,60}?)?|` +
		`head(?: of [\pL &-]{2,60})?|(?:managing |executive )?director|chair(?:man|woman|person)?|ceo|president|represented by|editor(?:[ -]in[ -]chief)?|editorial (?:office|team)|secretary|secretariat|dean|principal|team lead(?:er)?`},
	{what: "purpose", words: `(?:verwendungs|verarbeitungs|einsatz|nutzungs|anwendungs|haupt|betriebs)?zweck(?:e|bestimmung)?(?: der (?:verarbeitung|datenverarbeitung|seite|webseite|website|anwendung)| des (?:servers|systems))?|(?:server|system|haupt)?(?:aufgabe|funktion)(?: (?:des|der) (?:servers|systems|seite|webseite|anwendung|maschine))?|(?:server)?rolle(?: des (?:servers|systems))?|` +
		`verwendung|verwendet (?:für|als|zu[rm]?)|genutzt (?:für|als|zu[rm]?)|einsatz(?:gebiet|bereich)?|wofür|wozu|dient (?:als|zu[rm]?|für|dem|der)|(?:main |primary |intended )?purposes?(?: of (?:the )?(?:processing|server|system|site|website|application))?|used (?:for|as|by)|(?:intended|main|primary) use|use case|serves as|server role|what (?:it is|it's|is it) for`},
	{what: "legal", words: `(?:rechts|gesetzliche |rechtliche )(?:grundlagen?|grund)(?: (?:der|für die) (?:verarbeitung|datenverarbeitung))?|erlaubnistatbestand|(?:legal|lawful) (?:basis|bases|grounds?)(?: (?:of|for) (?:the )?processing)?|grounds? for processing`},
	{what: "retention", words: `(?:lösch|aufbewahrungs|speicher|vorhalte|archivierungs|daten)-?(?:frist(?:en)?|dauer|zeit(?:raum|en)?|pflicht|regeln?|konzept)|aufbewahrung|datenlöschung|löschung(?: (?:nach|der daten))?|(?:wird |werden )?(?:gelöscht|aufbewahrt|gespeichert) (?:nach|für|bis)|(?:data |log )?retention(?:[ _-](?:period|time|policy|days|duration))?|storage (?:period|duration|limitation)|deletion(?: (?:after|period|policy))?|(?:deleted?|removed?|purged?|expires?) after|(?:kept|stored|keep|store) for`},
	{what: "processor", words: `auftrags(?:daten)?verarbeiter(?:in|innen)?|auftrags(?:daten)?verarbeitung(?: durch)?|avv?(?:-vertrag)? mit|(?:data |sub-?)?processors?|processed by|hoster|hosting(?:[ -](?:anbieter|provider|partner|firma|dienstleister|bei|by|company))|(?:gehostet|gehosted|betrieben) bei|hosted (?:by|at|with)|(?:externer? |it-|edv-)?dienstleister(?:in)?|(?:external |cloud |it )?service provider|cloud[ -]?(?:anbieter|provider)|rechenzentrumsbetreiber`},
	{what: "subjects", words: `betroffene (?:personen(?:gruppen|kreise?)?|gruppen)|betroffenen(?:gruppen?|kreis|kategorien)|kategorien (?:von |der )?betroffene[nr]? personen|(?:kreis|gruppen) der betroffenen(?: personen)?|personen(?:gruppen|kreise?|kategorien)|(?:categories of )?(?:data subjects|affected persons|persons concerned|affected people)`},
	// "recipient" alone also stands in the settings of mail programs
	{what: "recipient", words: `datenempfänger(?:in|innen)?|empfänger(?:innen)? (?:der|von) (?:personenbezogenen )?daten|empfängerkategorien|kategorien (?:von |der )?empfängern?|datenweitergabe(?: an)?|(?:weitergabe|übermittlung)(?: (?:der|von) daten)? an|(?:daten )?(?:werden )?(?:weitergegeben|übermittelt) an|data recipients?|recipients? of (?:the |personal )?data|categories of recipients|(?:data )?(?:shared with|disclosed to|passed on to|transferred to)`},
	{what: "measures", words: `techni(?:sche|sch)[ -](?:und )?(?:/ ?)?organisatorische maßnahmen|(?:technische|organisatorische) maßnahmen|toms|(?:daten)?(?:schutz|sicherheits)(?:maßnahmen|vorkehrungen)|absicherung|technical and organi[sz]ational measures|(?:technical|organi[sz]ational|security|protective|protection) measures|security controls|safeguards`},
	{what: "comment", words: `(?:kurz)?(?:kommentare?|anmerkung(?:en)?|bemerkung(?:en)?|notiz(?:en)?|beschreibung|beschr\.?|info(?:s|text|rmation(?:en)?)?)|(?:zusatz|hintergrund|weitere )-?info(?:s|rmation(?:en)?)?|(?:wichtige[rn]? )?hinweise?|erläuterung(?:en)?|erklärung|details?|ergänzung(?:en)?|zusätzliches|sonstiges|besonderheit(?:en)?|zusammenfassung|überblick|nota bene|n\.? ?b\.?|wichtig|achtung|vorsicht|warnung|merke?|zu beachten|bitte beachten|vermerke?|aktennotiz|memo|doku(?:mentation)?|(?:bekannte (?:probleme|fehler))|offene punkte|offen|todos?|to-dos?|` +
		`(?:short |long )?(?:comments?|descriptions?|desc|notes?|remarks?|annotations?)|additional (?:info|information|notes?)|further (?:info|information)|information|explanation|summary|overview|background|important|attention|caution|warning|hints?|please note|known (?:issues|problems)|open issues|about`},
}

// dated are labels before a date. They stand apart: without a date they are
// ordinary words ("Stand: läuft wieder").
var dated = withDay([]kindOfLabel{
	{what: "created", words: `(?:erstellungs|erstell|anlage|einrichtungs|installations|gründungs|start|entstehungs|aufnahme)-?(?:datum|tag|zeitpunkt|jahr)|(?:neu )?(?:erstellt|angelegt|eingerichtet|installiert|aufgesetzt|aufgebaut|bereitgestellt|erzeugt|veröffentlicht|gestartet|erstinstallation|ersteinrichtung|neuinstallation)|datum der (?:erstellung|einrichtung|installation|inbetriebnahme|anlage)|` +
		`(?:in )?betrieb(?:snahme)?(?:datum)?(?: genommen)?|inbetriebnahme(?:datum)?|(?:in betrieb|online|live|aktiv|produktiv|läuft|besteht|vorhanden|verfügbar|im einsatz|im netz)|go-?live|erstellung|baujahr|angeschafft|anschaffung(?:sdatum)?|` +
		`(?:date )?(?:created|creation|installed|installation|set up|setup|deployed|built|commissioned|launched|established|published|provisioned)|(?:creation|created|install|installation|setup|start|launch|build|deployment|commissioning|provisioning)[ _-]?(?:date|time|day)|date of (?:creation|installation|commissioning)|(?:in service|in operation|in production|in use|running|active)`},
	{what: "changed", words: `(?:zuletzt|letztmals|letztmalig) (?:geändert|aktualisiert|bearbeitet|überarbeitet|geprüft|angepasst|gepflegt|gewartet|gesehen|upgedatet|ergänzt|modifiziert)|(?:letzte[rsn]?) (?:änderung|aktualisierung|bearbeitung|überarbeitung|anpassung|prüfung|revision|wartung|update|stand)|(?:änderungs|aktualisierungs|bearbeitungs|revisions)-?(?:datum|stand|tag|zeitpunkt)|datum der (?:letzten )?(?:änderung|aktualisierung|bearbeitung)|` +
		`(?:geändert|aktualisiert|bearbeitet|überarbeitet|angepasst|modifiziert|upgedatet|ergänzt)|(?:daten|informations|bearbeitungs)?stand(?: vom| der (?:information|informationen|dokumentation|daten))?|(?:version|fassung) vom|` +
		`(?:date )?(?:last[ _-])?(?:modified|updated|changed|edited|revised|reviewed|amended|touched)|last[ _-](?:modification|update|change|edit|revision|review|maintenance)|(?:modification|modified|update|updated|change|changed|revision|review|edit)[ _-]?(?:date|time)|date of (?:the )?(?:last )?(?:change|modification|revision|update)|as of|status as of|mtime`},
})

// withDay also takes "erstellt am" and "created_at".
func withDay(list []kindOfLabel) []kindOfLabel {
	for i := range list {
		list[i].words = `(?:` + list[i].words + `)(?:[ _](?:am|seit|vom|im|in|on|at|since|from))?`
	}
	return list
}

func init() {
	for _, l := range [][]kindOfLabel{labels, dated} {
		for i := range l {
			l[i].form = regexp.MustCompile(`^(?i:` + l[i].words + `)(?:\s*\([^)]*\))?$`)
		}
	}
}

func wordsOf(list []kindOfLabel) string {
	var all []string
	for _, l := range list {
		all = append(all, l.words)
	}
	return strings.Join(all, "|")
}
