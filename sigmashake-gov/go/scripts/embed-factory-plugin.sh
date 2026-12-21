#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
FACTORY_DIR="${REPO_ROOT}/sigmashake-factory"
SRC_DIR="${FACTORY_DIR}/dist-plugin"
DEST_DIR="${SCRIPT_DIR}/../internal/server/factory_plugin_dist"

PRINT_STAMP=0
if [[ $# -gt 0 ]]; then
  case "$1" in
    --print-stamp)
      PRINT_STAMP=1
      shift
      ;;
    *)
      echo "Usage: $(basename "${BASH_SOURCE[0]}") [--print-stamp]" >&2
      exit 2
      ;;
  esac
fi
if [[ $# -gt 0 ]]; then
  echo "Usage: $(basename "${BASH_SOURCE[0]}") [--print-stamp]" >&2
  exit 2
fi

list_stamp_inputs() {
  (
    cd "${FACTORY_DIR}"
    find src -type f -print
    find ../sigmashake-gov/src/client/terminal/factoryBoard -type f ! -name '*.test.*' -print
    find ../sigmashake-prompt/src/engine -type f ! -name '*.test.*' -print
    printf '%s\n' \
      index.html \
      vite.config.ts \
      vite.engine.config.ts \
      tsconfig.json \
      package.json \
      bun.lock \
      plugin.toml \
      boardAlias.ts \
      ../sigmashake-gov/go/scripts/embed-factory-plugin.sh \
      ../sigmashake-gov/src/client/lib/csrf.ts \
      ../sigmashake-gov/src/client/lib/timers.ts \
      ../sigmashake-gov/src/client/terminal/paneTree.ts \
      ../sigmashake-gov/src/client/terminal/nanoid.ts \
      ../sigmashake-gov/src/client/components/run/RunHeader.tsx \
      ../sigmashake-gov/src/client/components/run/StatusGlyph.tsx \
      ../sigmashake-gov/src/client/components/run/StepRow.tsx \
      ../sigmashake-gov/src/client/components/run/run-status.ts
  ) | LC_ALL=C sort
}

sha256_stream() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  else
    echo "[embed-factory-plugin] ERROR: sha256sum or shasum is required to stamp the bundle." >&2
    return 1
  fi
}

compute_stamp() {
  {
    while IFS= read -r relative_path; do
      printf '%s\0' "${relative_path}"
      cat "${FACTORY_DIR}/${relative_path}"
      printf '\0'
    done < <(list_stamp_inputs)
  } | sha256_stream
}

if [[ "${PRINT_STAMP}" -eq 1 ]]; then
  if [[ ! -d "${FACTORY_DIR}" ]]; then
    echo "[embed-factory-plugin] ERROR: ${FACTORY_DIR} not found — cannot compute stamp." >&2
    exit 1
  fi
  compute_stamp
  exit 0
fi

if [[ ! -d "${SRC_DIR}" ]]; then
  echo "[embed-factory-plugin] SKIP: ${SRC_DIR} not found (plugin not built yet)." >&2
  echo "[embed-factory-plugin] Placeholder bundle remains in ${DEST_DIR}." >&2
  exit 0
fi

if [[ ! -f "${SRC_DIR}/index.html" ]]; then
  echo "[embed-factory-plugin] SKIP: ${SRC_DIR}/index.html missing — plugin build incomplete." >&2
  exit 0
fi

INDEX_SIZE=$(wc -c < "${SRC_DIR}/index.html")
if [[ "${INDEX_SIZE}" -lt 100 ]]; then
  echo "[embed-factory-plugin] ERROR: ${SRC_DIR}/index.html is only ${INDEX_SIZE} bytes — looks like a placeholder, not a real bundle." >&2
  exit 1
fi

SOURCE_STAMP="$(compute_stamp)"
BUILD_STAMP_FILE="${SRC_DIR}/source-stamp.txt"
if [[ ! -f "${BUILD_STAMP_FILE}" ]]; then
  echo "[embed-factory-plugin] ERROR: dist-plugin was not built from this source tree; run bun run build:plugin first. (${BUILD_STAMP_FILE} is missing)" >&2
  exit 1
fi
BUILD_STAMP="$(cat "${BUILD_STAMP_FILE}")"
if [[ "${BUILD_STAMP}" != "${SOURCE_STAMP}" ]]; then
  echo "[embed-factory-plugin] ERROR: dist-plugin was not built from this source tree; run bun run build:plugin first. (build stamp ${BUILD_STAMP} != source stamp ${SOURCE_STAMP})" >&2
  exit 1
fi

if [[ ! -f "${SRC_DIR}/preflight-engine.js" ]]; then
  echo "[embed-factory-plugin] ERROR: ${SRC_DIR}/preflight-engine.js not found — run bun run build:plugin first (it builds the engine file after the page)." >&2
  exit 1
fi

echo "[embed-factory-plugin] Staging ${SRC_DIR} → ${DEST_DIR}"

for f in index.html app.js app.css; do
  if [[ -f "${SRC_DIR}/${f}" ]]; then
    cp "${SRC_DIR}/${f}" "${DEST_DIR}/${f}"
    echo "[embed-factory-plugin]   copied ${f}"
  else
    echo "[embed-factory-plugin]   WARNING: ${f} not found in source — skipping" >&2
  fi
done

ENGINE_FILE="preflight-engine.js"
ENGINE_DEST="${SCRIPT_DIR}/../internal/server/factory_engine_dist"
ENGINE_MANIFEST="${SCRIPT_DIR}/../internal/server/factory_engine_manifest.json"
mkdir -p "${ENGINE_DEST}"
cp "${SRC_DIR}/${ENGINE_FILE}" "${ENGINE_DEST}/${ENGINE_FILE}"
ENGINE_SHA="$(sha256_stream < "${ENGINE_DEST}/${ENGINE_FILE}")"
ENGINE_SIZE="$(wc -c < "${ENGINE_DEST}/${ENGINE_FILE}" | tr -d '[:space:]')"
printf '{\n  "file": "%s",\n  "sha256": "%s",\n  "size": %s\n}\n' \
  "${ENGINE_FILE}" "${ENGINE_SHA}" "${ENGINE_SIZE}" > "${ENGINE_MANIFEST}"
echo "[embed-factory-plugin]   staged ${ENGINE_FILE} (owner embed) and its manifest (${ENGINE_SHA})"

if [[ -f "${DEST_DIR}/index.html" ]]; then
  STAMP_SHA="${SOURCE_STAMP}"
  STAMP_TMP="${DEST_DIR}/index.html.stamp-tmp"
  awk -v stamp="<!-- ssg-factory-plugin-stamp:${STAMP_SHA} -->" '
    /<!-- ssg-factory-plugin-stamp:/ { next }
    /<\/html>/ { print stamp }
    { print }
  ' "${DEST_DIR}/index.html" > "${STAMP_TMP}" && mv "${STAMP_TMP}" "${DEST_DIR}/index.html"
  echo "[embed-factory-plugin]   stamped index.html (composite @ ${STAMP_SHA})"
fi

echo "[embed-factory-plugin] Done. Staged files:"
find "${DEST_DIR}" -maxdepth 1 -type f | sort | sed "s|${DEST_DIR}/||"
echo ""
echo "[embed-factory-plugin] Next step: rebuild the Go binary to embed the new plugin bundle."
