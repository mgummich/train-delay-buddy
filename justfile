# Verspätungs-Begleiter — Standardized Developer Interface

set shell := ["bash", "-euo", "pipefail", "-c"]

# List available tasks
default:
	@just --list

# Install dependencies and configure git pre-commit hooks
setup:
	git config core.hooksPath .github/hooks
	chmod +x .github/hooks/pre-commit
	npm --prefix frontend ci
	if [ -d frontend/e2e ]; then npm --prefix frontend/e2e ci; elif [ -d tests/e2e ]; then npm --prefix tests/e2e ci; fi
	cd backend && go mod download

# Local watch / development stack via Docker Compose
dev:
	docker compose up --build

# Auto-format Go and TypeScript/CSS/JSON code
fmt:
	gofmt -w backend
	npm --prefix frontend run lint:fix

# Static analysis, format verification, OpenAPI drift check, and typecheck (read-only)
lint:
	test -z "$(gofmt -l backend)" || (echo "gofmt required:" && gofmt -l backend && exit 1)
	cd backend && GOCACHE="${GOCACHE:-/tmp/go-build}" go vet ./...
	npm --prefix frontend run codegen:check
	npm --prefix frontend run lint
	npm --prefix frontend run typecheck

# Unit and integration test suites (Go -race + Vitest)
test:
	cd backend && CGO_ENABLED=1 GOCACHE="${GOCACHE:-/tmp/go-build}" go test -race -count=1 ./...
	npm --prefix frontend test

# Full local CI gate (format check + lint + tests + docs-check)
check: lint test docs-check

# Production binary and PWA bundle build + 200 KB gzip size-limit gate
build:
	cd backend && GOCACHE="${GOCACHE:-/tmp/go-build}" go build -o /tmp/verspaetungs-begleiter-server ./cmd/server
	rm -f /tmp/verspaetungs-begleiter-server
	npm --prefix frontend run build
	npm --prefix frontend run size-limit
	rm -rf frontend/dist

# Verify OpenAPI schema, runnable examples, and internal Markdown links
docs-check:
	python3 .github/scripts/docs-check.py
	for f in examples/*.sh; do bash -n "$f" && bash "$f" --dry-run; done
