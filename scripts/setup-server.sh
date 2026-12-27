#!/bin/sh
# Richtet .env für den Server-Betrieb ein (docker-compose.yml) oder aktualisiert sie.
#
#   ./scripts/setup-server.sh
#
# Fragt Domain, Administrator, Mail-Zugang, Port und ob schon ein Reverse Proxy läuft.
# Eine vorhandene .env wird vorher als .env.bak-<Zeitpunkt> gesichert; vorhandene Werte sind
# die Vorgaben (Enter übernimmt sie). Datenbank-Passwort und Schlüssel für Geheimnisse werden nur
# beim ersten Mal erzeugt und danach nie geändert. Zeilen, die das Skript nicht kennt, bleiben erhalten.
set -eu
cd "$(dirname "$0")/.."
umask 077

say() { printf '%s\n' "$*"; }
die() { say "Fehler: $*" >&2; exit 1; }

# Wert eines Schlüssels aus .env lesen (ohne die Datei auszuführen).
get() {
  [ -f .env ] || return 0
  sed -n "s/^$1=//p" .env | tail -n 1 | sed "s/^'\(.*\)'\$/\1/"
}

# Frage mit Vorgabe; Ergebnis in $REPLY.
ask() { # Frage Vorgabe
  if [ -n "$2" ]; then printf '%s [%s]: ' "$1" "$2"; else printf '%s: ' "$1"; fi
  if ! IFS= read -r REPLY; then [ -n "$REPLY" ] || [ -n "$2" ] || die "Eingabe abgebrochen."; fi
  [ -n "$REPLY" ] || REPLY=$2
}

# Ja/Nein-Frage; Rückgabe 0 bei Ja.
yes() { # Frage Vorgabe(j/n)
  while :; do
    ask "$1 (j/n)" "$2"
    case $REPLY in j|J|ja|Ja|y|Y|yes) return 0 ;; n|N|nein|Nein|no) return 1 ;; esac
    say "Bitte j oder n eingeben."
  done
}

# Verdeckte Eingabe (Passwort); Ergebnis in $REPLY.
secret() {
  printf '%s: ' "$1"
  if [ -t 0 ]; then stty -echo; trap 'stty echo' EXIT INT TERM; fi
  IFS= read -r REPLY || REPLY=""
  if [ -t 0 ]; then stty echo; trap - EXIT INT TERM; printf '\n'; fi
}

