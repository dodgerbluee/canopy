# Outside assistants (MCP)

Canopy exposes named MCP tools for garden records, garden watch, future planting plans, photos, care, knowledge, purchases, AI runs, notifications and reviewed changes. The endpoint is disabled by default. Enable it locally with these API process environment settings:

```sh
CANOPY_MCP_ENABLED=true
CANOPY_MCP_PUBLIC_URL=http://localhost:8080/mcp
CANOPY_MCP_ALLOWED_HOSTS=localhost:8080,127.0.0.1:8080,host.docker.internal:8080
```

Create a connection in **Settings → Agent connections**. Choose permissions, optional plant restrictions and an expiry. Tokens are shown once, stored only as hashes on the server, and independently revocable. Agent credentials are separate from the app password and Strata/provider keys. Normal record reads and logging do not invoke the configured AI model.

Direct watering/rain/observation logging uses saved permissions. Identity, historical, financial, care-schedule and export changes create immutable proposals for owner approval. Agents cannot approve themselves. Retries reuse `operation_id`; authorization and record revisions are checked again when a proposal is applied. Rain is area context, unmeasured watering stays unmeasured, and photo attachment prefers original capture metadata.

See [assistant setup and tested compatibility](../../examples/agents/README.md) for Hermes HTTP/stdio, Grok Bot considerations, the client-host photo upload helper and limitations. Native Hermes/Grok account onboarding has not been exercised; pinned SDK HTTP/stdio paths, the actual queued worker and local owner UI are tested. The prepared [HTTPS proxy example](../../examples/agents/Caddyfile.example) exposes only agent routes. Production requires an HTTPS public URL and explicit host allowlist. No public tunnel or external account is enabled automatically.

Authenticated byte routes are `PUT /agent/uploads/{assetID}` and `GET /agent/exports/{id}/download`; they use the agent bearer credential. Backups preserve grant history but revoke copied credentials on restore. User exports exclude credential verifiers and operation receipts. `contracts/mcp/v1/tools.json` is authoritative; `make gen` regenerates its embedded catalog.
