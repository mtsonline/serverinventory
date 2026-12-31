-- SCIM 2.0: Ein Identitätsanbieter (Entra ID, Okta …) legt Personen und Gruppen bei uns an, ändert und sperrt sie.
CREATE TABLE scim_settings (
  id              boolean PRIMARY KEY DEFAULT true CHECK (id),
  enabled         boolean NOT NULL DEFAULT false,
  link_existing   boolean NOT NULL DEFAULT true, -- vorhandene Konten mit gleicher Mail-Adresse oder gleichem Benutzernamen verknüpfen
  last_request_at timestamptz
);
INSERT INTO scim_settings DEFAULT VALUES;

-- Zugangsschlüssel des Anbieters, nur als Hash. Mehrere, damit man sie ohne Unterbrechung wechseln kann.
CREATE TABLE scim_tokens (
  id         bigserial PRIMARY KEY,
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  token_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz, -- NULL = unbegrenzt
  last_used  timestamptz
);

-- Was der Anbieter über eine Person geschickt hat. Entfernt er sie, wird das Konto gesperrt und die Zeile bleibt mit
-- deleted_at: Kommt die Person zurück, ist es wieder dasselbe Konto, aber mit neuer Kennung.
CREATE TABLE scim_users (
  user_id       bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
  id            uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
  external_id   text NOT NULL DEFAULT '' CHECK (length(external_id) <= 500),
  user_name     text NOT NULL CHECK (length(user_name) BETWEEN 1 AND 254),
  display_name  text NOT NULL DEFAULT '' CHECK (length(display_name) <= 200),
  formatted     text NOT NULL DEFAULT '' CHECK (length(formatted) <= 200),
  given_name    text NOT NULL DEFAULT '' CHECK (length(given_name) <= 200),
  family_name   text NOT NULL DEFAULT '' CHECK (length(family_name) <= 200),
  email_type    text NOT NULL DEFAULT '' CHECK (length(email_type) <= 50), -- leer: die Adresse kommt aus user_name
  sync_disabled boolean NOT NULL DEFAULT false, -- vom Anbieter gesperrt; er darf auch wieder entsperren
  created_at    timestamptz NOT NULL DEFAULT now(),
  updated_at    timestamptz NOT NULL DEFAULT now(),
  deleted_at    timestamptz
);
CREATE UNIQUE INDEX scim_users_name ON scim_users (lower(user_name)) WHERE deleted_at IS NULL;
CREATE INDEX scim_users_external ON scim_users (external_id) WHERE deleted_at IS NULL;

ALTER TABLE groups DROP CONSTRAINT groups_external_source_check;
ALTER TABLE groups ADD CONSTRAINT groups_external_source_check CHECK (external_source IN ('ldap', 'oidc', 'scim')); -- SCIM: external_id = scim_groups.id

-- Entfernt der Anbieter eine Gruppe, bleibt sie ohne Mitglieder (sie kann Rollen haben) und lässt sich in der Verwaltung löschen.
CREATE TABLE scim_groups (
  group_id    bigint PRIMARY KEY REFERENCES groups ON DELETE CASCADE,
  id          uuid NOT NULL UNIQUE DEFAULT gen_random_uuid(),
  external_id text NOT NULL DEFAULT '' CHECK (length(external_id) <= 500),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  deleted_at  timestamptz
);
