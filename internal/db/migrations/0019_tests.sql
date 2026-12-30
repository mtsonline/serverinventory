-- Testsysteme: Server, Webseiten, Anwendungen und Container, die nicht in der Datenschutz-Übersicht zählen.
-- Leer heißt: wie der Container, in dem es läuft, sonst wie der Server.
ALTER TABLE hosts ADD COLUMN test boolean NOT NULL DEFAULT false;
ALTER TABLE sites ADD COLUMN test boolean;
ALTER TABLE apps ADD COLUMN test boolean;
ALTER TABLE containers ADD COLUMN test boolean;
CREATE INDEX hosts_test ON hosts (id) WHERE test;
CREATE INDEX containers_test ON containers (id, test) WHERE test IS NOT NULL;
