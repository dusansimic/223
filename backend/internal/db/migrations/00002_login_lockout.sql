-- +goose Up
ALTER TABLE users
  ADD COLUMN failed_login_count integer NOT NULL DEFAULT 0,
  ADD COLUMN login_strikes integer NOT NULL DEFAULT 0,
  ADD COLUMN login_backoff_until timestamptz,
  ADD COLUMN locked_at timestamptz;

-- +goose Down
ALTER TABLE users
  DROP COLUMN failed_login_count,
  DROP COLUMN login_strikes,
  DROP COLUMN login_backoff_until,
  DROP COLUMN locked_at;
