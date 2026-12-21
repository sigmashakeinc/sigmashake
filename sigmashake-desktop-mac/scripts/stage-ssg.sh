#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
PROJECT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
ROOT_DIR="$(cd "$PROJECT_DIR/.." && pwd)"

BIN="binaries/ssg"
INFO="binaries/ssg.buildinfo"
ARM="binaries/ssg-darwin-arm64"
X64="binaries/ssg-darwin-x64"
GOV_PKG="$ROOT_DIR/sigmashake-gov/package.json"

die() {
  echo "✗ stage-ssg: $*" >&2
  exit 1
}

if [[ "${1:-}" == "--plan" ]]; then
  echo "# plan: stage-ssg (project dir: $PROJECT_DIR)"
  echo "+ sha256 $ARM and $X64   (each must equal sha256= of its .buildinfo, and its .sha256 when it exists)"
  echo "+ git rev-parse HEAD   (must equal commit= of both .buildinfo files)"
  echo "+ version= of both .buildinfo files must equal version of sigmashake-gov/package.json"
  echo "+ lipo -create $ARM $X64 -output $BIN"
  echo "+ lipo -archs $BIN   (must name arm64 and x86_64)"
  echo "+ $BIN --version   (must equal the package version)"
  echo "+ write $INFO (commit, version, sha256, arm64_sha256, x64_sha256), chmod 755 $BIN"
  exit 0
fi
[[ $# -eq 0 ]] || { echo "usage: stage-ssg.sh [--plan]" >&2; exit 2; }

cd "$PROJECT_DIR"

sha_of() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print tolower($1)}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print tolower($1)}'
  else
    die "no shasum or sha256sum"
  fi
}

info_field() {
  sed -n "s/^$1=//p" "$2" | head -1 | tr -d '[:space:]' || true
}

rm -f "$BIN" "$INFO"
trap 'rm -f "$BIN" "$INFO"' EXIT
command -v lipo >/dev/null 2>&1 || die "lipo not found"

[[ -f "$GOV_PKG" ]] || die "$GOV_PKG is missing: cannot read the release version"
want_ver="$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$GOV_PKG" | head -1)"
[[ -n "$want_ver" ]] || die "no version in $GOV_PKG"
head_sha="$(git -C "$ROOT_DIR" rev-parse HEAD)" || die "git rev-parse HEAD failed"

SLICE_SHA=""
check_slice() {
  local f="$1" info="$1.buildinfo" sum="$1.sha256" actual want commit ver s
  [[ -f "$f" ]] || die "$f is missing: the controller did not copy the slice (a release build never bundles another ssg)"
  [[ -f "$info" ]] || die "$info is missing: the controller did not copy the build record"
  actual="$(sha_of "$f")"
  want="$(info_field sha256 "$info" | tr 'A-F' 'a-f')"
  [[ -n "$want" ]] || die "$info has no sha256= line"
  [[ "$actual" == "$want" ]] || die "sha256 of $f is $actual but $info says $want"
  if [[ -f "$sum" ]]; then
    s="$(head -1 "$sum" | awk '{print tolower($1)}' | tr -d '[:space:]')"
    [[ "$actual" == "$s" ]] || die "sha256 of $f is $actual but $sum says ${s:-<none>}"
  fi
  commit="$(info_field commit "$info")"
  [[ -n "$commit" ]] || die "$info has no commit= line"
  [[ "$commit" == "$head_sha" ]] || die "$f was built at $commit but this checkout is at $head_sha: sync the peer to the HEAD of the controller"
  ver="$(info_field version "$info")"
  [[ "$ver" == "$want_ver" ]] || die "$info says version ${ver:-<none>} but sigmashake-gov/package.json is $want_ver"
  SLICE_SHA="$actual"
}

check_slice "$ARM"
ARM_SHA="$SLICE_SHA"
check_slice "$X64"
X64_SHA="$SLICE_SHA"

lipo -create "$ARM" "$X64" -output "$BIN" || die "lipo -create failed"
archs="$(lipo -archs "$BIN" 2>/dev/null || echo "")"
if [[ "$archs" != *arm64* || "$archs" != *x86_64* ]]; then
  rm -f "$BIN"
  die "$BIN has archs '${archs:-none}', expected both arm64 and x86_64"
fi
chmod 755 "$BIN"

first="$("$PWD/$BIN" --version 2>/dev/null </dev/null | head -1 | tr -d '\r' || true)"
got="${first#ssg }"
got="$(printf '%s' "$got" | tr -d ' \t')"
if [[ -z "$got" || "$got" != "$want_ver" ]]; then
  rm -f "$BIN"
  die "$BIN reports version '${got:-<none>}' but sigmashake-gov/package.json is $want_ver (wrong architecture, truncated, or not executable)"
fi

uni_sha="$(sha_of "$BIN")"
{
  printf 'commit=%s\n' "$head_sha"
  printf 'version=%s\n' "$want_ver"
  printf 'sha256=%s\n' "$uni_sha"
  printf 'arm64_sha256=%s\n' "$ARM_SHA"
  printf 'x64_sha256=%s\n' "$X64_SHA"
} > "$INFO"

trap - EXIT
echo "==> staged universal ssg OK: version $got, archs $archs, sha256 ${uni_sha:0:16}..., built at ${head_sha:0:10}"
