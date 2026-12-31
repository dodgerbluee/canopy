# ADR-0014: Where the container differs from the house standard

Date: 2026-12-31
Status: Accepted when the pull request that adds it is merged

## Context

The house standard for these apps asks for a small Alpine image that listens on
8080, keeps everything in `/data` and answers its health check on `/healthz`.
Canopy was already published with other choices, and people run it with their own compose files,
volumes and proxies.

## Decisions

1. **Port 80 inside the container.** Compose files and proxies map to `:80`.
   Listening on 8080 instead would cut them off at the next pull. The Compose file
   publishes 7080, so nothing needs a low port on the host.
2. **Files stay in `/var/lib/canopy`.** Existing volumes are mounted there. With
   another path the app would start without its photos and keys. `/data` holds only
   Caddy's own certificates.
3. **The health check asks `/readyz`.** It also checks the database, which
   `/healthz` does not, and it runs through the bundled web server, so "healthy"
   means people can use the app. `/healthz` stays available.
4. **Ubuntu 24.04 as the base.** Photos and receipts need libvips with HEIF,
   Tesseract, Poppler and `pg_dump` 17. The image was built and tested
   with Ubuntu's packages, and its limits on those tools use `prlimit`. Moving to
   Alpine means testing every photo and receipt format again.

## Consequences

The image is larger than the standard asks for. An audit should treat these four
as settled. Changing 1 or 2 needs a release that accepts both the old and the new
value for a while.
