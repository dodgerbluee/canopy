# Deploy Canopy

The application is one image: `ghcr.io/dodgerbluee/canopy`. It includes the
frontend, API, worker, migrations and existing photo/receipt tools. Compose runs
two services: Canopy and PostgreSQL. No Docker socket or host-directory mounts
are required. Photo processing and receipt OCR run inside the app container.

## Portainer / Docker Compose

Use `deploy/compose.yaml` in a Docker Standalone stack. Set:

- `POSTGRES_PASSWORD`: a hex password (`openssl rand -hex 32`).
- `CANOPY_INITIAL_PASSWORD`: the login password to create on a new installation.
- `CANOPY_PUBLIC_URL`: your browser/agent URL, such as `http://192.168.1.10:7080`.

The app is available on port 7080. The initial password creates the first owner;
it never resets an existing owner. Existing data and the AI encryption key stay
in the persistent application volume. Database data has its own volume.
The default configuration matches the local application: HTTP and a database
reachable only on the Docker network. No database port is published.

For an HTTPS reverse proxy, set `CANOPY_PUBLIC_URL=https://your-hostname`.
Secure cookies are enabled for that URL. The proxy must keep the `Host` header and
send `X-Forwarded-Proto`, as most do. Direct public HTTP exposure is not intended.

Also set `CANOPY_TRUSTED_PROXY` to the address the proxy connects from, such as
`172.20.0.5`; a range such as `172.20.0.0/24` and several entries separated by commas work too.
List only the proxy: whatever is listed may say who a request comes from.

| | Not set | Set |
| --- | --- | --- |
| Wrong passwords for one account | 10 in 15 minutes | 100 in 15 minutes, from all devices together |
| After 10 sign-in attempts from one address | Everyone may share it, so nobody is shut out; each account gets 3 wrong passwords instead of 10 | That device waits; others are not affected |
| From a browser that signed in to the account before | 10 wrong passwords in 15 minutes, counted apart | The same |
| Invite links and starting single sign-on | Not limited by address | 10 in 15 minutes for each device |

Signing in clears the account's count. `CANOPY_LOGIN_LIMIT` changes the 10, and the 100 with it.
A browser is remembered for 90 days in a signed cookie that only changes which count applies, so
somebody guessing at an account cannot keep its owner out. Without a trusted proxy they can still
keep out a browser the account has never used, which is one more reason to set it. A new password,
another role, disabling the account or an admin disconnecting it from a provider forgets its browsers. An IPv6 network (/64) counts as one address.
Requests without a username count against the first account, which they sign in to.

The existing production configuration remains available for
operators supplying their own TLS database and HTTPS setup.

The published Canopy image is public; registry credentials are not required.
For private forks, configure GHCR credentials with package-read permission in
Portainer or run `docker login ghcr.io` before pulling with Compose.

```sh
# In the folder holding deploy/compose.yaml and deploy/.env.example:
cp .env.example .env
# Fill the passwords and public URL.
docker compose pull
docker compose up -d
```

For a source build, set `CANOPY_VERSION=local` in `.env` and build that tag:

```sh
docker build -t ghcr.io/dodgerbluee/canopy:local .
```

A source build calls itself “Version dev” in the account menu. To give it a number, add
`--build-arg VERSION=1.4.0`; anything that is not a release number shows as `dev`.

## Settings

Everything here is optional; the Compose file sets what a normal install needs. AI connections, sensors, email, Pl@ntNet and garden location are set in the app.

