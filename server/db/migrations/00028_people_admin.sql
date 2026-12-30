-- +goose Up
-- Two separate powers: a garden role (ADMIN or MEMBER, unchanged) and managing
-- the whole installation. Columns stay nullable so archives made before this
-- migration still restore; NULL means "not an instance administrator".
ALTER TABLE auth_users
  ADD COLUMN instance_admin boolean DEFAULT false,
  ADD COLUMN last_login_at timestamptz,
  ADD COLUMN avatar bytea,
  ADD COLUMN avatar_updated_at timestamptz;
-- Administrators could already manage accounts and sign-in. They keep that.
UPDATE auth_users SET instance_admin=(role='ADMIN');

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION create_primary_auth_user() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO auth_users(id,owner_id,username,display_name,role,is_primary,instance_admin)
  VALUES(NEW.id,NEW.id,CASE WHEN EXISTS(SELECT 1 FROM auth_users WHERE username='owner')
    THEN 'owner-'||NEW.id::text ELSE 'owner' END,'Garden owner','ADMIN',true,true);
  RETURN NEW;
END $$;
-- +goose StatementEnd

-- One-time links. Only a hash is kept, and backups leave them out.
CREATE TABLE garden_invites (
  id uuid PRIMARY KEY,
  owner_id uuid NOT NULL REFERENCES owner(id) ON DELETE CASCADE,
  role text NOT NULL CHECK (role IN ('ADMIN','MEMBER')),
  token_hash text NOT NULL UNIQUE,
  created_by uuid NOT NULL REFERENCES auth_users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL,
  used_at timestamptz
);
CREATE INDEX garden_invites_owner_idx ON garden_invites(owner_id);
ALTER TABLE oidc_attempts ADD COLUMN invite_id uuid REFERENCES garden_invites(id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE oidc_attempts DROP COLUMN invite_id;
DROP TABLE garden_invites;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION create_primary_auth_user() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO auth_users(id,owner_id,username,display_name,role,is_primary)
  VALUES(NEW.id,NEW.id,CASE WHEN EXISTS(SELECT 1 FROM auth_users WHERE username='owner')
    THEN 'owner-'||NEW.id::text ELSE 'owner' END,'Garden owner','ADMIN',true);
  RETURN NEW;
END $$;
-- +goose StatementEnd
ALTER TABLE auth_users DROP COLUMN instance_admin, DROP COLUMN last_login_at,
  DROP COLUMN avatar, DROP COLUMN avatar_updated_at;
