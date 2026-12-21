#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
GOV_DIR="${REPO_ROOT}/sigmashake-gov"
SRC_DIR="${GOV_DIR}/public"
DEST_DIR="${SCRIPT_DIR}/../internal/server/spa"

cp "${GOV_DIR}/CHANGELOG.md" "${SCRIPT_DIR}/../internal/changelog/CHANGELOG.md"

if [[ ! -d "${SRC_DIR}" ]]; then
  echo "[embed-spa] ERROR: ${SRC_DIR} not found." >&2
  echo "[embed-spa] Run: cd sigmashake-gov && bun run build:client" >&2
  exit 1
fi

if [[ ! -f "${SRC_DIR}/index.html" ]]; then
  echo "[embed-spa] ERROR: ${SRC_DIR}/index.html missing — build:client did not complete." >&2
  exit 1
fi

for required in app.js app.css; do
  if [[ ! -s "${SRC_DIR}/assets/${required}" ]]; then
    echo "[embed-spa] ERROR: ${SRC_DIR}/assets/${required} missing or empty — build:client did not complete." >&2
    exit 1
  fi
done

if [[ -n "$(find "${SRC_DIR}/assets" -mindepth 1 -type d -print -quit)" ]]; then
  echo "[embed-spa] ERROR: ${SRC_DIR}/assets has a sub-directory. The Go asset handler serves flat names only." >&2
  echo "[embed-spa] Fix chunkFileNames in vite.config.ts, or teach handleAsset about sub-directories." >&2
  exit 1
fi

INDEX_SIZE=$(wc -c < "${SRC_DIR}/index.html")
if [[ "${INDEX_SIZE}" -lt 200 ]]; then
  echo "[embed-spa] ERROR: ${SRC_DIR}/index.html is only ${INDEX_SIZE} bytes — looks like a placeholder, not a real Vite build." >&2
  exit 1
fi

echo "[embed-spa] Staging ${SRC_DIR} → ${DEST_DIR}"

cp "${SRC_DIR}/index.html" "${DEST_DIR}/index.html"

mkdir -p "${DEST_DIR}/assets"
find "${DEST_DIR}/assets" -mindepth 1 ! -name placeholder.txt -delete
cp -r "${SRC_DIR}/assets/." "${DEST_DIR}/assets/"

CHUNK_COUNT=$(find "${DEST_DIR}/assets" -maxdepth 1 -type f -name 'chunk-*.js' | wc -l)
echo "[embed-spa] Staged entry + stylesheet + ${CHUNK_COUNT} route chunks."

if command -v bun >/dev/null 2>&1; then
  if ! bun "${GOV_DIR}/scripts/spa-source-stamp.ts" write; then
    echo "[embed-spa] WARNING: source stamp not written (the old freshness rules apply)." >&2
    if [[ "${SSG_EMBED_STRICT:-}" == "1" ]]; then
      echo "[embed-spa] ERROR: SSG_EMBED_STRICT=1 and no source stamp can be written." >&2
      exit 1
    fi
  fi
  if [[ "${SSG_EMBED_STRICT:-}" == "1" && ! -s "${DEST_DIR}/embed-source.stamp" ]]; then
    echo "[embed-spa] ERROR: SSG_EMBED_STRICT=1 and no source stamp was written." >&2
    exit 1
  fi
else
  rm -f "${DEST_DIR}/embed-source.stamp"
  echo "[embed-spa] WARNING: bun not found, source stamp not written." >&2
  if [[ "${SSG_EMBED_STRICT:-}" == "1" ]]; then
    echo "[embed-spa] ERROR: SSG_EMBED_STRICT=1 and no source stamp can be written." >&2
    exit 1
  fi
fi

echo "[embed-spa] Done. Staged files:"
find "${DEST_DIR}" -type f | sort | sed "s|${DEST_DIR}/||"
echo ""
echo "[embed-spa] Next step: rebuild the Go binary to embed the new SPA."
