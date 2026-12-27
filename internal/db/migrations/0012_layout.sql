-- Gespeicherte Ansichten, eigene Einrichtung, Vorgaben der Verwaltung und Berichte. Alles davon ordnet nur die Anzeige und gibt nie Rechte.
CREATE TABLE views (
  id         bigserial PRIMARY KEY,
  owner_id   bigint REFERENCES users ON DELETE CASCADE, -- leer: für alle, von der Verwaltung
  name       text NOT NULL,
  kind       text NOT NULL,                             -- welche Liste: hosts, sites …
  query      text NOT NULL DEFAULT '',                  -- wie in der Adresse: Filter, Sortierung, Darstellung, Spalten
  shared     boolean NOT NULL DEFAULT false,            -- jede angemeldete Person darf sie über den Link öffnen
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX views_name ON views (coalesce(owner_id, 0), lower(name));

-- Was eine Person für sich eingerichtet hat
CREATE TABLE layouts (
  user_id    bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
  settings   jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Vorgaben: für eine Person, eine Gruppe, eine Rolle oder (alles leer) für alle
CREATE TABLE presets (
  id         bigserial PRIMARY KEY,
  user_id    bigint REFERENCES users ON DELETE CASCADE,
  group_id   bigint REFERENCES groups ON DELETE CASCADE,
  role_id    bigint REFERENCES roles ON DELETE CASCADE,
  rank       int NOT NULL DEFAULT 0,          -- unter mehreren Gruppen oder Rollen gewinnt die kleinere Zahl
  fixed      boolean NOT NULL DEFAULT false,  -- die Person darf nichts daran ändern
  settings   jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(user_id, group_id, role_id) <= 1),
  UNIQUE NULLS NOT DISTINCT (user_id, group_id, role_id)
);

CREATE TABLE reports (
  id         bigserial PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  view       text NOT NULL,                   -- Nummer einer Ansicht oder Kürzel einer mitgelieferten
  rhythm     text NOT NULL CHECK (rhythm IN ('daily', 'weekly', 'monthly')),
  day        int NOT NULL,                    -- Wochentag 1 (Montag) bis 7 oder Tag im Monat 1 bis 28, täglich 0
  hour       int NOT NULL CHECK (hour BETWEEN 0 AND 23), -- in der Zeitzone der Person
  skip_empty boolean NOT NULL DEFAULT false,
  paused     boolean NOT NULL DEFAULT false,
  handled_at timestamptz NOT NULL DEFAULT now(), -- bis hierher ist alles Fällige erledigt
  sent_at    timestamptz,
  state      text NOT NULL DEFAULT '',        -- wie es zuletzt ausging: sent, empty, gone, forbidden, broken
  total      bigint,                          -- Einträge im letzten Bericht
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reports_user ON reports (user_id);
