-- Datenschutz: Angaben zu Webseite, Anwendung, Container, Server, Liste oder Netz. Was wo gilt, rechnet internal/privacy.
-- Leer heißt immer „nicht angegeben" und verdeckt nie die Angabe eines weiteren Orts.
CREATE TABLE privacy (
  id           bigserial PRIMARY KEY,
  site_id      bigint UNIQUE REFERENCES sites ON DELETE CASCADE,
  app_id       bigint UNIQUE REFERENCES apps ON DELETE CASCADE,
  container_id bigint UNIQUE REFERENCES containers ON DELETE CASCADE,
  host_id      bigint UNIQUE REFERENCES hosts ON DELETE CASCADE,
  list_id      bigint UNIQUE REFERENCES host_lists ON DELETE CASCADE,
  network_id   bigint UNIQUE REFERENCES networks ON DELETE CASCADE,
  personal     text NOT NULL DEFAULT '' CHECK (personal IN ('', 'yes', 'no')), -- personenbezogene Daten
  data         text[] NOT NULL DEFAULT '{}',   -- Datenarten, siehe internal/privacy
  data_other   text NOT NULL DEFAULT '' CHECK (length(data_other) <= 500),
  purpose      text NOT NULL DEFAULT '' CHECK (length(purpose) <= 2000),
  legal        text[] NOT NULL DEFAULT '{}',   -- Buchstaben aus Art. 6 Abs. 1 DSGVO
  retention    text NOT NULL DEFAULT '' CHECK (length(retention) <= 500),
  processing   text NOT NULL DEFAULT '' CHECK (processing IN ('', 'none', 'some')), -- Auftragsverarbeiter
  processors   jsonb NOT NULL DEFAULT '[]',    -- [{name, service, contract}]
  note         text NOT NULL DEFAULT '' CHECK (length(note) <= 2000),
  reviewed_at  timestamptz NOT NULL DEFAULT now(),
  reviewed_by  bigint REFERENCES users ON DELETE SET NULL,
  CHECK (num_nonnulls(site_id, app_id, container_id, host_id, list_id, network_id) = 1),
  CHECK ((processing = 'some') = (jsonb_array_length(processors) > 0))
);
CREATE INDEX privacy_by ON privacy (reviewed_by) WHERE reviewed_by IS NOT NULL;

-- Kontakte, die nirgends mehr zuständig sind, nach so vielen Tagen löschen; 0: nie.
ALTER TABLE settings ADD COLUMN contact_days int NOT NULL DEFAULT 0 CHECK (contact_days BETWEEN 0 AND 3650);
ALTER TABLE contacts ADD COLUMN unused_since timestamptz;
