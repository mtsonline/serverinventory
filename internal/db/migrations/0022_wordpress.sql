-- WordPress-Schutz: Prüfsummen der Plugins, verdächtige Dateien mit ihren Spuren, Überwachung von selbst.

CREATE TABLE wordpress_plugin_sums (
  slug     text NOT NULL,
  version  text NOT NULL,
  files    jsonb,                           -- Datei -> SHA-256, wie wordpress.org sie veröffentlicht
  known    boolean,                         -- leer: noch keine Antwort; false: dort gibt es keine (z. B. gekaufte Plugins)
  asked_at timestamptz NOT NULL DEFAULT now(),
  tried_at timestamptz,
  failed   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (slug, version)
);

ALTER TABLE settings
  ADD COLUMN wordpress_watch boolean NOT NULL DEFAULT true, -- alle WordPress-Verzeichnisse von selbst überwachen
  ADD COLUMN wordpress_level smallint NOT NULL DEFAULT 0 CHECK (wordpress_level BETWEEN 0 AND 3), -- Stufe der Warnung dabei; 0: nur anzeigen
  ADD COLUMN trace_days int NOT NULL DEFAULT 14 CHECK (trace_days BETWEEN 1 AND 90); -- so lange bleiben Spuren mit IP-Adressen

-- Eine Datei, die jemand eingeschleust haben könnte. Bleibt offen, bis sie weg ist oder jemand sie geprüft hat.
CREATE TABLE wordpress_suspects (
  id          bigserial PRIMARY KEY,
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  directory   text NOT NULL,                -- der Installation
  file        text NOT NULL,                -- darin
  reasons     text[] NOT NULL,              -- remote, hidden, shell, include, handler, uploads, plugin_changed, plugin_extra, core_changed, core_extra
  sum         text NOT NULL DEFAULT '',     -- SHA-256; leer: nicht lesbar
  size        bigint,
  owner       text NOT NULL DEFAULT '',
  written_at  timestamptz,                  -- Änderungsdatum, das sich fälschen lässt
  placed_at   timestamptz,                  -- seit wann sie das Dateisystem so kennt (ctime)
  near        int NOT NULL DEFAULT 0,       -- so viele Dateien wurden zur selben Zeit geändert
  near_files  jsonb NOT NULL DEFAULT '[]',  -- die nächsten davon: [Name, Unixzeit]
  first_seen  timestamptz NOT NULL DEFAULT now(),
  last_seen   timestamptz NOT NULL DEFAULT now(),
  seq         bigint NOT NULL DEFAULT nextval('folder_seq'), -- neu, wenn sie anders wurde
  gone_at     timestamptz,
  accepted_at timestamptz,                  -- geprüft: gehört hierher
  accepted_by bigint REFERENCES users ON DELETE SET NULL,
  note        text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  UNIQUE (host_id, directory, file)
);
CREATE INDEX wordpress_suspects_by ON wordpress_suspects (accepted_by) WHERE accepted_by IS NOT NULL;

-- Was in den Protokollen des Servers dazu steht. Enthält IP-Adressen und wird nach settings.trace_days gelöscht.
CREATE TABLE wordpress_traces (
  suspect_id bigint NOT NULL REFERENCES wordpress_suspects ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('call', 'request', 'login', 'transfer')),
  address    text NOT NULL,
  what       text NOT NULL,                 -- Anfrage ohne Parameter, oder das Konto
  log        text NOT NULL,
  first_at   timestamptz NOT NULL,
  last_at    timestamptz NOT NULL,
  count      bigint NOT NULL,
  PRIMARY KEY (suspect_id, kind, address, what, log)
);
CREATE INDEX wordpress_traces_last ON wordpress_traces (last_at);

CREATE TRIGGER wordpress_suspects_judge AFTER INSERT OR DELETE ON wordpress_suspects FOR EACH ROW EXECUTE FUNCTION judge_host();
CREATE TRIGGER wordpress_suspects_judge_change AFTER UPDATE ON wordpress_suspects FOR EACH ROW
  WHEN ((OLD.seq, OLD.reasons, OLD.gone_at, OLD.accepted_at) IS DISTINCT FROM (NEW.seq, NEW.reasons, NEW.gone_at, NEW.accepted_at)) EXECUTE FUNCTION judge_host();

