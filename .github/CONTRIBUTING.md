# Contributing

Bug reports, fixes, and feature suggestions are welcome. Keep changes focused, tested, and simple.

## Local Setup (3 Commands)

```bash
cp .env.example .env   # set POSTGRES_PASSWORD
just setup             # installs dependencies and enables .github/hooks/pre-commit
just check             # runs format check, linters, typecheck, race/unit tests, and docs-check
```

Start the full local stack (PostgreSQL, Valkey, HAFAS sidecar, Go backend, Vite HMR) with `just dev`.

## Reporting a Bug

Use the [Bug Report template](ISSUE_TEMPLATE/bug_report.yml) and include:
- Specific title (`POST /v1/journeys returns 503 when hub departure scan times out`).
- Reproduction steps and `X-Request-Id` response header when available.
- Browser, OS, and whether it reproduces in a private window.

## Suggesting a Feature

Open a [Feature Request](ISSUE_TEMPLATE/feature_request.yml) describing the **passenger or operator problem** before proposing implementation details.

- **In scope**: routing accuracy, delay resilience, multi-carrier support, offline PWA reliability, accessibility.
- **Out of scope**: user accounts, ticket sales, or proprietary DB API keys.

## Pull Request Checklist

- [ ] Conventional Commits title (`feat:`, `fix:`, `refactor:`, `docs:`, `test:`, `chore:`).
- [ ] `just check` and `just build` pass locally.
- [ ] If [openapi.yaml](../backend/openapi.yaml) changed, regenerate frontend types (`cd frontend && npm run codegen`).
- [ ] If environment variables changed, update [`.env.example`](../.env.example).
- [ ] No new direct dependencies without a one-line justification in the PR body.

## License & Conduct

By contributing, you agree that your contributions are licensed under the [MIT License](../LICENSE). Be constructive, specific, and assume good faith.
