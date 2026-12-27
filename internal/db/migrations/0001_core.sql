-- Kern-Schema. Migrationen laufen beim Start, nur vorwärts, mit Prüfsumme: eine
-- gemergte Datei nie ändern, Änderungen immer als neue Datei.
-- Spalten mit dem Vermerk "verschlüsselt" enthalten nur Werte aus internal/secret.

CREATE TABLE users (
  id           bigserial PRIMARY KEY,
  email        text NOT NULL CHECK (email = lower(email) AND length(email) BETWEEN 3 AND 254),
  name         text NOT NULL DEFAULT '' CHECK (length(name) <= 200),
  -- optional, z. B. aus REMOTE_USER, OIDC preferred_username oder LDAP uid
  username     text CHECK (username IS NULL OR length(username) BETWEEN 1 AND 100),
  kind         text NOT NULL DEFAULT 'user' CHECK (kind IN ('user', 'deleted')), -- deleted: anonymisiert
  lang         text NOT NULL DEFAULT 'de' CHECK (lang IN ('de', 'en')),
  time_zone    text NOT NULL DEFAULT '' CHECK (length(time_zone) <= 64), -- IANA-Name, leer = automatisch
  notify_mail  boolean NOT NULL DEFAULT true,
  notify_push  boolean NOT NULL DEFAULT true,
  push_asked   boolean NOT NULL DEFAULT false, -- nach Mitteilungen wird nur einmal gefragt
  webauthn_id  bytea NOT NULL DEFAULT decode(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 'hex'),
  created_at   timestamptz NOT NULL DEFAULT now(),
  confirmed_at timestamptz, -- erste Anmeldung
  disabled_at  timestamptz
);
CREATE UNIQUE INDEX users_email ON users (email);
CREATE UNIQUE INDEX users_username ON users (lower(username)) WHERE username IS NOT NULL;

CREATE TABLE groups (
  id              bigserial PRIMARY KEY,
  name            text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
  external_source text CHECK (external_source IN ('ldap', 'oidc')),
  external_id     text, -- LDAP: DN (klein geschrieben), OIDC: Gruppenname
  created_at      timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT groups_external_source CHECK ((external_id IS NULL) = (external_source IS NULL))
);
CREATE UNIQUE INDEX groups_name ON groups (lower(name));
CREATE UNIQUE INDEX groups_external ON groups (external_source, external_id) WHERE external_id IS NOT NULL;

CREATE TABLE user_groups (
  user_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  group_id bigint NOT NULL REFERENCES groups ON DELETE CASCADE,
  PRIMARY KEY (user_id, group_id)
);
CREATE INDEX user_groups_group ON user_groups (group_id);

CREATE TABLE sessions (
  token_hash    bytea PRIMARY KEY,
  user_id       bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  created_at    timestamptz NOT NULL DEFAULT now(), -- auch: letzte Anmeldung (für heikle Änderungen)
  expires_at    timestamptz NOT NULL,
  -- Sitzungen aus OIDC: Anbieter, dessen Sitzung und das ID-Token fürs Abmelden beim Anbieter
  oidc_issuer   text,
  oidc_subject  text,
  oidc_sid      text,
  oidc_id_token text -- verschlüsselt
);
CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_oidc ON sessions (oidc_issuer, oidc_sid) WHERE oidc_issuer IS NOT NULL;

CREATE TABLE login_links (
  token_hash bytea PRIMARY KEY,
  email      text NOT NULL,
  next       text NOT NULL DEFAULT '/',
  welcome    boolean NOT NULL DEFAULT false, -- Willkommens-Link: gilt länger, der alte wird beim neuen Senden ungültig
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  used_at    timestamptz
);
CREATE INDEX login_links_email ON login_links (email, created_at);
CREATE INDEX login_links_expires ON login_links (expires_at);

