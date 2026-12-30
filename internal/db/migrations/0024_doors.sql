-- Zugänge und Zeitpläne der Server: Konten mit Admin-Rechten, SSH-Keys, und was zu festen Zeiten läuft.

CREATE SEQUENCE door_seq;
CREATE TABLE host_doors (
  id          bigserial PRIMARY KEY,
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  kind        text NOT NULL CHECK (kind IN ('admin', 'key', 'job')),
  ident       text NOT NULL,                -- Prüfsumme dessen, was den Eintrag ausmacht; ändert es sich, ist es ein neuer
  account     text NOT NULL,
  name        text NOT NULL DEFAULT '',     -- Bezeichnung des Keys; Befehl ohne das, was geheim sein könnte
  what        text NOT NULL DEFAULT '',     -- Fingerabdruck des Keys; wann der Zeitplan läuft
  type        text NOT NULL DEFAULT '',     -- des Keys
  reasons     text[] NOT NULL DEFAULT '{}', -- wodurch ein Konto Admin-Rechte hat
  file        text NOT NULL DEFAULT '',
  package     text NOT NULL DEFAULT '',     -- aus dem die Datei stammt
  origin      text NOT NULL CHECK (origin IN ('first', 'package', 'own', 'new')), -- war beim ersten Lesen da, kam mit einem Paket, Key dieser App, neu
  first_seen  timestamptz NOT NULL DEFAULT now(),
  seq         bigint NOT NULL DEFAULT nextval('door_seq'), -- neu, wenn wieder jemand hinsehen muss
  gone_at     timestamptz,
  accepted_at timestamptz,                  -- gehört hierher
  accepted_by bigint REFERENCES users ON DELETE SET NULL, -- leer: von selbst, siehe origin
  note        text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
  UNIQUE (host_id, kind, ident)
);
CREATE INDEX host_doors_open ON host_doors (host_id) WHERE gone_at IS NULL AND accepted_at IS NULL;
CREATE INDEX host_doors_what ON host_doors (what) WHERE kind = 'key';
CREATE INDEX host_doors_by ON host_doors (accepted_by) WHERE accepted_by IS NOT NULL;

-- Wann was gelesen wurde. Beim ersten Lesen, und beim ersten vollständigen, gilt der Stand als bekannt.
CREATE TABLE door_reads (
  host_id  bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  kind     text NOT NULL CHECK (kind IN ('admin', 'key', 'job')),
  read_at  timestamptz NOT NULL DEFAULT now(),
  whole    boolean NOT NULL,                -- beim letzten Mal war alles lesbar
  whole_at timestamptz,                     -- zum ersten Mal alles
  PRIMARY KEY (host_id, kind)
);

CREATE TRIGGER host_doors_judge AFTER INSERT OR DELETE ON host_doors FOR EACH ROW EXECUTE FUNCTION judge_host();
CREATE TRIGGER host_doors_judge_change AFTER UPDATE ON host_doors FOR EACH ROW
  WHEN ((OLD.seq, OLD.gone_at, OLD.accepted_at) IS DISTINCT FROM (NEW.seq, NEW.gone_at, NEW.accepted_at)) EXECUTE FUNCTION judge_host();