# Zeichen, die in .env oder Compose stören würden, nicht zulassen.
plain() { # Name Wert
  case $2 in *"'"*|*'"'*|*'$'*|*'\'*|*'`'*) die "$1 darf keine Anführungszeichen, \$, \\ oder \` enthalten." ;; esac
}

# Prozent-Kodierung für Benutzer und Passwort in der SMTP-Adresse.
urlenc() {
  printf '%s' "$1" | od -An -v -tx1 | tr -s ' \n' '  ' | {
    out=""
    for hex in $(cat); do
      case $hex in
        3[0-9]|4[1-9a-f]|5[0-9a]|6[1-9a-f]|7[0-9a]|2d|2e|5f|7e) out="$out$(printf "\\$(printf '%03o' "0x$hex")")" ;;
        *) out="$out%$(printf '%s' "$hex" | tr 'a-f' 'A-F')" ;;
      esac
    done
    printf '%s' "$out"
  }
}

if [ -f .env ]; then
  say "Vorhandene .env gefunden: die Werte darin sind die Vorgaben, Enter übernimmt sie."
else
  say "Neue .env wird angelegt."
fi
say ""

# Domain
while :; do
  cur=$(get SI_HOST); [ "$cur" = inventar.example.com ] && cur=""
  ask "Domain, unter der Serverinventar erreichbar ist (ohne https://)" "$cur"
  host=$(printf '%s' "$REPLY" | sed 's#^https\?://##; s#/.*$##')
  case $host in
    ""|*[!A-Za-z0-9.-]*|.*|*.) say "Bitte eine Domain wie inventar.example.com eingeben." ;;
    *.*) break ;;
    *) say "Bitte eine Domain wie inventar.example.com eingeben." ;;
  esac
done

# Administrator
while :; do
  cur=$(get SI_ADMIN_EMAIL); [ "$cur" = du@example.com ] && cur=""
  ask "Mail-Adresse des ersten Administrators" "$cur"
  admin=$REPLY
  case $admin in *@*.*) plain SI_ADMIN_EMAIL "$admin"; case $admin in *[[:space:]]*) ;; *) break ;; esac ;; esac
  say "Bitte eine gültige Mail-Adresse eingeben."
done

# Reverse Proxy und Port
cur=$(get COMPOSE_PROFILES)
case ",$cur," in *,https,*) def=n ;; *) if [ -f .env ]; then def=j; else def=n; fi ;; esac
if yes "Läuft auf dem Server schon ein Reverse Proxy (z. B. nginx, Apache, Traefik), der HTTPS übernimmt?" "$def"; then
  proxy=1
else
  proxy=0
fi
while :; do
  cur=$(get SI_PORT); [ -n "$cur" ] || cur=8087
  ask "Port, auf dem Serverinventar lokal lauscht (nur 127.0.0.1)" "$cur"
  port=$REPLY
  case $port in ""|*[!0-9]*) ;; *) [ "$port" -ge 1 ] && [ "$port" -le 65535 ] && break ;; esac
  say "Bitte eine Zahl von 1 bis 65535 eingeben."
done

# Sprachmodell
if [ -n "$(get SI_MODEL_SOCKET)" ]; then def=j; else def=n; fi
if yes "Kleines Sprachmodell für Texte in „Quellen“ einrichten (2,7 GB Platz, etwa 5 GB Arbeitsspeicher, ohne Grafikkarte)?" "$def"; then
  model=/run/model/model.sock
else
  model=""
fi
# andere Profile bleiben, wie sie sind
profiles=$(get COMPOSE_PROFILES | tr ',' '\n' | grep -v -x -e https -e model -e '' | tr '\n' ',' || true)
[ "$proxy" = 1 ] || profiles="${profiles}https,"
[ -z "$model" ] || profiles="${profiles}model,"
profiles=${profiles%,}

# Mail
smtp=$(get SI_SMTP_URL)
case $smtp in ""|*mail.example.com*) smtp="" ;; esac
# Rechnername aus einer SMTP-Adresse (smtp://user:pass@host:port).
smtphost() { printf '%s' "$1" | sed 's#^[a-z]*://##; s#^.*@##; s#:[0-9]*$##'; }
islocal() { case $1 in localhost|localhost.*|127.*|::1|0.0.0.0) return 0 ;; esac; return 1; }
localhint() {
  say "  Hinweis: Im Container ist localhost der Container selbst, nicht dieser Server."
  say "  Bitte den Namen des Mailservers eintragen, auf den sein Zertifikat lautet (z. B. mail.example.com)."
  say "  Läuft der Mailserver auf diesem Server, leitet das Skript den Namen im Container hierher um."
}
if [ -n "$smtp" ] && islocal "$(smtphost "$smtp")"; then
  say "Der bisherige Mail-Zugang zeigt auf $(smtphost "$smtp") und muss geändert werden."
  localhint
  change=1
elif [ -n "$smtp" ] && ! yes "Mail-Zugang (SMTP) ändern?" n; then
  change=0
else
  change=1
fi
if [ "$change" = 1 ]; then
  while :; do
    ask "SMTP-Server (z. B. mail.example.com)" ""
    shost=$REPLY
    case $shost in ""|*[!A-Za-z0-9.-]*) say "Bitte einen Namen wie mail.example.com eingeben."; continue ;; esac
    if islocal "$shost"; then localhint; continue; fi
    break
  done
  if yes "Verschlüsselung über Port 465 (SMTPS) statt 587 (STARTTLS)?" n; then scheme=smtps; sport=465; else scheme=smtp; sport=587; fi
  ask "SMTP-Port" "$sport"
  sport=$REPLY
  case $sport in ""|*[!0-9]*) die "ungültiger Port." ;; esac
  ask "SMTP-Benutzer" ""
  suser=$REPLY
  secret "SMTP-Passwort (wird nicht angezeigt)"
  spass=$REPLY
  [ -n "$suser" ] && [ -n "$spass" ] || die "Benutzer und Passwort sind nötig."
  smtp="$scheme://$(urlenc "$suser"):$(urlenc "$spass")@$shost:$sport"
fi
shost=$(smtphost "$smtp")
cur=$(get SI_SMTP_ON_HOST)
if [ -n "$cur" ]; then def=j; else def=n; fi
if yes "Läuft der Mailserver $shost auf diesem Server (z. B. Postfix)?" "$def"; then
  onhost=$shost
else
  onhost=""
fi
cur=$(get SI_MAIL_FROM); case $cur in *inventar@example.com*) cur="" ;; esac
[ -n "$cur" ] || cur="Serverinventar <inventar@$host>"
ask "Absender der Mails" "$cur"
from=$REPLY
plain SI_MAIL_FROM "$from"
case $from in *@*) ;; *) die "Der Absender braucht eine Mail-Adresse." ;; esac
cur=$(get SI_MAIL_NAME)
ask "Name des Absenders, den Mailprogramme statt der Adresse zeigen (leer oder - = keiner)" "$cur"
mailname=$REPLY; [ "$mailname" != "-" ] || mailname=""
plain SI_MAIL_NAME "$mailname"

# Datenbank-Passwort: nur beim ersten Mal erzeugen, nie ändern.
dbpw=$(get SI_DB_PASSWORD)
case $dbpw in ""|wird-von-setup-server-gesetzt) dbpw=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n') ;; esac

# Schlüssel für die Geheimnisse in der Datenbank: ebenso nur beim ersten Mal, 32 Byte als base64.
key=$(get SI_SECRET_KEY)
newkey=0
case $key in ""|wird-von-setup-server-gesetzt) key=$(head -c 32 /dev/urandom | base64 | tr -d '\n'); newkey=1 ;; esac
[ "$(printf '%s' "$key" | base64 -d 2>/dev/null | wc -c)" -eq 32 ] || die "SI_SECRET_KEY in .env ist kein gültiger Schlüssel (32 Byte, base64)."

# Neue .env schreiben: bekannte Schlüssel ersetzen, alles andere behalten.
tmp=$(mktemp .env.neu.XXXXXX)
trap 'rm -f "$tmp"' EXIT
if [ -f .env ]; then
  grep -v -E '^(SI_HOST|SI_ADMIN_EMAIL|SI_SMTP_URL|SI_MAIL_FROM|SI_MAIL_NAME|SI_PORT|SI_SMTP_ON_HOST|SI_SECRET_KEY|SI_DB_PASSWORD|SI_MODEL_SOCKET|COMPOSE_PROFILES)=' .env > "$tmp" || true
else
  say "# Erstellt von scripts/setup-server.sh. Nie ins Repository. Ändern: Skript erneut ausführen." > "$tmp"
fi
{
  say "SI_HOST=$host"
  say "SI_ADMIN_EMAIL=$admin"
  say "SI_SMTP_URL='$smtp'"
  say "SI_MAIL_FROM='$from'"
  say "SI_MAIL_NAME='$mailname'"
  say "SI_PORT=$port"
  say "SI_SMTP_ON_HOST=$onhost"
  say "SI_DB_PASSWORD=$dbpw"
  say "SI_SECRET_KEY='$key'"
  say "SI_MODEL_SOCKET=$model"
  say "COMPOSE_PROFILES=$profiles"
} >> "$tmp"

if [ -f .env ]; then
  bak=".env.bak-$(date +%Y%m%d-%H%M%S)"
  cp -p .env "$bak"
  say "Bisherige .env gesichert als $bak"
fi
chmod 600 "$tmp"
mv "$tmp" .env
trap - EXIT

say ""
say ".env ist fertig. Starten mit: docker compose up -d"
if [ "$newkey" = 1 ]; then
  say ""
  say "WICHTIG: In .env steht der neue Schlüssel SI_SECRET_KEY. Damit sind Geheimnisse in der Datenbank"
  say "verschlüsselt. Bitte .env getrennt von der Datenbank sichern (z. B. im Passwort-Manager):"
  say "Ohne den Schlüssel sind die gespeicherten Geheimnisse auch mit einer Sicherung der Datenbank verloren."
  say ""
fi
if [ "$proxy" = 1 ]; then
  say "Den Reverse Proxy für https://$host auf http://127.0.0.1:$port weiterleiten lassen"
  say "(Header Host und X-Forwarded-For mitgeben). Passkeys brauchen HTTPS."
else
  say "Caddy holt das HTTPS-Zertifikat für $host automatisch; die Ports 80 und 443 müssen frei sein"
  say "und der DNS-Eintrag von $host muss auf diesen Server zeigen."
fi
if [ -n "$onhost" ]; then
  sp=$(printf '%s' "$smtp" | sed -n 's#.*:\([0-9][0-9]*\)$#\1#p'); [ -n "$sp" ] || sp=587
  say ""
  say "Mailserver auf diesem Server: Im Container zeigt $onhost auf diesen Server (Docker host-gateway)."
  say "Der Mailserver muss dafür auch auf der Docker-Brücke lauschen (Postfix: inet_interfaces = all),"
  say "und eine Firewall muss Verbindungen aus den Docker-Netzen erlauben, z. B. mit ufw:"
  say "  ufw allow from 172.16.0.0/12 to any port $sp proto tcp"
fi
