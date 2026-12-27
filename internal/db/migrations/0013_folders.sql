-- Überwachte Verzeichnisse: was eingestellt ist, was je Server gilt und was sich geändert hat.

-- Eintrag für einen Server, eine Liste, ein Netz oder (alle drei leer) überall. Alle Einträge rund um einen
-- Server gelten zusammen; dasselbe Verzeichnis mehrfach: der genaueste Ort zählt.
CREATE TABLE watches (
  id         bigserial PRIMARY KEY,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  path       text NOT NULL CHECK (length(path) BETWEEN 2 AND 200),
  excludes   text[] NOT NULL DEFAULT '{}',   -- mit / am Anfang: Pfad im Verzeichnis, sonst Name überall darunter
  content    boolean NOT NULL DEFAULT true,  -- mit Prüfsummen
  level      smallint NOT NULL CHECK (level BETWEEN 0 AND 3), -- Stufe der Warnung; 0: nur anzeigen
  hours      int NOT NULL CHECK (hours BETWEEN 1 AND 168),
  active     boolean NOT NULL DEFAULT true,  -- false: hier nicht überwachen, auch wenn ein weiterer Ort es will
  note       text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, list_id, network_id) <= 1),
  UNIQUE NULLS NOT DISTINCT (path, host_id, list_id, network_id)
);
CREATE INDEX watches_host ON watches (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX watches_list ON watches (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX watches_network ON watches (network_id) WHERE network_id IS NOT NULL;

-- Zählt Änderungen, damit eine Warnung merkt, dass etwas dazugekommen ist.
CREATE SEQUENCE folder_seq;

-- Ein Verzeichnis eines Servers: was dafür gilt (aus watches, siehe sync_folders) und sein Stand.
CREATE TABLE host_folders (
  id       bigserial PRIMARY KEY,
  host_id  bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  path     text NOT NULL,
  watched  boolean NOT NULL DEFAULT true,    -- false: kein Eintrag mehr; Stand und Verlauf bleiben
  excludes text[] NOT NULL,
  content  boolean NOT NULL,
  level    smallint NOT NULL,
  hours    int NOT NULL,
  state    text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'ok', 'partly', 'missing', 'unread')), -- letzter Versuch
  reason   text NOT NULL DEFAULT '',
  base     bytea,                            -- Vergleichsstand, gepackt (internal/folders/state.go)
  base_at  timestamptz,
  base_by  bigint REFERENCES users ON DELETE SET NULL,
  latest   bytea,                            -- zuletzt gelesen
  entries  int NOT NULL DEFAULT 0,
  added    int NOT NULL DEFAULT 0,           -- offene Änderungen
  changed  int NOT NULL DEFAULT 0,
  gone     int NOT NULL DEFAULT 0,
  since    timestamptz,                      -- älteste offene Änderung
  seq      bigint NOT NULL DEFAULT 0,        -- letzte Änderung (folder_seq)
  read_at  timestamptz,                      -- zuletzt etwas gelesen
  tried_at timestamptz,
  due_at   timestamptz NOT NULL DEFAULT now(),
  UNIQUE (host_id, path)
);
CREATE INDEX host_folders_open ON host_folders (host_id) WHERE watched AND added + changed + gone > 0;

-- Unterschiede zum Vergleichsstand. Offen, bis jemand sie übernimmt oder alles wieder wie vorher ist.
CREATE TABLE folder_changes (
  id         bigserial PRIMARY KEY,
  folder_id  bigint NOT NULL REFERENCES host_folders ON DELETE CASCADE,
  path       text NOT NULL,                  -- im Verzeichnis; leer: das Verzeichnis selbst
  kind       text NOT NULL CHECK (kind IN ('new', 'changed', 'gone')),
  what       text[] NOT NULL DEFAULT '{}',   -- kind, content, mode, owner
  old        jsonb,
  new        jsonb,
  found_at   timestamptz NOT NULL DEFAULT now(),
  settled_at timestamptz,
  settled_as text CHECK (settled_as IN ('accepted', 'reverted')),
  settled_by bigint REFERENCES users ON DELETE SET NULL,
  note       text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  CHECK ((settled_at IS NULL) = (settled_as IS NULL))
);
CREATE UNIQUE INDEX folder_changes_open ON folder_changes (folder_id, path) WHERE settled_at IS NULL;
CREATE INDEX folder_changes_settled ON folder_changes (folder_id, settled_at DESC, id DESC) WHERE settled_at IS NOT NULL;
CREATE INDEX folder_changes_by ON folder_changes (settled_by) WHERE settled_by IS NOT NULL;

