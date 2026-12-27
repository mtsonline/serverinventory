-- Inventar: Hosts, Hostlisten, Netze, Zuständige, Kommentare und Rollen für einzelne Bereiche.

-- Sortiert Zahlen in Namen der Größe nach (web2 vor web10), ohne Rücksicht auf Groß- und Kleinschreibung.
CREATE COLLATION natural_ci (provider = icu, locale = 'und-u-kn-true-ks-level2', deterministic = false);

CREATE TABLE networks (
  id          bigserial PRIMARY KEY,
  cidr        cidr NOT NULL UNIQUE,
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  description text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX networks_cidr ON networks USING gist (cidr inet_ops);

CREATE TABLE host_lists (
  id          bigserial PRIMARY KEY,
  name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  description text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX host_lists_name ON host_lists (lower(name));

-- address: DNS-Name oder IP-Adresse, unter der die App den Host erreicht.
-- ip: zuletzt aufgelöste Adresse (bestimmt das Netz); NULL, solange der Name nicht auflösbar ist.
CREATE TABLE hosts (
  id          bigserial PRIMARY KEY,
  name        text NOT NULL COLLATE natural_ci CHECK (length(name) BETWEEN 1 AND 200),
  address     text NOT NULL CHECK (address = lower(address) AND length(address) BETWEEN 1 AND 253),
  ip          inet CHECK (ip IS NULL OR masklen(ip) = CASE family(ip) WHEN 4 THEN 32 ELSE 128 END),
  ip_at       timestamptz, -- letzter Versuch der Auflösung
  description text NOT NULL DEFAULT '' CHECK (length(description) <= 2000),
  tags        text[] NOT NULL DEFAULT '{}' CHECK (cardinality(tags) <= 50),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  deleted_at  timestamptz -- im Papierkorb
);
CREATE UNIQUE INDEX hosts_address ON hosts (address) WHERE deleted_at IS NULL;
CREATE INDEX hosts_name ON hosts (name, id);
CREATE INDEX hosts_ip ON hosts USING gist (ip inet_ops);
CREATE INDEX hosts_tags ON hosts USING gin (tags);
CREATE INDEX hosts_deleted ON hosts (deleted_at) WHERE deleted_at IS NOT NULL;

CREATE TABLE host_list_members (
  list_id bigint NOT NULL REFERENCES host_lists ON DELETE CASCADE,
  host_id bigint NOT NULL REFERENCES hosts ON DELETE CASCADE,
  PRIMARY KEY (list_id, host_id)
);
CREATE INDEX host_list_members_host ON host_list_members (host_id);

-- Zuständige: Personen oder Stellen mit Kontakt (müssen kein Konto haben).
CREATE TABLE contacts (
  id         bigserial PRIMARY KEY,
  kind       text NOT NULL DEFAULT 'person' CHECK (kind IN ('person', 'unit')),
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  email      text NOT NULL DEFAULT '' CHECK (length(email) <= 254),
  phone      text NOT NULL DEFAULT '' CHECK (length(phone) <= 100),
  note       text NOT NULL DEFAULT '' CHECK (length(note) <= 2000),
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- Wer wofür zuständig ist. Es gilt je Aufgabe die genaueste Angabe: Host, dann Liste, dann kleinstes Netz.
CREATE TABLE duties (
  id         bigserial PRIMARY KEY,
  contact_id bigint NOT NULL REFERENCES contacts ON DELETE RESTRICT,
  duty       text NOT NULL CHECK (duty IN ('technical', 'business', 'privacy')),
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  CHECK (num_nonnulls(host_id, list_id, network_id) = 1),
  UNIQUE NULLS NOT DISTINCT (contact_id, duty, host_id, list_id, network_id)
);
CREATE INDEX duties_host ON duties (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX duties_list ON duties (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX duties_network ON duties (network_id) WHERE network_id IS NOT NULL;

-- Kommentare von Menschen. field: leer = zum Ganzen, sonst zu dieser Angabe (z. B. address).
CREATE TABLE comments (
  id         bigserial PRIMARY KEY,
  host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  network_id bigint REFERENCES networks ON DELETE CASCADE,
  field      text NOT NULL DEFAULT '' CHECK (length(field) <= 100),
  body       text NOT NULL CHECK (length(body) BETWEEN 1 AND 10000),
  author_id  bigint REFERENCES users ON DELETE SET NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  edited_by  bigint REFERENCES users ON DELETE SET NULL,
  edited_at  timestamptz,
  CHECK (num_nonnulls(host_id, list_id, network_id) = 1)
);
CREATE INDEX comments_host ON comments (host_id) WHERE host_id IS NOT NULL;
CREATE INDEX comments_list ON comments (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX comments_network ON comments (network_id) WHERE network_id IS NOT NULL;
CREATE INDEX comments_author ON comments (author_id);

-- frühere Fassungen eines Kommentars
CREATE TABLE comment_versions (
  id         bigserial PRIMARY KEY,
  comment_id bigint NOT NULL REFERENCES comments ON DELETE CASCADE,
  body       text NOT NULL,
  author_id  bigint REFERENCES users ON DELETE SET NULL,
  written_at timestamptz NOT NULL
);
CREATE INDEX comment_versions_comment ON comment_versions (comment_id);

-- Rollen gelten überall (alle drei leer) oder nur für ein Netz, eine Liste oder einen Host.
ALTER TABLE role_members
  ADD COLUMN network_id bigint REFERENCES networks ON DELETE CASCADE,
  ADD COLUMN list_id    bigint REFERENCES host_lists ON DELETE CASCADE,
  ADD COLUMN host_id    bigint REFERENCES hosts ON DELETE CASCADE,
  ADD CONSTRAINT role_members_scope CHECK (num_nonnulls(network_id, list_id, host_id) <= 1);
DROP INDEX role_members_user;
DROP INDEX role_members_group;
CREATE UNIQUE INDEX role_members_unique ON role_members (role_id, user_id, group_id, network_id, list_id, host_id) NULLS NOT DISTINCT;
CREATE INDEX role_members_network ON role_members (network_id) WHERE network_id IS NOT NULL;
CREATE INDEX role_members_list ON role_members (list_id) WHERE list_id IS NOT NULL;
CREATE INDEX role_members_host ON role_members (host_id) WHERE host_id IS NOT NULL;

-- So lange bleiben gelöschte Hosts im Papierkorb.
ALTER TABLE settings ADD COLUMN trash_days int NOT NULL DEFAULT 90 CHECK (trash_days BETWEEN 1 AND 3650);
