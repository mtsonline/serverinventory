-- Sicherungen: wo sie liegen und wie alt die letzte höchstens sein darf, und was systemd von selbst verrät.

-- Ein Eintrag gilt für einen Server, eine Liste, ein Netz oder alles; der nähere geht vor.
CREATE TABLE backup_places (
  id         bigserial PRIMARY KEY,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  kind       text NOT NULL CHECK (kind IN ('files', 'folders', 'stated')), -- Dateien darin, Verzeichnisse darin, nur eine Angabe
  path       text NOT NULL DEFAULT '' CHECK ((kind = 'stated') = (path = '') AND length(path) <= 200),
  pattern    text NOT NULL DEFAULT '' CHECK (length(pattern) <= 100),      -- Name mit *; leer: jeder
  hours      int NOT NULL DEFAULT 26 CHECK (hours BETWEEN 1 AND 9000),     -- so alt darf die letzte höchstens sein
  bytes      bigint NOT NULL DEFAULT 1 CHECK (bytes BETWEEN 1 AND 1000000000000000), -- kleinere Dateien zählen nicht
  covers_id  bigint REFERENCES hosts ON DELETE CASCADE,                    -- der Server, der hier gesichert wird; leer: der, auf dem es liegt
  active     boolean NOT NULL DEFAULT true,                                -- false: hier nicht, auch wenn ein weiterer Ort es will
  note       text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now(),
  CHECK (num_nonnulls(host_id, list_id, network_id) <= 1),
  CHECK (covers_id IS NULL OR host_id IS NOT NULL AND covers_id <> host_id AND kind <> 'stated'),
  CHECK (kind <> 'stated' OR note <> '' OR NOT active),
  UNIQUE NULLS NOT DISTINCT (kind, path, pattern, host_id, list_id, network_id, covers_id)
);
CREATE INDEX backup_places_host ON backup_places (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX backup_places_list ON backup_places (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX backup_places_network ON backup_places (network_id) WHERE network_id IS NOT NULL;
CREATE INDEX backup_places_covers ON backup_places (covers_id) WHERE covers_id IS NOT NULL;

-- Was für einen Server gilt (aus backup_places, siehe sync_backups) oder dort gefunden wurde (job), und sein Stand.
CREATE TABLE host_backups (
  id        bigserial PRIMARY KEY,
  host_id   bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,  -- hier wird gelesen
  covers_id bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,  -- dieser Server ist damit gesichert
  kind      text NOT NULL CHECK (kind IN ('files', 'folders', 'stated', 'job')),
  path      text NOT NULL DEFAULT '',        -- bei job der Name des Dienstes
  pattern   text NOT NULL DEFAULT '',
  hours     int NOT NULL DEFAULT 0,
  bytes     bigint NOT NULL DEFAULT 1,
  note      text NOT NULL DEFAULT '',        -- bei job die Beschreibung des Dienstes
  state     text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'ok', 'late', 'none', 'missing', 'unread', 'failed', 'gone', 'stated')),
  reason    text NOT NULL DEFAULT '',        -- warum es nicht (ganz) lesbar war; bei job, was systemd zum Fehler sagt
  since     timestamptz NOT NULL DEFAULT now(), -- seit wann es so ist
  last_at   timestamptz,                     -- die letzte Sicherung; leer: nicht bekannt
  last_name text NOT NULL DEFAULT '',
  last_size bigint,
  running   timestamptz,                     -- job: läuft seit
  read_at   timestamptz,
  tried_at  timestamptz,
  due_at    timestamptz NOT NULL DEFAULT now(),
  CHECK (kind = 'files' OR kind = 'folders' OR host_id = covers_id),
  UNIQUE (host_id, kind, path, pattern, covers_id)
);
CREATE INDEX host_backups_covers ON host_backups (covers_id);

