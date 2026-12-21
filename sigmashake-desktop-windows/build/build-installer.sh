#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
NSI="$PROJECT_ROOT/installers/windows/SigmaShakeDesktop-Setup.nsi"
PUBLISH_SC="$PROJECT_ROOT/publish/self-contained"
ASSETS_DIR="$PROJECT_ROOT/src/SigmaShake.Desktop/assets"
DIST_DIR="$PROJECT_ROOT/dist"

# shellcheck source=lib/child-daemons.sh
source "$SCRIPT_DIR/lib/child-daemons.sh"

command -v jq >/dev/null 2>&1 || { echo "✗ jq not found" >&2; exit 1; }
command -v bun >/dev/null 2>&1 || { echo "✗ bun not found" >&2; exit 1; }

assert_gui_subsystem() {
  local f="$1" pe off sub
  [[ -f "$f" ]] || { echo "✗ $f missing — stage the GUI-subsystem ssg-hookw as binaries/ssg-hookw.exe first" >&2; exit 1; }
  pe=$(od -An -j 60 -N 4 -tu1 "$f" | awk '{print $1 + $2*256 + $3*65536 + $4*16777216}')
  off=$((pe + 92))
  sub=$(od -An -j "$off" -N 2 -tu1 "$f" | awk '{print $1 + $2*256}')
  if [[ "$sub" != "2" ]]; then
    echo "✗ $f PE subsystem=$sub (need 2=WINDOWS_GUI). A console-subsystem ssg flashes conhost windows on launch — stage ssg-hookw-win32-x64.exe, not ssg-win32-x64.exe." >&2
    exit 1
  fi
}

assert_console_subsystem() {
  local f="$1" pe off sub
  [[ -f "$f" ]] || { echo "✗ $f missing — stage the console ssg as binaries/ssg.exe first" >&2; exit 1; }
  pe=$(od -An -j 60 -N 4 -tu1 "$f" | awk '{print $1 + $2*256 + $3*65536 + $4*16777216}')
  off=$((pe + 92))
  sub=$(od -An -j "$off" -N 2 -tu1 "$f" | awk '{print $1 + $2*256}')
  [[ "$sub" == "3" ]] || { echo "✗ $f PE subsystem=$sub (need 3=WINDOWS_CUI)." >&2; exit 1; }
}

VERSION="$(jq -r .version "$PROJECT_ROOT/package.json")"
[[ "$VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "✗ bad version: $VERSION" >&2; exit 1; }

[[ -f "$PUBLISH_SC/SigmaShakeDesktop.exe" ]] || { echo "✗ missing $PUBLISH_SC/SigmaShakeDesktop.exe — run build/release.sh --self-contained-only first" >&2; exit 1; }
assert_gui_subsystem "$PUBLISH_SC/binaries/ssg-hookw.exe"
assert_console_subsystem "$PUBLISH_SC/binaries/ssg.exe"
child_require_bundled_dir "$PUBLISH_SC/binaries"
[[ -f "$NSI" ]]                             || { echo "✗ missing $NSI" >&2; exit 1; }

resolve_makensis() {
  command -v makensis >/dev/null 2>&1 && { command -v makensis; return; }
  for d in "$HOME"/.sigmashake/toolchain/nsis-*; do
    for c in "$d/makensis.exe" "$d/Bin/makensis.exe"; do
      [[ -x "$c" ]] && { echo "$c"; return; }
    done
  done
  echo ""
}
MAKENSIS="$(resolve_makensis)"
[[ -n "$MAKENSIS" ]] || { echo "✗ makensis not found (PATH or ~/.sigmashake/toolchain/nsis-*)" >&2; exit 1; }

OUT_EXE="$DIST_DIR/SigmaShakeDesktop-Setup-$VERSION.exe"
mkdir -p "$DIST_DIR"
rm -f "$OUT_EXE"

w() { cygpath -w "$1"; }

echo "==> makensis SigmaShakeDesktop-Setup-$VERSION.exe  [$MAKENSIS]"
export SSG_SIGN_REQUIRE="${SSG_SIGN_REQUIRE:-0}"
MAKENSIS_LOG="$(mktemp)"
MSYS2_ARG_CONV_EXCL='*' "$MAKENSIS" \
  /V2 \
  "/DVERSION=$VERSION" \
  "/DBUILD_DIR=$(w "$PUBLISH_SC")" \
  "/DASSETS_DIR=$(w "$ASSETS_DIR")" \
  "/DOUT_FILE=$(w "$OUT_EXE")" \
  "/DPROJECT_ROOT=$(w "$PROJECT_ROOT")" \
  "$(w "$NSI")" 2>&1 | tee "$MAKENSIS_LOG"

if grep -qE "refusing to ship|✗ signtool|sign-files: aborting|file\(s\) not found" "$MAKENSIS_LOG"; then
  rm -f "$MAKENSIS_LOG"
  echo "✗ Uninstall.exe signing failed inside the NSIS !uninstfinalize hook (see log above) — refusing to ship an installer with an unsigned/mis-signed uninstaller." >&2
  exit 1
fi
rm -f "$MAKENSIS_LOG"

[[ -f "$OUT_EXE" ]] || { echo "✗ makensis did not produce $OUT_EXE" >&2; exit 1; }
echo "    -> $OUT_EXE ($(stat --format=%s "$OUT_EXE" 2>/dev/null || stat -f%z "$OUT_EXE") bytes)"

echo "==> Authenticode-sign the installer"
SSG_SIGN_REQUIRE="${SSG_SIGN_REQUIRE:-0}" bun "$SCRIPT_DIR/sign-files.ts" "$OUT_EXE"

MANIFEST="$DIST_DIR/.host-bundles.txt"
TRIPLE="win32-x64"
if [[ -f "$MANIFEST" ]]; then
  grep -v "SigmaShakeDesktop-Setup-" "$MANIFEST" > "$MANIFEST.tmp" || true
  mv "$MANIFEST.tmp" "$MANIFEST"
fi
echo "$OUT_EXE|$TRIPLE" >> "$MANIFEST"

echo "✓ signed installer staged: $OUT_EXE"
echo "  manifest now:"; sed 's/^/    /' "$MANIFEST"
