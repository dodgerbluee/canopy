# AIW01 — Garden watch

Status: PLANNED. Implemented on a local branch; exact-source GitHub CI has not run.

### AIW01 — Garden watch: soil sensors, weather, photo checks and briefs

Depends: FIX09.

Own: `server/db/migrations/00025_garden_watch.sql`, `server/db/queries/`, `server/db/generated/` (generator only), `server/internal/`, `server/cmd/`, `server/gqlgen.yml`, `contracts/graphql/`, `contracts/operations/`, `contracts/mcp/v1/tools.json`, `contracts/generated/` (generator only), `web/src/`, `web/public/`, `web/e2e/`, `web/playwright.e2e.config.ts`, `scripts/`, `Makefile`, `.github/workflows/ci.yml`, `examples/agents/README.md`, `README.md`, `docs/`, `.artifacts/agents/AIW01/`. Integrator owns graph/ledger. Generated code remains generator-only.

Acceptance: Soil probes arrive from Home Assistant or an Ecowitt gateway, are placed on a plant or bed, and keep bounded history. Deterministic rules turn probes, rain, evaporation, container and season into a per-plant watering outlook and warnings that work with no model. A vision-language model (written for Qwen4 through any OpenAI-compatible server) checks new photos against earlier ones and writes one cited daily brief; uncited claims are dropped and a brief never hides an urgent measured warning. Automatic model use defaults on only for deployment-local models; hosted use is opt-in and shares the monthly ceiling. Chat keeps a conversation and shows validated sources. Credentials are encrypted, write-only and excluded from exports. Home Assistant can read Canopy's advice with a read-only key; agents can read it through `garden_watch`. Today, a Garden watch page, plant pages and Settings expose it on desktop and phone in both themes. No physical probe, live Home Assistant or live Qwen4 result is claimed.

Verify: Engine table tests; real PG17 HTTP tests for sync, ingest, scopes, isolation, limits and token rotation against simulated services; migration and portability tests; Angular units and build; browser journey with the real API, worker, simulated Home Assistant and model; Axe; full Go regression, generation, lint, plan and boundary checks.
