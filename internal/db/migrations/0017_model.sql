-- Kleines Sprachmodell auf dem eigenen Rechner: liest Absätze, in denen die festen Regeln nichts erkennen.
-- Ein Absatz (bereinigt) steht nur hier, bis das Modell ihn gelesen hat; danach bleibt nur die Antwort.
CREATE TABLE model_questions (
  source_id   bigint NOT NULL REFERENCES sources ON DELETE CASCADE,
  key         bytea NOT NULL,                -- Prüfsumme über Absatz, Namen, Modell und Fassung der Frage
  files       text[] NOT NULL,               -- darin steht der Absatz
  places      jsonb,                         -- Absatz mit Fundstellen, leer sobald beantwortet
  answers     jsonb,                         -- leer: noch nicht gefragt
  failed      boolean NOT NULL DEFAULT false, -- mehrmals keine Antwort
  tries       int NOT NULL DEFAULT 0,
  next_at     timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (source_id, key),
  CHECK ((places IS NULL) = (answers IS NOT NULL))
);
CREATE INDEX model_questions_next ON model_questions (next_at) WHERE answers IS NULL;

-- Absätze, die nur mit festen Regeln gelesen wurden, weil es zu viele sind.
ALTER TABLE sources ADD COLUMN unasked int NOT NULL DEFAULT 0;

-- Vom Modell statt von einer Regel gefunden.
ALTER TABLE suggestion_places ADD COLUMN model boolean NOT NULL DEFAULT false;

-- Was der Sammler über das Modell weiß.
CREATE TABLE model_status (
  one     boolean PRIMARY KEY DEFAULT true CHECK (one),
  state   text NOT NULL DEFAULT 'off' CHECK (state IN ('off', 'ok', 'unreachable')), -- off: nicht eingerichtet
  name    text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
  seen_at timestamptz -- zuletzt erreicht
);
INSERT INTO model_status DEFAULT VALUES;
