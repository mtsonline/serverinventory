-- Meldungen: wer bei welcher Stufe wie erfährt, dass es eine neue Warnung gibt oder dass sie vorbei ist.

-- Wahl je Person und Stufe. Ohne Eintrag gilt die Vorgabe der App (internal/notice).
CREATE TABLE notice_levels (
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  level   smallint NOT NULL CHECK (level BETWEEN 1 AND 3),
  app     boolean NOT NULL,
  push    boolean NOT NULL,
  mail    text NOT NULL CHECK (mail IN ('off', 'now', 'daily')),
  PRIMARY KEY (user_id, level)
);

-- Übrige Wahl der Person, und wann sie zuletzt etwas bekommen hat (damit viele Meldungen zusammen kommen).
CREATE TABLE notice_people (
  user_id     bigint PRIMARY KEY REFERENCES users ON DELETE CASCADE,
  only_mine   boolean NOT NULL DEFAULT false, -- nur Server, für die sie zuständig ist
  digest_hour smallint NOT NULL DEFAULT 7 CHECK (digest_hour BETWEEN 0 AND 23),
  pushed_at   timestamptz,
  mailed_at   timestamptz
);

-- Eine Meldung an eine Person. Sie enthält keine Daten über den Server; was sie zeigt, wird beim Lesen
-- mit den Rechten von dann geholt.
CREATE TABLE notices (
  id       bigserial PRIMARY KEY,
  user_id  bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  event_id bigint REFERENCES warning_events ON DELETE CASCADE,
  topic    text NOT NULL DEFAULT 'warning' CHECK (topic IN ('warning', 'collector_down', 'collector_up')),
  level    smallint NOT NULL CHECK (level BETWEEN 1 AND 3),
  at       timestamptz NOT NULL DEFAULT now(),
  app      boolean NOT NULL,          -- steht in der Meldungsliste
  push     boolean NOT NULL,          -- muss noch auf die Geräte
  mail     text NOT NULL DEFAULT 'off' CHECK (mail IN ('off', 'now', 'daily')), -- muss noch per Mail hinaus
  read_at  timestamptz,
  done_at  timestamptz,
  CHECK ((topic = 'warning') = (event_id IS NOT NULL)),
  UNIQUE (user_id, event_id)
);
CREATE INDEX notices_person ON notices (user_id, id DESC) WHERE app;
CREATE INDEX notices_unread ON notices (user_id) WHERE app AND read_at IS NULL AND done_at IS NULL;
CREATE INDEX notices_event ON notices (event_id);
CREATE INDEX notices_pending ON notices (user_id) WHERE push OR mail <> 'off';

-- Steht der Sammler, merkt das der Webteil: seit wann gemeldet.
ALTER TABLE collector ADD down_told_at timestamptz;

-- Die Wahl "per Mail" und "auf meinen Geräten" galt bisher für alles und gilt jetzt je Stufe.
INSERT INTO notice_levels (user_id, level, app, push, mail)
  SELECT u.id, l.level, true, u.notify_push AND l.level >= 2, CASE WHEN NOT u.notify_mail OR l.level = 1 THEN 'off' WHEN l.level = 3 THEN 'now' ELSE 'daily' END
  FROM users u CROSS JOIN (VALUES (1), (2), (3)) l(level) WHERE u.kind = 'user' AND NOT (u.notify_mail AND u.notify_push);
ALTER TABLE users DROP notify_mail, DROP notify_push;
