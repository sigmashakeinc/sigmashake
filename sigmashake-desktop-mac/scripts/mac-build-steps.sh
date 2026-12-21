#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
ROOT_DIR="$(cd "$PROJECT_DIR/.." && pwd)"

STEPS="slice-arm64 slice-x86-lipo assemble selfcheck codesign dmg"
APP="build/SigmaShake Desktop.app"
APP_EXE="$APP/Contents/MacOS/SigmaShakeDesktop"
UNIVERSAL_EXE=".build-universal/SigmaShakeDesktop"
X86_TRIPLE="x86_64-apple-macosx"
X86_SCRATCH=".build-x86_64"

PLAN=0
BUN=""

usage() {
  echo "usage: mac-build-steps.sh <slice-arm64|slice-x86-lipo|assemble|selfcheck|codesign|dmg> | --plan [<step>]" >&2
}

die() {
  echo "✗ $*" >&2
  exit 1
}

resolve_bun() {
  if command -v bun >/dev/null 2>&1; then
    BUN="bun"
  elif [[ -x "$HOME/.bun/bin/bun" ]]; then
    BUN="$HOME/.bun/bin/bun"
  else
    BUN=""
  fi
}

need_bun() {
  resolve_bun
  [[ -n "$BUN" ]] || die "bun not found (PATH or ~/.bun/bin)"
}

need_tool() {
  command -v "$1" >/dev/null 2>&1 || die "$1 not found"
}

run() {
  if [[ "$PLAN" == "1" ]]; then
    echo "+ $*"
    return 0
  fi
  "$@"
}

note() {
  if [[ "$PLAN" == "1" ]]; then
    echo "# $*"
  fi
}

version() {
  local ver
  ver="$(jq -r .version package.json)"
  [[ -n "$ver" && "$ver" != "null" ]] || die "no version in package.json"
  printf '%s' "$ver"
}

selfcheck_verdict() {
  local label="$1" rc="$2" out="$3" line shown ok=1
  line="$(printf '%s\n' "$out" | awk '/^[[:space:]]*[{]/ { last = $0 } END { print last }')"
  if [[ "$rc" -eq 0 && -n "$line" ]]; then
    resolve_bun
    if [[ -n "$BUN" ]]; then
      if SSFW_SELFCHECK_LINE="$line" "$BUN" -e 'let o; try { o = JSON.parse(process.env.SSFW_SELFCHECK_LINE); } catch { process.exit(1); } process.exit(o !== null && typeof o === "object" && o.ok === true ? 0 : 1);'; then
        ok=0
      fi
    elif command -v jq >/dev/null 2>&1; then
      if printf '%s\n' "$line" | jq -e '.ok == true' >/dev/null 2>&1; then
        ok=0
      fi
    fi
  fi
  if [[ "$ok" -eq 0 ]]; then
    echo "==> ssfw selfcheck ($label): ok"
    return 0
  fi
  shown="$(printf '%s' "$out" | tr '\n' ' ' | cut -c1-300)"
  echo "✗ ssfw selfcheck ($label) failed (rc=$rc): ${shown:-<no output>}" >&2
  return 1
}

assert_universal() {
  local archs
  archs="$(lipo -archs "$1" 2>/dev/null || echo "")"
  if [[ "$archs" != *arm64* || "$archs" != *x86_64* ]]; then
    echo "✗ not universal: $1 has archs: ${archs:-none}" >&2
    echo "  expected both arm64 and x86_64 (lane id is darwin-universal)." >&2
    exit 1
  fi
  echo "==> universal verified: $archs"
}

