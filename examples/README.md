# Examples

Runnable API and load-testing samples verified in CI via `just docs-check`.

- [**`journey-lifecycle.sh`**](journey-lifecycle.sh): End-to-end REST walkthrough (`GET /v1/stations`, `POST /v1/journeys` with `Idempotency-Key`, conditional `If-None-Match` ETag polling on `GET /v1/journeys/{id}/summary`, and `DELETE /v1/journeys/{id}`). Run `bash examples/journey-lifecycle.sh --dry-run` to validate against [openapi.yaml](../backend/openapi.yaml) offline.
- [**`k6-journey-load.js`**](k6-journey-load.js): [k6](https://k6.io/) load-test scenario exercising concurrent journey creation and polling (`k6 run examples/k6-journey-load.js`).
