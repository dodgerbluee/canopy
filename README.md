# Canopy

A private, self-hosted garden journal that watches your plants with you. Canopy reads new photos, soil probes and the weather together, then tells you what needs water, what to look out for, and why.

- **Today** explains the most urgent job first and lists the rest, beside the week's weather and recent activity.
- **Plants** shows how each one is doing. **Garden** shows watering, soil, weather, photo findings and trends. **Plan** shows what is coming up.
- **New photos are checked** against the plant's earlier ones, its care history and the current season.
- **Watering advice is measured first.** A soil probe decides when there is one. Otherwise Canopy uses rain, evaporation, containers and season. The model explains the result; it never sets the numbers.
- **Ask Canopy** is on every page. It answers from your own records and shows its sources.
- Plus a journal, care plans, planting plans, purchases, and tools for outside AI assistants.

Everything works without a model. AI adds the brief, photo checks and answers.

## Try it

You need Docker, Go 1.26, Node 24 and `make`.

```sh
make db-up
docker run --rm -v "$PWD":/w -w /w node:24 sh -c "cd contracts && npm ci && cd ../web && npm ci && npx ng build"
make media-image demo
```

Open http://localhost:4310 and sign in with `demo-garden`. The demo has four plants, four simulated WH51 probes and a simulated model, so no hardware or account is needed. It keeps its own database; `make demo-reset` deletes it.

## Install

Canopy is one container plus PostgreSQL. With [`deploy/compose.yaml`](deploy/compose.yaml) and [`deploy/.env.example`](deploy/.env.example) in one folder:

```sh
cp .env.example .env    # set POSTGRES_PASSWORD and CANOPY_PUBLIC_URL
docker compose up -d
```

Open port 7080 and create your account. [Deployment](docs/deployment.md) covers Portainer, HTTPS, single sign-on, backups, upgrades and every setting.

## Set up garden watch

1. **Location.** Settings → Garden → Garden location. Coordinates turn on the forecast, frost and heat warnings, and the rain and evaporation behind watering advice.
2. **Model.** Settings → AI → Add connection. Canopy is written for **Qwen4**, which reads text and images: run it with Ollama, LM Studio or vLLM, enter the server's address and choose **Find models**. Then choose it for *Garden brief* and *Photo checks*. Any OpenAI-compatible server, Anthropic or Gemini also works.
3. **Soil probes.** Settings → Soil sensors. Connect Home Assistant with its address and a long-lived access token, pick your Ecowitt WH51 probes, and say which plant or bed each one is in.
4. **People.** Settings → People → Invite someone. Choose *User* or *Admin* and send the link; it works once, for seven days. Single sign-on, every account and the server log are under **Admin**, in the menu behind your name.

With a model on your own hardware, briefs and photo checks start by themselves. A hosted model stays off until you turn it on, and stops at a monthly spending limit.

No Home Assistant? An Ecowitt gateway can send readings straight to Canopy. Canopy can also give Home Assistant its advice for dashboards and automations. See [garden watch](docs/features/garden-watch.md).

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

```sh
make db-up          # disposable PostgreSQL
make check          # generation, boundaries, lint, unit and integration tests
make test-e2e       # browser journeys with a real API and worker
make test-ai-eval   # recorded model replies against the validators
```

The original plan and its decisions: [product](docs/plan/01-product.md), [architecture](docs/plan/02-architecture.md), [contracts](docs/plan/03-contracts.md), [experience](docs/plan/04-experience.md), [verification](docs/plan/05-verification.md), [tasks](docs/plan/07-tasks.md), [task graph](docs/plan/task-graph.json).
