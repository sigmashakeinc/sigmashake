#!/usr/bin/env bash

CHILD_DAEMON_EXES=(sigmashake-vitals.exe openrigd.exe)

child_buildinfo() {
  local f="$1" go_cmd="${GO:-go}"
  if command -v "$go_cmd" >/dev/null 2>&1; then
    "$go_cmd" version -m "$f" 2>/dev/null || true
  else
    LC_ALL=C grep -aoE 'build[[:space:]]+-tags=[^[:space:]]*' "$f" 2>/dev/null || true
  fi
}

child_require_bundled() {
  local f="$1" info
  [[ -s "$f" ]] || { echo "FATAL: $f is missing or empty. Stage the child daemons: bash build/stage-child-daemons.sh" >&2; exit 1; }
  info="$(child_buildinfo "$f")"
  if ! grep -Eq '^[[:space:]]*build[[:space:]]+-tags=([^[:space:]]*,)?ssgbundled(,[^[:space:]]*)?[[:space:]]*$' <<<"$info"; then
    echo "FATAL: $f was not built with -tags ssgbundled. Never package an ungated daemon." >&2
    echo "       Rebuild it: go build -tags ssgbundled ... or run: bash build/stage-child-daemons.sh" >&2
    exit 1
  fi
}

child_require_bundled_dir() {
  local d="$1" n
  for n in "${CHILD_DAEMON_EXES[@]}"; do child_require_bundled "$d/$n"; done
}

child_strip() {
  local d="$1" n
  for n in "${CHILD_DAEMON_EXES[@]}"; do rm -f "$d/$n"; done
}

child_assert_absent() {
  local d="$1" n
  for n in "${CHILD_DAEMON_EXES[@]}"; do
    if [[ -e "$d/$n" ]]; then
      echo "FATAL: $d/$n is in the Store package. The Store lane must not ship the child daemons." >&2
      exit 1
    fi
  done
}
