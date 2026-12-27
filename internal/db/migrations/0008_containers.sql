-- Container, wie sie auf den Servern gefunden wurden. Wie Webseiten bekommen sie eine feste Nummer; was verschwindet,
-- bleibt mit gone_at stehen, bis es jemand löscht.
CREATE TABLE containers (
  id             bigserial PRIMARY KEY,
  host_id        bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  engine         text NOT NULL,             -- docker, podman
  name           text NOT NULL,
  label          text NOT NULL GENERATED ALWAYS AS (CASE WHEN engine='podman' THEN name || ' (Podman)' ELSE name END) STORED, -- eindeutig je Server
  number         text NOT NULL,             -- Kennung der Laufzeit, neu bei jedem Anlegen
  state          text NOT NULL,
  health         text NOT NULL DEFAULT '',
  image          text NOT NULL DEFAULT '',
  image_id       text NOT NULL DEFAULT '',
  image_version  text NOT NULL DEFAULT '',
  image_digests  text[] NOT NULL DEFAULT '{}', -- Kennungen, unter denen das Image geladen wurde
  project        text NOT NULL DEFAULT '',
  service        text NOT NULL DEFAULT '',
  started_at     timestamptz,
  finished_at    timestamptz,
  exit_code      bigint,
  memory_kill    boolean NOT NULL DEFAULT false,
  restarts       bigint NOT NULL DEFAULT 0,
  restart_marks  jsonb NOT NULL DEFAULT '[]', -- [Zeit, Zähler] der letzten 24 Stunden, für Neustart-Schleifen
  restart_policy text NOT NULL DEFAULT '',
  ports          text NOT NULL DEFAULT '',
  mounts         text NOT NULL DEFAULT '',
  network        text NOT NULL DEFAULT '',
  risks          text NOT NULL DEFAULT '',
  os_name        text NOT NULL DEFAULT '',
  os_id          text NOT NULL DEFAULT '',
  os_version     text NOT NULL DEFAULT '',
  product        text NOT NULL DEFAULT '',  -- Name des Systems bei endoflife.date
  packages       bigint,                    -- leer: nicht lesbar
  packages_hash  text NOT NULL DEFAULT '',
  compared_at    timestamptz,               -- wann die Pakete mit den bekannten Lücken verglichen wurden
  flaws_fixed    bigint NOT NULL DEFAULT 0, -- Zahl der Lücken in container_flaws mit Korrektur, für Listen gleich mitgezählt
  flaws_open     bigint NOT NULL DEFAULT 0, -- und ohne
  first_seen     timestamptz NOT NULL DEFAULT now(),
  last_seen      timestamptz NOT NULL DEFAULT now(),
  gone_at        timestamptz,
  UNIQUE (host_id, engine, name)
);
CREATE INDEX containers_image ON containers (image);

ALTER TABLE apps ADD COLUMN container_id bigint REFERENCES containers ON DELETE CASCADE; -- leer: direkt auf dem Server
CREATE INDEX apps_container ON apps (container_id) WHERE container_id IS NOT NULL;
ALTER TABLE sites ADD COLUMN container_id bigint REFERENCES containers ON DELETE CASCADE;
CREATE INDEX sites_container ON sites (container_id) WHERE container_id IS NOT NULL;
ALTER TABLE sites DROP CONSTRAINT sites_host_id_server_name_key, ADD CONSTRAINT sites_once UNIQUE NULLS NOT DISTINCT (host_id, server, name, container_id);

ALTER TABLE comments ADD COLUMN container_id bigint REFERENCES containers ON DELETE CASCADE;
ALTER TABLE comments DROP CONSTRAINT comments_check, ADD CONSTRAINT comments_check CHECK (num_nonnulls(host_id, list_id, network_id, site_id, app_id, container_id) = 1);
CREATE INDEX comments_container ON comments (container_id) WHERE container_id IS NOT NULL;
ALTER TABLE duties ADD COLUMN container_id bigint REFERENCES containers ON DELETE CASCADE;
ALTER TABLE duties DROP CONSTRAINT duties_check, ADD CONSTRAINT duties_check CHECK (num_nonnulls(host_id, list_id, network_id, site_id, app_id, container_id) = 1);
ALTER TABLE duties DROP CONSTRAINT duties_once,
  ADD CONSTRAINT duties_once UNIQUE NULLS NOT DISTINCT (contact_id, duty, host_id, list_id, network_id, site_id, app_id, container_id);
CREATE INDEX duties_container ON duties (container_id) WHERE container_id IS NOT NULL;

