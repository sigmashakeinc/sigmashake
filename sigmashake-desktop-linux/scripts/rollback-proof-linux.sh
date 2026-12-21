#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
STUB_SRC="$SCRIPT_DIR/stub-ssg.sh"
OLD_BIN=""
NEW_BIN=""
OLD_VERSION="1.0.0"
NEW_VERSION="9.9.9"
DRY_RUN=0
KEEP=0
SCRATCH=""
TMP_ROOT=""
OLD_SHA=""
NEW_SHA=""
RESULTS=()

usage() {
  echo "usage: rollback-proof-linux.sh --old <exe> --new <exe> [--old-version V] [--new-version V] [--keep]" >&2
  echo "       rollback-proof-linux.sh --dry-run" >&2
}

fail_usage() {
  usage
  echo "rollback-proof-linux: $*" >&2
  exit 2
}

real_home() {
  getent passwd "$(id -u)" | cut -d: -f6
}

guard_home() {
  local real home_real real_canon
  real="$(real_home)"
  if [ -z "$real" ]; then
    echo "rollback-proof-linux: refusing to run: the real home directory is unknown" >&2
    return 1
  fi
  if [ -z "${HOME:-}" ]; then
    echo "rollback-proof-linux: refusing to run: HOME is unset" >&2
    return 1
  fi
  home_real="$(readlink -f -- "$HOME" 2>/dev/null || printf '%s' "$HOME")"
  real_canon="$(readlink -f -- "$real" 2>/dev/null || printf '%s' "$real")"
  if [ "$home_real" = "$real_canon" ]; then
    echo "rollback-proof-linux: refusing to run: HOME is the real home ($real)" >&2
    return 1
  fi
  case "${SIGMASHAKE_HOME:-}" in
    "") ;;
    "$real" | "$real"/.sigmashake | "$real"/.sigmashake/*)
      echo "rollback-proof-linux: refusing to run: SIGMASHAKE_HOME points at the real home ($SIGMASHAKE_HOME)" >&2
      return 1
      ;;
  esac
  return 0
}

sha_of() {
  sha256sum -- "$1" | cut -d' ' -f1
}

scratch_pid_match() {
  local cmd
  cmd="$(tr '\0' ' ' 2>/dev/null </proc/"$1"/cmdline || true)"
  case "$cmd" in
    *"$SCRATCH"*) return 0 ;;
  esac
  return 1
}

stop_scratch_processes() {
  local dir pid
  local -a pids=()
  [ -n "$SCRATCH" ] || return 0
  for dir in /proc/[0-9]*; do
    pid="${dir#/proc/}"
    [ "$pid" = "$$" ] && continue
    if scratch_pid_match "$pid"; then
      pids+=("$pid")
    fi
  done
  for pid in ${pids[@]+"${pids[@]}"}; do
    kill -TERM "$pid" 2>/dev/null || true
  done
  sleep 1
  for pid in ${pids[@]+"${pids[@]}"}; do
    if scratch_pid_match "$pid"; then
      kill -KILL "$pid" 2>/dev/null || true
    fi
  done
  return 0
}

# shellcheck disable=SC2329
cleanup() {
  local rc=$?
  if [ -n "$SCRATCH" ] && [ -d "$SCRATCH" ]; then
    stop_scratch_processes
    if [ "$KEEP" -eq 0 ]; then
      case "$SCRATCH" in
        "$TMP_ROOT"/sigmashake-rollback-proof.*) find "$SCRATCH" -depth -delete ;;
      esac
    else
      echo "rollback-proof-linux: scratch kept at $SCRATCH" >&2
    fi
  fi
  exit "$rc"
}

step_pass() {
  RESULTS+=("$1|PASS|$2")
}

step_fail() {
  local detail="${2//$'\n'/ }"
  RESULTS+=("$1|FAIL|$detail")
  print_table
  exit 1
}

print_table() {
  local row name result detail
  printf 'rollback-proof-linux: old=%s sha256=%s  new=%s sha256=%s\n' \
    "$OLD_VERSION" "$OLD_SHA" "$NEW_VERSION" "$NEW_SHA"
  printf '%-22s %-6s %s\n' STEP RESULT DETAIL
  for row in ${RESULTS[@]+"${RESULTS[@]}"}; do
    IFS='|' read -r name result detail <<<"$row"
    printf '%-22s %-6s %s\n' "$name" "$result" "$detail"
  done
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --old | --new | --old-version | --new-version)
      [ "$#" -ge 2 ] || fail_usage "$1 needs a value"
      case "$1" in
        --old) OLD_BIN="$2" ;;
        --new) NEW_BIN="$2" ;;
        --old-version) OLD_VERSION="$2" ;;
        --new-version) NEW_VERSION="$2" ;;
      esac
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    --keep)
      KEEP=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      fail_usage "unknown argument: $1"
      ;;
  esac
done

if [ "$DRY_RUN" -eq 1 ]; then
  guard_home || exit 1
  echo "rollback-proof-linux: dry-run guard passed (HOME=$HOME)"
  exit 0
fi

[ -n "$OLD_BIN" ] || fail_usage "--old is required"
[ -n "$NEW_BIN" ] || fail_usage "--new is required"
if [ ! -f "$OLD_BIN" ] || [ ! -x "$OLD_BIN" ]; then
  fail_usage "--old is not an executable file: $OLD_BIN"
fi
if [ ! -f "$NEW_BIN" ] || [ ! -x "$NEW_BIN" ]; then
  fail_usage "--new is not an executable file: $NEW_BIN"
fi
if [ ! -f "$STUB_SRC" ]; then
  fail_usage "the ssg stub is missing: $STUB_SRC"
fi

guard_home || exit 1

for tool in xvfb-run dbus-run-session timeout sha256sum tar getent readlink; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "rollback-proof-linux: missing tool: $tool" >&2
    exit 1
  fi
done

OLD_BIN="$(readlink -f -- "$OLD_BIN")"
NEW_BIN="$(readlink -f -- "$NEW_BIN")"
OLD_SHA="$(sha_of "$OLD_BIN")"
NEW_SHA="$(sha_of "$NEW_BIN")"
if [ "$OLD_SHA" = "$NEW_SHA" ]; then
  fail_usage "--old and --new are the same binary; the proof needs two builds"
fi

TMP_ROOT="$(readlink -f -- "${TMPDIR:-/tmp}")"
if [[ "$TMP_ROOT" == *\"* || "$TMP_ROOT" == *\\* ]]; then
  fail_usage "TMPDIR contains a quote or a backslash: $TMP_ROOT"
fi
SCRATCH="$(mktemp -d "$TMP_ROOT/sigmashake-rollback-proof.XXXXXX")"
SCRATCH="$(readlink -f -- "$SCRATCH")"
trap cleanup EXIT

export HOME="$SCRATCH/home"
export SIGMASHAKE_HOME="$HOME/.sigmashake"
export XDG_DATA_HOME="$SCRATCH/xdg/data"
export XDG_CONFIG_HOME="$SCRATCH/xdg/config"
export XDG_CACHE_HOME="$SCRATCH/xdg/cache"
export XDG_STATE_HOME="$SCRATCH/xdg/state"
export XDG_RUNTIME_DIR="$SCRATCH/xdg/runtime"
EXE="$SCRATCH/install/SigmaShakeDesktop"
STATE_DIR="$SIGMASHAKE_HOME/desktop-update-state"
ROLLBACK_JSON="$STATE_DIR/rollback.json"
APPLY_LOG="$SCRATCH/apply.log"
TARBALL="$SCRATCH/update.tar.gz"
mkdir -p -- "$HOME" "$SCRATCH/install" "$SCRATCH/bin" "$SCRATCH/pkg" "$STATE_DIR" \
  "$XDG_DATA_HOME" "$XDG_CONFIG_HOME" "$XDG_CACHE_HOME" "$XDG_STATE_HOME"
mkdir -m 0700 -- "$XDG_RUNTIME_DIR"

cp -- "$OLD_BIN" "$EXE"
chmod 0755 -- "$EXE"
cp -- "$STUB_SRC" "$SCRATCH/bin/ssg"
chmod 0755 -- "$SCRATCH/bin/ssg"

cp -- "$NEW_BIN" "$SCRATCH/pkg/SigmaShakeDesktop"
chmod 0755 -- "$SCRATCH/pkg/SigmaShakeDesktop"
tar -C "$SCRATCH/pkg" -czf "$TARBALL" SigmaShakeDesktop
printf '{"version":"%s","tarball":"%s","sha256":"%s"}\n' \
  "$NEW_VERSION" "$TARBALL" "$(sha_of "$TARBALL")" >"$STATE_DIR/staged-update.json"

rc=0
out="$("$EXE" --rollback-check 2>&1)" || rc=$?
if [ "$rc" -ne 1 ] || [[ "$out" != *"no previous desktop version is retained"* ]]; then
  step_fail "1 check-refused" "exit=$rc output=$out"
fi
step_pass "1 check-refused" "exit=1; refusal text printed"

rc=0
timeout 20 xvfb-run -a env -u WAYLAND_DISPLAY GDK_BACKEND=x11 \
  dbus-run-session -- env SSG_BIN="$SCRATCH/bin/ssg" "$EXE" >"$APPLY_LOG" 2>&1 || rc=$?
stop_scratch_processes
now_sha="$(sha_of "$EXE")"
if [ "$rc" -ne 0 ] || [ "$now_sha" != "$NEW_SHA" ]; then
  step_fail "2 apply" "exit=$rc exe_sha=$now_sha log=$APPLY_LOG"
fi
step_pass "2 apply" "exit=0; exe swapped to new build"

if [ ! -f "$EXE.prev" ] || [ "$(sha_of "$EXE.prev")" != "$OLD_SHA" ]; then
  step_fail "3 retained" "$EXE.prev is missing or its sha differs from the old build"
fi
if [ ! -f "$ROLLBACK_JSON" ] || ! grep -qF '"previous_version"' "$ROLLBACK_JSON" ||
  ! grep -qF "\"$OLD_VERSION\"" "$ROLLBACK_JSON"; then
  step_fail "3 retained" "rollback.json is missing or does not record $OLD_VERSION"
fi
step_pass "3 retained" ".prev sha matches old build; rollback.json records $OLD_VERSION"

rc=0
out="$("$EXE" --rollback-check 2>&1)" || rc=$?
if [ "$rc" -ne 0 ] || [[ "$out" != *"Would restore SigmaShake Desktop $OLD_VERSION"* ]]; then
  step_fail "4 rollback" "check exit=$rc output=$out"
fi
rc=0
out="$("$EXE" --rollback 2>&1)" || rc=$?
if [ "$rc" -ne 0 ] || [[ "$out" != *"rolled back to $OLD_VERSION"* ]]; then
  step_fail "4 rollback" "run exit=$rc output=$out"
fi
now_sha="$(sha_of "$EXE")"
if [ "$now_sha" != "$OLD_SHA" ]; then
  step_fail "4 rollback" "exe sha after rollback is $now_sha, want $OLD_SHA"
fi
step_pass "4 rollback" "check and run exit 0; exe sha equals old build"

print_table
exit 0
