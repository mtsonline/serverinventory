-- Quellen: Texte, in denen etwas über Server und Webseiten steht. Der Sammler liest sie; gespeichert werden nur
-- Vorschläge mit Fundstelle und bereinigtem Ausschnitt, nie ganze Dateien.
CREATE TABLE sources (
  id          bigserial PRIMARY KEY,
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  kind        text NOT NULL CHECK (kind IN ('git', 'folder', 'server')), -- Repository, Ordner beim Sammler, Ordner auf einem Server
  url         text NOT NULL DEFAULT '' CHECK (length(url) <= 1000),
  branch      text NOT NULL DEFAULT '' CHECK (length(branch) <= 200),    -- leer: der übliche
  path        text NOT NULL DEFAULT '' CHECK (length(path) <= 500),      -- nur dieser Ordner
  on_host_id  bigint REFERENCES hosts ON DELETE CASCADE,                 -- der Server mit dem Ordner
  login       text NOT NULL DEFAULT 'none' CHECK (login IN ('none', 'password', 'key')),
  username    text NOT NULL DEFAULT '' CHECK (length(username) <= 100),
  public_key  text NOT NULL DEFAULT '',
  sealed      bytea,                                                     -- nur der Sammler kann es öffnen
  sealed_for  text NOT NULL DEFAULT '',
  host_key    text NOT NULL DEFAULT '',                                  -- bestätigter Schlüssel des Git-Servers (SSH)
  offered_key text NOT NULL DEFAULT '',                                  -- den hat er gezeigt, noch nicht bestätigt
  -- worum es darin geht; alle leer: überall
  host_id     bigint REFERENCES hosts ON DELETE CASCADE,
  list_id     bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id  bigint REFERENCES networks ON DELETE CASCADE,
  site_id     bigint REFERENCES sites ON DELETE CASCADE,
  every_hours int NOT NULL DEFAULT 24 CHECK (every_hours BETWEEN 1 AND 720),
  enabled     boolean NOT NULL DEFAULT true,
  next_at     timestamptz NOT NULL DEFAULT now(),
  lease_until timestamptz,
  state       text NOT NULL DEFAULT 'new',  -- new, ok, partly oder der Grund, warum nichts gelesen wurde
  revision    text NOT NULL DEFAULT '',     -- Commit
  files       int NOT NULL DEFAULT 0,       -- gelesen
  skipped     int NOT NULL DEFAULT 0,       -- gehörten dazu, waren aber zu groß, zu viele oder nicht lesbar
  tried_at    timestamptz,
  read_at     timestamptz,                  -- zuletzt erfolgreich
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, list_id, network_id, site_id) <= 1),
  CHECK ((kind = 'git') = (url <> '')),
  CHECK ((kind = 'server') = (on_host_id IS NOT NULL)),
  CHECK (kind = 'git' OR login = 'none'),
  CHECK ((login = 'none') = (sealed IS NULL)),
  CHECK ((login = 'key') = (public_key <> ''))
);
CREATE UNIQUE INDEX sources_name ON sources (lower(name));
CREATE INDEX sources_on_host ON sources (on_host_id) WHERE on_host_id IS NOT NULL;
CREATE INDEX sources_host ON sources (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX sources_list ON sources (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX sources_network ON sources (network_id) WHERE network_id IS NOT NULL;
CREATE INDEX sources_site ON sources (site_id) WHERE site_id IS NOT NULL;

-- Vorschlag: eine Aussage über einen Server oder eine Webseite. Gilt erst, wenn ein Mensch sie übernimmt.
-- Verworfenes bleibt stehen, damit es nicht wiederkommt.
CREATE TABLE suggestions (
  id         bigserial PRIMARY KEY,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  site_id    bigint REFERENCES sites ON DELETE CASCADE,
  what       text NOT NULL CHECK (what IN ('contact', 'purpose', 'legal', 'retention', 'processor', 'comment')),
  value      jsonb NOT NULL,
  key        bytea NOT NULL,  -- Prüfsumme der Aussage: dieselbe kommt nur einmal
  state      text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'accepted', 'dismissed')),
  decided_by bigint REFERENCES users ON DELETE SET NULL,
  decided_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, site_id) = 1),
  UNIQUE NULLS NOT DISTINCT (site_id, host_id, key)
);
CREATE INDEX suggestions_host ON suggestions (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX suggestions_open ON suggestions (id) WHERE state = 'open';
CREATE INDEX suggestions_by ON suggestions (decided_by) WHERE decided_by IS NOT NULL;

-- Fundstelle eines Vorschlags: Datei einer Quelle oder Seite einer besuchten Webseite.
CREATE TABLE suggestion_places (
  id            bigserial PRIMARY KEY,
  suggestion_id bigint NOT NULL REFERENCES suggestions ON DELETE CASCADE,
  source_id     bigint REFERENCES sources ON DELETE CASCADE,
  site_id       bigint REFERENCES sites ON DELETE CASCADE, -- diese Webseite wurde besucht
  file          text NOT NULL,                             -- Pfad in der Quelle oder Adresse der Seite
  line          int NOT NULL,
  excerpt       text NOT NULL,
  verified      boolean NOT NULL DEFAULT true,             -- falsch: ohne gültiges Zertifikat gelesen
  seen_at       timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(source_id, site_id) = 1)
);
CREATE INDEX suggestion_places_of ON suggestion_places (suggestion_id);
CREATE INDEX suggestion_places_source ON suggestion_places (source_id) WHERE source_id IS NOT NULL;
CREATE INDEX suggestion_places_site ON suggestion_places (site_id) WHERE site_id IS NOT NULL;

-- Besuch einer Webseite ohne Zuständige: Impressum und Kontakt.
CREATE TABLE site_visits (
  site_id     bigint PRIMARY KEY REFERENCES sites ON DELETE CASCADE,
  next_at     timestamptz NOT NULL DEFAULT now(),
  lease_until timestamptz,
  asked       boolean NOT NULL DEFAULT false, -- jemand wollte es, auch wenn es schon Zuständige gibt
  state       text NOT NULL DEFAULT 'new',    -- new, ok, off oder der Grund, warum nichts gelesen wurde
  pages       int NOT NULL DEFAULT 0,
  tried_at    timestamptz,
  read_at     timestamptz
);
CREATE INDEX site_visits_next ON site_visits (next_at);

-- Webseiten besuchen: je Server, Liste, Netz oder überall.
ALTER TABLE connections ADD COLUMN visit boolean;
UPDATE connections SET visit = true WHERE num_nonnulls(host_id, list_id, network_id) = 0;
