-- +goose Up
-- Any number of sign-in providers, and for each person one connection to each.
-- Removing a provider removes its connections and everything half-finished.
ALTER TABLE oidc_connections
  ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid(),
  ADD COLUMN identifier text NOT NULL DEFAULT 'sso',
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE oidc_connections
  ALTER COLUMN identifier DROP DEFAULT,
  DROP CONSTRAINT oidc_connections_pkey,
  ADD PRIMARY KEY (id),
  ADD CONSTRAINT oidc_connections_identifier UNIQUE (owner_id,identifier);
CREATE UNIQUE INDEX oidc_connections_name ON oidc_connections(owner_id,lower(display_name));

-- Dates of older connections are not known. Connections whose provider is gone,
-- or has another address now, could not sign anyone in and are dropped.
ALTER TABLE oidc_identities
  ADD COLUMN provider_id uuid REFERENCES oidc_connections(id) ON DELETE CASCADE,
  ADD COLUMN connected_at timestamptz,
  ADD COLUMN last_used_at timestamptz;
UPDATE oidc_identities i SET provider_id=p.id FROM auth_users u,oidc_connections p
WHERE u.id=i.user_id AND p.owner_id=u.owner_id AND p.issuer=i.issuer;
DELETE FROM oidc_identities WHERE provider_id IS NULL;
ALTER TABLE oidc_identities
  ALTER COLUMN provider_id SET NOT NULL,
  DROP CONSTRAINT oidc_identities_pkey,
  DROP CONSTRAINT oidc_identities_user_id_issuer_key,
  ADD PRIMARY KEY (provider_id,issuer,subject),
  ADD CONSTRAINT oidc_identities_user_provider UNIQUE (user_id,provider_id);

-- These last minutes. Whoever was halfway starts again.
DELETE FROM oidc_attempts;
DELETE FROM oidc_pending_links;
ALTER TABLE oidc_attempts
  ADD COLUMN provider_id uuid NOT NULL REFERENCES oidc_connections(id) ON DELETE CASCADE;
ALTER TABLE oidc_pending_links
  ADD COLUMN provider_id uuid NOT NULL REFERENCES oidc_connections(id) ON DELETE CASCADE,
  DROP CONSTRAINT oidc_pending_links_issuer_subject_key,
  ADD CONSTRAINT oidc_pending_links_subject UNIQUE (provider_id,subject);

-- +goose Down
-- Only one provider fits: the one added first stays.
DELETE FROM oidc_attempts;
DELETE FROM oidc_pending_links;
DELETE FROM oidc_connections p USING oidc_connections q
WHERE q.owner_id=p.owner_id AND (q.created_at,q.id)<(p.created_at,p.id);
ALTER TABLE oidc_pending_links DROP COLUMN provider_id,
  ADD CONSTRAINT oidc_pending_links_issuer_subject_key UNIQUE (issuer,subject);
ALTER TABLE oidc_attempts DROP COLUMN provider_id;
ALTER TABLE oidc_identities DROP COLUMN provider_id, DROP COLUMN connected_at, DROP COLUMN last_used_at,
  ADD PRIMARY KEY (issuer,subject),
  ADD CONSTRAINT oidc_identities_user_id_issuer_key UNIQUE (user_id,issuer);
DROP INDEX oidc_connections_name;
ALTER TABLE oidc_connections DROP COLUMN id, DROP COLUMN identifier, DROP COLUMN created_at,
  ADD PRIMARY KEY (owner_id);
