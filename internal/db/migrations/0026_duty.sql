-- Warnungen per Mail an Zuständige, auch ohne Konto, und Wartungsfenster.

-- Wartungsfenster: Warnungen entstehen weiter, die Meldungen dazu warten bis zum Ende.
-- Ein Fenster gilt für einen Server, eine Liste, ein Netz oder alles.
CREATE TABLE maintenance (
  id         bigserial PRIMARY KEY,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  title      text NOT NULL CHECK (title <> '' AND length(title) <= 200),
  starts     timestamp NOT NULL,             -- Uhrzeit in der Zone; bei Wiederholung das erste Mal
  zone       text NOT NULL,
  minutes    int NOT NULL CHECK (minutes >= 5 AND minutes <= CASE every WHEN 'day' THEN 1200 WHEN 'week' THEN 8640 ELSE 20160 END),
  every      text NOT NULL DEFAULT '' CHECK (every IN ('', 'day', 'week', 'month')), -- month: am selben Wochentag, z. B. dem 2. Dienstag
  until      date CHECK (until IS NULL OR every <> '' AND until >= starts::date),    -- letzter Tag, an dem es beginnt
  critical   boolean NOT NULL DEFAULT false, -- Critical trotzdem sofort melden
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, list_id, network_id) <= 1)
);
CREATE INDEX maintenance_host ON maintenance (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX maintenance_list ON maintenance (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX maintenance_network ON maintenance (network_id) WHERE network_id IS NOT NULL;

ALTER TABLE warning_events ADD COLUMN held boolean NOT NULL DEFAULT false; -- hat das Ende einer Wartung abgewartet

-- Mails an Zuständige: erst wenn die Adresse zugestimmt hat, und nur, bis sie abbestellt.
ALTER TABLE contacts
  ADD COLUMN mail_level smallint NOT NULL DEFAULT 0 CHECK (mail_level BETWEEN 0 AND 3), -- ab dieser Stufe; 0: keine
  ADD COLUMN mail_lang  text NOT NULL DEFAULT 'de' CHECK (mail_lang IN ('de', 'en')),
  ADD COLUMN mail_state text NOT NULL DEFAULT 'off' CHECK (mail_state IN ('off', 'ask', 'asked', 'on', 'stopped')), -- ask: Anfrage geht gleich hinaus
  ADD COLUMN mail_since timestamptz,          -- seit wann es so ist
  ADD COLUMN mailed_at  timestamptz,          -- die letzte Mail mit Warnungen
  ADD CONSTRAINT contacts_mail CHECK ((mail_level = 0) = (mail_state = 'off') AND (mail_state = 'off' OR email <> ''));

-- Links in diesen Mails: zustimmen (nur mit ask, bis expires_at) und abbestellen. Nur die Prüfsumme bleibt hier.
CREATE TABLE contact_links (
  token_hash bytea PRIMARY KEY,
  contact_id bigint NOT NULL REFERENCES contacts ON DELETE CASCADE,
  ask        boolean NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX contact_links_contact ON contact_links (contact_id);

-- Eine Warnung an einen Kontakt. Wie bei notices steht hier nichts über den Server.
CREATE TABLE contact_notices (
  id         bigserial PRIMARY KEY,
  contact_id bigint NOT NULL REFERENCES contacts ON DELETE CASCADE,
  event_id   bigint NOT NULL REFERENCES warning_events ON DELETE CASCADE,
  level      smallint NOT NULL CHECK (level BETWEEN 1 AND 3),
  at         timestamptz NOT NULL DEFAULT now(),
  sent_at    timestamptz,
  UNIQUE (contact_id, event_id)
);
CREATE INDEX contact_notices_event ON contact_notices (event_id);
CREATE INDEX contact_notices_pending ON contact_notices (contact_id) WHERE sent_at IS NULL;
