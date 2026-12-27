-- Je Außenstelle wählbar: nur weiterleiten (der Sammler meldet sich durch sie hindurch an) oder sich selbst an den Servern
-- anmelden. Dafür hat sie ein eigenes Schlüsselpaar; die Zugänge dafür sind nur für sie verschlüsselt, auch der Sammler
-- kann sie nicht lesen.
ALTER TABLE outposts ADD COLUMN logs_in boolean NOT NULL DEFAULT false,
  ADD COLUMN seal_key bytea,                          -- öffentlicher Teil; leer: noch nicht eingerichtet oder altes Programm
  ADD COLUMN seal_fingerprint text NOT NULL DEFAULT '';

-- Leer: Zugang des Sammlers. Sonst gehört er genau dieser Außenstelle.
ALTER TABLE credentials ADD COLUMN outpost_id bigint REFERENCES outposts ON DELETE RESTRICT;
CREATE INDEX credentials_outpost ON credentials (outpost_id) WHERE outpost_id IS NOT NULL;