-- Verzeichnisse, die niemand eingetragen hat: von selbst, weil dort ein WordPress liegt.
ALTER TABLE host_folders ADD COLUMN automatic boolean NOT NULL DEFAULT false;
-- 'official': genau die Dateien, die wordpress.org für die neue Version eines Plugins veröffentlicht hat
ALTER TABLE folder_changes DROP CONSTRAINT folder_changes_settled_as_check;
ALTER TABLE folder_changes ADD CONSTRAINT folder_changes_settled_as_check CHECK (settled_as IN ('accepted', 'reverted', 'official'));

-- Was ohne Eintrag überwacht wird. Kerndateien vergleicht die App schon mit den Prüfsummen; Zwischenspeicher, Bilder und Ähnliches
-- ändern sich ständig. Programme unter den Bildern findet die Suche nach verdächtigen Dateien.
CREATE FUNCTION wordpress_folders(ids bigint[]) RETURNS TABLE (host_id bigint, path text, excludes text[], level smallint) LANGUAGE sql STABLE AS $$
  SELECT DISTINCT s.host_id, s.directory, '{/wp-admin,/wp-includes,/wp-content/cache,/wp-content/upgrade,/wp-content/upgrade-temp-backup,/wp-content/wflogs,*.log,*.jpg,*.jpeg,*.JPG,*.png,*.PNG,*.gif,*.webp,*.avif,*.svg,*.pdf,*.mp3,*.mp4,*.webm,*.zip,*.gz}'::text[], c.wordpress_level
    FROM sites s CROSS JOIN settings c WHERE s.host_id = ANY(ids) AND c.wordpress_watch AND s.kind = 'wordpress' AND s.container_id IS NULL AND s.gone_at IS NULL
    -- dieselbe strenge Form wie für eingetragene (probe.Watch)
    AND length(s.directory) BETWEEN 2 AND 200 AND s.directory ~ '^(/[A-Za-z0-9._@+-]+)+$' AND s.directory !~ '(^|/)[.]{1,2}(/|$)'
$$;

