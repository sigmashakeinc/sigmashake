#!/usr/bin/env bash
# embed-agentkit.sh — Stage the catalog and the starter pack into the Go embed
# directory of gov. Mirrors sigmashake-gov/go/scripts/embed-factory-plugin.sh.
#
# Source:  sigmashake-agentkit/catalog.json + sigmashake-agentkit/starter/**
# Dest:    sigmashake-gov/go/internal/agentkit/assets/
#
# The script copies the source files, then writes assets/STAMP. STAMP is the
# sha256 of the sorted source file list with the file contents. The script is
# idempotent. Before the copy, it deletes the old files inside the dest dir
# (and only inside it), so a file that left the sources leaves the assets too.
#
# --print-stamp: print the stamp (64 hex chars + newline) and write nothing.
# --check:       exit 1 when the dest dir is not an exact copy of the sources.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
KIT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
REPO_ROOT="$(cd "${KIT_DIR}/.." && pwd)"
DEST_DIR="${REPO_ROOT}/sigmashake-gov/go/internal/agentkit/assets"
MODE="embed"

case "${1:-}" in
  "") ;;
  --print-stamp) MODE="print"; shift ;;
  --check) MODE="check"; shift ;;
  *) echo "Usage: $(basename "${BASH_SOURCE[0]}") [--print-stamp|--check]" >&2; exit 2 ;;
esac
if [[ $# -gt 0 ]]; then
  echo "Usage: $(basename "${BASH_SOURCE[0]}") [--print-stamp|--check]" >&2
  exit 2
fi

list_inputs() {
  (
    cd "${KIT_DIR}"
    printf '%s\n' catalog.json
    find starter -type f -print
  ) | LC_ALL=C sort
}

sha256_stream() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 | awk '{print $1}'
  else
    echo "[embed-agentkit] ERROR: sha256sum or shasum is required to stamp the assets." >&2
    return 1
  fi
}

# compute_stamp: the single source of truth for the stamp. The embed run,
# --print-stamp, and --check all use it.
compute_stamp() {
  {
    while IFS= read -r relative_path; do
      printf '%s\0' "${relative_path}"
      cat "${KIT_DIR}/${relative_path}"
      printf '\0'
    done < <(list_inputs)
  } | sha256_stream
}

if [[ ! -f "${KIT_DIR}/catalog.json" || ! -d "${KIT_DIR}/starter" ]]; then
  echo "[embed-agentkit] ERROR: catalog.json or starter/ is missing in ${KIT_DIR}." >&2
  exit 1
fi

SOURCE_STAMP="$(compute_stamp)"

if [[ "${MODE}" == "print" ]]; then
  echo "${SOURCE_STAMP}"
  exit 0
fi

if [[ "${MODE}" == "check" ]]; then
  if [[ ! -d "${DEST_DIR}" || "$(cat "${DEST_DIR}/STAMP" 2>/dev/null || true)" != "${SOURCE_STAMP}" ]]; then
    echo "[embed-agentkit] ERROR: assets are stale. Run: bun run agentkit:embed" >&2
    exit 1
  fi
  while IFS= read -r relative_path; do
    cmp -s "${KIT_DIR}/${relative_path}" "${DEST_DIR}/${relative_path}" || {
      echo "[embed-agentkit] ERROR: ${relative_path} differs. Run: bun run agentkit:embed" >&2
      exit 1
    }
  done < <(list_inputs)
  extra="$(cd "${DEST_DIR}" && find . -type f ! -name STAMP | sed 's|^\./||' | LC_ALL=C sort | diff - <(list_inputs) || true)"
  if [[ -n "${extra}" ]]; then
    echo "[embed-agentkit] ERROR: assets hold files that the sources do not. Run: bun run agentkit:embed" >&2
    exit 1
  fi
  exit 0
fi

# Guard: the dest dir must be the expected path. Delete only inside it.
case "${DEST_DIR}" in
  */sigmashake-gov/go/internal/agentkit/assets) ;;
  *) echo "[embed-agentkit] ERROR: unexpected dest dir ${DEST_DIR}." >&2; exit 1 ;;
esac
mkdir -p "${DEST_DIR}"
find "${DEST_DIR}" -mindepth 1 -delete

echo "[embed-agentkit] Staging ${KIT_DIR} -> ${DEST_DIR}"
while IFS= read -r relative_path; do
  mkdir -p "${DEST_DIR}/$(dirname "${relative_path}")"
  cp "${KIT_DIR}/${relative_path}" "${DEST_DIR}/${relative_path}"
  echo "[embed-agentkit]   copied ${relative_path}"
done < <(list_inputs)

printf '%s\n' "${SOURCE_STAMP}" > "${DEST_DIR}/STAMP"
echo "[embed-agentkit] Done. STAMP ${SOURCE_STAMP}"