CREATE TABLE passkeys (
  id         bytea PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  name       text NOT NULL DEFAULT '' CHECK (length(name) <= 100),
  credential jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_used  timestamptz
);
CREATE INDEX passkeys_user ON passkeys (user_id);

CREATE TABLE webauthn_challenges (
  id         bytea PRIMARY KEY,
  user_id    bigint REFERENCES users ON DELETE CASCADE,
  data       jsonb NOT NULL,
  expires_at timestamptz NOT NULL
);

CREATE TABLE api_keys (
  id         bigserial PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  name       text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  token_hash bytea NOT NULL UNIQUE,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_used  timestamptz
);
CREATE INDEX api_keys_user ON api_keys (user_id);

-- Verknüpfung eines Kontos mit dem Konto beim Anbieter (OIDC: issuer + sub, Proxy, LDAP)
CREATE TABLE user_identities (
  provider      text NOT NULL,
  subject       text NOT NULL,
  user_id       bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_login    timestamptz NOT NULL DEFAULT now(),
  sync_disabled boolean NOT NULL DEFAULT false, -- vom Abgleich gesperrt; kommt die Person zurück, wieder frei
  PRIMARY KEY (provider, subject)
);
CREATE INDEX user_identities_user ON user_identities (user_id);

-- laufende OIDC-Anmeldungen (state, nonce, PKCE), wenige Minuten gültig
CREATE TABLE oidc_states (
  state_hash text PRIMARY KEY,
  nonce      text NOT NULL,
  verifier   text NOT NULL, -- verschlüsselt
  next       text NOT NULL DEFAULT '/',
  expires_at timestamptz NOT NULL
);

-- schon benutzte Logout-Tokens (jti), gegen Wiederholung
CREATE TABLE oidc_logout_tokens (
  key        text PRIMARY KEY, -- issuer|jti
  expires_at timestamptz NOT NULL
);

-- Rollen: Rechte (Schlüssel aus den Manifesten) gibt es nur über Rollen.
-- builtin: admin (core.admin), everyone (gilt für alle Konten); nicht löschbar.
CREATE TABLE roles (
  id      bigserial PRIMARY KEY,
  builtin text UNIQUE CHECK (builtin IN ('admin', 'everyone')),
  name    text NOT NULL DEFAULT '' CHECK (length(name) <= 100),
  perms   text[] NOT NULL DEFAULT '{}',
  CHECK (builtin IS NOT NULL OR name <> '')
);
CREATE UNIQUE INDEX roles_name ON roles (lower(name)) WHERE builtin IS NULL;

