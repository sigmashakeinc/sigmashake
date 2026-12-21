#!/usr/bin/env bash
set -euo pipefail

PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MONO_ROOT="${MONO_ROOT:-$(cd "$PROJECT_ROOT/.." && pwd)}"
OUT_DIR="${1:-$PROJECT_ROOT/src/SigmaShake.Desktop/binaries}"
GO_BIN="${GO:-go}"
export GO="$GO_BIN"

# shellcheck source=lib/child-daemons.sh
. "$PROJECT_ROOT/build/lib/child-daemons.sh"

HAVE_GO=0
command -v "$GO_BIN" >/dev/null 2>&1 && HAVE_GO=1

mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"
trap 'rm -f "$OUT_DIR"/.*.stage."$$"' EXIT

stage_one() {
  local name="$1" override="$2" dir="$3" flags="$4" pkg="$5" tmp
  tmp="$OUT_DIR/.$name.stage.$$"
  if [[ -n "$override" ]]; then
    [[ -f "$override" ]] || { echo "FATAL: override file $override not found" >&2; exit 1; }
    cp "$override" "$tmp"
  elif [[ "$HAVE_GO" == 1 ]]; then
    [[ -d "$dir" ]] || { echo "FATAL: $dir not found" >&2; exit 1; }
    # shellcheck disable=SC2086
    ( cd "$dir" && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 "$GO_BIN" build -tags ssgbundled $flags -o "$tmp" "$pkg" )
    echo "==> built $OUT_DIR/$name"
  else
    [[ -f "$OUT_DIR/$name" ]] || {
      echo "FATAL: $GO_BIN not found and $OUT_DIR/$name is missing." >&2
      echo "       Run this script on a Go host, or sync the tagged $name into $OUT_DIR." >&2
      exit 1
    }
    [[ "$(head -c 2 "$OUT_DIR/$name")" == "MZ" ]] || { echo "FATAL: $name is not a PE file" >&2; exit 1; }
    child_require_bundled "$OUT_DIR/$name"
    echo "==> kept $OUT_DIR/$name (checked in place)"
    return
  fi
  [[ -s "$tmp" ]] || { echo "FATAL: $name is missing or empty" >&2; exit 1; }
  [[ "$(head -c 2 "$tmp")" == "MZ" ]] || { echo "FATAL: $name is not a PE file" >&2; exit 1; }
  child_require_bundled "$tmp"
  mv -f "$tmp" "$OUT_DIR/$name"
}

stage_one sigmashake-vitals.exe "${VITALS_BIN:-}"   "$MONO_ROOT/sigmashake-vitals/go" ""                    ./cmd/sigmashake-vitals
stage_one openrigd.exe          "${OPENRIGD_BIN:-}" "$MONO_ROOT/sigmashake-openrig"   "-ldflags=-H=windowsgui" ./cmd/openrigd
echo "==> staged the child daemons in $OUT_DIR"
