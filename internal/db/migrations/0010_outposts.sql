-- Außenstellen: ein Programm in einem entfernten Netz, durch das der Sammler die Server dort erreicht. Es baut die Verbindung
-- zum Webteil auf, nie umgekehrt, und leitet nur in die Netze weiter, die am Ort selbst eingestellt sind.
CREATE TABLE outposts (
  id              bigserial PRIMARY KEY,
  name            text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  code_hash       bytea UNIQUE,   -- zum Einrichten, gilt einmal
  code_expires_at timestamptz,
  token_hash      bytea UNIQUE,   -- leer: noch nicht eingerichtet oder gesperrt
  host_key        bytea,          -- Schlüssel, mit dem sie sich gegenüber dem Sammler ausweist
  networks        cidr[] NOT NULL DEFAULT '{}', -- dorthin leitet sie weiter; ab hier sagt sie es über sich selbst
  ports           int[] NOT NULL DEFAULT '{}',
  hostname        text NOT NULL DEFAULT '',
  system          text NOT NULL DEFAULT '',
  version         text NOT NULL DEFAULT '',
  address         text NOT NULL DEFAULT '', -- von dort kommt ihre Verbindung
  created_at      timestamptz NOT NULL DEFAULT now(),
  joined_at       timestamptz,
  seen_at         timestamptz
);
CREATE UNIQUE INDEX outposts_name ON outposts (lower(name));

-- Damit weist sich der Sammler gegenüber dem Webteil aus, wenn er durch eine Außenstelle will. Gilt einmal und kurz.
CREATE TABLE outpost_tickets (
  hash       bytea PRIMARY KEY,
  outpost_id bigint NOT NULL REFERENCES outposts ON DELETE CASCADE,
  expires_at timestamptz NOT NULL
);

-- Öffentlicher Schlüssel, an dem Außenstellen den Sammler erkennen.
ALTER TABLE collector ADD COLUMN login_key text NOT NULL DEFAULT '';

ALTER TABLE connections ADD COLUMN outpost_id bigint REFERENCES outposts ON DELETE SET NULL,
  DROP CONSTRAINT connections_route_check, ADD CONSTRAINT connections_route_check CHECK (route IN ('direct', 'jump', 'outpost')),
  ADD CONSTRAINT connections_outpost_check CHECK (outpost_id IS NULL OR route = 'outpost');
CREATE INDEX connections_outpost ON connections (outpost_id) WHERE outpost_id IS NOT NULL;

ALTER TABLE host_checks DROP CONSTRAINT host_checks_state_check, ADD CONSTRAINT host_checks_state_check CHECK (state IN ('new', 'ok', 'partial', 'off',
  'conflict', 'no_access', 'no_helper', 'key_new', 'key_changed', 'key_rejected', 'unreachable', 'login_failed', 'jump', 'outpost', 'refused', 'unsupported', 'error'));
ALTER TABLE network_scans DROP CONSTRAINT network_scans_state_check, ADD CONSTRAINT network_scans_state_check CHECK (state IN ('new', 'ok', 'jump', 'outpost', 'unreachable', 'stopped', 'error'));
