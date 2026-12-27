-- Suche nach Servern in einem Netz: Einstellungen, Stand und Funde. Ein Fund ist noch kein Server;
-- erst wenn ihn ein Mensch übernimmt, wird er einer.
CREATE TABLE network_scans (
  network_id  bigint PRIMARY KEY REFERENCES networks ON DELETE CASCADE,
  ports       int[] NOT NULL DEFAULT '{22}' CHECK (cardinality(ports) BETWEEN 1 AND 20),
  every_hours int NOT NULL DEFAULT 0 CHECK (every_hours BETWEEN 0 AND 8760), -- 0: nur auf Wunsch
  per_second  int NOT NULL DEFAULT 50 CHECK (per_second BETWEEN 1 AND 1000), -- neue Verbindungen
  next_at     timestamptz,                -- leer: nichts geplant
  lease_until timestamptz,                -- läuft gerade
  started_at  timestamptz,
  finished_at timestamptz,                -- Ende der letzten Suche
  done        int NOT NULL DEFAULT 0,     -- so viele Adressen der laufenden Suche sind geprüft
  total       int NOT NULL DEFAULT 0,
  state       text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'ok', 'jump', 'unreachable', 'stopped', 'error')),
  detail      text NOT NULL DEFAULT '' CHECK (length(detail) <= 500)
);
CREATE INDEX network_scans_next ON network_scans (next_at) WHERE next_at IS NOT NULL;

CREATE TABLE found_hosts (
  id         bigserial PRIMARY KEY,
  ip         inet NOT NULL UNIQUE, -- das Netz ergibt sich daraus, wie bei hosts
  ports      int[] NOT NULL,                -- offen beim letzten Mal
  name       text NOT NULL DEFAULT '' CHECK (length(name) <= 253),    -- laut DNS
  banner     text NOT NULL DEFAULT '' CHECK (length(banner) <= 255),  -- womit sich der SSH-Dienst vorstellt
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_seen  timestamptz NOT NULL DEFAULT now(),
  ignored    boolean NOT NULL DEFAULT false
);
