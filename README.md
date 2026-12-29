<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg" />
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg" />
  <img alt="Verspätungs-Begleiter" src="docs/assets/logo-light.svg" width="400" height="65" />
</picture>

<p><strong>Real-time alternative routing companion for delayed Deutsche Bahn rail journeys — starting from the train you are already on.</strong></p>

<p>
  <a href="https://github.com/mgummich/train-delay-buddy/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/mgummich/train-delay-buddy/ci.yml?branch=master&style=flat-square&label=CI" alt="CI Status" /></a>
  <img src="https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.26" />
  <img src="https://img.shields.io/badge/PWA_Bundle-188_kB_gzip-0d9488?style=flat-square" alt="PWA Bundle 188 kB gzipped" />
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-22c55e?style=flat-square" alt="MIT License" /></a>
</p>

<p>
  <a href="#quick-install">Quickstart</a> ·
  <a href="docs/index.md">Docs</a> ·
  <a href="https://mgummich.github.io/train-delay-buddy/">Live Docs Site</a> ·
  <a href="docs/explanation/architecture.md">Architecture</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

<table>
  <tr>
    <th align="center">1. Enter Active Train</th>
    <th align="center">2. Ranked Faster Routes</th>
    <th align="center">3. Live Travel Companion</th>
  </tr>
  <tr>
    <td><img src="docs/assets/screenshots/1-start.png" alt="Start screen" width="240" /></td>
    <td><img src="docs/assets/screenshots/2-alternativen.png" alt="Alternatives screen" width="240" /></td>
    <td><img src="docs/assets/screenshots/3-reisebegleiter-timeline.png" alt="Companion timeline" width="240" /></td>
  </tr>
</table>

</div>

> [!NOTE]
> **Independent Open-Source Companion**: Not affiliated with Deutsche Bahn and sells no tickets. Realtime timetable data is queried through a self-hosted [`db-vendo-client`](https://github.com/public-transport/db-vendo-client) HAFAS sidecar.

---

## Quick Install

```bash
git clone https://github.com/mgummich/train-delay-buddy.git && cd train-delay-buddy
cp .env.example .env && POSTGRES_PASSWORD=localdev docker compose up -d
```

Open `http://localhost` (production Nginx proxy) or `http://localhost:5173` (Vite HMR dev server). Check dependency readiness at `http://localhost:8080/readyz`.

## Minimal Working Example

Create a monitored journey, inspect ranked faster alternatives, and poll live ETag-cached status over REST:

```bash
INSTALL_ID="550e8400-e29b-41d4-a716-446655440000"

# 1. Start monitoring ICE 123 toward Frankfurt (Main) Hbf (8000105)
JOURNEY_ID=$(curl -fsS -X POST http://localhost:8080/v1/journeys \
  -H "Content-Type: application/json" \
  -H "X-Install-Id: $INSTALL_ID" \
  -d '{"trainNumber":"ICE 123","destination":"8000105","iAmOnThisTrain":true}' \
  | python3 -c 'import json,sys; print(json.load(sys.stdin)["journeyId"])')

# 2. Poll compact live summary (supports If-None-Match -> 304 Not Modified)
curl -fsS -H "X-Install-Id: $INSTALL_ID" \
  "http://localhost:8080/v1/journeys/$JOURNEY_ID/summary"
```

## Key Features

- **Mid-Journey BFS Rerouting**: Scans upcoming reachable transfer hubs along your running train, filters out already-departed connections, and switches automatically to recovery mode when a leg is cancelled or a connection is missed.
- **Zero-Account Privacy & Ownership**: Scopes journeys to a local device UUID (`X-Install-Id`) returning `404` on mismatches, backed by IP-first Valkey rate limiting.
- **Multi-Replica Leased Polling**: Coordinates 30-second HAFAS trip pollers across stateless Go replicas with atomic Lua Valkey leases and automatic crash/rolling-deploy failover.
- **Lossless Dual Persistence**: Combines PostgreSQL 18 (`fillfactor=70` HOT updates) for durable journeys, baseline ETAs, and alternatives with Valkey 9.1 ETag caching (`304 Not Modified`).
- **Offline-Hydrated 188 kB PWA**: Installable React 19 + Workbox PWA with IndexedDB full-journey hydration, opt-in live disruption/platform-change alerts, dark/light themes, and full DE/EN localization.

<details>
<summary><strong>Developer Tasks (<code>justfile</code>) &amp; Stack Reference</strong></summary>

```bash
just setup        # Install npm/Go dependencies and enable .github/hooks/pre-commit
just check        # Run gofmt, go vet, OpenAPI drift check, ESLint, tsc, -race/Vitest suites, docs-check
just build        # Build Go server binary + Vite PWA bundle and enforce <200 KB gzip budget
just dev          # Launch full Docker Compose stack with hot reload
```

| Layer | Technology |
| --- | --- |
| Backend | Go `1.26` (`chi/v5`, `pgx/v5`, `go-redis/v9`, `kin-openapi`, Prometheus) |
| Frontend | React `19.3`, TypeScript `5.9`, Vite `8.4`, TanStack Query `5`, Zustand `5`, Tailwind `4.3` |
| Data & Proxy | PostgreSQL `18.4`, Valkey `9.1`, `db-vendo-client` HAFAS sidecar, unprivileged Nginx `1.31.11` |

</details>

## Documentation & AI Context

- **Documentation Hub**: [`docs/index.md`](docs/index.md) ([Tutorials](docs/tutorials/getting-started.md) · [How-To Guides](docs/guides/usage/app-walkthrough.md) · [API Reference](docs/reference/api/reference.md) · [Architecture](docs/explanation/architecture.md) · [ADRs](docs/adr/0001-current-architecture.md))
- **Runnable Samples**: [`examples/`](examples/README.md) ([`journey-lifecycle.sh`](examples/journey-lifecycle.sh) · [`k6-journey-load.js`](examples/k6-journey-load.js))
- **AI / LLM Context**: [`AGENTS.md`](AGENTS.md) & [`docs/llms.txt`](docs/llms.txt)

## Governance & License

Contributions and security reports follow [`.github/CONTRIBUTING.md`](.github/CONTRIBUTING.md) and [`.github/SECURITY.md`](.github/SECURITY.md). Licensed under the [MIT License](LICENSE).