-- Pakete im Container. Lückendaten nennen das Quellpaket.
CREATE TABLE container_packages (
  container_id bigint NOT NULL REFERENCES containers ON DELETE CASCADE,
  name         text NOT NULL,
  version      text NOT NULL,
  source       text NOT NULL,
  source_version text NOT NULL,
  PRIMARY KEY (container_id, name, version)
);

-- Bekannte Lücken je Distribution, wie OSV sie veröffentlicht: ganze Listen, der Abgleich passiert hier.
CREATE TABLE flaws (
  system     text NOT NULL,                 -- z. B. Debian:13, Alpine:v3.25
  package    text NOT NULL,                 -- Quellpaket
  flaw       text NOT NULL,                 -- z. B. CVE-2026-1234
  introduced text NOT NULL DEFAULT '',
  fixed      text NOT NULL DEFAULT ''       -- leer: noch keine Korrektur
);
CREATE INDEX flaws_package ON flaws (system, package);

CREATE TABLE container_flaws (
  container_id bigint NOT NULL REFERENCES containers ON DELETE CASCADE,
  flaw         text NOT NULL,
  package      text NOT NULL,
  version      text NOT NULL,
  fixed        text NOT NULL,
  PRIMARY KEY (container_id, flaw, package, version)
);

-- Was die Registry gerade für ein Image ausliefert.
CREATE TABLE images (
  name      text PRIMARY KEY,               -- wie beim Container, z. B. nginx:1.29
  digest    text NOT NULL DEFAULT '',       -- leer: nicht bekannt
  asked_at  timestamptz NOT NULL DEFAULT now(),
  tried_at  timestamptz,
  known_at  timestamptz,                    -- letzte Antwort
  error     text NOT NULL DEFAULT ''        -- missing: gibt es dort nicht (oder nur mit Anmeldung); failed: nicht erreicht
);

ALTER TABLE settings
  ADD COLUMN online_images boolean NOT NULL DEFAULT true, -- neuere Images (verrät der Registry die Namen der Images)
  ADD COLUMN online_flaws  boolean NOT NULL DEFAULT true; -- Lückendaten von OSV
ALTER TABLE version_lists ADD COLUMN etag text NOT NULL DEFAULT '', ADD COLUMN loaded_at timestamptz; -- Stand der Lückendaten und seit wann er hier ist
INSERT INTO version_lists (id) VALUES ('images'), ('flaws-debian'), ('flaws-alpine');

-- Name der Distribution in den Lückendaten; leer: dafür gibt es hier keine.
CREATE FUNCTION flaw_system(id text, version text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
  SELECT CASE WHEN version !~ '^[0-9]+([.][0-9]+)*$' THEN NULL WHEN id='debian' THEN 'Debian:' || split_part(version, '.', 1)
    WHEN id='alpine' THEN 'Alpine:v' || split_part(version, '.', 1) || '.' || split_part(version, '.', 2) END
$$;

-- current, newer (die Registry liefert inzwischen etwas anderes), pinned (fest auf eine Kennung gesetzt), unknown
CREATE FUNCTION image_state(image text, digests text[], latest text) RETURNS text LANGUAGE sql STABLE AS $$ -- ohne Unterabfrage, damit PostgreSQL sie in Listen einsetzen kann
  SELECT CASE WHEN image LIKE '%@sha256:%' THEN 'pinned' WHEN coalesce(latest, '') = '' OR cardinality(digests) = 0 THEN 'unknown'
    WHEN position('@' || latest || ',' IN array_to_string(digests, ',') || ',') > 0 THEN 'current' ELSE 'newer' END
$$;

-- neue Angaben aus dem Internet: die betroffenen Server neu bewerten
CREATE FUNCTION judge_containers() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_TABLE_NAME = 'images' THEN
    UPDATE host_health SET due_at = now() WHERE host_id IN (SELECT host_id FROM host_health WHERE host_id IN (SELECT host_id FROM containers WHERE image = NEW.name) ORDER BY host_id FOR UPDATE);
  ELSE
    UPDATE host_health SET due_at = now() WHERE host_id = NEW.host_id;
  END IF;
  RETURN NULL;
END $$;
CREATE TRIGGER images_judge AFTER UPDATE OF digest ON images FOR EACH ROW WHEN (OLD.digest IS DISTINCT FROM NEW.digest) EXECUTE FUNCTION judge_containers();
CREATE TRIGGER containers_judge AFTER UPDATE OF compared_at ON containers FOR EACH ROW WHEN (NEW.compared_at IS NOT NULL AND OLD.compared_at IS DISTINCT FROM NEW.compared_at) EXECUTE FUNCTION judge_containers();