views_fresh() {
  local out_setup="$PROJECT_DIR/Resources/views/setup/index.js"
  local out_wizard="$PROJECT_DIR/Resources/views/wizard/index.js"
  local src="$ROOT_DIR/shared/desktop-views"
  local gen="$ROOT_DIR/sigmashake-framework/generated/ts/desktopview.generated.ts"
  local m1 m2 oldest sf smt cmt
  [[ "${SSG_BUNDLE_VIEWS_FORCE:-0}" != "1" ]] || return 1
  [[ -f "$out_setup" && -f "$out_wizard" && -d "$src" ]] || return 1
  m1="$(stat -f %m "$out_setup" 2>/dev/null || echo 0)"
  m2="$(stat -f %m "$out_wizard" 2>/dev/null || echo 0)"
  oldest=$(( m1 < m2 ? m1 : m2 ))
  while IFS= read -r -d '' sf; do
    smt="$(stat -f %m "$sf" 2>/dev/null || echo 0)"
    if (( smt > oldest )); then return 1; fi
  done < <(find "$src" -type f -print0 2>/dev/null)
  if [[ -f "$gen" ]]; then
    cmt="$(stat -f %m "$gen" 2>/dev/null || echo 0)"
    if (( cmt > oldest )); then return 1; fi
  fi
  return 0
}

step_slice_arm64() {
  echo "==> swift build -c release -j 4 (arm64 slice)"
  [[ "$PLAN" == "1" ]] || need_tool swift
  run swift build -c release -j 4
}

step_slice_x86_lipo() {
  local arm=".build/release/SigmaShakeDesktop" x86
  [[ "$PLAN" == "1" ]] || { need_tool swift; need_tool lipo; }
  echo "==> swift build -c release -j 4 --triple $X86_TRIPLE (Intel slice)"
  run swift build -c release -j 4 --scratch-path "$X86_SCRATCH" --triple "$X86_TRIPLE"
  if [[ "$PLAN" == "1" ]]; then
    echo "+ swift build -c release --scratch-path $X86_SCRATCH --triple $X86_TRIPLE --show-bin-path"
    x86="<x86-bin-path>/SigmaShakeDesktop"
  else
    x86="$(swift build -c release --scratch-path "$X86_SCRATCH" --triple "$X86_TRIPLE" --show-bin-path)/SigmaShakeDesktop"
    local slice
    for slice in "$arm" "$x86"; do
      [[ -x "$slice" ]] || die "slice missing: $slice"
    done
  fi
  run mkdir -p .build-universal
  run lipo -create "$arm" "$x86" -output "$UNIVERSAL_EXE"
  if [[ "$PLAN" != "1" ]]; then
    echo "==> lipo: $(lipo -archs "$UNIVERSAL_EXE")"
  fi
}

sha256_of() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print tolower($1)}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print tolower($1)}'
  else
    die "no shasum or sha256sum"
  fi
}

check_staged_ssg() {
  local f="binaries/ssg" info="binaries/ssg.buildinfo" want got
  [[ -f "$f" ]] || die "SSFW_STAGED_SSG=1 but $f is missing: run stage-ssg.sh first (no other ssg is bundled)"
  [[ -f "$info" ]] || die "SSFW_STAGED_SSG=1 but $info is missing: run stage-ssg.sh first"
  want="$(sed -n 's/^sha256=//p' "$info" | head -1 | tr -d '[:space:]' | tr 'A-F' 'a-f' || true)"
  [[ -n "$want" ]] || die "$info has no sha256= line"
  got="$(sha256_of "$f")"
  [[ "$got" == "$want" ]] || die "sha256 of $f is $got but $info says $want: the staged ssg changed after stage-ssg.sh"
  echo "==> staged ssg checked: sha256 ${got:0:16}..."
}

