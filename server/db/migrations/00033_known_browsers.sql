-- +goose Up
-- Goes up when someone's sessions are ended for them, which also makes their
-- browsers strangers to the sign-in page again.
ALTER TABLE auth_users ADD COLUMN browser_epoch integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE auth_users DROP COLUMN browser_epoch;