-- Leitet für diese Server ab, was gilt. Sagen zwei Listen Verschiedenes, gilt das Strengere.
CREATE FUNCTION sync_backups(ids bigint[]) RETURNS void LANGUAGE sql AS $$
  WITH near AS (
    SELECT p.host_id AS host, 0 AS place, p.* FROM backup_places p WHERE p.host_id = ANY(ids)
    UNION ALL SELECT m.host_id, 1, p.* FROM backup_places p JOIN host_list_members m ON m.list_id = p.list_id WHERE m.host_id = ANY(ids)
    UNION ALL SELECT h.id, 200 - masklen(n.cidr), p.* FROM backup_places p JOIN networks n ON n.id = p.network_id JOIN hosts h ON h.ip <<= n.cidr WHERE h.id = ANY(ids)
    UNION ALL SELECT h.id, 1000, p.* FROM backup_places p CROSS JOIN hosts h WHERE num_nonnulls(p.host_id, p.list_id, p.network_id) = 0 AND h.id = ANY(ids)
  ), best AS (
    SELECT r.* FROM (SELECT near.*, coalesce(covers_id, host) AS covers, rank() OVER (PARTITION BY host, kind, path, pattern, coalesce(covers_id, host) ORDER BY place) AS nth FROM near) r
      JOIN hosts h ON h.id = r.host JOIN hosts c ON c.id = r.covers WHERE r.nth = 1 AND r.active
  ), joined AS MATERIALIZED (
    SELECT host, covers, kind, path, pattern, min(hours) AS hours, max(bytes) AS bytes, left(string_agg(DISTINCT nullif(note, ''), ' · '), 500) AS note FROM best GROUP BY 1, 2, 3, 4, 5
  ), over AS (
    DELETE FROM host_backups b WHERE b.host_id = ANY(ids) AND b.kind <> 'job'
      AND NOT EXISTS (SELECT 1 FROM joined j WHERE (j.host, j.covers, j.kind, j.path, j.pattern) = (b.host_id, b.covers_id, b.kind, b.path, b.pattern))
  )
  INSERT INTO host_backups AS b (host_id, covers_id, kind, path, pattern, hours, bytes, note, state)
    SELECT host, covers, kind, path, pattern, hours, bytes, coalesce(note, ''), CASE kind WHEN 'stated' THEN 'stated' ELSE 'new' END FROM joined ORDER BY 1, 2, 3, 4, 5
    ON CONFLICT (host_id, kind, path, pattern, covers_id) DO UPDATE SET hours = excluded.hours, bytes = excluded.bytes, note = excluded.note,
      due_at = CASE WHEN (b.hours, b.bytes) = (excluded.hours, excluded.bytes) THEN b.due_at ELSE now() END
    WHERE (b.hours, b.bytes, b.note) IS DISTINCT FROM (excluded.hours, excluded.bytes, excluded.note);
$$;

CREATE FUNCTION backup_places_changed() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  p backup_places;
BEGIN
  IF TG_OP = 'DELETE' THEN p := OLD; ELSE p := NEW; END IF;
  PERFORM sync_backups(ARRAY(SELECT h.id FROM hosts h WHERE CASE
    WHEN p.host_id IS NOT NULL THEN h.id = p.host_id
    WHEN p.list_id IS NOT NULL THEN h.id IN (SELECT m.host_id FROM host_list_members m WHERE m.list_id = p.list_id)
    WHEN p.network_id IS NOT NULL THEN h.ip <<= (SELECT n.cidr FROM networks n WHERE n.id = p.network_id)
    ELSE true END));
  RETURN NULL;
END $$;
CREATE TRIGGER backup_places_sync AFTER INSERT OR UPDATE OR DELETE ON backup_places FOR EACH ROW EXECUTE FUNCTION backup_places_changed();

-- Ein Server kommt dazu, wechselt die Adresse oder die Liste, ein Netz ändert sich: dann gelten andere Einträge.
CREATE FUNCTION backups_moved() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  ids bigint[];
BEGIN
  IF NOT EXISTS (SELECT 1 FROM backup_places) AND NOT EXISTS (SELECT 1 FROM host_backups WHERE kind <> 'job') THEN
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
  PERFORM sync_backups(ids);
  RETURN NULL;
END $$;
CREATE TRIGGER hosts_sync_backups AFTER INSERT OR UPDATE OF ip ON hosts FOR EACH ROW EXECUTE FUNCTION backups_moved();
CREATE TRIGGER host_list_members_sync_backups AFTER INSERT OR DELETE ON host_list_members FOR EACH ROW EXECUTE FUNCTION backups_moved();
CREATE TRIGGER networks_sync_backups AFTER UPDATE OF cidr OR DELETE ON networks FOR EACH ROW EXECUTE FUNCTION backups_moved();

-- Gewarnt wird beim gesicherten Server, nicht bei dem, auf dem die Sicherung liegt.
CREATE FUNCTION judge_covered() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE host_health SET due_at = now() WHERE host_id = CASE WHEN TG_OP = 'DELETE' THEN OLD.covers_id ELSE NEW.covers_id END;
  RETURN NULL;
END $$;
CREATE TRIGGER host_backups_judge AFTER INSERT OR DELETE ON host_backups FOR EACH ROW EXECUTE FUNCTION judge_covered();
CREATE TRIGGER host_backups_judge_change AFTER UPDATE ON host_backups FOR EACH ROW
  WHEN ((OLD.state, OLD.since, OLD.last_at, OLD.hours) IS DISTINCT FROM (NEW.state, NEW.since, NEW.last_at, NEW.hours)) EXECUTE FUNCTION judge_covered();

-- Der Stand, wie er jetzt gilt: Was lange niemand mehr nachgesehen hat, etwa weil der andere Server im Papierkorb liegt, ist nicht in Ordnung, sondern unbekannt.
CREATE FUNCTION backup_state(b host_backups) RETURNS text LANGUAGE sql STABLE AS $$
  SELECT CASE WHEN b.kind <> 'stated' AND b.state = 'ok' AND b.read_at < now() - make_interval(hours => b.hours) - interval '2 days' THEN 'unread' ELSE b.state END;
$$;
