#!/usr/bin/env bash
# End-to-end REST API walkthrough for Verspätungs-Begleiter.
#
# Live usage (against local Docker Compose stack):
#   bash examples/journey-lifecycle.sh
#
# Contract smoke verification (no running server required; executed in CI via `just docs-check`):
#   bash examples/journey-lifecycle.sh --dry-run

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
OPENAPI_SPEC="${REPO_ROOT}/backend/openapi.yaml"

API_BASE_URL="${API_BASE_URL:-http://localhost:8080}"
INSTALL_ID="${INSTALL_ID:-550e8400-e29b-41d4-a716-446655440000}"
TRAIN_NUMBER="${TRAIN_NUMBER:-ICE 123}"
DEST_STATION_ID="${DEST_STATION_ID:-8000105}" # Frankfurt (Main) Hbf

REQUIRED_PATHS=(
  "/stations:"
  "/trains/{number}:"
  "/journeys:"
  "/journeys/{id}:"
  "/journeys/{id}/summary:"
  "/journeys/{id}/alternatives:"
  "/journeys/{id}/adopt:"
)

if [[ "${1:-}" == "--dry-run" ]]; then
  [[ -f "${OPENAPI_SPEC}" ]] || { echo "Missing ${OPENAPI_SPEC}" >&2; exit 1; }
  for endpoint in "${REQUIRED_PATHS[@]}"; do
    grep -q "${endpoint}" "${OPENAPI_SPEC}" || {
      echo "Contract drift: ${endpoint} missing from backend/openapi.yaml" >&2
      exit 1
    }
  done
  echo "journey-lifecycle.sh: verified all example endpoints against backend/openapi.yaml."
  exit 0
fi

echo "1. Searching destination stations matching 'Frankfurt'..."
curl -fsS -H "X-Install-Id: ${INSTALL_ID}" \
  "${API_BASE_URL}/v1/stations?q=Frankfurt&limit=3"
echo ""

echo "2. Creating monitored journey for ${TRAIN_NUMBER} -> ${DEST_STATION_ID}..."
CREATE_RESP="$(curl -fsS -X POST "${API_BASE_URL}/v1/journeys" \
  -H "Content-Type: application/json" \
  -H "X-Install-Id: ${INSTALL_ID}" \
  -H "Idempotency-Key: $(uuidgen | tr '[:upper:]' '[:lower:]')" \
  -d "{\"trainNumber\":\"${TRAIN_NUMBER}\",\"destination\":\"${DEST_STATION_ID}\",\"iAmOnThisTrain\":true}")"

JOURNEY_ID="$(printf '%s' "${CREATE_RESP}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["journeyId"])')"
echo "   Created journey: ${JOURNEY_ID}"

echo "3. Polling ETag-cached summary..."
ETAG_FILE="$(mktemp)"
trap 'rm -f "${ETAG_FILE}"' EXIT
curl -fsS -D "${ETAG_FILE}" -H "X-Install-Id: ${INSTALL_ID}" \
  "${API_BASE_URL}/v1/journeys/${JOURNEY_ID}/summary"
echo ""

ETAG="$(awk 'tolower($1)=="etag:" {print $2}' "${ETAG_FILE}" | tr -d '\r')"
if [[ -n "${ETAG}" ]]; then
  STATUS="$(curl -s -o /dev/null -w '%{http_code}' \
    -H "X-Install-Id: ${INSTALL_ID}" \
    -H "If-None-Match: ${ETAG}" \
    "${API_BASE_URL}/v1/journeys/${JOURNEY_ID}/summary")"
  echo "4. Conditional re-poll with If-None-Match ${ETAG} returned HTTP ${STATUS}"
fi

echo "5. Terminating monitored journey ${JOURNEY_ID}..."
curl -fsS -X DELETE -H "X-Install-Id: ${INSTALL_ID}" \
  "${API_BASE_URL}/v1/journeys/${JOURNEY_ID}"
echo "Done."
