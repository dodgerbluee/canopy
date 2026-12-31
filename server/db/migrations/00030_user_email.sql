-- +goose Up
-- An optional address on an account, for people to read. Nobody signs in with
-- it and it never links accounts. Nullable so older archives still restore.
ALTER TABLE auth_users ADD COLUMN email text CHECK (char_length(email) BETWEEN 3 AND 254);

-- +goose Down
ALTER TABLE auth_users DROP COLUMN email;
