#!/usr/bin/env bash
set -euo pipefail

DO_FDD=1
DO_SC=1
case "${1:-}" in
  --framework-dependent-only) DO_SC=0 ;;
  --self-contained-only)      DO_FDD=0 ;;
  "" ) ;;
  * ) echo "unknown arg: $1" >&2; exit 2 ;;
esac

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
CSPROJ="$PROJECT_ROOT/src/SigmaShake.Desktop/SigmaShake.Desktop.csproj"
PUBLISH_DIR="$PROJECT_ROOT/publish"
DIST_DIR="$PROJECT_ROOT/dist"
RID="win-x64"
TRIPLE="win32-x64"
UPDATES_BASE="https://github.com/sigmashakeinc/sigmashake/releases/download/updates"
NOTICE_JSON='{"id":"oss-2026-12","text":"SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake","url":"https://github.com/sigmashakeinc/sigmashake"}'

_TIMING_LIB="$PROJECT_ROOT/../sigmashake-dist/scripts/lib/timing.sh"
if [[ -f "$_TIMING_LIB" ]]; then
  # shellcheck source=/dev/null
  source "$_TIMING_LIB"
else
  phase_start() { :; }
  phase_end() { :; }
fi

[[ -f "$CSPROJ" ]] || { echo "project not found: $CSPROJ" >&2; exit 1; }

# shellcheck source=lib/child-daemons.sh
source "$SCRIPT_DIR/lib/child-daemons.sh"

resolve_dotnet() {
  if command -v dotnet >/dev/null 2>&1; then echo "dotnet"; return; fi
  if [[ -n "${DOTNET_ROOT:-}" && -x "$DOTNET_ROOT/dotnet.exe" ]]; then echo "$DOTNET_ROOT/dotnet.exe"; return; fi
  if [[ -x "$HOME/.dotnet/dotnet.exe" ]]; then echo "$HOME/.dotnet/dotnet.exe"; return; fi
  echo ""
}
DOTNET="$(resolve_dotnet)"
[[ -n "$DOTNET" ]] || { echo ".NET SDK not found (PATH, %DOTNET_ROOT%, or ~/.dotnet)." >&2; exit 1; }
command -v jq        >/dev/null 2>&1 || { echo "jq not found" >&2; exit 1; }
command -v sha256sum >/dev/null 2>&1 || { echo "sha256sum not found" >&2; exit 1; }

export DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1

VERSION="$(jq -r '.version' "$PROJECT_ROOT/package.json")"
RELEASE_BASE="https://github.com/sigmashakeinc/sigmashake/releases/download/desktop-windows-v$VERSION"
[[ -n "$VERSION" && "$VERSION" != "null" ]] || { echo "no version in package.json" >&2; exit 1; }

BSDTAR=""
for cand in /c/Windows/System32/tar.exe "$(command -v tar.exe 2>/dev/null || true)"; do
  [[ -x "$cand" ]] && { BSDTAR="$cand"; break; }
done
make_zip() {
  local out="$1" src="$2"
  if command -v 7z >/dev/null 2>&1; then
    ( cd "$src" && 7z -bso0 -bsp0 a -tzip "$out" "." >/dev/null )
  elif [[ -n "$BSDTAR" ]]; then
    "$BSDTAR" -a -c -f "$out" -C "$src" .
  else
    echo "no zip archiver (need 7z or Windows System32 bsdtar)" >&2; exit 1
  fi
}

assert_gui_subsystem() {
  local f="$1" pe off sub
  [[ -f "$f" ]] || { echo "FATAL: $f missing — stage the GUI-subsystem ssg-hookw as binaries/ssg-hookw.exe" >&2; exit 1; }
  pe=$(od -An -j 60 -N 4 -tu1 "$f" | awk '{print $1 + $2*256 + $3*65536 + $4*16777216}')
  off=$((pe + 92))
  sub=$(od -An -j "$off" -N 2 -tu1 "$f" | awk '{print $1 + $2*256}')
  if [[ "$sub" != "2" ]]; then
    echo "FATAL: $f PE subsystem=$sub (need 2=WINDOWS_GUI). A console-subsystem ssg flashes conhost windows on launch — stage ssg-hookw-win32-x64.exe, not ssg-win32-x64.exe." >&2
    exit 1
  fi
}

