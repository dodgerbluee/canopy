-- +goose Up
-- What to ask the provider for, separated by commas. The default is what Canopy
-- asked for before this could be chosen, so nothing changes for a saved provider.
ALTER TABLE oidc_connections ADD COLUMN scopes text NOT NULL DEFAULT 'openid,profile,email';

-- +goose Down
ALTER TABLE oidc_connections DROP COLUMN scopes;
