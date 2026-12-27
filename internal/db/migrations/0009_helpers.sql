-- Helfer: ein kleines Programm auf dem Server, das sich selbst meldet. Der Webteil ruft es nie an.

-- Code zum Einrichten. Für einen bestimmten Server gilt er einmal; einer ohne Server gilt für viele, und was sich damit
-- meldet, muss erst jemand bestätigen.
CREATE TABLE helper_codes (
  id         bigserial PRIMARY KEY,
  name       text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
  code_hash  bytea NOT NULL UNIQUE,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  uses_left  int NOT NULL CHECK (uses_left >= 0),
  expires_at timestamptz NOT NULL,
  created_by bigint REFERENCES users ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX helper_codes_host ON helper_codes (host_id) WHERE host_id IS NOT NULL;

CREATE TABLE helpers (
  id         bigserial PRIMARY KEY,
  host_id    bigint UNIQUE REFERENCES hosts ON DELETE CASCADE, -- leer: wartet auf Bestätigung
  token_hash bytea NOT NULL UNIQUE,
  code_name  text NOT NULL DEFAULT '',
  hostname   text NOT NULL DEFAULT '', -- diese vier sagt der Server über sich selbst
  system     text NOT NULL DEFAULT '',
  version    text NOT NULL DEFAULT '',
  root       boolean NOT NULL DEFAULT false, -- läuft mit allen Rechten
  address    text NOT NULL DEFAULT '', -- von dort kam die letzte Meldung
  used       boolean NOT NULL DEFAULT true, -- falsch: nach den Einstellungen prüft gerade nicht der Helfer
  joined_at  timestamptz NOT NULL DEFAULT now(),
  seen_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX helpers_waiting ON helpers (joined_at) WHERE host_id IS NULL;

ALTER TABLE connections DROP CONSTRAINT connections_method_check, ADD CONSTRAINT connections_method_check CHECK (method IN ('ssh', 'helper', 'off'));
ALTER TABLE host_checks DROP CONSTRAINT host_checks_state_check, ADD CONSTRAINT host_checks_state_check CHECK (state IN ('new', 'ok', 'partial', 'off',
  'conflict', 'no_access', 'no_helper', 'key_new', 'key_changed', 'key_rejected', 'unreachable', 'login_failed', 'jump', 'refused', 'unsupported', 'error'));