step_assemble() {
  local staged=0
  [[ "${SSFW_STAGED_SSG:-}" == "1" ]] && staged=1
  [[ "$PLAN" == "1" ]] || { need_bun; need_tool lipo; }
  if [[ "$staged" == "1" && "$PLAN" != "1" ]]; then
    check_staged_ssg
  fi
  if [[ "$PLAN" == "1" ]]; then
    note "bundle views: skipped when both outputs are newer than all sources (SSG_BUNDLE_VIEWS_FORCE=1 forces)"
    echo "+ bun scripts/bundle-views.ts"
  elif views_fresh; then
    echo "==> bundle views SKIPPED (outputs newer than all sources; set SSG_BUNDLE_VIEWS_FORCE=1 to override)"
  else
    echo "==> bundle views"
    "$BUN" scripts/bundle-views.ts
  fi
  echo "==> assemble SigmaShake Desktop.app"
  if [[ "$PLAN" == "1" ]]; then
    if [[ "$staged" == "1" ]]; then
      note "SSFW_STAGED_SSG=1: sha256 of binaries/ssg must equal sha256= of binaries/ssg.buildinfo"
      echo "+ bun scripts/build-app.ts --swift-exe=\$PWD/$UNIVERSAL_EXE --ssg=\$PWD/binaries/ssg"
    else
      echo "+ bun scripts/build-app.ts --swift-exe=\$PWD/$UNIVERSAL_EXE"
    fi
    note "assert both arm64 and x86_64 in $APP_EXE (lipo -archs)"
    return 0
  fi
  if [[ "$staged" == "1" ]]; then
    "$BUN" scripts/build-app.ts --swift-exe="$PWD/$UNIVERSAL_EXE" --ssg="$PWD/binaries/ssg"
  else
    "$BUN" scripts/build-app.ts --swift-exe="$PWD/$UNIVERSAL_EXE"
  fi
  assert_universal "$APP_EXE"
}

step_selfcheck() {
  local out rc=0
  if [[ "$PLAN" == "1" ]]; then
    echo "+ $APP_EXE --ssfw-selfcheck"
    note "verdict: rc 0 and the last JSON line has ok == true (bun, jq fallback)"
    return 0
  fi
  [[ -x "$APP_EXE" ]] || die "built host missing: $APP_EXE"
  out="$("$APP_EXE" --ssfw-selfcheck)" || rc=$?
  selfcheck_verdict "macOS" "$rc" "$out"
}

step_codesign() {
  local ver
  if [[ ! -f "scripts/sign-notarize.ts" ]]; then
    echo "==> unsigned build: scripts/sign-notarize.ts is absent (operator-only), ad-hoc codesign only"
    if [[ "$PLAN" == "1" ]]; then
      echo "+ codesign --force --deep --sign - \"$APP\""
      return 0
    fi
    need_tool codesign
    codesign --force --deep --sign - "$APP"
    return 0
  fi
  if [[ "${MAC_NOTARIZE_SKIP:-}" == "1" ]]; then
    echo "==> codesign only (notary deferred, MAC_NOTARIZE_SKIP=1)"
    if [[ "$PLAN" == "1" ]]; then
      echo "+ env MAC_NOTARIZE_SKIP=1 bun scripts/sign-notarize.ts"
      return 0
    fi
    need_bun
    MAC_NOTARIZE_SKIP=1 "$BUN" scripts/sign-notarize.ts
    return 0
  fi
  echo "==> sign + notarize + staple (full)"
  if [[ "$PLAN" == "1" ]]; then
    echo "+ bun scripts/sign-notarize.ts"
    note "then assert build/SigmaShake Desktop-<version>.dmg exists"
    return 0
  fi
  need_bun
  need_tool jq
  "$BUN" scripts/sign-notarize.ts
  ver="$(version)"
  [[ -f "build/SigmaShake Desktop-$ver.dmg" ]] || die "expected notarized .dmg not found: build/SigmaShake Desktop-$ver.dmg"
}

