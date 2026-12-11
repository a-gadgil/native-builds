#!/usr/bin/env bash
set -euo pipefail

RELEASE_ID="${1:-$(date +%Y%m%d-%H%M%S)}"
DIST_DIR="$(pwd)/dist"
STAGE_DIR="/tmp/ride-hailing-${RELEASE_ID}"

rm -rf "${STAGE_DIR}"
mkdir -p "${STAGE_DIR}" "${DIST_DIR}"

cp -r trip_api fare_engine dispatch_worker db requirements.txt "${STAGE_DIR}/"

tar -czf "${DIST_DIR}/ride-hailing-${RELEASE_ID}.tar.gz" -C "${STAGE_DIR}" .
rm -rf "${STAGE_DIR}"

echo "Built artifact: ${DIST_DIR}/ride-hailing-${RELEASE_ID}.tar.gz"