assert_console_subsystem() {
  local f="$1" pe off sub
  [[ -f "$f" ]] || { echo "FATAL: $f missing — stage the console ssg as binaries/ssg.exe" >&2; exit 1; }
  pe=$(od -An -j 60 -N 4 -tu1 "$f" | awk '{print $1 + $2*256 + $3*65536 + $4*16777216}')
  off=$((pe + 92))
  sub=$(od -An -j "$off" -N 2 -tu1 "$f" | awk '{print $1 + $2*256}')
  if [[ "$sub" != "3" ]]; then
    echo "FATAL: $f PE subsystem=$sub (need 3=WINDOWS_CUI). The PATH-facing ssg must be ssg-win32-x64.exe, not ssg-hookw." >&2
    exit 1
  fi
}

assert_ssg_version_fresh() {
  local f="$1" gov_ver ssg_ver
  gov_ver="$(jq -r '.version' "$GOV_ROOT/package.json")"
  ssg_ver="$("$f" --version 2>/dev/null | grep -oE '[0-9]+\.[0-9]+\.[0-9]+[^[:space:]]*' | head -1)"
  [[ -n "$ssg_ver" ]] || { echo "FATAL: could not read --version from staged ssg ($f)" >&2; exit 1; }
  if [[ "$ssg_ver" != "$gov_ver" ]]; then
    echo "FATAL: staged ssg is STALE: $f reports $ssg_ver but sigmashake-gov/package.json is $gov_ver." >&2
    echo "  Rebuild the win32 Go ssg before publishing (a stale binary ships a build whose newer" >&2
    echo "  governance logic is missing and makes the SBOM misreport):" >&2
    echo "    SSG_CLI_RUNTIME=go bash ../sigmashake-dist/scripts/build-protected.sh" >&2
    exit 1
  fi
  echo "==> staged ssg version $ssg_ver matches sigmashake-gov ($gov_ver)"
}

PUBLISH_OBF_ARGS=(-p:SSG_PUBLISH_OBFUSCATED=1)
LOG_DIR="$PUBLISH_DIR/logs"

run_publish() {
  local label="$1" log
  shift
  mkdir -p "$LOG_DIR"
  log="$LOG_DIR/$label.log"
  if ! "$DOTNET" publish "$@" >"$log" 2>&1; then
    tail -n 40 "$log" >&2
    echo "FATAL: dotnet publish ($label) failed. Full log: $log" >&2
    exit 1
  fi
  if ! grep -q "Obfuscar: publishing the obfuscated assembly" "$log"; then
    echo "FATAL: publish ($label) did not use the obfuscated assembly: the log has no 'Obfuscar: publishing the obfuscated assembly' line." >&2
    echo "  Check that PUBLISH_OBF_ARGS reached this 'dotnet publish' and that SSG_NO_OBFUSCATE is not set. Log: $log" >&2
    exit 1
  fi
}

assert_obfuscated() {
  local f="$1" rc
  [[ -s "$f" ]] || { echo "FATAL: $f is missing or empty - cannot check obfuscation" >&2; exit 1; }
  grep -q "class PendingDedupeTracker" "$PROJECT_ROOT/src/SigmaShake.Desktop/Daemon/PendingAskPoller.cs" \
    || { echo "FATAL: 'class PendingDedupeTracker' is gone from PendingAskPoller.cs - update assert_obfuscated" >&2; exit 1; }
  grep -q "public sealed class StaleUnreapableException" "$PROJECT_ROOT/src/SigmaShake.Desktop/Daemon/DaemonHandles.cs" \
    || { echo "FATAL: 'public sealed class StaleUnreapableException' is gone from DaemonHandles.cs - update assert_obfuscated" >&2; exit 1; }
  rc=0; grep -aq "StaleUnreapableException" "$f" || rc=$?
  if [[ "$rc" != 0 ]]; then
    echo "FATAL: positive control failed (grep rc=$rc): $f does not hold the public type name StaleUnreapableException. The file is not a readable assembly." >&2
    exit 1
  fi
  rc=0; grep -aq "PendingDedupeTracker" "$f" || rc=$?
  case "$rc" in
    0) echo "FATAL: $f still holds the internal type name 'PendingDedupeTracker' - this assembly is NOT obfuscated." >&2
       exit 1 ;;
    1) ;;
    *) echo "FATAL: grep failed (rc=$rc) on $f" >&2; exit 1 ;;
  esac
}

