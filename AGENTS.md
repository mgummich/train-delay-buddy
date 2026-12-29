# AGENTS.md — AI Coding Context

## Quick Commands

```bash
just setup                                         # Install npm/Go deps + configure .github/hooks
just check                                         # Full local CI gate (lint + -race/unit tests + docs-check)
just build                                         # Build Go server + Vite PWA + verify <200 KB gzip budget
just fmt                                           # Auto-format Go (gofmt) and TS/CSS/JSON (ESLint + Prettier)
cd backend && go test -race -run TestName ./internal/journey
cd frontend && npx vitest run src/start/StartScreen.test.tsx
cd frontend && npm run codegen                     # Regenerate types from ../backend/openapi.yaml
```

## Stack & Versions

- **Backend**: Go `1.26` (`chi/v5`, `pgx/v5`, `go-redis/v9`, `kin-openapi`, `prometheus/client_golang`)
- **Frontend**: Node `22`, React `19.3`, TypeScript `5.9` (`strict`, `exactOptionalPropertyTypes`, `noUncheckedIndexedAccess`), Vite `8.4`, Tailwind `4.3`, TanStack Query `5`, Zustand `5`, `i18next`, `zod/mini`
- **Data & Ops**: PostgreSQL `18.4`, Valkey `9.1`, `db-vendo-client` HAFAS sidecar (`DB_PROFILE=dbnav`), Nginx `1.31.11` (unprivileged `:8080`, `read_only: true`, `cap_drop: [ALL]`)
- **E2E**: Playwright `1.60` (`frontend/e2e/`)

## Architecture Map

- **Contract**: `backend/openapi.yaml` is the single source of truth; Go handler tests validate responses via `backend/internal/api/openapitest`, and frontend types are generated to `frontend/src/internal/api/types.gen.ts`.
- **Backend (`backend/`)**:
  - `cmd/server/main.go`: Thin process entrypoint (<45 lines) delegating to `internal/app`.
  - `internal/app/`: Server wiring, DB/Valkey connection lifecycle, staggered `bootRecovery`, `gcJob`, graceful shutdown.
  - `internal/api/`: Chi router (`router.go`), HTTP handlers (`handlers/`), middleware (`middleware/`: IP-first rate limit, `X-Install-Id` 404 ownership, request ID, Prometheus logging).
  - `internal/hafas/`: Circuit-breaker + semaphore-bounded HAFAS client, major-hub departure pagination, `Coalescer`.
  - `internal/routing/`: `BFSEngine` (mid-journey upcoming-stop transfer scanning, active-leg context, recovery fallback) and `scorer.go`.
  - `internal/journey/`: Domain model, `ComputeSummary`, `PollerManager`, `ValkeyLeaseCoordinator` (`lease.go`), `WorkerPool`, `RedisPostgresStore` (`store.go`).
  - `migrations/`: Sequential SQL migrations (`001`–`003`) applied automatically at startup via `internal/migrate`.
- **Frontend (`frontend/src/`)**:
  - `index.ts`: Narrow public barrel enforced via `package.json` `"exports"`.
  - `start/`: Train validation, station autocomplete, recent-route chips, URL prefill, `StartScreen`.
  - `alternatives/`: Ranked alternative cards, expandable route details, `FilterRow`, `FilterSheet`, adoption flow.
  - `companion/`: `SummaryHeader`, leg-grouped `Timeline`, WGS84 `MapView`, ETag-polled `useJourney`, live alerts.
  - `settings/`: Theme (`next-themes`), default routing filters, alert opt-in, DE/EN language switcher.
  - `internal/`: Private app boundary (`api/`, `i18n/`, `offline/`, `state/`, `ui/`, `styles/`, `mocks/`, `test/`).
- **Deep Dive**: See [docs/explanation/architecture.md](docs/explanation/architecture.md) and [docs/adr/0001-current-architecture.md](docs/adr/0001-current-architecture.md).

## Hard Rules

### ALWAYS
- Keep `backend/openapi.yaml` and generated TypeScript types in sync (`cd frontend && npm run codegen`).
- Localize all user-facing strings in both `de.json` and `en.json`.
- Keep the summed gzipped production JS bundle under **200 KB** (`npm --prefix frontend run size-limit`).
- Return `404 Not Found` (never `403`) on `X-Install-Id` ownership mismatches to prevent journey ID enumeration.
- Detach `singleflight` upstream HAFAS calls with `context.WithoutCancel` + bounded timeouts so one aborted client never poisons sibling callers.
- Add unindexed columns or preserve `fillfactor=70` when altering `journeys` so 30s poll `UPDATE`s stay Heap-Only Tuple (HOT).

### ASK FIRST
- Adding any new direct runtime dependency in `backend/go.mod` or `frontend/package.json`.
- Changing public REST paths, HTTP status contracts, environment variable names, or container ports.
- Modifying `DB_PROFILE=dbnav` or raising HAFAS upstream concurrency above `4`.

### NEVER
- Never expose `/metrics` publicly through `frontend/nginx.conf`.
- Never trust `X-Forwarded-For` for rate limiting (only Nginx-set `X-Real-IP` / `RemoteAddr`).
- Never use raw dynamic URL paths as Prometheus labels (always use Chi `RoutePattern()`).
- Never commit secrets, `.env`, build binaries (`backend/server`), or `frontend/dist/`.
