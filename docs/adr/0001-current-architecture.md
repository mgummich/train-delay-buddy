# ADR-0001: Self-Hosted HAFAS Sidecar, Dual-Store Persistence, and Leased Polling

- **Status**: Accepted
- **Date**: 2026-12-29

## Context

Passengers aboard delayed Deutsche Bahn trains need earlier-arriving transfer alternatives computed mid-journey without user accounts, proprietary DB API keys, or heavy client battery drain. Multiple backend replicas must monitor active journeys every 30 seconds without duplicating upstream HAFAS traffic or losing state across cache evictions.

## Decision

1. **Upstream Data**: Run a self-hosted `db-vendo-client` HAFAS proxy sidecar (`DB_PROFILE=dbnav`) shielded by a Go circuit breaker, concurrency semaphore (`4` slots), and `singleflight` request coalescing.
2. **Dual Persistence**: Store authoritative journey state, baseline ETAs, and computed alternatives in PostgreSQL 18 (`fillfactor=70` for Heap-Only Tuple updates) with write-through caching and ETag counters in Valkey 9.1 (`volatile-lru`).
3. **Distributed Polling**: Coordinate 30-second per-journey pollers across replicas via atomic Lua Valkey leases (`ValkeyLeaseCoordinator`) and periodic orphan reconciliation, serving ETag-conditional (`304 Not Modified`) summaries to the React 19 offline-hydrated PWA.

## Consequences

- **Positive**: Zero account friction (`X-Install-Id` device ownership), sub-millisecond `304` mobile polls, lossless Valkey restart recovery, and horizontal backend replica scaling without duplicate HAFAS calls.
- **Negative / Trade-off**: Self-hosted HAFAS departure-board lookups require parallel major-hub pagination when upstream direct trip search is unavailable.
