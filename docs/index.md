# Verspätungs-Begleiter Documentation

Real-time alternative routing companion for delayed Deutsche Bahn rail journeys — structured around the [Diátaxis](https://diataxis.fr/) documentation framework.

> **AI & LLM Index**: Machine-readable table of contents available at [`llms.txt`](llms.txt) and repository coding context in [`AGENTS.md`](https://github.com/mgummich/train-delay-buddy/blob/master/AGENTS.md).

## Tutorials — Get Running Fast

- [**Getting Started (Docker Compose)**](tutorials/getting-started.md) — Start PostgreSQL, Valkey, HAFAS sidecar, Go API, and Nginx PWA in under 5 minutes.
- [**Prerequisites**](tutorials/prerequisites.md) — Required container and local development runtimes.
- [**Local Development**](tutorials/local-development.md) — Run Go hot-reload and Vite HMR directly against backing services.

## How-To Guides — Solve Specific Tasks

- **Passenger Usage**: [App Walkthrough](guides/usage/app-walkthrough.md) · [PWA Installation](guides/usage/pwa-installation.md)
- **Engineering**: [Development Workflow](guides/development/workflow.md) · [Task Scripts (`just`)](guides/development/scripts.md) · [OpenAPI Codegen](guides/development/codegen.md)
- **Verification**: [Testing Concept](guides/testing/concept.md) · [Backend Unit & Store Tests](guides/testing/backend-unit.md) · [Frontend Unit Tests](guides/testing/frontend-unit.md) · [Playwright E2E](guides/testing/end-to-end.md)
- **Operations**: [Deployment](guides/operations/deployment.md) · [Monitoring & Metrics](guides/operations/monitoring.md) · [Health Checks](guides/operations/health-checks.md) · [CI/CD](guides/operations/ci-cd.md) · [Troubleshooting](guides/troubleshooting.md)

## Reference — Technical Contracts & Schemas

- [**REST API Reference**](reference/api/reference.md) & [**API Conventions**](reference/api/conventions.md)
- [**Environment Variables**](reference/configuration/environment-variables.md) & [**Docker Compose Topology**](reference/configuration/docker-compose.md)
- [**PostgreSQL Database Schema**](reference/database.md)

## Explanation & ADRs — Design & Trade-Offs

- [**System Architecture**](explanation/architecture.md) · [Backend](explanation/backend.md) · [Frontend](explanation/frontend.md) · [Realtime Data Flow](explanation/data-flow.md) · [Caching](explanation/caching.md) · [Security Model](explanation/security-model.md)
- [**ADR-0001: Self-Hosted HAFAS, Dual-Store Persistence & Leased Polling**](adr/0001-current-architecture.md) · [ADR Template](adr/0000-template.md)
