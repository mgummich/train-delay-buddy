---
title: CI/CD pipelines
---

# CI/CD pipelines

Three workflows in `.github/workflows/`:

| Workflow | Trigger | Purpose |
|----------|---------|---------|
| `ci.yml` | push/PR to `master` | Docs & examples check, Go `-race` + 70% coverage, Frontend + `<200 KB` budget, Playwright E2E, SAST, Docker image builds |
| `docs.yml` | push/PR (`docs/**`, `README.md`, `.github/mkdocs.yml`) | Build MkDocs Material site (`--strict`) and deploy to GitHub Pages |
| `codeql.yml` | push/PR to `master` + weekly schedule | CodeQL Advanced analysis (`actions`, `go`, `javascript-typescript`) |

All jobs run on `ubuntu-latest`.

!!! note "Actions are SHA-pinned"

    Every `uses:` is pinned to a full commit SHA with the human-readable version in a trailing comment:

    ```yaml
    - uses: actions/checkout@d23441a48e516b6c34aea4fa41551a30e30af803 # v6
    ```

    A tag like `@v6` is mutable — whoever controls the action repo can repoint it at new code, which runs with your workflow's token. Semgrep's `github-actions-mutable-action-tag` enforces this. The listings below show the readable version; the workflow files carry the SHA. Dependabot's `github-actions` ecosystem bumps both together.

## `ci.yml`

Jobs: `docs` + `backend` + `frontend` + `sast` run in parallel; `e2e` waits on `frontend`, and `docker` waits on `docs`, `backend`, and `frontend`.

### `docs` (`Docs & Examples`)

```yaml
- checkout@v7.0.1
- python3 .github/scripts/docs-check.py   # verifies Markdown links + backend/openapi.yaml
- bash -n examples/*.sh && bash examples/*.sh --dry-run
```

### `backend`

```yaml
- services: postgres:18.4-alpine3.23 + valkey:9.1.0-alpine3.23
- checkout@v7.0.1
- setup-go@v7.1.0 (cache-dependency-path: backend/go.sum)
- go mod verify
- go vet ./...
- gofmt -l .          # non-empty output = fail
- go build ./...
- go test -race -count=1 -timeout=5m -coverprofile=coverage.out ./...
- coverage check: fail if < 70%
- setup-go@v7.1.0 (go-version: stable, cache: false)
- govulncheck ./...
```

`-race` adds ~30% runtime but catches concurrency bugs. `-count=1` defeats test cache. `CGO_ENABLED=1` required for the race detector. `govulncheck` scans against the Go vuln DB using the latest stable Go release. `gofmt -l` prints unformatted files and exits 0, so the step tests the output for emptiness — `.github/hooks/pre-commit` gates the same thing locally on staged files.

### `frontend`

```yaml
- checkout@v7.0.1
- setup-node@v7.2.0 (node 22, npm cache)
- npm ci
- npm run codegen:check     # fails if src/internal/api/types.gen.ts is stale
- npm run lint
- npm run typecheck
- npm audit --audit-level=high
- npm run test -- --reporter=default
- npx vite build
- npm run size-limit        # < 200 KB gzipped JS budget
- upload-artifact@v7 (frontend-dist)
```

### `e2e` (`needs: [frontend]`, `timeout-minutes: 20`)

```yaml
- checkout@v7.0.1
- setup-node@v7.2.0 (node 22, npm cache for frontend + frontend/e2e)
- npm ci (frontend) + download-artifact@v8 (frontend-dist)
- npm ci (frontend/e2e)
- npm run typecheck (frontend/e2e)
- npx playwright install --with-deps chromium
- npx playwright test
- upload-artifact@v7 (playwright-report + traces, on failure, 7-day retention)
```

**Hard gate** — failures block merges. HTML report + traces uploaded for offline inspection.

### `sast` (parallel)

```yaml
permissions:
  contents: read
  security-events: write
- gitleaks/gitleaks-action@v3        # secrets, full history
- securego/gosec@v2.28.0             # Go SAST, HIGH severity, SARIF
- github/codeql-action/upload-sarif@v4
- pip install semgrep
  semgrep scan \
    --config p/default --config p/security-audit \
    --config p/owasp-top-ten --config p/dockerfile --config p/secrets \
    --error
```

