-- +goose Up
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS unaccent;

-- +goose StatementBegin
CREATE FUNCTION f_unaccent(text) RETURNS text LANGUAGE sql IMMUTABLE PARALLEL SAFE STRICT
  AS $$ SELECT public.unaccent('public.unaccent'::regdictionary, $1) $$;
-- +goose StatementEnd

CREATE TABLE users (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  username text NOT NULL UNIQUE,
  password_hash text NOT NULL,
  is_admin boolean NOT NULL DEFAULT false,
  disabled boolean NOT NULL DEFAULT false,
  timezone text NOT NULL DEFAULT 'Europe/Belgrade',
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
  token_hash bytea PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  user_agent text, ip inet
);
CREATE INDEX ON sessions (user_id);
CREATE INDEX ON sessions (expires_at);

CREATE TYPE wa_status AS ENUM ('unlinked','pairing','connecting','connected','disconnected','logged_out','banned');

CREATE TABLE wa_accounts (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL UNIQUE REFERENCES users ON DELETE CASCADE,
  device_jid text UNIQUE,
  phone text, push_name text,
  status wa_status NOT NULL DEFAULT 'unlinked',
  status_detail text,
  linked_at timestamptz, last_connected_at timestamptz,
  groups_synced_at timestamptz
);

CREATE TABLE wa_groups (
  account_id bigint NOT NULL REFERENCES wa_accounts ON DELETE CASCADE,
  jid text NOT NULL,
  name text NOT NULL,
  community_jid text,
  community_name text,
  is_announce boolean NOT NULL DEFAULT false,
  self_is_admin boolean NOT NULL DEFAULT false,
  is_default_sub boolean NOT NULL DEFAULT false,
  participant_count int,
  left_at timestamptz,
  updated_at timestamptz NOT NULL DEFAULT now(),
  search_text text GENERATED ALWAYS AS
    (f_unaccent(lower(name || ' ' || coalesce(community_name,'')))) STORED,
  PRIMARY KEY (account_id, jid)
);
CREATE INDEX wa_groups_search ON wa_groups USING gin (search_text gin_trgm_ops);

CREATE TYPE message_status AS ENUM ('draft','active','paused','archived');

CREATE TABLE messages (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id bigint NOT NULL REFERENCES users ON DELETE CASCADE,
  title text NOT NULL,
  body text NOT NULL CHECK (length(body) BETWEEN 1 AND 65536),
  status message_status NOT NULL DEFAULT 'draft',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON messages (user_id, status);

CREATE TABLE targets (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
  account_id bigint NOT NULL REFERENCES wa_accounts ON DELETE CASCADE,
  group_jid text NOT NULL,
  UNIQUE (message_id, group_jid),
  FOREIGN KEY (account_id, group_jid) REFERENCES wa_groups (account_id, jid)
);

CREATE TYPE schedule_kind AS ENUM ('once','daily','weekly','monthly');

CREATE TABLE schedules (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  target_id bigint NOT NULL REFERENCES targets ON DELETE CASCADE,
  kind schedule_kind NOT NULL,
  timezone text NOT NULL,
  once_at timestamptz,
  times time[] NOT NULL DEFAULT '{}',
  weekdays smallint[] NOT NULL DEFAULT '{}',
  month_days smallint[] NOT NULL DEFAULT '{}',
  starts_on date, ends_on date,
  enabled boolean NOT NULL DEFAULT true,
  next_run_at timestamptz,
  last_planned_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  CHECK ( (kind='once' AND once_at IS NOT NULL)
       OR (kind='daily' AND cardinality(times)>0)
       OR (kind='weekly' AND cardinality(times)>0 AND cardinality(weekdays)>0)
       OR (kind='monthly' AND cardinality(times)>0 AND cardinality(month_days)>0) )
);
CREATE INDEX schedules_due ON schedules (next_run_at) WHERE enabled AND next_run_at IS NOT NULL;
CREATE INDEX ON schedules (target_id);

CREATE TYPE delivery_status AS ENUM ('pending','sending','retry','sent','failed','skipped','canceled');

CREATE TABLE deliveries (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  schedule_id bigint REFERENCES schedules ON DELETE SET NULL,
  target_id bigint REFERENCES targets ON DELETE SET NULL,
  message_id bigint NOT NULL REFERENCES messages ON DELETE CASCADE,
  account_id bigint NOT NULL REFERENCES wa_accounts ON DELETE CASCADE,
  group_jid text NOT NULL,
  scheduled_for timestamptz NOT NULL,
  status delivery_status NOT NULL DEFAULT 'pending',
  attempts smallint NOT NULL DEFAULT 0,
  next_attempt_at timestamptz NOT NULL,
  locked_until timestamptz,
  wa_message_id text NOT NULL,
  body_snapshot text,
  last_error text,
  sent_at timestamptz,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (schedule_id, scheduled_for)
);
CREATE INDEX deliveries_queue ON deliveries (account_id, next_attempt_at)
  WHERE status IN ('pending','retry');
CREATE INDEX ON deliveries (message_id, scheduled_for DESC);
CREATE INDEX ON deliveries (account_id, created_at DESC);

-- +goose Down
DROP TABLE deliveries;
DROP TYPE delivery_status;
DROP TABLE schedules;
DROP TYPE schedule_kind;
DROP TABLE targets;
DROP TABLE messages;
DROP TYPE message_status;
DROP TABLE wa_groups;
DROP TABLE wa_accounts;
DROP TYPE wa_status;
DROP TABLE sessions;
DROP TABLE users;
DROP FUNCTION f_unaccent(text);
DROP EXTENSION IF EXISTS unaccent;
DROP EXTENSION IF EXISTS pg_trgm;
