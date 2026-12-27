-- Webseiten und Anwendungen, wie sie auf den Servern gefunden wurden. Sie bekommen eine feste Nummer, damit
-- Kommentare und Zuständige daran hängen können. Was verschwindet, bleibt mit gone_at stehen, bis es jemand löscht.
CREATE TABLE sites (
  id          bigserial PRIMARY KEY,
  host_id     bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  server      text NOT NULL,               -- nginx, apache, tomcat
  name        text NOT NULL,               -- Domain, mit Unterverzeichnis; "*:8080" ohne Namen
  aliases     text NOT NULL DEFAULT '',
  kind        text NOT NULL DEFAULT 'unknown',
  version     text NOT NULL DEFAULT '',
  running     boolean,                     -- leer: nicht bekannt
  ports       text NOT NULL DEFAULT '',
  directory   text NOT NULL DEFAULT '',
  target      text NOT NULL DEFAULT '',
  tls         boolean NOT NULL DEFAULT false,
  cert_until  timestamptz,
  cert_issuer text NOT NULL DEFAULT '',
  cert_names  text NOT NULL DEFAULT '',
  config      text NOT NULL DEFAULT '',
  first_seen  timestamptz NOT NULL DEFAULT now(),
  last_seen   timestamptz NOT NULL DEFAULT now(),
  gone_at     timestamptz,
  UNIQUE (host_id, server, name)
);
CREATE INDEX sites_name ON sites (name);
CREATE INDEX sites_kind ON sites (kind, version);

CREATE TABLE apps (
  id         bigserial PRIMARY KEY,
  host_id    bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  name       text NOT NULL,                -- z. B. MariaDB
  place      text NOT NULL DEFAULT '',     -- Verzeichnis, wenn es mehrere auf einem Server geben kann
  version    text NOT NULL DEFAULT '',
  source     text NOT NULL DEFAULT '',     -- package: vom Betriebssystem gepflegt; other: selbst installiert; leer: nicht bekannt
  running    boolean,
  account    text NOT NULL DEFAULT '',
  product    text NOT NULL DEFAULT '',     -- Name bei endoflife.date
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_seen  timestamptz NOT NULL DEFAULT now(),
  gone_at    timestamptz,
  UNIQUE (host_id, name, place)
);
CREATE INDEX apps_name ON apps (name, version);

ALTER TABLE comments ADD COLUMN site_id bigint REFERENCES sites ON DELETE CASCADE, ADD COLUMN app_id bigint REFERENCES apps ON DELETE CASCADE;
ALTER TABLE comments DROP CONSTRAINT comments_check, ADD CONSTRAINT comments_check CHECK (num_nonnulls(host_id, list_id, network_id, site_id, app_id) = 1);
CREATE INDEX comments_site ON comments (site_id) WHERE site_id IS NOT NULL;
CREATE INDEX comments_app ON comments (app_id) WHERE app_id IS NOT NULL;

ALTER TABLE duties ADD COLUMN site_id bigint REFERENCES sites ON DELETE CASCADE, ADD COLUMN app_id bigint REFERENCES apps ON DELETE CASCADE;
ALTER TABLE duties DROP CONSTRAINT duties_check, ADD CONSTRAINT duties_check CHECK (num_nonnulls(host_id, list_id, network_id, site_id, app_id) = 1);
ALTER TABLE duties DROP CONSTRAINT duties_contact_id_duty_host_id_list_id_network_id_key,
  ADD CONSTRAINT duties_once UNIQUE NULLS NOT DISTINCT (contact_id, duty, host_id, list_id, network_id, site_id, app_id);
CREATE INDEX duties_site ON duties (site_id) WHERE site_id IS NOT NULL;
CREATE INDEX duties_app ON duties (app_id) WHERE app_id IS NOT NULL;

-- Was aus dem Internet geholt wird: ganze Listen, nie Namen oder Adressen von Servern.
ALTER TABLE settings
  ADD COLUMN online_versions boolean NOT NULL DEFAULT true, -- Supportzeiträume und WordPress-Prüfsummen
  ADD COLUMN online_plugins  boolean NOT NULL DEFAULT true; -- Versionen der WordPress-Plugins und -Themes (verrät, welche es gibt)

CREATE TABLE version_lists (
  id         text PRIMARY KEY,             -- endoflife, extensions
  tried_at   timestamptz,
  fetched_at timestamptz,
  error      text NOT NULL DEFAULT ''
);
INSERT INTO version_lists (id) VALUES ('endoflife'), ('extensions');

CREATE TABLE product_releases (
  product  text NOT NULL,                  -- Name bei endoflife.date
  release  text NOT NULL,                  -- z. B. 8.4
  position int NOT NULL,                   -- 0: die neueste
  ended    boolean,                        -- leer: nicht bekannt
  ends_on  date,
  latest   text NOT NULL DEFAULT '',
  PRIMARY KEY (product, release)
);

CREATE TABLE wordpress_checksums (
  version    text NOT NULL,
  locale     text NOT NULL,
  files      jsonb,                        -- Datei -> MD5, wie wordpress.org sie veröffentlicht
  asked_at   timestamptz NOT NULL DEFAULT now(),
  tried_at   timestamptz,                  -- letzter Versuch, auch wenn er noch läuft
  failed     boolean NOT NULL DEFAULT false, -- er ist gescheitert
  PRIMARY KEY (version, locale)
);

CREATE TABLE wordpress_extensions (
  kind       text NOT NULL CHECK (kind IN ('plugin', 'theme')),
  slug       text NOT NULL,
  known      boolean,                      -- leer: noch nicht gefragt; false: nicht (mehr) bei wordpress.org
  latest     text NOT NULL DEFAULT '',
  tried_at   timestamptz,
  PRIMARY KEY (kind, slug)
);

-- neue Supportdaten: alle Server neu bewerten
CREATE TRIGGER product_releases_judge AFTER INSERT OR UPDATE OR DELETE ON product_releases FOR EACH STATEMENT EXECUTE FUNCTION judge_all();

-- Die Reihe, zu der eine Version gehört: 10.6.21 gehört zu 10.6, nicht zu 10.
CREATE FUNCTION release_of(p text, v text) RETURNS SETOF product_releases LANGUAGE sql STABLE ROWS 1 AS $$
  SELECT * FROM product_releases r WHERE r.product = p AND p <> '' AND (v = r.release OR starts_with(v, r.release || '.')) ORDER BY length(r.release) DESC LIMIT 1
$$;
