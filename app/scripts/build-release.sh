#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-0.1.0}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
DIST_DIR="${REPO_ROOT}/dist"
STAGE_DIR="${DIST_DIR}/acoustics-${VERSION}"
ARCHIVE_PATH="${DIST_DIR}/acoustics-${VERSION}.tar.gz"

rm -rf "${STAGE_DIR}" "${ARCHIVE_PATH}" "${ARCHIVE_PATH}.sha256"
mkdir -p "${STAGE_DIR}/app" "${STAGE_DIR}/deploy-assets"

cp "${REPO_ROOT}/main.py" "${STAGE_DIR}/app/main.py"
cp "${REPO_ROOT}/requirements.txt" "${STAGE_DIR}/app/requirements.txt"
cp "${REPO_ROOT}/app/main.py" "${STAGE_DIR}/app/main.py"
cp "${REPO_ROOT}/app/requirements.txt" "${STAGE_DIR}/app/requirements.txt"
cp "${REPO_ROOT}/deploy-assets/acoustics.service" "${STAGE_DIR}/deploy-assets/acoustics.service"
cp "${REPO_ROOT}/deploy-assets/acoustics.env.example" "${STAGE_DIR}/deploy-assets/acoustics.env.example"

tar -czf "${ARCHIVE_PATH}" -C "${DIST_DIR}" "acoustics-${VERSION}"
sha256sum "${ARCHIVE_PATH}" > "${ARCHIVE_PATH}.sha256"

rm -rf "${STAGE_DIR}"
echo "Built release artifact: ${ARCHIVE_PATH}"
echo "Checksum written to:  ${ARCHIVE_PATH}.sha256"
echo "Checksum written to:  ${ARCHIVE_PATH}.sha256"