check_obfuscated_publish() {
  local csproj="$1" rid="$2" tmpdir
  tmpdir="$(mktemp -d)"
  run_publish check "$csproj" -c Release -r "$rid" --self-contained false \
    -p:PublishSingleFile=false -p:Version="$VERSION" "${PUBLISH_OBF_ARGS[@]}" \
    --no-restore -m:2 -o "$tmpdir"
  assert_obfuscated "$tmpdir/SigmaShakeDesktop.dll"
  rm -r "$tmpdir"
  echo "==> check publish: the obfuscated assembly was published and the internal type name is renamed"
}

assert_ssg_source_fresh() {
  local f="$1" sidecar commit expected_head
  sidecar="${f}.buildinfo"
  if [[ ! -f "$sidecar" ]]; then
    echo "FATAL: .buildinfo sidecar missing: $sidecar" >&2
    echo "  The binary must be cross-built on Linux at the current commit via:" >&2
    echo "    SSG_CLI_RUNTIME=go SSG_TARGETS=win32-x64 bash ../sigmashake-dist/scripts/build-protected.sh" >&2
    echo "  then synced to this peer (build-protected.sh writes the sidecar next to the artifact)." >&2
    exit 1
  fi
  local sidecar_sha actual_sha
  sidecar_sha="$(grep -m1 '^sha256=' "$sidecar" | cut -d= -f2 | tr -d '[:space:]')"
  actual_sha="$( { if command -v sha256sum >/dev/null 2>&1; then sha256sum "$f"; else shasum -a 256 "$f"; fi; } | cut -d' ' -f1 )"
  if [[ -z "$sidecar_sha" ]]; then
    echo "FATAL: .buildinfo sidecar has no sha256= binding: $sidecar" >&2
    echo "  Rebuild via build-protected.sh (it records the artifact hash) and re-sync." >&2
    exit 1
  fi
  if [[ "$sidecar_sha" != "$actual_sha" ]]; then
    echo "FATAL: .buildinfo sidecar does not describe this binary (hash mismatch):" >&2
    echo "  sidecar sha256 : $sidecar_sha" >&2
    echo "  binary  sha256 : $actual_sha  ($f)" >&2
    echo "  A stale binary was paired with a fresh sidecar — cross-build + re-sync both together." >&2
    exit 1
  fi
  commit="$(grep -m1 '^commit=' "$sidecar" | cut -d= -f2 | tr -d '[:space:]')"
  if [[ -z "$commit" || "$commit" == "UNKNOWN" ]]; then
    echo "FATAL: .buildinfo sidecar has no usable commit value (got: '${commit:-<empty>}'): $sidecar" >&2
    echo "  Cross-build on Linux at the current commit and re-sync." >&2
    exit 1
  fi
  expected_head="$(git -C "$GOV_ROOT" rev-parse HEAD 2>/dev/null || true)"
  if [[ -z "$expected_head" ]]; then
    echo "FATAL: could not resolve repo HEAD (git -C $GOV_ROOT rev-parse HEAD failed)" >&2
    exit 1
  fi
  if [[ "$commit" != "$expected_head" ]]; then
    echo "FATAL: staged ssg binary is STALE (1.0.7-class incident guard):" >&2
    echo "  binary built from commit : $commit" >&2
    echo "  current repo HEAD        : $expected_head" >&2
    echo "  The binary must be cross-built on Linux at the current commit via:" >&2
    echo "    SSG_CLI_RUNTIME=go SSG_TARGETS=win32-x64 bash ../sigmashake-dist/scripts/build-protected.sh" >&2
    echo "  then synced to this peer before re-running this script." >&2
    exit 1
  fi
  echo "==> staged ssg source-fresh: commit $commit matches repo HEAD"
}

echo "==> SigmaShake Desktop (Windows / C#) release $VERSION  [$DOTNET]"
mkdir -p "$DIST_DIR" "$PUBLISH_DIR"

