# Changelog

All notable changes to **Verspätungs-Begleiter** are documented in this file.
Format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- Distributed Valkey poller lease coordinator (`ValkeyLeaseCoordinator`) with atomic Lua acquire/renew, compare-and-delete release, rolling-shutdown lease handoff, and background orphan reconciliation for multi-replica deployments.
- Lossless PostgreSQL persistence (`003_persist_alternatives_and_etas.sql`) for computed alternatives, `alts_etag_counter`, `original_eta`, and `previous_route_eta` with automatic Valkey rehydration.
- Active-leg awareness (`ActiveLegContext`) for multi-leg and adopted journey re-routing, plus `FallbackOriginal` recovery when cancelled trains drop out of HAFAS.
- Prometheus HTTP route histograms/counters, HAFAS upstream latency/outcome metrics, Valkey cache hit/miss counters, and poller lease metrics.
- Inline train chain, boarding time/platform, transfer station summary, and expandable leg-by-leg route details on alternative cards.
- Opt-in browser/Service Worker live disruption alerts and document-title warning indicators for critical transfers, platform changes, and new faster alternatives.
- Recent route quick-select chips and `?train=...&to=...&toName=...` URL prefill on StartScreen.
- Complete German (`de`) and English (`en`) localization across all screens and dialogs.
- Standardized developer task interface (`justfile`), `AGENTS.md`, Diátaxis `docs/` + ADRs + `docs/llms.txt`, and runnable `examples/`.

### Changed
- Hardened `nginx` production container to run unprivileged (`USER nginx` on port `8080`, `read_only: true`, `tmpfs`, `cap_drop: [ALL]`) and enforced `hafas-proxy` health dependency ordering.
- Live Companion polling now invalidates full journey legs/stops on ETag version advances and links failed journeys directly to recovery alternatives.
- Replaced `react-hook-form` with native controlled state, shrinking the production JS bundle from `198.8 kB` to `188.4 kB` gzipped (`< 200 kB` budget).
- Raised backend CI race-test statement coverage gate from `55%` to `70%` backed by PostgreSQL 18.4 and Valkey 9.1 service containers.

## [0.2.0] - 2026-12-29

### Added
- `POST /v1/journeys/{id}/adopt` endpoint to promote selected alternatives into live-polled journeys (#262).
- Mid-journey upcoming-stopover BFS transfer scanning, past-origin filtering, and `StatusFailed` recovery routing (#262).
- Full-journey IndexedDB offline hydration, WGS84 schematic map projection, and System/Light/Dark theme support (#262).

### Fixed
- Preserved `Leg.TripID` across PostgreSQL/Valkey JSON serialization, isolated `singleflight` upstream cancellation, and atomized Valkey alternative ETag writes (#263).
