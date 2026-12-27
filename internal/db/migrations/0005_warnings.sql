-- Warnregeln: Schwellen je Regel und Ort. Fehlt ein Eintrag für überall, gelten die Vorgaben der App
-- (internal/warn/rules.go). Der genaueste Ort zählt: Server, Liste, kleinstes Netz, größere Netze, überall.
CREATE TABLE warning_settings (
  id         bigserial PRIMARY KEY,
  rule       text NOT NULL CHECK (length(rule) <= 40),
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  enabled    boolean NOT NULL,
  soft       double precision CHECK (soft >= 0),
  hard       double precision CHECK (hard >= 0),
  critical   double precision CHECK (critical >= 0),
  CHECK (num_nonnulls(host_id, list_id, network_id) <= 1),
  UNIQUE NULLS NOT DISTINCT (rule, host_id, list_id, network_id)
);
CREATE INDEX warning_settings_host ON warning_settings (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX warning_settings_list ON warning_settings (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX warning_settings_network ON warning_settings (network_id) WHERE network_id IS NOT NULL;

-- Was auffällt. Stufe 0: Es besteht, hat aber noch keine Schwelle erreicht (z. B. erst seit gestern).
CREATE TABLE warnings (
  id          bigserial PRIMARY KEY,
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  rule        text NOT NULL CHECK (length(rule) <= 40),
  subject     text NOT NULL DEFAULT '', -- z. B. das Dateisystem
  since       timestamptz NOT NULL,     -- besteht seit
  value       double precision NOT NULL,
  detail      jsonb NOT NULL DEFAULT '{}',
  seen        jsonb NOT NULL DEFAULT '{}', -- Paket -> seit wann es fehlt (Unixzeit)
  level       smallint NOT NULL CHECK (level BETWEEN 0 AND 3), -- 1 soft, 2 hard, 3 critical
  raised_at   timestamptz,              -- seit wann es eine Warnung ist
  level_at    timestamptz NOT NULL DEFAULT now(),
  resolved_at timestamptz,
  acked_at    timestamptz,
  acked_by    bigint REFERENCES users ON DELETE SET NULL,
  muted_until timestamptz,              -- 'infinity': bis jemand das ändert
  muted_by    bigint REFERENCES users ON DELETE SET NULL,
  note        text NOT NULL DEFAULT '' CHECK (length(note) <= 500), -- Grund beim Bestätigen oder Stummschalten
  CHECK (level = 0 OR raised_at IS NOT NULL)
);
CREATE UNIQUE INDEX warnings_open ON warnings (host_id, rule, subject) WHERE resolved_at IS NULL;
CREATE INDEX warnings_level ON warnings (level DESC, raised_at DESC) WHERE resolved_at IS NULL AND level > 0;
CREATE INDEX warnings_resolved ON warnings (resolved_at DESC) WHERE resolved_at IS NOT NULL;
CREATE INDEX warnings_host ON warnings (host_id);

-- Verlauf der Warnungen und zugleich Auftrag zum Benachrichtigen.
CREATE TABLE warning_events (
  id         bigserial PRIMARY KEY,
  warning_id bigint NOT NULL REFERENCES warnings ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('raised', 'higher', 'lower', 'resolved', 'unmuted')),
  level      smallint NOT NULL,          -- neue Stufe; bei 'resolved' die letzte
  silent     boolean NOT NULL DEFAULT false, -- war stummgeschaltet: niemanden benachrichtigen
  at         timestamptz NOT NULL DEFAULT now(),
  told_at    timestamptz
);
CREATE INDEX warning_events_warning ON warning_events (warning_id);
CREATE INDEX warning_events_open ON warning_events (id) WHERE told_at IS NULL;

-- Gesamtstand je Server. unknown: warum er nicht als in Ordnung gelten darf.
CREATE TABLE host_health (
  host_id   bigint PRIMARY KEY REFERENCES hosts ON DELETE CASCADE,
  level     smallint NOT NULL DEFAULT 0,
  unknown   text[] NOT NULL DEFAULT '{new}',
  due_at    timestamptz NOT NULL DEFAULT now(), -- dann neu bewerten
  judged_at timestamptz
);
CREATE INDEX host_health_due ON host_health (due_at);
CREATE INDEX host_health_level ON host_health (level);
INSERT INTO host_health (host_id) SELECT id FROM hosts;

-- Neu bewerten, sobald sich etwas ändert, wovon das Ergebnis abhängt.
CREATE FUNCTION judge_host() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  host bigint;
BEGIN
  IF TG_TABLE_NAME = 'hosts' THEN
    IF TG_OP = 'INSERT' THEN
      INSERT INTO host_health (host_id) VALUES (NEW.id);
      RETURN NULL;
    END IF;
    host := NEW.id;
  ELSIF TG_OP = 'DELETE' THEN
    host := OLD.host_id;
  ELSE
    host := NEW.host_id;
  END IF;
  UPDATE host_health SET due_at = now() WHERE host_id = host;
  RETURN NULL;
END $$;
CREATE TRIGGER hosts_health AFTER INSERT ON hosts FOR EACH ROW EXECUTE FUNCTION judge_host();
CREATE TRIGGER hosts_judge AFTER UPDATE OF ip, deleted_at ON hosts FOR EACH ROW EXECUTE FUNCTION judge_host();
CREATE TRIGGER host_checks_judge AFTER UPDATE OF state, finished_at ON host_checks FOR EACH ROW
  WHEN (OLD.state IS DISTINCT FROM NEW.state OR OLD.finished_at IS DISTINCT FROM NEW.finished_at) EXECUTE FUNCTION judge_host();
CREATE TRIGGER host_list_members_judge AFTER INSERT OR DELETE ON host_list_members FOR EACH ROW EXECUTE FUNCTION judge_host();

CREATE FUNCTION judge_all() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE host_health SET due_at = now() WHERE host_id IN (SELECT host_id FROM host_health WHERE due_at > now() ORDER BY host_id FOR UPDATE);
  RETURN NULL;
END $$;
CREATE TRIGGER networks_judge AFTER INSERT OR UPDATE OF cidr OR DELETE ON networks FOR EACH STATEMENT EXECUTE FUNCTION judge_all();
CREATE TRIGGER warning_settings_judge AFTER INSERT OR UPDATE OR DELETE ON warning_settings FOR EACH STATEMENT EXECUTE FUNCTION judge_all();