CREATE OR REPLACE FUNCTION sync_folders(ids bigint[]) RETURNS void LANGUAGE sql AS $$
  WITH near AS (
    SELECT w.host_id AS host, 0 AS place, w.id, w.path, w.excludes, w.content, w.level, w.hours, w.active, false AS automatic FROM watches w WHERE w.host_id = ANY(ids)
    UNION ALL SELECT m.host_id, 1, w.id, w.path, w.excludes, w.content, w.level, w.hours, w.active, false FROM watches w JOIN host_list_members m ON m.list_id = w.list_id WHERE m.host_id = ANY(ids)
    UNION ALL SELECT h.id, 200 - masklen(n.cidr), w.id, w.path, w.excludes, w.content, w.level, w.hours, w.active, false FROM watches w JOIN networks n ON n.id = w.network_id JOIN hosts h ON h.ip <<= n.cidr WHERE h.id = ANY(ids)
    UNION ALL SELECT h.id, 1000, w.id, w.path, w.excludes, w.content, w.level, w.hours, w.active, false FROM watches w CROSS JOIN hosts h WHERE num_nonnulls(w.host_id, w.list_id, w.network_id) = 0 AND h.id = ANY(ids)
    UNION ALL SELECT f.host_id, 2000, 0, f.path, f.excludes, true, f.level, 6, true, true FROM wordpress_folders(ids) f
  ), first AS MATERIALIZED (
    SELECT r.* FROM (SELECT near.*, rank() OVER (PARTITION BY host, path ORDER BY place) AS nth FROM near) r JOIN hosts h ON h.id = r.host WHERE r.nth = 1 AND r.active
  ), best AS MATERIALIZED ( -- liegt es in einem eingetragenen Verzeichnis, wird es nicht noch einmal gelesen
    SELECT b.* FROM first b WHERE NOT (b.automatic AND EXISTS (SELECT 1 FROM first o WHERE o.host = b.host AND NOT o.automatic AND starts_with(b.path, o.path || '/')))
  ), joined AS (
    SELECT host, path, bool_or(content) AS content, max(level) AS level, min(hours) AS hours, bool_and(automatic) AS automatic, count(*) AS n FROM best GROUP BY host, path
  ), left_out AS (
    SELECT x.host, x.path, array_agg(x.e ORDER BY x.e COLLATE "C") AS excludes FROM (SELECT b.host, b.path, e, count(DISTINCT b.id) AS n FROM best b, unnest(b.excludes) e GROUP BY 1, 2, 3) x
      JOIN joined j ON j.host = x.host AND j.path = x.path AND j.n = x.n GROUP BY 1, 2
  ), over AS (
    UPDATE host_folders f SET watched = false WHERE f.host_id = ANY(ids) AND f.watched AND NOT EXISTS (SELECT 1 FROM joined j WHERE j.host = f.host_id AND j.path = f.path)
  )
  INSERT INTO host_folders AS f (host_id, path, excludes, content, level, hours, automatic)
    SELECT j.host, j.path, coalesce(o.excludes, '{}'), j.content, j.level, j.hours, j.automatic FROM joined j LEFT JOIN left_out o ON o.host = j.host AND o.path = j.path ORDER BY 1, 2
    ON CONFLICT (host_id, path) DO UPDATE SET watched = true, excludes = excluded.excludes, content = excluded.content, level = excluded.level, hours = excluded.hours, automatic = excluded.automatic,
      due_at = CASE WHEN f.watched AND f.excludes = excluded.excludes AND f.content = excluded.content THEN least(f.due_at, coalesce(f.tried_at, now()) + make_interval(hours => excluded.hours)) ELSE now() END
    WHERE (f.watched, f.excludes, f.content, f.level, f.hours, f.automatic) IS DISTINCT FROM (true, excluded.excludes, excluded.content, excluded.level, excluded.hours, excluded.automatic);
$$;

-- Ein WordPress kommt dazu, zieht um oder verschwindet; oder die Einstellung ändert sich.
CREATE FUNCTION wordpress_moved() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_TABLE_NAME = 'settings' THEN
    PERFORM sync_folders(ARRAY(SELECT DISTINCT s.host_id FROM sites s WHERE s.kind = 'wordpress' AND s.container_id IS NULL));
  ELSIF TG_OP = 'DELETE' THEN
    PERFORM sync_folders(ARRAY[OLD.host_id]);
  ELSE
    PERFORM sync_folders(ARRAY[NEW.host_id]);
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER sites_wordpress_new AFTER INSERT ON sites FOR EACH ROW WHEN (NEW.kind = 'wordpress' AND NEW.container_id IS NULL) EXECUTE FUNCTION wordpress_moved();
CREATE TRIGGER sites_wordpress_gone AFTER DELETE ON sites FOR EACH ROW WHEN (OLD.kind = 'wordpress' AND OLD.container_id IS NULL) EXECUTE FUNCTION wordpress_moved();
CREATE TRIGGER sites_wordpress_moved AFTER UPDATE OF kind, directory, gone_at ON sites FOR EACH ROW
  WHEN ((OLD.kind = 'wordpress' OR NEW.kind = 'wordpress') AND (OLD.kind, OLD.directory, OLD.gone_at) IS DISTINCT FROM (NEW.kind, NEW.directory, NEW.gone_at)) EXECUTE FUNCTION wordpress_moved();
CREATE TRIGGER settings_wordpress AFTER UPDATE OF wordpress_watch, wordpress_level ON settings FOR EACH ROW
  WHEN ((OLD.wordpress_watch, OLD.wordpress_level) IS DISTINCT FROM (NEW.wordpress_watch, NEW.wordpress_level)) EXECUTE FUNCTION wordpress_moved();

-- die schon bekannten
SELECT sync_folders(ARRAY(SELECT DISTINCT host_id FROM sites WHERE kind = 'wordpress' AND container_id IS NULL));