Direct semgrep CLI (not the deprecated `returntocorp/semgrep-action`) avoids version lock. gosec SARIF surfaces in the Security tab.

### `docker` (`needs: [backend, frontend]`)

```yaml
- cp .env.example .env       # compose validation needs it
- docker compose config --quiet
- docker/setup-buildx-action@v4
- docker/build-push-action@v7 (backend, target=production)
- docker/build-push-action@v7 (frontend, target=prod)
```

`cache-from` / `cache-to: type=gha,mode=max` reuse layers. Warm ~30 s, cold ~3 min. Images built, **not pushed** — see "Publishing images" below.

### Concurrency

```yaml
permissions:
  contents: read
concurrency:
  group: ci-${{ github.ref }}
  cancel-in-progress: true
```

`contents: read` is the minimum. `cancel-in-progress` kills superseded runs.

## `docs.yml`

Builds `docs/` via MkDocs Material (`.github/mkdocs.yml`) and publishes `site/` to GitHub Pages.

```yaml
on:
  push:
    branches: [master]
    paths:
      - "docs/**"
      - "README.md"
      - ".github/mkdocs.yml"
      - ".github/requirements.txt"
      - ".github/workflows/docs.yml"
  pull_request:
    paths:
      - "docs/**"
      - "README.md"
      - ".github/mkdocs.yml"
      - ".github/requirements.txt"
      - ".github/workflows/docs.yml"
  workflow_dispatch:
```

```yaml
- checkout@v7.0.1
- setup-python@v7.0.0 (python 3.13, pip cache scoped to .github/requirements.txt)
- pip install -r .github/requirements.txt
- python3 .github/scripts/docs-check.py
- mkdocs build --strict -f .github/mkdocs.yml
- upload-pages-artifact@v5.0.1 (path: site)
- deploy-pages@v5 (push/workflow_dispatch only)
```

```yaml
permissions:
  contents: read
  pages: write
  id-token: write   # required by deploy-pages@v5
```

**One-time setup:** Settings → Pages → source: **GitHub Actions**. Site lands at `https://mgummich.github.io/train-delay-buddy/` (`site_url` in `.github/mkdocs.yml`).

## Local CI simulation

```bash
# Full local CI gate (format check, lint, typecheck, Go -race + Vitest, docs-check)
just check

# Production Go binary + Vite PWA build + <200 KB gzip budget check
just build

# E2E
(cd frontend/e2e && npm ci && npx playwright install chromium && npx playwright test)

# Security
pip install semgrep && semgrep scan --config p/default --config p/security-audit --config p/owasp-top-ten --config p/dockerfile --config p/secrets --error

# Docker
cp .env.example .env && docker compose config --quiet && docker compose -f docker-compose.yml build

# Docs site
pip install -r .github/requirements.txt && mkdocs build --strict -f .github/mkdocs.yml
```

## Publishing images (optional)

Add to the `docker` job, plus `packages: write` permission:

```yaml
- uses: docker/login-action@v3
  with:
    registry: ghcr.io
    username: ${{ github.actor }}
    password: ${{ secrets.GITHUB_TOKEN }}

- uses: docker/build-push-action@v7
  with:
    context: ./backend
    target: production
    push: true
    tags: |
      ghcr.io/mgummich/verspaetungs-begleiter-backend:latest
      ghcr.io/mgummich/verspaetungs-begleiter-backend:${{ github.sha }}
    cache-from: type=gha,scope=backend
    cache-to: type=gha,scope=backend,mode=max
```

## Vulnerability scanning

Go: `govulncheck` (in `backend`). Frontend: `npm audit --audit-level=high` (in `frontend`).

Trivy for built images:

```yaml
- uses: aquasecurity/trivy-action@master
  with:
    image-ref: verspaetungs-begleiter-backend:ci
    severity: HIGH,CRITICAL
    exit-code: 1
    ignore-unfixed: true
```

Place after each `docker build`. Fails on unfixed `HIGH` / `CRITICAL` CVEs.