resolve_bun() {
  if command -v bun >/dev/null 2>&1; then echo "bun"; return; fi
  [[ -x "$HOME/.bun/bin/bun" ]] && { echo "$HOME/.bun/bin/bun"; return; }
  echo ""
}
BUN="$(resolve_bun)"
[[ -n "$BUN" ]] || { echo "bun not found (PATH or ~/.bun/bin) — needed to bundle setup/wizard views" >&2; exit 1; }
_should_bundle_views=1
_VIEWS_DIR="$PROJECT_ROOT/src/SigmaShake.Desktop/views"
_VIEW_OUTS=(
  "$_VIEWS_DIR/setup/index.js"  "$_VIEWS_DIR/setup/index.html"  "$_VIEWS_DIR/setup/index.css"
  "$_VIEWS_DIR/wizard/index.js" "$_VIEWS_DIR/wizard/index.html" "$_VIEWS_DIR/wizard/index.css"
)
_MONO_ROOT="$(cd "$PROJECT_ROOT/.." 2>/dev/null && pwd || true)"
_VIEW_SRC_DIR="$(cd "$PROJECT_ROOT/../shared/desktop-views" 2>/dev/null && pwd || true)"
_VIEW_EXTRA_INPUTS=(
  "sigmashake-gov/src/client/core/agent-catalog/toggle-catalog.ts"
  "sigmashake-gov/src/client/core/categories.ts"
  "sigmashake-framework/generated/ts/ssfw.generated.ts"
  "bun.lock"
)
_VIEW_INPUT_FILES=(
  "$_MONO_ROOT/sigmashake-framework/generated/ts/desktopview.generated.ts"
  "$PROJECT_ROOT/scripts/bundle-views.ts"
)
for _x in "${_VIEW_EXTRA_INPUTS[@]}"; do _VIEW_INPUT_FILES+=("$_MONO_ROOT/$_x"); done
_BUN_BIN="$(command -v "${BUN:-}" 2>/dev/null || true)"
_VIEW_INPUT_FILES+=("$_BUN_BIN")
_mtime() { stat -L -c %Y "$1" 2>/dev/null || stat -L -f %m "$1" 2>/dev/null || echo 0; }
if [[ "${SSG_BUNDLE_VIEWS_SKIP_FRESH:-0}" == "1" ]] \
    && [[ "${SSG_BUNDLE_VIEWS_FORCE:-0}" != "1" ]] && [[ -d "$_VIEW_SRC_DIR" ]]; then
  _src_newer=0
  _oldest_out=""
  for _f in "${_VIEW_OUTS[@]}"; do
    if [[ ! -f "$_f" ]]; then _src_newer=1; break; fi
    _m=$(_mtime "$_f")
    if [[ -z "$_oldest_out" ]] || (( _m < _oldest_out )); then _oldest_out="$_m"; fi
  done
  if [[ "$_src_newer" == "0" ]]; then
    for _f in "${_VIEW_INPUT_FILES[@]}"; do
      if [[ -z "$_f" || ! -f "$_f" ]]; then _src_newer=1; break; fi
      if (( $(_mtime "$_f") > _oldest_out )); then _src_newer=1; break; fi
    done
  fi
  if [[ "$_src_newer" == "0" ]]; then
    while IFS= read -r -d '' _f; do
      if (( $(_mtime "$_f") > _oldest_out )); then _src_newer=1; break; fi
    done < <(find "$_VIEW_SRC_DIR" -print0 2>/dev/null)
  fi
  [[ "$_src_newer" == "0" ]] && _should_bundle_views=0
fi
if [[ "$_should_bundle_views" == "1" ]]; then
  echo "==> bundle views (from shared/desktop-views)"
  "$BUN" "$PROJECT_ROOT/scripts/bundle-views.ts"
else
  echo "==> bundle views SKIPPED (SSG_BUNDLE_VIEWS_SKIP_FRESH=1 and outputs newer than all inputs; SSG_BUNDLE_VIEWS_FORCE=1 overrides)"
fi
for v in setup wizard; do
  [[ -f "$PROJECT_ROOT/src/SigmaShake.Desktop/views/$v/index.js" ]] \
    || { echo "FATAL: views/$v/index.js missing after bundle — aborting publish" >&2; exit 1; }
done

GOV_ROOT="$(cd "$PROJECT_ROOT/../sigmashake-gov" 2>/dev/null && pwd)" || { echo "FATAL: the sigmashake-gov directory is missing next to this project ($PROJECT_ROOT/../sigmashake-gov). Check out the full monorepo, or put the ssg engine source at that path, then run this script again." >&2; exit 1; }
HOOKW_SRC="$GOV_ROOT/dist/ssg-hookw-win32-x64.exe"
CLI_SRC="$GOV_ROOT/dist/ssg-win32-x64.exe"
BINARIES_DIR="$PROJECT_ROOT/src/SigmaShake.Desktop/binaries"
HOOKW_DEST="$BINARIES_DIR/ssg-hookw.exe"
CLI_DEST="$BINARIES_DIR/ssg.exe"
if [[ ! -f "$HOOKW_SRC" ]]; then
  echo "FATAL: $HOOKW_SRC not found — the GUI-subsystem Go ssg has not been synced to this peer." >&2
  echo "  Cross-build on Linux (the Go build host) then sync the artifact here:" >&2
  echo "    SSG_CLI_RUNTIME=go SSG_TARGETS=win32-x64 bash ../sigmashake-dist/scripts/build-protected.sh" >&2
  echo "  (run on the Linux box, not this Go-less Windows peer; sync dist/ after)" >&2
  exit 1
