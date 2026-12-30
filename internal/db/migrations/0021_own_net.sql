-- Eigenes Netz: Hosts, Adressen und Netze, die überhaupt abgefragt werden dürfen. Leer: keine Grenze für die Server im Inventar.
ALTER TABLE settings ADD COLUMN own_net text[] NOT NULL DEFAULT '{}' CHECK (cardinality(own_net) <= 1000);

ALTER TABLE host_checks DROP CONSTRAINT host_checks_state_check, ADD CONSTRAINT host_checks_state_check CHECK (state IN ('new', 'ok', 'partial', 'off',
  'conflict', 'no_access', 'no_helper', 'key_new', 'key_changed', 'key_rejected', 'unreachable', 'login_failed', 'jump', 'outpost', 'outside', 'refused', 'unsupported', 'error'));
ALTER TABLE network_scans DROP CONSTRAINT network_scans_state_check, ADD CONSTRAINT network_scans_state_check CHECK (state IN ('new', 'ok', 'jump', 'outpost', 'outside', 'unreachable', 'stopped', 'error'));

-- Wohin Webseiten weiterleiten oder woher sie als Proxy ihre Seiten holen, und was dort antwortet.
ALTER TABLE sites ADD COLUMN target_read text NOT NULL DEFAULT ''; -- das Ziel, aus dem site_targets zuletzt gelesen wurde
CREATE TABLE site_targets (
  site_id     bigint NOT NULL REFERENCES sites ON DELETE CASCADE,
  position    int NOT NULL,
  host        text NOT NULL,               -- Name oder Adresse; leer: der Server oder Container selbst
  port        int NOT NULL,
  tls         boolean NOT NULL,
  state       text NOT NULL DEFAULT 'new',
  ip          inet,                        -- laut DNS oder Inventar, zuletzt
  status      int,                         -- HTTP
  server      text NOT NULL DEFAULT '',
  product     text NOT NULL DEFAULT '',
  title       text NOT NULL DEFAULT '',
  location    text NOT NULL DEFAULT '',
  next_at     timestamptz NOT NULL DEFAULT now(),
  lease_until timestamptz,
  tried_at    timestamptz,
  read_at     timestamptz,                 -- wann zuletzt etwas geantwortet hat
  PRIMARY KEY (site_id, host, port)
);
CREATE INDEX site_targets_next ON site_targets (next_at);
CREATE INDEX site_targets_ip ON site_targets (ip);
CREATE INDEX site_targets_host ON site_targets (host);
