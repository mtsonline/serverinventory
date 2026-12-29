-- Verzeichnis der Verarbeitungstätigkeiten (Art. 30 DSGVO): weitere Angaben, siehe internal/privacy.
ALTER TABLE privacy
  ADD COLUMN subjects       text[] NOT NULL DEFAULT '{}',   -- Kategorien betroffener Personen
  ADD COLUMN subjects_other text NOT NULL DEFAULT '' CHECK (length(subjects_other) <= 500),
  ADD COLUMN disclosure     text NOT NULL DEFAULT '' CHECK (disclosure IN ('', 'none', 'some')), -- Empfänger außer Auftragsverarbeitern
  ADD COLUMN recipients     text[] NOT NULL DEFAULT '{}',
  ADD COLUMN transfer       text NOT NULL DEFAULT '' CHECK (transfer IN ('', 'none', 'some')),   -- Drittland oder internationale Organisation
  ADD COLUMN transfers      jsonb NOT NULL DEFAULT '[]',    -- [{country, recipient, basis}]
  ADD COLUMN measures       text[] NOT NULL DEFAULT '{}',   -- technische und organisatorische Maßnahmen
  ADD COLUMN measures_other text NOT NULL DEFAULT '' CHECK (length(measures_other) <= 2000),
  ADD CHECK ((disclosure = 'some') = (cardinality(recipients) > 0)),
  ADD CHECK ((transfer = 'some') = (jsonb_array_length(transfers) > 0));

-- Eingeschaltet zählen die weiteren Angaben als nötig, und das Verzeichnis hat eine eigene Seite.
ALTER TABLE settings
  ADD COLUMN register                boolean NOT NULL DEFAULT false,
  ADD COLUMN register_controller     text NOT NULL DEFAULT '' CHECK (length(register_controller) <= 1000),     -- Verantwortlicher
  ADD COLUMN register_joint          text NOT NULL DEFAULT '' CHECK (length(register_joint) <= 1000),          -- gemeinsam Verantwortliche
  ADD COLUMN register_representative text NOT NULL DEFAULT '' CHECK (length(register_representative) <= 1000), -- Vertreter
  ADD COLUMN register_officer        text NOT NULL DEFAULT '' CHECK (length(register_officer) <= 1000);        -- Datenschutzbeauftragte Person

ALTER TABLE suggestions DROP CONSTRAINT suggestions_what_check,
  ADD CONSTRAINT suggestions_what_check CHECK (what IN ('contact', 'purpose', 'legal', 'retention', 'processor', 'subjects', 'recipient', 'measures', 'comment'));
