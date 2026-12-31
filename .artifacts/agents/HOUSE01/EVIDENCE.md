# HOUSE01 — House standard

Status: implemented and checked locally. Reviewed once at a4e4294; its findings are fixed below. Not accepted yet.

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

## Sign-in limits

An earlier version of this file said that one address was stopped after ten tries whatever `X-Forwarded-For` it sent. That was wrong for clients on a private address: the web server believed them, so each made-up address got its own count. A review found it. The runs below replace that claim. "Before" is commit a4e4294. Both images ran with 1 GB of memory and an empty database, and the client was another container on the same private network.

| Test | Before | After |
|---|---|---|
| 12 guesses at one account, each with its own `X-Forwarded-For` | 10 × 401, 2 × 429 | 10 × 401, 2 × 429 |
| 10,100 junk requests from made-up addresses, then 12 more guesses | 10 × 401, 2 × 429: the count was lost | 12 × 429 |
| 60 sign-ins at once for unknown accounts | 2 × 401, 58 × 502, killed for memory | 60 × 401, no restart, 609 MB at most |

- One address that tries many different accounts is not stopped unless a trusted proxy names it; each account then gets 3 guesses instead of 10. This is deliberate: behind a proxy nobody has named, everyone shares that address.
- Behind a separate HTTPS proxy, `CANOPY_TRUSTED_PROXY` empty: one person used up an account and the address; another person then signed in with a secure cookie. A page from another site, or from `http://`, got 403.
- The same with the proxy's address set: the first device got 429 for every account, the other device signed in.
- `CANOPY_TRUSTED_PROXY=traefik` (not an address): a message in the log, and the app started.
- `scripts/release/smoke.py` now checks the address the bundled web server reports for made-up headers, and that a junk flood does not reset an account's count.

## Upgrades that fail or take long

- v1.2.0 to this build with migration 30 made to fail: 7 starts, database at migration 29, one copy, still holding migration 24. After the cause was removed the upgrade finished and the copy was kept.
- A copy that took 230 seconds: `starting` throughout, then `healthy` at 240 seconds; never `unhealthy`.
- A table locked by another session: the copy gave up after 30 seconds, the log said so, and the upgrade went on.

## Exports, single sign-on test, recovery, on the running image

- A member asking for an admin's export by its ID: 403 from both the query and the download. The admin: `READY` and 200.
- Twelve single sign-on tests in a row: ten answers, then 429.
- `admin owner recover` with 5 characters: refused, exit 1. With 12: done.

## Connecting single sign-on with the current password

- The built image with a small test provider, at 390 and 1280 pixels, light and dark: connecting and disconnecting refused an empty and a wrong password and worked with the right one; too many tries gave the waiting message; a connected account signed in; someone joined by invite. No page errors, Axe violations or sideways scrolling. Screenshots were looked at.
- An account without a password saw advice instead of the forms, and could still change its name. `admin owner recover --username` gave an instance admin without a password one, and their connection stayed.
- Go tests: a started connection cannot be finished after a new password, a changed role or a disabled account.

## Confirming instance admins and password resets

- `POST /api/auth/users` and `PUT /api/auth/users/{id}` are the only requests that make an instance admin or set someone else's password. Each was tried through HTTP with a missing, empty, wrong and someone else's password, with the right one, by an admin without a password, and past the limit. After every refusal the accounts, password hashes and sessions were identical.
- A refused request never reaches the hashing of the new password. The check is repeated inside the transaction.
- Replacing your own password there asks too. Otherwise an open session could choose the password it is then asked for.
- Invites give a garden role only, so they do not ask. A test sends `instanceAdmin` and an unknown role to both invite requests and gets 400.
- Adding a provider, changing its address, client ID or secret, and turning it on were tried the same way. Renaming it, letting people join and turning it off do not ask. Auto-join gives a user account, never instance admin.
- No request in the web app imports or restores accounts. Restoring is the container command.
- The limit on confirmations counted per account, so a stolen session could use up its owner's tries. It now counts per session. A test uses up one session on every request that asks, and another session of the same person still gets through.
- An account without a password got 403 through HTTP for a new username, a new email, connecting, disconnecting and deleting itself, with an empty password and with its old one.
- The built image at 390 and 1280 pixels, light and dark: adding an instance admin, making one and resetting a password each refused a wrong password, kept the form, and worked with the right one. An ordinary account and a demotion did not ask. An admin without a password saw who can set one. Too many tries gave the waiting message. Adding a provider, giving it a new address and turning it on asked in the same way; renaming it and turning it off did not. No page errors, Axe violations or sideways scrolling.

## Not tested

- A real identity provider, model, Home Assistant, gateway or phone. AMD64 was not built here.
- The version in a published image. The publishing workflow on main passes `VERSION`; the first release after this change will show it.