-- Leitet für diese Server ab, welche Verzeichnisse mit welchen Einstellungen gelten. Sagen zwei Listen
-- Verschiedenes, gilt das Strengere: nur Ausnahmen, die beide haben, die höhere Stufe, der kürzere Abstand.
CREATE FUNCTION sync_folders(ids bigint[]) RETURNS void LANGUAGE sql AS $$
  WITH near AS (
    SELECT w.host_id AS host, 0 AS place, w.* FROM watches w WHERE w.host_id = ANY(ids)
    UNION ALL SELECT m.host_id, 1, w.* FROM watches w JOIN host_list_members m ON m.list_id = w.list_id WHERE m.host_id = ANY(ids)
    UNION ALL SELECT h.id, 200 - masklen(n.cidr), w.* FROM watches w JOIN networks n ON n.id = w.network_id JOIN hosts h ON h.ip <<= n.cidr WHERE h.id = ANY(ids)
    UNION ALL SELECT h.id, 1000, w.* FROM watches w CROSS JOIN hosts h WHERE num_nonnulls(w.host_id, w.list_id, w.network_id) = 0 AND h.id = ANY(ids)
  ), best AS MATERIALIZED (
    SELECT r.* FROM (SELECT near.*, rank() OVER (PARTITION BY host, path ORDER BY place) AS nth FROM near) r JOIN hosts h ON h.id = r.host WHERE r.nth = 1 AND r.active
  ), joined AS (
    SELECT host, path, bool_or(content) AS content, max(level) AS level, min(hours) AS hours, count(*) AS n FROM best GROUP BY host, path
  ), left_out AS (
    SELECT x.host, x.path, array_agg(x.e ORDER BY x.e COLLATE "C") AS excludes FROM (SELECT b.host, b.path, e, count(DISTINCT b.id) AS n FROM best b, unnest(b.excludes) e GROUP BY 1, 2, 3) x
      JOIN joined j ON j.host = x.host AND j.path = x.path AND j.n = x.n GROUP BY 1, 2
  ), over AS (
    UPDATE host_folders f SET watched = false WHERE f.host_id = ANY(ids) AND f.watched AND NOT EXISTS (SELECT 1 FROM joined j WHERE j.host = f.host_id AND j.path = f.path)
  )
  INSERT INTO host_folders AS f (host_id, path, excludes, content, level, hours)
    SELECT j.host, j.path, coalesce(o.excludes, '{}'), j.content, j.level, j.hours FROM joined j LEFT JOIN left_out o ON o.host = j.host AND o.path = j.path ORDER BY 1, 2
    ON CONFLICT (host_id, path) DO UPDATE SET watched = true, excludes = excluded.excludes, content = excluded.content, level = excluded.level, hours = excluded.hours,
      due_at = CASE WHEN f.watched AND f.excludes = excluded.excludes AND f.content = excluded.content THEN least(f.due_at, coalesce(f.tried_at, now()) + make_interval(hours => excluded.hours)) ELSE now() END
    WHERE (f.watched, f.excludes, f.content, f.level, f.hours) IS DISTINCT FROM (true, excluded.excludes, excluded.content, excluded.level, excluded.hours);
$$;

CREATE FUNCTION watches_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  w watches;
BEGIN
  IF TG_OP = 'DELETE' THEN w := OLD; ELSE w := NEW; END IF;
  PERFORM sync_folders(ARRAY(SELECT h.id FROM hosts h WHERE CASE
    WHEN w.host_id IS NOT NULL THEN h.id = w.host_id
    WHEN w.list_id IS NOT NULL THEN h.id IN (SELECT m.host_id FROM host_list_members m WHERE m.list_id = w.list_id)
    WHEN w.network_id IS NOT NULL THEN h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id = w.network_id)
    ELSE true END));
  RETURN NULL;
END $$;
CREATE TRIGGER watches_sync AFTER INSERT OR UPDATE OR DELETE ON watches FOR EACH ROW EXECUTE FUNCTION watches_changed();

-- Ein Server kommt dazu, wechselt die Adresse oder die Liste, ein Netz ändert sich: dann gelten andere Einträge.
CREATE FUNCTION hosts_moved() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  ids bigint[];
BEGIN
  IF NOT EXISTS (SELECT 1 FROM watches) AND NOT EXISTS (SELECT 1 FROM host_folders WHERE watched) THEN
    RETURN NULL;
  END IF;
  IF TG_TABLE_NAME = 'networks' THEN
    IF TG_OP = 'DELETE' THEN
      ids := ARRAY(SELECT id FROM hosts WHERE ip <<= OLD.cidr);
    ELSE
      ids := ARRAY(SELECT id FROM hosts WHERE ip <<= OLD.cidr OR ip <<= NEW.cidr);
    END IF;
  ELSIF TG_TABLE_NAME = 'hosts' THEN
    ids := ARRAY[NEW.id];
  ELSIF TG_OP = 'DELETE' THEN
    ids := ARRAY[OLD.host_id];
  ELSE
    ids := ARRAY[NEW.host_id];
  END IF;
  PERFORM sync_folders(ids);
  RETURN NULL;
END $$;
CREATE TRIGGER hosts_sync_folders AFTER INSERT OR UPDATE OF ip ON hosts FOR EACH ROW EXECUTE FUNCTION hosts_moved();
CREATE TRIGGER host_list_members_sync_folders AFTER INSERT OR DELETE ON host_list_members FOR EACH ROW EXECUTE FUNCTION hosts_moved();
CREATE TRIGGER networks_sync_folders AFTER UPDATE OF cidr OR DELETE ON networks FOR EACH ROW EXECUTE FUNCTION hosts_moved();

CREATE TRIGGER host_folders_judge AFTER INSERT OR DELETE ON host_folders FOR EACH ROW EXECUTE FUNCTION judge_host();
CREATE TRIGGER host_folders_judge_change AFTER UPDATE ON host_folders FOR EACH ROW
  WHEN ((OLD.watched, OLD.level, OLD.state, OLD.seq, OLD.added, OLD.changed, OLD.gone) IS DISTINCT FROM (NEW.watched, NEW.level, NEW.state, NEW.seq, NEW.added, NEW.changed, NEW.gone)) EXECUTE FUNCTION judge_host();

-- 'more': Es ist wieder etwas dazugekommen, obwohl die Stufe gleich blieb.
ALTER TABLE warning_events DROP CONSTRAINT warning_events_kind_check;
ALTER TABLE warning_events ADD CONSTRAINT warning_events_kind_check CHECK (kind IN ('raised', 'higher', 'lower', 'more', 'resolved', 'unmuted'));
