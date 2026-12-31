-- +goose Up
-- Someone the provider vouched for whose username belongs to an account here.
-- They have ten minutes to enter that account's password in the same browser.
-- Only hashes of the browser's token and of what the password was are kept, and
-- backups leave these out.
CREATE TABLE oidc_pending_links (
  browser_hash text PRIMARY KEY,
  owner_id uuid NOT NULL REFERENCES owner(id) ON DELETE CASCADE,
  user_id uuid NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
  username text NOT NULL,
  password_mark text NOT NULL,
  issuer text NOT NULL,
  subject text NOT NULL,
  revision integer NOT NULL,
  expires_at timestamptz NOT NULL,
  UNIQUE (issuer,subject)
);
CREATE INDEX oidc_pending_links_user_idx ON oidc_pending_links(user_id);

-- +goose Down
DROP TABLE oidc_pending_links;
