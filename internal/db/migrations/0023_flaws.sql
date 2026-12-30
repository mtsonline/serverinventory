-- Bekannte Sicherheitslücken auch für die Pakete der Server und für Plugins und Themes von WordPress.
-- Rocky, AlmaLinux, openSUSE und Ubuntu veröffentlichen Meldungen: Eine nennt mehrere Lücken und ab welcher Version sie behoben sind.
ALTER TABLE flaws
  ADD COLUMN upto    text NOT NULL DEFAULT '',     -- letzte betroffene Version, wenn keine Korrektur genannt ist
  ADD COLUMN streams text[] NOT NULL DEFAULT '{}', -- Modul und Reihe, z. B. nodejs:20; leer: Pakete ohne Modul
  ADD COLUMN module  boolean NOT NULL DEFAULT false, -- gilt nur für Pakete aus Modulen
  ADD COLUMN paid    boolean NOT NULL DEFAULT false; -- die Korrektur gibt es nur mit einem Abonnement (Ubuntu Pro)
CREATE TABLE flaw_names (
  list  text NOT NULL,                             -- z. B. flaws-rocky
  flaw  text NOT NULL,                             -- Meldung, z. B. RLSA-2026:1234
  names text[] NOT NULL,                           -- die Lücken darin, z. B. CVE-2026-1234
  PRIMARY KEY (flaw, list)
);
ALTER TABLE container_flaws ADD COLUMN advisory text NOT NULL DEFAULT '', ADD COLUMN paid boolean NOT NULL DEFAULT false;
INSERT INTO version_lists (id) VALUES ('flaws-ubuntu'), ('flaws-rocky'), ('flaws-almalinux'), ('flaws-opensuse'), ('flaws-wordpress');
-- die vorhandenen Listen ohne Änderung an der Quelle nicht neu laden: Ihre Zeilen stimmen schon

CREATE OR REPLACE FUNCTION flaw_system(id text, version text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN id='opensuse-tumbleweed' THEN 'openSUSE:Tumbleweed' WHEN version !~ '^[0-9]+([.][0-9]+)*$' THEN NULL WHEN id='debian' THEN 'Debian:' || split_part(version, '.', 1)
    WHEN id='alpine' THEN 'Alpine:v' || split_part(version, '.', 1) || '.' || split_part(version, '.', 2) WHEN id='ubuntu' THEN 'Ubuntu:' || version
    WHEN id='rocky' THEN 'Rocky Linux:' || split_part(version, '.', 1) WHEN id='almalinux' THEN 'AlmaLinux:' || split_part(version, '.', 1) WHEN id='opensuse-leap' THEN 'openSUSE:Leap ' || version END
$$;
-- in welcher Liste das System steht
CREATE FUNCTION flaw_list(system text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE split_part(system, ':', 1) WHEN 'Debian' THEN 'flaws-debian' WHEN 'Alpine' THEN 'flaws-alpine' WHEN 'Ubuntu' THEN 'flaws-ubuntu' WHEN 'Rocky Linux' THEN 'flaws-rocky'
    WHEN 'AlmaLinux' THEN 'flaws-almalinux' WHEN 'openSUSE' THEN 'flaws-opensuse' END
$$;

-- Alle Pakete eines Servers in einer Zeile: verglichen wird immer der ganze Server.
CREATE TABLE host_packages (
  host_id     bigint PRIMARY KEY REFERENCES hosts ON DELETE CASCADE,
  system      text,                                -- Name in den Listen; leer: dafür gibt es keine
  packages    jsonb NOT NULL,                      -- [Name, Version, Quellpaket, dessen Version, Modul]
  hash        text NOT NULL,
  compared_at timestamptz,
  flaws_fixed bigint NOT NULL DEFAULT 0,           -- Zahl der Lücken mit Korrektur
  flaws_open  bigint NOT NULL DEFAULT 0            -- und ohne, oder nur mit Abonnement
);
CREATE TABLE host_flaws (
  host_id  bigint NOT NULL REFERENCES host_packages ON DELETE CASCADE,
  flaw     text NOT NULL,
  source   text NOT NULL,                          -- Paket, das die Liste nennt
  packages text[] NOT NULL,                        -- davon installiert
  version  text NOT NULL,
  fixed    text NOT NULL,                          -- leer: noch keine Korrektur
  paid     boolean NOT NULL,
  advisory text NOT NULL,
  PRIMARY KEY (host_id, flaw, source)
);
CREATE INDEX host_flaws_flaw ON host_flaws (flaw);
CREATE TRIGGER host_packages_judge AFTER UPDATE OF compared_at ON host_packages FOR EACH ROW WHEN (NEW.compared_at IS NOT NULL AND OLD.compared_at IS DISTINCT FROM NEW.compared_at) EXECUTE FUNCTION judge_containers();

-- Plugins und Themes je Installation von WordPress.
CREATE TABLE wordpress_installs (
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  directory   text NOT NULL,
  extensions  jsonb NOT NULL,                      -- [Art, Ordner, Name, Version]
  hash        text NOT NULL,
  compared_at timestamptz,
  PRIMARY KEY (host_id, directory)
);
CREATE TABLE wordpress_flaws (
  host_id   bigint NOT NULL,
  directory text NOT NULL,
  kind      text NOT NULL,                         -- plugin, theme
  slug      text NOT NULL,
  flaw      text NOT NULL,
  name      text NOT NULL,
  version   text NOT NULL,
  fixed     text NOT NULL,
  upto      text NOT NULL,
  PRIMARY KEY (host_id, directory, kind, slug, flaw),
  FOREIGN KEY (host_id, directory) REFERENCES wordpress_installs ON DELETE CASCADE
);
CREATE TRIGGER wordpress_installs_judge AFTER UPDATE OF compared_at ON wordpress_installs FOR EACH ROW WHEN (NEW.compared_at IS NOT NULL AND OLD.compared_at IS DISTINCT FROM NEW.compared_at) EXECUTE FUNCTION judge_containers();
