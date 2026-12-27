-- Auswertungen: fehlende Updates je Paket, Supportende des Betriebssystems, Verlauf der Stufen.

-- Ein Paket, dem ein Update fehlt, je Zeile, aus dem Modul updates. War die Liste nicht lesbar, bleibt der letzte Stand.
CREATE TABLE host_updates (
  host_id   bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  name      text NOT NULL,
  installed text NOT NULL DEFAULT '',       -- mehrere Versionen mit Beistrich
  available text NOT NULL DEFAULT '',
  kind      text NOT NULL,                  -- security, normal, held, held_security
  since     timestamptz NOT NULL DEFAULT now(), -- seit wann bekannt ist, dass es fehlt
  PRIMARY KEY (host_id, name)
);
CREATE INDEX host_updates_name ON host_updates (name, host_id);
INSERT INTO host_updates (host_id, name, installed, available, kind, since)
  SELECT DISTINCT ON (1, 2) r.host_id, u->>'name', coalesce(u->>'installed', ''), coalesce(u->>'available', ''), coalesce(u->>'kind', 'normal'),
    coalesce((SELECT to_timestamp(min((w.seen->>(u->>'name'))::bigint)) FROM warnings w WHERE w.host_id=r.host_id AND w.resolved_at IS NULL AND w.rule IN ('security', 'updates')), now())
  FROM host_results r, jsonb_array_elements(r.data->'packages') u WHERE r.module='updates' AND jsonb_typeof(r.data->'packages')='array' AND u->>'name' IS NOT NULL;

ALTER TABLE host_checks
  ADD COLUMN updates    bigint,                   -- fehlende Updates; leer: nicht bekannt
  ADD COLUMN security   bigint,                   -- davon Sicherheitsupdates; leer: nicht bekannt
  ADD COLUMN os_product text NOT NULL DEFAULT '', -- Name bei endoflife.date
  ADD COLUMN os_version text NOT NULL DEFAULT '';
UPDATE host_checks k SET updates=(r.data->>'updates')::bigint, security=(r.data->>'security')::bigint FROM host_results r WHERE r.host_id=k.host_id AND r.module='updates';

-- Seit wann ein Server welche Stufe hat; eine neue Zeile nur bei einem Wechsel. Der Verlauf beginnt mit dieser Version.
CREATE TABLE level_history (
  host_id    bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  level      smallint NOT NULL,            -- 0 bis 3 wie in host_health, -1: nicht alles bekannt
  from_at    timestamptz NOT NULL DEFAULT now(),
  until_at   timestamptz
);
CREATE UNIQUE INDEX level_history_now ON level_history (host_id) WHERE until_at IS NULL;
CREATE INDEX level_history_until ON level_history (until_at);
CREATE INDEX level_history_host ON level_history (host_id);
INSERT INTO level_history (host_id, level) SELECT host_id, CASE WHEN level = 0 AND unknown <> '{}' THEN -1 ELSE level END FROM host_health;
CREATE FUNCTION keep_level() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
  now_level smallint := CASE WHEN NEW.level = 0 AND NEW.unknown <> '{}' THEN -1 ELSE NEW.level END;
BEGIN
  IF TG_OP = 'UPDATE' THEN
    UPDATE level_history SET until_at=now() WHERE host_id=NEW.host_id AND until_at IS NULL AND level <> now_level;
    IF NOT FOUND THEN
      RETURN NULL;
    END IF;
  END IF;
  INSERT INTO level_history (host_id, level) VALUES (NEW.host_id, now_level);
  RETURN NULL;
END $$;
CREATE TRIGGER host_health_level AFTER INSERT ON host_health FOR EACH ROW EXECUTE FUNCTION keep_level();
CREATE TRIGGER host_health_level_change AFTER UPDATE OF level, unknown ON host_health FOR EACH ROW
  WHEN ((OLD.level, OLD.unknown) IS DISTINCT FROM (NEW.level, NEW.unknown)) EXECUTE FUNCTION keep_level();

CREATE INDEX sites_cert ON sites (cert_until) WHERE gone_at IS NULL AND cert_until IS NOT NULL;
