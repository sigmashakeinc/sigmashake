#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../../.." && pwd)"
GOV_DIR="${REPO_ROOT}/sigmashake-gov"
SRC_DIR="${GOV_DIR}/plugin-terminal/dist-plugin"
DEST_DIR="${SCRIPT_DIR}/../internal/server/terminal_plugin_dist"

list_stamp_inputs() {
  (
    cd "${GOV_DIR}"
    find src/client -type f ! -name '.DS_Store' -print
    find plugin-terminal \
      \( -type d \( \
        -name dist-plugin -o \
        -name dist -o \
        -name node_modules -o \
        -name coverage -o \
        -name .cache -o \
        -name .tmp -o \
        -name tmp -o \
        -name .turbo \
      \) -prune \) -o \
      \( -type f ! -name '.DS_Store' -path 'plugin-terminal/src/*' -print \)
    find ../sigmashake-design/vendor/react-bits \
      \( -type d \( \
        -name dist-plugin -o \
        -name dist -o \
        -name node_modules -o \
        -name coverage -o \
        -name .cache -o \
        -name .tmp -o \
        -name tmp -o \
        -name .turbo \
      \) -prune \) -o \
      \( -type f ! -name '.DS_Store' -print \)
    printf '%s\n' \
      vite.plugin-terminal.config.ts \
      vite.reactbits-patches.ts \
      scripts/build-terminal-plugin.ts \
      tsconfig.json \
      package.json \
      bun.lock \
      go/scripts/embed-terminal-plugin.sh \
      ../sigmashake-design/shell.css \
      ../sigmashake-design/console-shell.css \
      ../shared/design-tokens/shell.css \
      ../shared/design-tokens/console-tokens.css
  ) | LC_ALL=C sort
}

sha256_stream() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  else
    echo "[embed-terminal-plugin] ERROR: sha256sum or shasum is required to stamp the bundle." >&2
    return 1
  fi
}

compute_stamp() {
  {
    while IFS= read -r relative_path; do
      printf '%s\0' "${relative_path}"
      cat "${GOV_DIR}/${relative_path}"
      printf '\0'
    done < <(list_stamp_inputs)
  } | sha256_stream
}

if [[ ! -d "${SRC_DIR}" ]]; then
  echo "[embed-terminal-plugin] ERROR: ${SRC_DIR} not found. Run: cd sigmashake-gov && bun run build:plugin:terminal" >&2
  exit 1
fi

if [[ ! -f "${SRC_DIR}/index.html" ]]; then
  echo "[embed-terminal-plugin] ERROR: ${SRC_DIR}/index.html missing. The plugin build is incomplete." >&2
  exit 1
fi

INDEX_SIZE=$(wc -c < "${SRC_DIR}/index.html")
if [[ "${INDEX_SIZE}" -lt 100 ]]; then
  echo "[embed-terminal-plugin] ERROR: ${SRC_DIR}/index.html is only ${INDEX_SIZE} bytes — looks like a placeholder, not a real bundle." >&2
  exit 1
fi

SOURCE_STAMP="$(compute_stamp)"
BUILD_STAMP_FILE="${SRC_DIR}/source-stamp.txt"
if [[ ! -f "${BUILD_STAMP_FILE}" ]]; then
  echo "[embed-terminal-plugin] ERROR: dist-plugin was not built from this source tree; run bun run build:plugin:terminal first. (${BUILD_STAMP_FILE} is missing)" >&2
  exit 1
fi
BUILD_STAMP="$(cat "${BUILD_STAMP_FILE}")"
if [[ "${BUILD_STAMP}" != "${SOURCE_STAMP}" ]]; then
  echo "[embed-terminal-plugin] ERROR: dist-plugin was not built from this source tree; run bun run build:plugin:terminal first. (build stamp ${BUILD_STAMP} != source stamp ${SOURCE_STAMP})" >&2
  exit 1
fi

echo "[embed-terminal-plugin] Staging ${SRC_DIR} → ${DEST_DIR}"

for f in index.html app.js app.css; do
  if [[ -f "${SRC_DIR}/${f}" ]]; then
    cp "${SRC_DIR}/${f}" "${DEST_DIR}/${f}"
    echo "[embed-terminal-plugin]   copied ${f}"
  else
    echo "[embed-terminal-plugin]   WARNING: ${f} not found in source — skipping" >&2
    if [[ "${SSG_EMBED_STRICT:-}" == "1" ]]; then
      echo "[embed-terminal-plugin] ERROR: SSG_EMBED_STRICT=1 and ${f} is missing from the build output." >&2
      exit 1
    fi
  fi
done

if [[ -f "${DEST_DIR}/index.html" ]]; then
  STAMP_SHA="${SOURCE_STAMP}"
  STAMP_TMP="${DEST_DIR}/index.html.stamp-tmp"
  awk -v stamp="<!-- ssg-terminal-plugin-stamp:${STAMP_SHA} -->" '
    /<!-- ssg-terminal-plugin-stamp:/ { next }
    /<\/html>/ { print stamp }
    { print }
  ' "${DEST_DIR}/index.html" > "${STAMP_TMP}" && mv "${STAMP_TMP}" "${DEST_DIR}/index.html"
  echo "[embed-terminal-plugin]   stamped index.html (composite @ ${STAMP_SHA})"
fi

echo "[embed-terminal-plugin] Done. Staged files:"
find "${DEST_DIR}" -maxdepth 1 -type f | sort | sed "s|${DEST_DIR}/||"
echo ""
echo "[embed-terminal-plugin] Next step: rebuild the Go binary to embed the new plugin bundle."
