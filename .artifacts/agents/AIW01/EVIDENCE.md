# AIW01 — Garden watch: soil sensors, weather, photo checks and briefs

Status: everything below is on `main` once this commit is pushed. Not ACCEPTED.

## Weather pictures and rounds first (2026-12-30)

Cloud cover and weather code from Open-Meteo (migration 29), an icon per day, the next rain on the weather card, and Rounds in the middle of the phone bar. Rounds leaves watering to working soil sensors.

- `go test ./... -p 2 -count=1` with PostgreSQL 17: passed. Angular unit tests in one run: 646 passed.
- `make test-e2e`: 18 passed. `make test-visual`: 69 passed. `accounts` browser suite, `make lint` and the boundary check: passed.
- axe on Today, Rounds and Garden, two widths, light and dark: no violations.
- Not run: the browser specs `rain`, `planning` and `planning-integrations`.

## Settings, admin, people and one set of controls (2026-12-30)

Adds instance admins, invites, avatars, Admin (users, sign-in, logs), the account menu and shared buttons, tabs, forms and rows on every page. Migration 28.

- `go test ./... -p 2 -count=1` with PostgreSQL 17: passed. At full parallelism three packages (care, collection, insights) had failed with "out of shared memory" from PostgreSQL.
- Angular unit tests in three shards, one after another: 625 passed (136 + 330 + 159).
- `make test-e2e`: 18 of 18 passed in one run (`e2e-full.log`), including axe checks.
- `accounts` browser suite on an empty installation (setup, photo, invite, roles, admin, what a user may not do): passed. Screenshots in `accounts/`.
- `make test-visual`: 69 passed (`visual.log`). `make lint` and the boundary check: passed.
- An independent agent reviewed screenshots, code and the running demo against Trajectory in rounds. Round 1: 4 major, 21 minor, 9 nit. Round 2: 0, 7, 8. Round 3: 0, 3, 7. Round 4: 2, 3, 4. Round 5: 0, 5, 4. Round 6: 0, 0, 2, both fixed afterwards; axe found nothing on 11 surfaces in light and dark at two widths.
- Round 4 found forms that reported success when the server returned an error without a payload. All GraphQL forms now treat that as a failure (`unanswered.ts`).
- Single sign-on was tested against a simulated provider only.
- Not run: `make gen-check` (needs a commit), GitHub CI, and the browser specs `rain`, `planning` and `planning-integrations`, which need separate deployments.

## Guided redesign (2026-12-29, web and docs only)

- Angular unit tests in three shards: 583 passed (134 + 290 + 159), run one after another. Two parallel runs before it had timeouts in form and planning specs, which passed here unchanged (`web-unit.log`).
- `make test-e2e`: 18 of 18 passed in one run (`e2e-full.log`).
- `make test-visual`: 69 passed (`visual.log`). `make lint` and `make plan-validate boundary`: passed.
- Rerun 2026-12-30 with the same totals after restoring the original Canopy logo and icons; the open palm mark is now used only for the assistant.
- Not run: `make gen-check` (needs a commit), Go tests and `make test-ai-eval` (no server change), GitHub CI, and the edited browser specs `accounts`, `rain`, `planning` and `planning-integrations`, which need separate deployments.

## Earlier work: executed verification (2026-12-29, then-uncommitted tree on `feature/ai-garden-intelligence`)

- `go test ./... -count=1` with PostgreSQL 17: 30 packages passed (`go-full.log`).
- Angular unit tests in two shards: 597 passed (237 + 360) .
- `make test-e2e`: 18 of 18 passed in one run.
- `make test-visual`: 69 passed.
- `make lint`, `make plan-validate boundary`: passed.
- The web logs of this earlier run have been replaced by those of the redesign.
- `make test-ai-eval`: passed. The garden replies are hand-written in the formats Qwen models use, not recordings.

All of the above ran in one sequence on the final code, with no source change afterwards.

## Earlier failures

- A Go run failed when the host disk filled and PostgreSQL crashed. The next run failed two context tests; plant contexts are now current even when the application clock is slightly ahead of the database.
- Web shards run beside the Go suite had timing failures; they passed when run alone.

## Not verified

- Any real Qwen4 server, Home Assistant or WH51 probe. All were simulated.
- `make gen-check` was still to be run when this was written: it needs the change to be committed first.
- GitHub CI.