-- Wer eine Rolle hat: eine Person oder eine Gruppe.
CREATE TABLE role_members (
  id       bigserial PRIMARY KEY,
  role_id  bigint NOT NULL REFERENCES roles ON DELETE CASCADE,
  user_id  bigint REFERENCES users ON DELETE CASCADE,
  group_id bigint REFERENCES groups ON DELETE CASCADE,
  CHECK ((user_id IS NULL) <> (group_id IS NULL))
);
CREATE UNIQUE INDEX role_members_user ON role_members (role_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX role_members_group ON role_members (role_id, group_id) WHERE group_id IS NOT NULL;
CREATE INDEX role_members_by_user ON role_members (user_id) WHERE user_id IS NOT NULL;
CREATE INDEX role_members_by_group ON role_members (group_id) WHERE group_id IS NOT NULL;

-- Postausgang: wird in derselben Transaktion wie die auslösende Änderung geschrieben.
CREATE TABLE mail_outbox (
  id         bigserial PRIMARY KEY,
  to_addr    text NOT NULL,
  subject    text NOT NULL,
  body       text NOT NULL, -- verschlüsselt; nach dem Versand geleert
  created_at timestamptz NOT NULL DEFAULT now(),
  next_try   timestamptz NOT NULL DEFAULT now(),
  attempts   int NOT NULL DEFAULT 0,
  sent_at    timestamptz,
  last_error text NOT NULL DEFAULT ''
);
CREATE INDEX mail_outbox_due ON mail_outbox (next_try) WHERE sent_at IS NULL;
CREATE INDEX mail_outbox_created ON mail_outbox (created_at);

-- Von Admins angepasste Mailtexte; ohne Eintrag gilt der eingebaute Text.
CREATE TABLE mail_templates (
  key        text NOT NULL,
  lang       text NOT NULL CHECK (lang IN ('de', 'en')),
  subject    text NOT NULL,
  body       text NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (key, lang)
);

-- VAPID-Schlüssel des Servers (einmal erzeugt, nie geändert, sonst gelten alle Geräte nicht mehr).
CREATE TABLE push_keys (
  id          boolean PRIMARY KEY DEFAULT true CHECK (id),
  private_key text NOT NULL,  -- verschlüsselt (P-256, 32 Bytes, base64)
  public_key  bytea NOT NULL, -- unkomprimiert, 65 Bytes
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- Geräte, die Mitteilungen erlaubt haben. Der Endpunkt gehört einem bekannten Push-Dienst.
CREATE TABLE push_subscriptions (
  id         bigserial PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  endpoint   text NOT NULL UNIQUE CHECK (length(endpoint) <= 2000),
  p256dh     bytea NOT NULL,
  auth       bytea NOT NULL,
  urgency    text CHECK (urgency IN ('normal', 'high')), -- NULL = Vorgabe aus settings
  created_at timestamptz NOT NULL DEFAULT now(),
  last_ok    timestamptz
);
CREATE INDEX push_subscriptions_user ON push_subscriptions (user_id);

-- Warteschlange: wird nach dem Versand gelöscht. mail_body: nur gesetzt, wenn keine Mail ging;
-- kommt die Mitteilung auf keinem Gerät an, geht diese Mail hinaus, damit nichts verloren geht.
CREATE TABLE push_outbox (
  id         bigserial PRIMARY KEY,
  user_id    bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  to_addr    text NOT NULL,
  subject    text NOT NULL,
  url        text NOT NULL,
  mail_body  text NOT NULL DEFAULT '', -- verschlüsselt
  attempts   integer NOT NULL DEFAULT 0,
  next_try   timestamptz NOT NULL DEFAULT now(),
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX push_outbox_due ON push_outbox (next_try);

-- Allgemeine Einstellungen (eine Zeile): Aufbewahrung, Dauer der Anmeldung, Mitteilungen.
CREATE TABLE settings (
  id                   boolean PRIMARY KEY DEFAULT true CHECK (id),
  audit_days           int NOT NULL DEFAULT 365 CHECK (audit_days BETWEEN 30 AND 3650),
  mail_days            int NOT NULL DEFAULT 30 CHECK (mail_days BETWEEN 1 AND 3650),
  session_passkey_days int NOT NULL DEFAULT 30 CHECK (session_passkey_days BETWEEN 0 AND 3650), -- 0 = bis zum Abmelden
  session_link_days    int NOT NULL DEFAULT 7 CHECK (session_link_days BETWEEN 0 AND 3650),
  push_urgency         text NOT NULL DEFAULT 'high' CHECK (push_urgency IN ('normal', 'high'))
);
INSERT INTO settings DEFAULT VALUES;

-- Aussehen der Seite (eine Zeile): Name, Akzentfarben hell/dunkel, Logo.
CREATE TABLE branding (
  id           boolean PRIMARY KEY DEFAULT true CHECK (id),
  name         text NOT NULL DEFAULT '',
  accent       text NOT NULL DEFAULT '',
  accent_dark  text NOT NULL DEFAULT '',
  logo         bytea,
  logo_version integer NOT NULL DEFAULT 0,
  updated_at   timestamptz NOT NULL DEFAULT now()
);
INSERT INTO branding DEFAULT VALUES;

-- Anmeldung über OpenID Connect und über einen vorgeschalteten Proxy (REMOTE_USER), eine Zeile.
-- new_accounts: none = nur vorhandene Konten, user = neues Konto (Rechte nur über Rollen und Gruppen).
CREATE TABLE login_settings (
  id                  boolean PRIMARY KEY DEFAULT true CHECK (id),
  passkey_label_de    text NOT NULL DEFAULT '' CHECK (length(passkey_label_de) <= 60),
  passkey_label_en    text NOT NULL DEFAULT '' CHECK (length(passkey_label_en) <= 60),
  oidc_enabled        boolean NOT NULL DEFAULT false,
  oidc_label_de       text NOT NULL DEFAULT '' CHECK (length(oidc_label_de) <= 60),
  oidc_label_en       text NOT NULL DEFAULT '' CHECK (length(oidc_label_en) <= 60),
  oidc_issuer         text NOT NULL DEFAULT '' CHECK (length(oidc_issuer) <= 500),
  oidc_client_id      text NOT NULL DEFAULT '' CHECK (length(oidc_client_id) <= 500),
  oidc_client_secret  text NOT NULL DEFAULT '', -- verschlüsselt
  oidc_scopes         text NOT NULL DEFAULT 'openid profile email' CHECK (length(oidc_scopes) <= 500),
  oidc_claim_email    text NOT NULL DEFAULT 'email' CHECK (length(oidc_claim_email) <= 100),
  oidc_claim_name     text NOT NULL DEFAULT 'name' CHECK (length(oidc_claim_name) <= 100),
  oidc_claim_username text NOT NULL DEFAULT 'preferred_username' CHECK (length(oidc_claim_username) <= 100),
  oidc_claim_groups   text NOT NULL DEFAULT '' CHECK (length(oidc_claim_groups) <= 100), -- leer = keine Gruppen übernehmen
  oidc_groups_allowed text NOT NULL DEFAULT '' CHECK (length(oidc_groups_allowed) <= 5000), -- leer = alle
  oidc_match          text NOT NULL DEFAULT 'email' CHECK (oidc_match IN ('email', 'username')),
  oidc_trust_email    boolean NOT NULL DEFAULT false, -- Adresse gilt ohne email_verified als bestätigt
  oidc_domains        text NOT NULL DEFAULT '' CHECK (length(oidc_domains) <= 1000), -- erlaubte Mail-Domänen, leer = alle
  oidc_new_accounts   text NOT NULL DEFAULT 'none' CHECK (oidc_new_accounts IN ('none', 'user')),
  oidc_single_logout  boolean NOT NULL DEFAULT false,
  proxy_enabled       boolean NOT NULL DEFAULT false,
  proxy_match         text NOT NULL DEFAULT 'email' CHECK (proxy_match IN ('email', 'username')),
  proxy_header        text NOT NULL DEFAULT 'Remote-User' CHECK (length(proxy_header) <= 100),
  proxy_name_header   text NOT NULL DEFAULT '' CHECK (length(proxy_name_header) <= 100),
  proxy_email_header  text NOT NULL DEFAULT '' CHECK (length(proxy_email_header) <= 100),
  proxy_email_domain  text NOT NULL DEFAULT '' CHECK (length(proxy_email_domain) <= 200), -- für Benutzernamen ohne @
  proxy_trusted       text NOT NULL DEFAULT '' CHECK (length(proxy_trusted) <= 1000), -- IP-Adressen/Netze des Proxys
  proxy_new_accounts  text NOT NULL DEFAULT 'none' CHECK (proxy_new_accounts IN ('none', 'user'))
);
INSERT INTO login_settings DEFAULT VALUES;

-- Abgleich von Personen und Gruppen aus einem Verzeichnis (LDAP, Active Directory).
-- Keine Anmeldung mit LDAP-Passwort: angemeldet wird mit Mail-Link, Passkey oder SSO.
-- group_mode: memberof = Gruppen aus einem Attribut der Person (AD: memberOf),
--             search = Gruppen suchen, in denen die Person Mitglied ist (groupOfNames: member).
CREATE TABLE directory_settings (
  id                  boolean PRIMARY KEY DEFAULT true CHECK (id),
  enabled             boolean NOT NULL DEFAULT false,
  url                 text NOT NULL DEFAULT '' CHECK (length(url) <= 500),
  start_tls           boolean NOT NULL DEFAULT false,
  ca_cert             text NOT NULL DEFAULT '' CHECK (length(ca_cert) <= 20000), -- PEM, leer = Zertifikate des Systems
  bind_dn             text NOT NULL DEFAULT '' CHECK (length(bind_dn) <= 500),
  bind_password       text NOT NULL DEFAULT '', -- verschlüsselt
  base_dn             text NOT NULL DEFAULT '' CHECK (length(base_dn) <= 500),
  user_filter         text NOT NULL DEFAULT '(&(objectClass=person)(mail=*))' CHECK (length(user_filter) <= 1000),
  disabled_filter     text NOT NULL DEFAULT '' CHECK (length(disabled_filter) <= 1000),
  attr_subject        text NOT NULL DEFAULT 'entryUUID' CHECK (length(attr_subject) <= 100),
  attr_email          text NOT NULL DEFAULT 'mail' CHECK (length(attr_email) <= 100),
  attr_name           text NOT NULL DEFAULT 'displayName' CHECK (length(attr_name) <= 100),
  attr_username       text NOT NULL DEFAULT '' CHECK (length(attr_username) <= 100),
  group_mode          text NOT NULL DEFAULT 'memberof' CHECK (group_mode IN ('none', 'memberof', 'search')),
  attr_groups         text NOT NULL DEFAULT 'memberOf' CHECK (length(attr_groups) <= 100),
  group_base_dn       text NOT NULL DEFAULT '' CHECK (length(group_base_dn) <= 500), -- nur Gruppen darunter, leer = alle
  group_filter        text NOT NULL DEFAULT '(objectClass=groupOfNames)' CHECK (length(group_filter) <= 1000),
  group_member_attr   text NOT NULL DEFAULT 'member' CHECK (length(group_member_attr) <= 100),
  group_name_attr     text NOT NULL DEFAULT 'cn' CHECK (length(group_name_attr) <= 100),
  interval_minutes    int NOT NULL DEFAULT 60 CHECK (interval_minutes BETWEEN 5 AND 10080),
  create_users        boolean NOT NULL DEFAULT true,
  disable_missing     boolean NOT NULL DEFAULT true,
  max_disable_percent int NOT NULL DEFAULT 10 CHECK (max_disable_percent BETWEEN 0 AND 100),
  last_run_at         timestamptz
);
INSERT INTO directory_settings DEFAULT VALUES;

-- Läufe des Abgleichs (nur Zahlen, keine Personen)
CREATE TABLE directory_runs (
  id           bigserial PRIMARY KEY,
  started_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz,
  status       text NOT NULL CHECK (status IN ('running', 'ok', 'preview', 'refused', 'failed')),
  manual       boolean NOT NULL DEFAULT false, -- false = Zeitplan
  triggered_by bigint REFERENCES users ON DELETE SET NULL, -- NULL bei manual: Konto inzwischen gelöscht
  counts       jsonb NOT NULL DEFAULT '{}',
  message      text NOT NULL DEFAULT ''
);

-- Unveränderliches Änderungsprotokoll (nur die Aufbewahrungsfrist löscht).
CREATE TABLE audit_log (
  id        bigserial PRIMARY KEY,
  at        timestamptz NOT NULL DEFAULT now(),
  actor_id  bigint,
  action    text NOT NULL,
  entity    text NOT NULL,
  entity_id bigint,
  before    jsonb,
  after     jsonb
);
CREATE INDEX audit_at ON audit_log (at);
CREATE INDEX audit_actor_action ON audit_log (actor_id, action, at);
CREATE INDEX audit_entity ON audit_log (entity, entity_id);
