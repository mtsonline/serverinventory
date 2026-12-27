-- Verbindung zu den Hosts: Zugänge, Weg und Einstellungen, Host-Keys, Prüfungen und ihre Ergebnisse.

-- Der Sammler meldet hier seinen öffentlichen Schlüssel; nur damit verschlüsselt der Webteil neue Zugänge.
CREATE TABLE collector (
  id          smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
  public_key  bytea NOT NULL,
  fingerprint text NOT NULL,
  version     text NOT NULL DEFAULT '',
  started_at  timestamptz NOT NULL DEFAULT now(),
  seen_at     timestamptz NOT NULL DEFAULT now()
);

-- Zugang: womit sich der Sammler anmeldet. Geheimes liegt nur für den Sammler lesbar in sealed_*.
CREATE TABLE credentials (
  id           bigserial PRIMARY KEY,
  name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  description  text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
  kind         text NOT NULL CHECK (kind IN ('key', 'password')),
  username     text NOT NULL CHECK (length(username) BETWEEN 1 AND 100),
  privilege    text NOT NULL CHECK (privilege IN ('none', 'sudo', 'sudo_password', 'doas', 'root')),
  networks     cidr[] NOT NULL DEFAULT '{}', -- nur für Hosts in diesen Adressbereichen; leer: für alle
  public_key   text NOT NULL DEFAULT '',     -- Zeile für authorized_keys, ohne Optionen
  fingerprint  text NOT NULL DEFAULT '',
  sealed_login bytea NOT NULL,
  sealed_sudo  bytea,
  sealed_for   text NOT NULL,                -- Fingerabdruck des Sammler-Schlüssels
  enabled      boolean NOT NULL DEFAULT true,
  created_at   timestamptz NOT NULL DEFAULT now(),
  updated_at   timestamptz NOT NULL DEFAULT now(),
  used_at      timestamptz,                  -- letzte erfolgreiche Anmeldung
  CHECK ((kind = 'key') = (public_key <> ''))
);
CREATE UNIQUE INDEX credentials_name ON credentials (lower(name));

-- Einstellungen der Verbindung: für einen Host, eine Liste, ein Netz oder (alle drei leer) überall.
-- NULL in einer Spalte: hier nichts festgelegt, es gilt die nächste Ebene.
CREATE TABLE connections (
  id              bigserial PRIMARY KEY,
  host_id         bigint REFERENCES hosts ON DELETE CASCADE,
  list_id         bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id      bigint REFERENCES networks ON DELETE CASCADE,
  method          text CHECK (method IN ('ssh', 'off')),
  port            int CHECK (port BETWEEN 1 AND 65535),
  route           text CHECK (route IN ('direct', 'jump')),
  jump_host_id    bigint REFERENCES hosts ON DELETE SET NULL,
  legacy          boolean, -- auch veraltete Verfahren zulassen
  own_credentials boolean NOT NULL DEFAULT false,
  updated_at      timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, list_id, network_id) <= 1),
  CHECK (jump_host_id IS NULL OR route = 'jump'),
  UNIQUE NULLS NOT DISTINCT (host_id, list_id, network_id)
);
CREATE INDEX connections_list ON connections (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX connections_network ON connections (network_id) WHERE network_id IS NOT NULL;
CREATE INDEX connections_jump ON connections (jump_host_id) WHERE jump_host_id IS NOT NULL;
INSERT INTO connections (method, port, route, legacy, own_credentials) VALUES ('ssh', 22, 'direct', false, true);

CREATE TABLE connection_credentials (
  connection_id bigint NOT NULL REFERENCES connections ON DELETE CASCADE,
  credential_id bigint NOT NULL REFERENCES credentials ON DELETE CASCADE,
  position      int NOT NULL,
  PRIMARY KEY (connection_id, credential_id)
);
CREATE INDEX connection_credentials_credential ON connection_credentials (credential_id);

-- Host-Keys: Erst nach der Bestätigung durch einen Menschen meldet sich der Sammler an.
CREATE TABLE host_keys (
  id          bigserial PRIMARY KEY,
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  key_type    text NOT NULL CHECK (length(key_type) <= 100),
  public_key  bytea NOT NULL,
  fingerprint text NOT NULL,
  state       text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'trusted', 'rejected', 'old')),
  first_seen  timestamptz NOT NULL DEFAULT now(),
  last_seen   timestamptz NOT NULL DEFAULT now(),
  decided_at  timestamptz,
  UNIQUE (host_id, fingerprint)
);
CREATE UNIQUE INDEX host_keys_trusted ON host_keys (host_id) WHERE state = 'trusted';
CREATE INDEX host_keys_new ON host_keys (first_seen) WHERE state = 'new';

-- Stand und Warteschlange der Prüfungen, eine Zeile je Host.
CREATE TABLE host_checks (
  host_id       bigint PRIMARY KEY REFERENCES hosts ON DELETE CASCADE,
  state         text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'ok', 'partial', 'off', 'conflict', 'no_access', 'key_new', 'key_changed',
                'key_rejected', 'unreachable', 'login_failed', 'jump', 'refused', 'unsupported', 'error')),
  detail        text NOT NULL DEFAULT '' CHECK (length(detail) <= 500),
  next_at       timestamptz NOT NULL DEFAULT now(),
  asked_at      timestamptz, -- von einem Menschen angestoßen, noch nicht erledigt
  lease_until   timestamptz, -- läuft gerade
  started_at    timestamptz,
  finished_at   timestamptz,
  ok_at         timestamptz,
  state_at      timestamptz NOT NULL DEFAULT now(),
  failures      int NOT NULL DEFAULT 0,
  skip          int NOT NULL DEFAULT 0, -- so viele Zugänge hat der letzte erfolglose Durchlauf schon versucht
  credential_id bigint REFERENCES credentials ON DELETE SET NULL,
  os            text NOT NULL DEFAULT ''
);
CREATE INDEX host_checks_next ON host_checks (next_at);
CREATE INDEX host_checks_state ON host_checks (state);
CREATE INDEX host_checks_os ON host_checks (os);
INSERT INTO host_checks (host_id) SELECT id FROM hosts;
CREATE FUNCTION add_host_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO host_checks (host_id) VALUES (NEW.id);
  RETURN NULL;
END $$;
CREATE TRIGGER hosts_check AFTER INSERT ON hosts FOR EACH ROW EXECUTE FUNCTION add_host_check();

-- Aktueller Stand je Prüfmodul. unread: Felder, die zuletzt nicht lesbar waren, mit Grund (ihr Wert ist der letzte bekannte).
CREATE TABLE host_results (
  host_id    bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  module     text NOT NULL,
  data       jsonb NOT NULL,
  unread     jsonb NOT NULL DEFAULT '{}',
  checked_at timestamptz NOT NULL DEFAULT now(),
  changed_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (host_id, module)
);

-- Verlauf: jede Änderung eines Werts.
CREATE TABLE host_changes (
  id      bigserial PRIMARY KEY,
  host_id bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  module  text NOT NULL,
  field   text NOT NULL,
  old     jsonb,
  new     jsonb,
  at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX host_changes_host ON host_changes (host_id, id DESC);

ALTER TABLE settings
  ADD COLUMN check_minutes  int NOT NULL DEFAULT 360 CHECK (check_minutes BETWEEN 5 AND 10080),
  ADD COLUMN check_parallel int NOT NULL DEFAULT 20 CHECK (check_parallel BETWEEN 1 AND 500);
