# Canopy

Canopy is a private, self-hosted garden journal that watches your plants with you. It reads new photos, soil probes and the weather together, then tells you what needs water, what to look out for, and why.

![Today in Canopy, with invented demo data: what to do first, watering advice from soil probes, and the week's weather](docs/images/today.png)

## What it does

- **Today** explains the most urgent job first and lists the rest, beside the week's weather and recent activity.
- **Plants** shows how each one is doing. **Garden** shows watering, soil, weather, photo findings and trends. **Plan** shows what is coming up.
- **New photos are checked** against the plant's earlier ones, its care history and the current season.
- **Watering advice is measured first.** A soil probe decides when there is one. Otherwise Canopy uses rain, evaporation, containers and season. The model explains the result; it never sets the numbers.
- **Ask Canopy** is on every page. It answers from your own records and shows its sources.
- Plus a journal, care plans, planting plans, purchases, and tools for outside AI assistants.

Everything works without a model. AI adds the brief, photo checks and answers.

## Install

You need Docker. Canopy is one container plus PostgreSQL, for AMD64 and ARM64. Save this as `compose.yaml`:

```yaml
services:
  canopy:
    image: ${CANOPY_IMAGE_PREFIX:-ghcr.io/dodgerbluee/canopy}:${CANOPY_VERSION:-latest}
    restart: unless-stopped
    ports:
      - "${CANOPY_PORT:-7080}:80"
    environment:
      DATABASE_URL: postgres://canopy:${POSTGRES_PASSWORD:?Set POSTGRES_PASSWORD}@postgres:5432/canopy
      CANOPY_PUBLIC_URL: ${CANOPY_PUBLIC_URL:-http://localhost:7080}
      CANOPY_INITIAL_PASSWORD: ${CANOPY_INITIAL_PASSWORD:-}
    volumes:
      - canopy-data:/var/lib/canopy
    depends_on:
      postgres:
        condition: service_healthy
    stop_grace_period: 3m

  postgres:
    image: postgres:17
    restart: unless-stopped
    environment:
      POSTGRES_DB: canopy
      POSTGRES_USER: canopy
      POSTGRES_PASSWORD: ${POSTGRES_PASSWORD}
    volumes:
      - postgres-data:/var/lib/postgresql/data
    healthcheck:
      test: [CMD-SHELL, "pg_isready -U canopy -d canopy"]
      interval: 5s
      timeout: 5s
      retries: 20

volumes:
  canopy-data:
  postgres-data:
```

Beside it, make a `.env` with a database password and the address you will open:

```sh
echo "POSTGRES_PASSWORD=$(openssl rand -hex 32)" > .env
echo "CANOPY_PUBLIC_URL=http://localhost:7080" >> .env
docker compose up -d
```

[Deployment](docs/deployment.md) covers Portainer, HTTPS, single sign-on and every setting.

## First run

Open http://localhost:7080 and create your account. There is no default password. The first account runs the garden and the installation; everyone else joins with an invite from **Settings → People**.

### Set up garden watch

1. **Location.** Settings → Garden → Garden location. Coordinates turn on the forecast, frost and heat warnings, and the rain and evaporation behind watering advice.
2. **Model.** Settings → Integrations → Add connection. Canopy is written for **Qwen4**, which reads text and images: run it with Ollama, LM Studio or vLLM, enter the server's address and choose **Find models**. Then choose it for *Garden brief* and *Photo checks*. Any OpenAI-compatible server, Anthropic or Gemini also works.
3. **Soil probes.** Settings → Integrations → Soil sensors. Connect Home Assistant with its address and a long-lived access token, pick your Ecowitt WH51 probes, and say which plant or bed each one is in.
4. **People.** Settings → People → Invite someone. Choose *User* or *Admin* and send the link; it works once, for seven days. Single sign-on, every account and the server log are under **Admin**, in the menu behind your name.

With a model on your own hardware, briefs and photo checks start by themselves. A hosted model stays off until you turn it on, and stops at a monthly spending limit.

No Home Assistant? An Ecowitt gateway can send readings straight to Canopy. Canopy can also give Home Assistant its advice for dashboards and automations. See [garden watch](docs/features/garden-watch.md).

## Backup and upgrade

Photos, receipts and keys are in the `canopy-data` volume; everything else is in `postgres-data`. Back up both:

```sh
docker compose stop canopy
docker compose exec -T postgres pg_dump -U canopy -Fc canopy > canopy.dump
docker compose run --rm --no-deps -T --entrypoint tar canopy -C /var/lib/canopy -cf - . > canopy-files.tar
docker compose start canopy
```

To upgrade:

```sh
docker compose pull && docker compose up -d
```

Canopy copies its database into `canopy-data` before an upgrade changes it. The version you run is at the bottom of the menu behind your name, and [releases](https://github.com/dodgerbluee/canopy/releases) says what changed. [Going back](docs/deployment.md#updates-and-releases) is described with the other operator tasks.

## More

| Topic | Page |
| --- | --- |
| Soil, weather, photo checks, Home Assistant | [docs/features/garden-watch.md](docs/features/garden-watch.md) |
| Installing, upgrading, settings | [docs/deployment.md](docs/deployment.md) |
| Models, receipts, regional knowledge | [docs/ai-and-knowledge.md](docs/ai-and-knowledge.md) |
| Planning future plantings | [docs/features/planning.md](docs/features/planning.md) |
| Outside assistants (MCP) | [docs/features/agent-connections.md](docs/features/agent-connections.md) |

## Development

Angular 22 in `web/`, a Go GraphQL API and queued worker in `server/`, PostgreSQL 17, and shared contracts in `contracts/`. [AGENTS.md](AGENTS.md) has the working rules.

Try it with invented data. You need Docker, Go 1.26, Node 24 and `make`:

```sh
make db-up
docker run --rm -v "$PWD":/w -w /w node:24 sh -c "cd contracts && npm ci && cd ../web && npm ci && npx ng build"
make media-image demo
```

Open http://localhost:4310 and sign in with `demo-garden`. The demo has four plants, four simulated WH51 probes and a simulated model, so no hardware or account is needed. It keeps its own database; `make demo-reset` deletes it.

```sh
make db-up          # disposable PostgreSQL
make check          # generation, boundaries, lint, unit and integration tests
make test-e2e       # browser journeys with a real API and worker
make test-ai-eval   # recorded model replies against the validators
```

The original plan and its decisions: [product](docs/plan/01-product.md), [architecture](docs/plan/02-architecture.md), [contracts](docs/plan/03-contracts.md), [experience](docs/plan/04-experience.md), [verification](docs/plan/05-verification.md), [tasks](docs/plan/07-tasks.md), [task graph](docs/plan/task-graph.json).

## License

[PolyForm Noncommercial 1.0.0](LICENSE): free to use, change and share for any noncommercial purpose. Third-party notices are in [NOTICE](NOTICE).