step_dmg() {
  local ver dmg identity identities stage raw
  if [[ "$PLAN" == "1" ]]; then
    echo "+ codesign --verify --deep --strict \"$APP\""
    echo "+ security find-identity -v -p codesigning"
    echo "+ ditto \"$APP\" <stage>/\"SigmaShake Desktop.app\""
    echo "+ ln -s /Applications <stage>/Applications"
    echo "+ hdiutil create -volname \"SigmaShake Desktop\" -srcfolder <stage> -ov -fs HFS+ -format UDZO \"build/SigmaShake Desktop-<version>.dmg\""
    note "on failure: hdiutil makehybrid then hdiutil convert"
    echo "+ codesign --force --sign <identity> --identifier SigmaShakeDesktop --timestamp \"build/SigmaShake Desktop-<version>.dmg\""
    echo "+ codesign --verify --verbose \"build/SigmaShake Desktop-<version>.dmg\""
    note "write build/.host-bundles.txt: <abs-dmg-path>|darwin-universal"
    return 0
  fi
  need_tool jq
  need_tool codesign
  need_tool security
  need_tool hdiutil
  need_tool ditto
  ver="$(version)"
  dmg="build/SigmaShake Desktop-$ver.dmg"
  [[ -n "${MAC_TEAM_ID:-}" && -n "${MAC_APP_DIST_NAME:-}" ]] \
    || die "the signing identity has no default. Set MAC_TEAM_ID and MAC_APP_DIST_NAME, then run again."
  identity="Developer ID Application: ${MAC_APP_DIST_NAME} (${MAC_TEAM_ID})"
  codesign --verify --deep --strict "$APP"
  identities="$(security find-identity -v -p codesigning)" || die "security find-identity failed"
  if ! printf '%s\n' "$identities" | grep -F "\"$identity\"" >/dev/null; then
    die "signing identity not found: $identity"
  fi
  stage="$(mktemp -d build/.dmg-stage.XXXXXX)"
  raw="$stage.raw.dmg"
  # shellcheck disable=SC2064
  trap "rm -f '$raw'; find '$stage' -depth -delete" EXIT
  ditto "$APP" "$stage/SigmaShake Desktop.app"
  ln -s /Applications "$stage/Applications"
  rm -f "$dmg"
  if ! hdiutil create -volname "SigmaShake Desktop" -srcfolder "$stage" -ov -fs HFS+ -format UDZO "$dmg"; then
    echo "hdiutil create failed. Falling back to makehybrid and convert." >&2
    rm -f "$dmg" "$raw"
    hdiutil makehybrid -hfs -hfs-volume-name "SigmaShake Desktop" -o "$raw" "$stage"
    hdiutil convert "$raw" -format UDZO -o "$dmg"
  fi
  codesign --force --sign "$identity" --identifier SigmaShakeDesktop --timestamp "$dmg"
  codesign --verify --verbose "$dmg"
  printf '%s|%s\n' "$PWD/$dmg" darwin-universal > build/.host-bundles.txt
  echo "signed dmg: $dmg"
}

dispatch() {
  case "$1" in
    slice-arm64) step_slice_arm64 ;;
    slice-x86-lipo) step_slice_x86_lipo ;;
    assemble) step_assemble ;;
    selfcheck) step_selfcheck ;;
    codesign) step_codesign ;;
    dmg) step_dmg ;;
    *) usage; exit 2 ;;
  esac
}

is_step() {
  local s
  for s in $STEPS; do
    [[ "$s" == "$1" ]] && return 0
  done
  return 1
}

main() {
  local step="" arg s
  for arg in "$@"; do
    if [[ "$arg" == "--plan" ]]; then
      PLAN=1
    elif [[ -z "$step" ]] && is_step "$arg"; then
      step="$arg"
    else
      usage
      exit 2
    fi
  done
  if [[ -z "$step" && "$PLAN" != "1" ]]; then
    usage
    exit 2
  fi
  if [[ "$PLAN" != "1" ]]; then
    [[ "$(uname -s)" == "Darwin" ]] || die "mac-build-steps.sh runs on macOS only (the native Swift app does not cross-compile)."
  fi
  cd "$PROJECT_DIR"
  if [[ -n "$step" ]]; then
    [[ "$PLAN" != "1" ]] || echo "# plan: $step (project dir: $PROJECT_DIR)"
    dispatch "$step"
  else
    echo "# plan: all steps (project dir: $PROJECT_DIR)"
    for s in $STEPS; do
      echo "## step: $s"
      dispatch "$s"
    done
  fi
}

main "$@"