fi
if [[ ! -f "$CLI_SRC" ]]; then
  echo "FATAL: $CLI_SRC not found — the console Go ssg has not been synced to this peer." >&2
  echo "  Cross-build on Linux, then sync both win32 artifacts:" >&2
  echo "    SSG_CLI_RUNTIME=go SSG_TARGETS=win32-x64 bash ../sigmashake-dist/scripts/build-protected.sh" >&2
  exit 1
fi
assert_ssg_source_fresh "$HOOKW_SRC"
assert_ssg_source_fresh "$CLI_SRC"
mkdir -p "$BINARIES_DIR"
cp -f "$HOOKW_SRC" "$HOOKW_DEST"
cp -f "$CLI_SRC" "$CLI_DEST"
assert_gui_subsystem "$HOOKW_DEST"
assert_console_subsystem "$CLI_DEST"
assert_ssg_version_fresh "$HOOKW_DEST"
assert_ssg_version_fresh "$CLI_DEST"
echo "==> staged GUI-subsystem ssg -> $HOOKW_DEST"
echo "==> staged console-subsystem ssg -> $CLI_DEST"

bash "$PROJECT_ROOT/build/stage-child-daemons.sh" "$BINARIES_DIR"

SBOM="$PROJECT_ROOT/sbom.spdx.json"
GOV_VERSION="$(jq -r '.version // empty' "$GOV_ROOT/package.json" 2>/dev/null || true)"
if [[ -f "$SBOM" ]]; then
  SBOM_TMP="$(mktemp)"
  jq \
    --arg v "$VERSION" \
    --arg gov "${GOV_VERSION:-NOASSERTION}" \
    --arg now "$(date -u +%Y-%m-%dT%H:%M:%S.000Z)" \
    --arg day "$(date -u +%Y-%m-%d)" \
    '
    .documentNamespace = "https://github.com/sigmashakeinc/sigmashake/spdx/desktop-windows/\($day)"
    | .creationInfo.created = $now
    | .creationInfo.comment = "SBOM for sigmashake-desktop-windows (C# / .NET 8 WinForms + WebView2). Package list derived from src/SigmaShake.Desktop/SigmaShake.Desktop.csproj plus the runtime components bundled by build/release.sh. Version \($v). Supplier: SigmaShake. Version-bearing fields are restamped by build/release.sh on every publish."
    | (.packages[] | select(.SPDXID == "SPDXRef-Package-sigmashake-desktop-windows") | .versionInfo) = $v
    | (.packages[] | select(.SPDXID == "SPDXRef-Package-ssg") | .versionInfo) = $gov
    ' "$SBOM" > "$SBOM_TMP"
  mv -f "$SBOM_TMP" "$SBOM"
  echo "==> stamped sbom.spdx.json (app $VERSION, bundled ssg ${GOV_VERSION:-NOASSERTION})"
else
  echo "WARN: sbom.spdx.json missing — skipped SBOM stamp" >&2
fi

echo "==> restore ($RID)"
phase_start "publish.desktop.win.restore"
"$DOTNET" restore "$CSPROJ" -r "$RID" -p:PublishReadyToRun=true >/dev/null
phase_end "publish.desktop.win.restore"

echo "==> supply-chain gate (SBOM lockstep + vulnerable packages)"
phase_start "publish.desktop.win.supply_chain"
"$BUN" "$PROJECT_ROOT/scripts/sbom-check.ts" \
  || { echo "FATAL: SBOM or version lockstep check failed - aborting publish" >&2; exit 1; }
VULN_OUT="$(mktemp)"
"$DOTNET" list "$CSPROJ" package --vulnerable --include-transitive > "$VULN_OUT" \
  || { cat "$VULN_OUT" >&2; rm -f "$VULN_OUT"; echo "FATAL: dotnet list package --vulnerable failed - aborting publish" >&2; exit 1; }
"$BUN" "$PROJECT_ROOT/scripts/sbom-check.ts" --vulnerable "$VULN_OUT" \
  || { cat "$VULN_OUT" >&2; rm -f "$VULN_OUT"; echo "FATAL: vulnerable-package gate failed - aborting publish" >&2; exit 1; }
