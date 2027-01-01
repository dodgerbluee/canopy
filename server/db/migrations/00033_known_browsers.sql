-- +goose Up
-- Goes up when someone's sessions are ended for them, which also makes their
-- browsers strangers to the sign-in page again.
ALTER TABLE auth_users ADD COLUMN browser_epoch integer NOT NULL DEFAULT 0;

-- Email and Pl@ntNet as an admin set them up. Without a row, the server's
-- environment variables are used.
CREATE TABLE integrations (
  workspace_id uuid NOT NULL REFERENCES workspace(id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('EMAIL','PLANTNET')),
  enabled boolean NOT NULL,
  settings jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(settings) = 'object'),
  secret_ciphertext bytea NOT NULL DEFAULT '',
  revision integer NOT NULL DEFAULT 1,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (workspace_id, kind)
);

-- +goose Down
DROP TABLE integrations;
ALTER TABLE auth_users DROP COLUMN browser_epoch;
