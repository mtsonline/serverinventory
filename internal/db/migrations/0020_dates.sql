-- Vorschläge aus Texten: seit wann es etwas gibt und wann es zuletzt geändert wurde. Übernommen werden sie als Kommentar.
ALTER TABLE suggestions DROP CONSTRAINT suggestions_what_check,
  ADD CONSTRAINT suggestions_what_check CHECK (what IN ('contact', 'purpose', 'legal', 'retention', 'processor', 'subjects', 'recipient', 'measures', 'comment', 'created', 'changed'));