rm -f "$VULN_OUT"
phase_end "publish.desktop.win.supply_chain"

echo "==> check publish (obfuscated assembly, WIN-obf-crossgen2)"
phase_start "publish.desktop.win.check_obfuscation"
check_obfuscated_publish "$CSPROJ" "$RID"
phase_end "publish.desktop.win.check_obfuscation"

MANIFEST="$DIST_DIR/.host-bundles.txt"
: > "$MANIFEST"
PRIMARY_ZIP=""

stage() {
  local base="$1" dir="$PUBLISH_DIR/$2"
  local zip="$DIST_DIR/$base.zip"
  assert_gui_subsystem "$dir/binaries/ssg-hookw.exe"
  assert_console_subsystem "$dir/binaries/ssg.exe"
  assert_ssg_version_fresh "$dir/binaries/ssg-hookw.exe"
  assert_ssg_version_fresh "$dir/binaries/ssg.exe"
  child_require_bundled_dir "$dir/binaries"
  if [[ "$2" == framework-dependent ]]; then
    assert_obfuscated "$dir/SigmaShakeDesktop.dll"
  fi
  make_zip "$zip" "$dir"
  ( cd "$DIST_DIR" && sha256sum "$base.zip" > "$base.zip.sha256" )
  echo "$zip|$TRIPLE" >> "$MANIFEST"
  echo "    -> $zip"
}

if [[ "$DO_FDD" == 1 ]]; then
  echo "==> publish framework-dependent (obfuscated)"
  phase_start "publish.desktop.win.publish_fdd"
  run_publish fdd "$CSPROJ" -c Release -r "$RID" --self-contained false \
    -p:PublishSingleFile=false -p:Version="$VERSION" "${PUBLISH_OBF_ARGS[@]}" \
    --no-restore -m:2 \
    -o "$PUBLISH_DIR/framework-dependent"
  phase_end "publish.desktop.win.publish_fdd"
  stage "SigmaShakeDesktop-$VERSION-win-x64-framework-dependent" framework-dependent
fi

if [[ "$DO_SC" == 1 ]]; then
  echo "==> publish self-contained single-file (R2R, obfuscated)"
  phase_start "publish.desktop.win.publish_sc"
  run_publish sc "$CSPROJ" -c Release -r "$RID" --self-contained true \
    -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true \
    -p:EnableCompressionInSingleFile=true -p:PublishReadyToRun=true \
    -p:Version="$VERSION" "${PUBLISH_OBF_ARGS[@]}" --no-restore -m:2 \
    -o "$PUBLISH_DIR/self-contained"
  phase_end "publish.desktop.win.publish_sc"
  stage "SigmaShakeDesktop-$VERSION-win-x64-self-contained" self-contained
  PRIMARY_ZIP="$DIST_DIR/SigmaShakeDesktop-$VERSION-win-x64-self-contained.zip"
fi

PLACEHOLDER_SHA=""
if [[ -n "$PRIMARY_ZIP" && -f "$PRIMARY_ZIP" ]]; then
  PLACEHOLDER_SHA="$(sha256sum "$PRIMARY_ZIP" | cut -d' ' -f1)"
fi
jq -n \
  --arg version "$VERSION" \
  --arg url     "$RELEASE_BASE/SigmaShakeDesktop-Setup-$VERSION.exe" \
  --argjson notice "$NOTICE_JSON" \
  --arg sha256  "$PLACEHOLDER_SHA" \
  --arg notes   "SigmaShake Desktop $VERSION (native Windows / C#). STAGING pointer: replace url with the signed NSIS installer and sha256 with that signed installer's digest before publishing." \
  '{version:$version, url:$url, sha256:$sha256, notes:$notes, notice:$notice}' \
  > "$DIST_DIR/desktop-windows-latest.json"

echo ""
echo "==> staged under $DIST_DIR"
ls -1 "$DIST_DIR"
echo ""
echo "Next (distribution lane — NOT done here, see RUNBOOK.md):"
echo "  1. Authenticode-sign + wrap an NSIS SigmaShakeDesktop-Setup-$VERSION.exe."
echo "  2. Point desktop-windows-latest.json url at the signed installer; recompute sha256 against it."
echo "  3. Attach the installer to the GitHub release tag desktop-windows-v$VERSION ($RELEASE_BASE/). Attach desktop-windows-latest.json and desktop-windows-latest-$VERSION.sig.json to the release tag updates ($UPDATES_BASE/)."
