# HOUSE01 — House standard

Status: implemented and checked locally. Not reviewed or accepted yet.

## Checks run

- `go test -p 2 ./... -count=1` against PostgreSQL 17: every package passed. `go vet ./...` and gofmt: clean.
- Angular: 79 files, 653 tests passed. Production build passed.
- `make gen-check plan-validate boundary`, `make dispatch-check TASK=HOUSE01`, contract validation and TypeScript check, `make test-ai-eval`, release script tests: passed.
- `playwright.e2e.config.ts` with the real API, worker, simulated model and simulated Home Assistant: 18 passed. The run used its own database, ports and container names, and no real weather service.
- `playwright.accounts.config.ts` on an empty install of the built image: 1 passed.
- `playwright.config.ts` (visual and Axe): 69 passed.
- A browser walk of the built image at 390 and 1280 pixels, light and dark: sign-in, Today, every Settings and Admin tab, old addresses, version link, unsaved-changes warning, focus return, reload on a settings page, adding a user and a plant, editing, deleting an account, export download. No page errors, Axe violations or sideways scrolling. Screenshots were looked at.
- `scripts/release/smoke.py` on the built image: passed.

## Upgrades

- From the published v1.2.0 image (migration 24) and from main (migration 29), each with its volume changed to belong to root first: healthy, same row counts, the old session cookie still signed in, all four processes running as user 10001, one database copy written with mode 0600. A restart wrote no second copy.
- The copy taken from v1.2.0 was restored with the documented command into an empty database. v1.2.0 started on it and signed in.
- The build of main before this change starts and signs in on a database at migration 30.
- The install and backup commands in the README were run as written, with only the image name and port changed.

## Sign-in limits, through the bundled web server from a private peer

- One account from eleven addresses: ten refusals, then 429. Another account from another address at that moment: still 401, not 429.
- One address with eleven accounts and forged `X-Forwarded-For` and `X-Canopy-Client-IP` values: ten refusals, then 429.

## Not tested

- A real identity provider, model, Home Assistant, gateway or phone. AMD64 was not built here.
- The version in a published image. The publishing workflow on main passes `VERSION`; the first release after this change will show it.