| Variable | Default | Purpose |
| --- | --- | --- |
| `DATABASE_URL` | set by Compose | PostgreSQL connection |
| `CANOPY_PUBLIC_URL` | `http://localhost:7080` | Address people and agents use; `https` turns on secure cookies |
| `CANOPY_INITIAL_PASSWORD` | empty | Creates the first owner; empty shows the setup screen |
| `CANOPY_TRUSTED_PROXY` | empty: trust none | Address or range of your reverse proxy, so sign-in limits can tell devices apart |
| `CANOPY_LOGIN_LIMIT` | `10` | Wrong passwords in 15 minutes for one account, and attempts from one device. See the table above |
| `CANOPY_STORAGE_ROOT` | the data volume | Photos, receipts and private keys |
| `CANOPY_AI_CREDENTIALS_KEY_FILE` | `.private/ai-credentials.key` in storage | Encrypts saved model keys, the Home Assistant token, the email password and the Pl@ntNet key |
| `CANOPY_QUOTA_BYTES` | 10 GiB | Media storage per garden |
| `CANOPY_AI_LOCAL_TIMEOUT` | `5m` | Longest one request to a model on your own network may take |
| `CANOPY_AI_LOCAL_CONTEXT_TOKENS` | `32768` | Context your local model server is set to; evidence is trimmed to fit |
| `CANOPY_AI_DAILY_RUN_LIMIT` | `30` | Reviews and receipt reads you start, per day |
| `CANOPY_AI_MONTH_CEILING_MICRO_USD` | `5000000` ($5) | Monthly limit for hosted models, garden watch included |
| `CANOPY_AI_ATTEMPT_COST_MICRO_USD` | `4000` | Cost assumed per hosted request |
| `CANOPY_WEATHER_BASE_URL` | Open-Meteo | Forecast service |
| `CANOPY_MCP_ENABLED` | see [MCP](#mcp-and-operator-tools) | Tools for outside assistants |
| `CANOPY_MCP_ALLOWED_HOSTS` | local hosts | Host names the MCP address accepts |
| `CANOPY_SMTP_HOST`, `_PORT`, `_USERNAME`, `_PASSWORD`, `_FROM`, `_TO` | off | Email for reminders, until an admin saves it in Settings → Integrations |
| `CANOPY_PLANTNET_API_KEY` | off | Plant names from photos, until an admin saves a key in Settings → Integrations |
| `CANOPY_UPGRADE_WITHOUT_COPY` | off | `1` upgrades without [copying the database first](#updates-and-releases) |
| `CANOPY_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

A default model can also come from the environment; see [AI connections](ai-and-knowledge.md). To reach Home Assistant or a model on another machine, the Canopy container needs a network route to it. `localhost` inside the container is the container itself, so use the machine's LAN address.

## Photo processing

Starting with v1.1.2, libvips, HEIF decoding, Tesseract and Poppler run as
unprivileged subprocesses inside the Canopy container. The worker invokes only
these installed tools using direct arguments, with no shell or inherited database
or provider credentials. Each command has address-space, CPU, file-size and
open-file limits, capped captured output and a wall-clock timeout that kills its
process group. The photo pixel budget, metadata stripping and capture-date
handling remain unchanged. Temporary job directories are removed after use.

These subprocesses share the worker's UID and container filesystem/network;
they are not separate security sandboxes. Keep Canopy and codec packages updated.
The app has no access to the Docker daemon. The optional legacy Docker adapter
is reserved for development harnesses, not the published Compose deployment.

When upgrading from v1.1.0, remove the Docker socket and host work-directory
mounts, along with `TMPDIR`/`CANOPY_WORK_DIR` overrides. Keep both named data
volumes. No database or media migration is required.

## MCP and operator tools

MCP is at `CANOPY_PUBLIC_URL/mcp`. Create its scoped credential under Settings →
Integrations. AI connections are configured there too; no provider keys
or personal garden records are baked into the image.

The existing operator CLI is included. In the Canopy container's console:

```sh
/usr/local/bin/admin owner create --workspace 'My garden' --timezone America/Chicago --currency USD
```

That prompts for a password if you did not use initial-password setup. The same
CLI supports owner recovery and encrypted backups/restores. Run it without
arguments for usage. This deployment starts a fresh garden; moving your local
one requires backup/restore, not mounting unrelated development files.

## Updates and releases

`CANOPY_VERSION=latest` follows releases; a number such as `1.2.0` pins one. To
upgrade, run `docker compose pull && docker compose up -d`. The API, worker and
frontend always move together. The account menu shows which version is running.

Migrations run before startup. When an upgrade is about to change the database,
Canopy first writes a copy to `backups/before-upgrade-from-v<migration>-<time>.dump` in
the application volume. The number is the version the copy holds. If the upgrade
fails, restarting does not replace that copy: while it keeps failing, Canopy adds
at most one more a day and removes none. Once an upgrade succeeds, it keeps the
newest three and the one that upgrade started from. The container shows as
`starting` while a large database is copied. Canopy reads the copy back to check it. The copy holds the database
only, not photos or keys.

If no good copy can be made, Canopy does not upgrade or start, and the log says why: the
disk is full, PostgreSQL is newer than the bundled client (17), or another program locks a
table for more than 30 seconds. Solve that and start it again. With a backup of your own you can
skip the copy instead: set `CANOPY_UPGRADE_WITHOUT_COPY=1`, start Canopy, and remove
it again afterwards. In a Compose file of your own, add it under `environment`. Pinning
`CANOPY_VERSION` to the release you had also gets you running again.

Migrations only go forward: to go back, stop Canopy,
restore the copy into an empty database and start the older version.

```sh
docker compose stop canopy
docker compose run --rm --no-deps --entrypoint sh canopy -c 'ls /var/lib/canopy/backups'
docker compose exec postgres sh -c 'dropdb -U canopy --force canopy && createdb -U canopy canopy'
docker compose run --rm --no-deps -T --entrypoint sh canopy -c \
  'pg_restore --no-owner -d "$DATABASE_URL" /var/lib/canopy/backups/FILE.dump'
```

The container starts as root only to hand its own files to user 10001, then drops
root before Canopy runs. Volumes made by earlier versions need no change. In the
storage folder that means the folder itself (unless user 10001 can already write in it),
photos and receipts, and Canopy's files in `keys`, `.private`, `.staged`, `exports` and
`backups`, and only where root owns them. Nothing else there is changed.

Give the database a folder of its own, next to Canopy's and not inside it. If you
mount folders from the host, use for example `canopy/files` for `/var/lib/canopy` and
`canopy/db` for PostgreSQL, and keep the Compose file and `.env` beside them.

A child-process failure stops the bundled app so Docker restarts the whole
unit. Existing owner credentials are retained across restarts and recreation.

Main/master builds publish development tags. Version tags publish AMD64/ARM64
images, a deployment bundle, digest manifest and checksums. Manual promotion
retags the tested image digest as `latest`; it never rebuilds it. Configure
GitHub's production environment reviewers if promotion needs approval.

The release smoke test uses only a disposable two-service stack. It verifies
initial setup, login, SPA routes, MCP authentication, queued original-photo
processing, capture date, private previews and recovery from a worker exit.
No live development garden is used.

## First-time setup and users

Leave `CANOPY_INITIAL_PASSWORD` empty to create your first account in the browser.
An empty installation opens the setup screen: choose your username,
password (at least 10 characters), garden name, timezone and currency. Setup
creates one administrator and closes automatically. Local public registration
is unavailable afterward; everyone else joins by invite.

There are three levels of access:

| | May |
|---|---|
| **User** | See and update everything in the garden: plants, photos, care, plans, purchases |
| **Admin** (of the garden) | Also invite people, change roles, and rename the garden, and set up AI, soil sensors and agents |
| **Instance admin** | Also open **Admin**: every account, single sign-on and the server log |

The first account is both kinds of admin. Upgrading makes existing administrators
instance admins, so nobody loses access; take it away under Admin → Users where
it is not needed. Canopy always keeps at least one active admin of each kind.

**Invites.** Settings → People → Invite someone creates a link that works once,
for seven days. The person chooses their own username and password, or uses single
sign-on. A link is shown only when it is created, and stops working if the admin
who made it loses that role.

**Accounts.** Everyone changes their own name, email, picture and password in
Settings → Account. The email is optional and only for people to read: nobody
signs in with it. In Settings → Your data, everyone but the first account can delete
their own account, and garden admins can export the garden as JSON, CSV and images.
An export is a copy to keep, not a backup that can be restored. Instance admins can also add an account with a first password, reset
passwords, disable and delete under Admin → Users. Disabling an account,
resetting its password or changing its role signs it out everywhere. Deleting one keeps what the person
recorded in the garden. The original account starts with username `owner`;
password-only API clients keep working. If every admin is locked out,
`admin owner recover` restores the original account's access, including both admin
roles, with a new password of at least 10 characters. `admin owner recover --username NAME` sets a new password for another
account and enables it again.

Making someone an instance admin, adding one, or setting a new password for an account
that exists asks for your own current password. An instance admin without a password
cannot do these until another one, or `admin owner recover --username NAME`, sets it.
Invites never give instance admin.

The same goes for adding a sign-in provider, changing its address, client ID or secret,
and turning it on. Renaming it, turning it off and choosing who may join do not ask.
Each session gets 10 tries at the current password in 15 minutes.

**Logs.** Admin → Logs shows the newest 500 messages from the web server since it
started. The background worker's messages are only in its container log.

### OIDC sign-in

Set `CANOPY_PUBLIC_URL` to the HTTPS address users visit. The provider needs HTTPS
too (localhost HTTP works for development). In Admin → Sign-in → Add provider, register
the shown callback address with your provider (it is the same for all of them), then
enter its exact issuer URL (without `/.well-known/openid-configuration`), client ID and
client secret. Use a confidential
authorization-code web client with PKCE S256. Canopy asks for the `openid profile email`
scopes unless you change them. No extra container is required.
Authentik, Authelia, Keycloak and other standards-compatible providers can use
this generic connection; provider-specific live credentials are not included.

**Test** checks the address, client ID and client secret, saved or not, and says what is
wrong. It does not check the callback address: use “Connect” on your own account for
that. Enabling the connection shows its button
on the login page. Password login remains available.

You can add any number of providers, each with its own name, and a person can connect
several. Connections belong to one provider at its current address: the same person at two
providers is connected twice, and after a new address everyone connects again with their
password. **Remove** deletes everyone's connection to that provider, and adding it again
connects nobody; accounts, passwords and open sessions stay. To pause a provider, turn it
off in Edit instead. An admin without a password cannot remove or turn off the only
provider they can sign in with.

Upgrading from a version with one provider keeps it, its secret and everyone connected to
it. Connections left behind by a provider that was removed earlier are deleted.

Nobody is linked by a matching name or email alone. When someone signs in with SSO
for the first time and their username already exists here, Canopy shows **Connect your
account** and asks for that account's password. The right one connects the two and signs
them in; from then on SSO just works. They have 10 minutes, in the same browser, and tries
count against the normal sign-in limit. If that account is disabled, has no password or is
connected to another SSO account, Canopy says so and to ask an admin. It never makes a
second account for a username that is taken. People can also connect SSO under
Settings → Account.

**Create accounts** gives new SSO identities User access only. Enabling it admits
everyone authorized for this client by your provider, so restrict the application's
audience there.

Connecting and disconnecting take the current password, and so do changing a username
or email and deleting your own account. A connection someone started ends if their
password or role changes, or their account is disabled, before they finish it.

An instance admin can disconnect someone else under Admin → Users, if that person has a
password, from one provider at a time. It signs them out everywhere, and they can
connect again with their password.

An account that only signs in with SSO has no password to confirm these with, so it
cannot make them. Its owner can still change their name and picture. An instance
admin sets a password for them under Admin → Users. An instance admin in that
position asks another instance admin, or the operator runs this in the Canopy container:

```sh
/usr/local/bin/admin owner recover --username NAME
```

The username is under Settings → Account. This signs that person out everywhere;
their SSO sign-in keeps working.

Client secrets are encrypted using `keys/oidc.key` in the application storage
volume. Preserve that file alongside your database and media when migrating.
The operator backup includes user records, encrypted connection settings and
identity links; login sessions and pending SSO attempts are excluded. Restore
disables SSO until the public URL/key are verified and an administrator enables
it again. Re-enter the client secret if the encryption key was not transferred.

### Re-register an existing garden after migration

An operator can prepare a one-time registration handover without moving or
recreating the garden's records:

```sh
admin owner handover --url https://your-canopy-host --output /private/registration.url
```

Run this against the migrated installation after making a consistent database
and complete storage backup. The private output file contains a one-use link,
valid for 24 hours. Open it locally for the owner; never place it in a public
log or shared source repository. The link uses a URL fragment and exchanges for
an HttpOnly SameSite cookie, then clears the fragment before registration.

Preparing handover disables existing browser accounts, revokes sessions, deletes
unused invites and turns off previous OIDC sign-in. The registration keeps the existing primary
account, garden owner/workspace IDs and all related items; it changes the login
credentials to the username/password the owner chooses. Existing garden name,
timezone and currency remain unchanged. The old primary SSO link is removed;
the owner can reconnect OIDC afterward. The capability is consumed atomically.
No public signup or unprotected claim is opened on an existing installation.

Operator `admin owner recover` cancels pending handover links and restores local
owner access if the handover needs to be abandoned. Preserve the original
