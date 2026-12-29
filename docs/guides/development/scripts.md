---
title: Scripts reference
---

# Scripts reference

Every `just`, npm, Go, Docker, and MkDocs command, by goal.

## Task runner (`justfile` at repo root)

| Recipe | Purpose |
|--------|---------|
| `just setup` | Install Go, frontend, and E2E dependencies + configure `.github/hooks` |
| `just dev` | Start full Docker Compose dev stack (`:5173` HMR + `:8080` API) |
| `just fmt` | Auto-format Go (`gofmt`) and TS/CSS/JSON (`eslint --fix` + `prettier`) |
| `just lint` | Static analysis, OpenAPI drift check, ESLint/Prettier check, `tsc -b` |
| `just test` | Go `-race` tests + Vitest unit suite |
| `just check` | Full local CI gate (`fmt-check` + `lint` + `test` + `docs-check`) |
| `just build` | Compile Go server + Vite PWA bundle + verify `<200 KB` gzip budget |
| `just docs-check` | Verify Markdown links, `backend/openapi.yaml`, and `examples/*.sh` |

## Frontend (`cd frontend`)

| Script | Purpose |
|--------|---------|
| `npm run dev` | Vite `:5173` + HMR + API proxy |
| `npm run build` | `tsc -b && vite build` → `dist/` |
| `npm run preview` | Serve prod build locally |
| `npm run typecheck` | `tsc -b --force` — build mode, see note below |
| `npm run lint` | ESLint + Prettier, **fails on warning** (`--max-warnings 0`) |
| `npm run lint:fix` | Auto-fix |
| `npm run test` | Vitest single run |
| `npm run test:watch` | Vitest watch |
| `npm run test:coverage` | Vitest + coverage → `coverage/` |
| `npm run test:e2e` | Playwright (needs `docker compose up`) |
| `npm run codegen` | Regenerate `src/internal/api/types.gen.ts` from `../backend/openapi.yaml` |
| `npm run codegen:check` | Verify generated types vs. spec (CI uses) |
| `npm run size-limit` | Check bundle vs. configured limits |

!!! danger "Use build mode — `tsc --noEmit` checks nothing here"

    `frontend/tsconfig.json` is a solution-style config: `"files": []` plus `references` to `tsconfig.app.json` and `tsconfig.node.json`. **Non-build mode does not follow project references.** So `tsc --noEmit` resolves the root config, finds zero files, and exits 0 no matter what the code says:

    ```
    tsc --noEmit --listFiles | grep -c src/    →  0
    tsc -b --force --listFiles | grep -c src/  →  84
    ```

    `typecheck` was `tsc --noEmit` and therefore could never fail — a type error reached CI green and was caught only by `npm run build` in the `e2e` job. It is now `tsc -b --force`, the same check `build` performs, minus the Vite bundling step. `--force` skips the `.tsbuildinfo` cache so CI always checks the real tree.

    If you add a project reference, the same trap applies to any new script: reach for `tsc -b`, not `tsc --noEmit`. `frontend/e2e` uses a plain `include`-based config with no references, so `tsc --noEmit` is correct there.

## Backend (`cd backend`)

| Command | Purpose |
|---------|---------|
| `go run ./cmd/server` | Start backend (migrations apply on start) |
| `go test ./...` | All tests |
| `go test -race -count=1 ./...` | CI flags |
| `go test -v ./internal/journey/...` | Verbose one package |
| `go test -run TestPollerTick ./...` | One test by name |
| `go test -bench=. ./internal/routing/` | Benchmarks |
| `go test -cover ./...` | Coverage summary |
| `go build -o /tmp/server ./cmd/server` | Compile binary |
| `go vet ./...` | Static analysis |
| `go mod tidy` | Sync `go.sum`, drop unused deps |
| `go mod verify` | Verify module sums |

## Whole-stack (repo root)

| Command | Purpose |
|---------|---------|
| `docker compose up -d` | Dev stack with override |
| `docker compose -f docker-compose.yml up -d` | Prod stack (no override) |
| `docker compose down` | Stop |
| `docker compose down -v` | Stop + drop volumes (resets DB!) |
| `docker compose ps` | Service + health |
| `docker compose logs -f backend` | Stream backend logs |
| `docker compose exec backend sh` | Shell into backend |
| `docker compose exec postgres psql -U vbb vbb` | psql |
| `docker compose config --quiet` | Validate merged config |

## Docs (MkDocs Material)

| Command | Purpose |
|---------|---------|
| `pip install -r .github/requirements.txt` | Install MkDocs Material dependencies |
| `mkdocs serve -f .github/mkdocs.yml` | Local live-reload preview (`:8000`) |
| `mkdocs build --strict -f .github/mkdocs.yml` | Static build → `site/` (strict link/nav validation) |
| `python3 .github/scripts/docs-check.py` | Zero-dep Markdown link + OpenAPI contract check |

## One-liners

```bash
# count active journeys
docker compose exec postgres psql -U vbb vbb -tAc \
  "SELECT count(*) FROM journeys WHERE terminated_at IS NULL"

# tail backend warns + errors
docker compose logs -f backend | grep -E '"level":"ERROR|level":"WARN'

# rebuild one service from scratch
docker compose up -d --build --force-recreate backend

# nuke node_modules + Vite cache
rm -rf frontend/node_modules frontend/.vite

# diff OpenAPI vs. main
git diff origin/master -- backend/openapi.yaml | bat -l diff
```
