# AIW01 — Garden watch: soil sensors, weather, photo checks and briefs

Status: implemented and verified locally. GitHub CI pending at the time of writing. Not ACCEPTED.

## Executed verification (2026-12-29, uncommitted tree on `feature/ai-garden-intelligence`)

- `go test ./... -count=1` with PostgreSQL 17: 30 packages passed (`go-full.log`).
- Angular unit tests in two shards: 597 passed (237 + 360) (`web-unit.log`).
- `make test-e2e`: 18 of 18 passed in one run (`e2e-full.log`).
- `make test-visual`: 69 passed (`visual.log`).
- `make lint`, `make plan-validate boundary`: passed (`lint.log`, `plan-boundary.log`).
- `make test-ai-eval`: passed. The garden replies are hand-written in the formats Qwen models use, not recordings.

All of the above ran in one sequence on the final code, with no source change afterwards.

## Earlier failures

- A Go run failed when the host disk filled and PostgreSQL crashed. The next run failed two context tests; plant contexts are now current even when the application clock is slightly ahead of the database.
- Web shards run beside the Go suite had timing failures; they passed when run alone.

## Not verified

- Any real Qwen4 server, Home Assistant or WH51 probe. All were simulated.
- `make gen-check` was still to be run when this was written: it needs the change to be committed first.
- GitHub CI.
