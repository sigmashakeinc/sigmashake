#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
AO_DIR="${REPO_ROOT}/sigmashake-agent-os"
SRC_DIR="${AO_DIR}/dist"
DEST_DIR="${SCRIPT_DIR}/../internal/server/agentos_plugin_dist"

if [[ $# -gt 0 ]]; then
  echo "Usage: $(basename "${BASH_SOURCE[0]}")" >&2
  exit 2
fi

if [[ ! -d "${SRC_DIR}" ]]; then
  echo "[embed-agentos-plugin] ERROR: ${SRC_DIR} not found. Run: cd sigmashake-agent-os && bun run build" >&2
  exit 1
fi

for f in index.html styles.css health.js; do
  if [[ ! -f "${SRC_DIR}/${f}" ]]; then
    echo "[embed-agentos-plugin] ERROR: ${SRC_DIR}/${f} missing. The page build is incomplete." >&2
    exit 1
  fi
done

INDEX_SIZE=$(wc -c < "${SRC_DIR}/index.html")
if [[ "${INDEX_SIZE}" -lt 400 ]]; then
  echo "[embed-agentos-plugin] ERROR: ${SRC_DIR}/index.html is only ${INDEX_SIZE} bytes — looks like a placeholder, not a real page." >&2
  exit 1
fi

TOML_VERSION="$(sed -n 's/^version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "${AO_DIR}/plugin.toml" | head -n 1)"
JSON_VERSION="$(sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "${DEST_DIR}/plugin.json" | head -n 1)"
if [[ -z "${TOML_VERSION}" || "${TOML_VERSION}" != "${JSON_VERSION}" ]]; then
  echo "[embed-agentos-plugin] ERROR: plugin.toml version '${TOML_VERSION}' differs from plugin.json version '${JSON_VERSION}'." >&2
  exit 1
fi

echo "[embed-agentos-plugin] Staging ${SRC_DIR} → ${DEST_DIR}"
for f in index.html styles.css health.js; do
  cp "${SRC_DIR}/${f}" "${DEST_DIR}/${f}"
  echo "[embed-agentos-plugin]   copied ${f}"
done

echo "[embed-agentos-plugin] Done. Next step: rebuild the Go binary to embed the new page."
