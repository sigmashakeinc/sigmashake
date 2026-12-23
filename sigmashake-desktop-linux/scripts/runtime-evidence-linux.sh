#!/usr/bin/env bash
set -euo pipefail

publish=0
case "${1:-}" in
  "") ;;
  --publish) publish=1 ;;
  *)
    echo "usage: runtime-evidence-linux.sh [--publish]" >&2
    exit 2
    ;;
esac

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
app_dir="$(dirname "$here")"

for tool in xvfb-run dbus-run-session go; do
  command -v "$tool" >/dev/null 2>&1 || {
    echo "runtime-evidence-linux: missing tool: $tool" >&2
    exit 1
  }
done

app_version="$(sed -nE 's/.*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$app_dir/package.json" | head -1)"
[ -n "$app_version" ] || {
  echo "runtime-evidence-linux: no version in package.json" >&2
  exit 1
}

gocache="${GOCACHE:-$(go env GOCACHE)}"

scratch="$(mktemp -d "${TMPDIR:-/tmp}/ssg-rtev.XXXXXX")"
cleanup() {
  if [ -n "${scratch:-}" ] && [ -d "$scratch" ]; then
    find "$scratch" -depth -delete
  fi
}
trap cleanup EXIT

evidence="$scratch/evidence"
log="$scratch/go-test.log"
mkdir -p "$evidence" "$scratch/xdg/data" "$scratch/xdg/config" "$scratch/xdg/cache"

export SSG_DESKTOP_RTEV_DIR="$evidence"
export SSG_DESKTOP_RTEV_APP_VERSION="$app_version"
export GOCACHE="$gocache"
export XDG_DATA_HOME="$scratch/xdg/data"
export XDG_CONFIG_HOME="$scratch/xdg/config"
export XDG_CACHE_HOME="$scratch/xdg/cache"
export WEBKIT_DISABLE_COMPOSITING_MODE=1
export WEBKIT_DISABLE_DMABUF_RENDERER=1
export NO_AT_BRIDGE=1
export LC_ALL=C

status=0
env -u WAYLAND_DISPLAY GDK_BACKEND=x11 \
  xvfb-run -a -s '-screen 0 1280x800x24' \
  dbus-run-session -- \
  go test -C "$app_dir" -p 1 -tags webkit2_41,ssgrtev,desktop,production -count=1 -run '^TestRTEV' -v ./internal/webview/ ./internal/ssfwview/ . \
  2>&1 | tee "$log" || status=1

echo
echo "== sentinel files in $evidence =="
shopt -s nullglob
files=("$evidence"/*.json)
for f in "${files[@]}"; do
  echo "-- $f"
  cat "$f"
done

if [ "$status" -ne 0 ] || grep -q '^--- FAIL' "$log"; then
  echo "runtime-evidence-linux: TestRTEV tests FAILED; nothing published" >&2
  exit 1
fi
if [ "${#files[@]}" -eq 0 ]; then
  echo "runtime-evidence-linux: tests passed but no sentinel was written" >&2
  exit 1
fi

if [ "$publish" -eq 1 ]; then
  dest="${SIGMASHAKE_HOME:-$HOME/.sigmashake}/desktop-runtime-evidence"
  mkdir -p "$dest"
  for f in "${files[@]}"; do
    install -m 0600 "$f" "$dest/$(basename "$f")"
  done
  echo "published ${#files[@]} sentinel(s) to $dest"
fi
