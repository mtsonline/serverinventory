-- Sicherungen sind eine Option, von sich aus aus: Viele Server werden zentral gesichert, und das ist anderswo eingerichtet.
ALTER TABLE settings ADD COLUMN backups boolean NOT NULL DEFAULT false;

-- Wer schon Orte festgelegt hat, behält alles, wie es ist.
UPDATE settings SET backups = true WHERE EXISTS (SELECT 1 FROM backup_places);
UPDATE host_health SET due_at = now();

-- Ein- und Ausschalten betrifft die Warnungen aller Server. Was vor der Pause galt, sagt nichts über jetzt: Beim Einschalten ist es
-- „noch nicht geprüft“, bis wieder jemand nachgesehen hat. Fehlgeschlagene und verschwundene Dienste bleiben offen.
CREATE FUNCTION backups_switched() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.backups THEN
    UPDATE host_backups SET state = 'new', reason = '', since = now(), running = NULL, due_at = now() WHERE kind IN ('files', 'folders') OR kind = 'job' AND state = 'ok';
  END IF;
  UPDATE host_health SET due_at = now() WHERE host_id IN (SELECT host_id FROM host_health ORDER BY host_id FOR UPDATE);
  RETURN NULL;
END $$;
CREATE TRIGGER settings_backups AFTER UPDATE OF backups ON settings FOR EACH ROW WHEN (OLD.backups IS DISTINCT FROM NEW.backups) EXECUTE FUNCTION backups_switched();
