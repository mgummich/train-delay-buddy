-- backend/migrations/003_persist_alternatives_and_etas.sql
--
-- Persists computed alternatives, alternatives ETag counter, and baseline ETAs
-- in Postgres so Valkey restarts or volatile-lru evictions never lose alternatives
-- (preventing 404 on adopt) or drop OriginalETA / PreviousRouteETA deltas.
-- All columns are unindexed to preserve Heap-Only Tuple (HOT) updates on poll ticks.

ALTER TABLE journeys
    ADD COLUMN IF NOT EXISTS alternatives_json  JSONB       NOT NULL DEFAULT '[]',
    ADD COLUMN IF NOT EXISTS alts_etag_counter  INTEGER     NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS original_eta       TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS previous_route_eta TIMESTAMPTZ;
