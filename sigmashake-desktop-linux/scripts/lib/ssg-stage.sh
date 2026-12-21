#!/usr/bin/env bash

ssg_is_release() {
  [ "${SSG_DESKTOP_SSFW_LEAF:-}" = "1" ] || [ "${SSG_RELEASE:-}" = "1" ]
}

ssg_resolve_source() {
  local mono="${1:?mono dir}" c p shims=""
  SSG_SRC=""
  if [ -n "${SSG_BIN_SRC:-}" ]; then
    if [ -f "$SSG_BIN_SRC" ]; then
      SSG_SRC="$SSG_BIN_SRC"
      echo "  ssg source: \$SSG_BIN_SRC=$SSG_SRC"; return 0
    fi
    if ssg_is_release; then
      echo "ERROR: SSG_BIN_SRC=$SSG_BIN_SRC is not a file — a release build does not fall back to another ssg"; return 1
    fi
    echo "  NOTE: SSG_BIN_SRC=$SSG_BIN_SRC is not a file — trying the other sources (dev build)"
  fi
  for c in "$mono/sigmashake-gov/dist/ssg-linux-x64" \
           "$mono/sigmashake-gov/go/dist/ssg" \
           "$mono/sigmashake-gov/go/dist/ssg-linux-amd64" \
           "$mono/sigmashake-gov/go/dist/ssg-linux-x64"; do
    if [ -f "$c" ]; then
      SSG_SRC="$c"; echo "  ssg source: $SSG_SRC"; return 0
    fi
  done
  if ssg_is_release; then
    echo "ERROR: no release ssg to bundle: SSG_BIN_SRC is unset and $mono/sigmashake-gov/dist/ssg-linux-x64 is missing."
    echo "       A release build never takes an ssg from PATH (it can be a dev build)."
    echo "       Build it first (sigmashake-dist/scripts/build-protected.sh, or ssfw build --legs ssg) or set SSG_BIN_SRC."
    return 2
  fi
  while IFS= read -r p; do
    { [ -n "$p" ] && [ -f "$p" ]; } || continue
    if [ "$(od -An -tx1 -N4 "$p" 2>/dev/null | tr -d ' \n')" = "7f454c46" ]; then
      SSG_SRC="$p"
      echo "  ssg source: PATH (native ELF) $SSG_SRC  [dev build only]"; return 0
    fi
    shims="$shims $p"
  done < <(type -ap ssg 2>/dev/null | awk '!seen[$0]++')
  if [ -n "$shims" ]; then
    echo "ERROR: no native Linux ELF ssg on PATH (skipped launcher shims:$shims) — pass the native ssg via SSG_BIN_SRC"; return 1
  fi
  echo "ERROR: no ssg binary to bundle — set SSG_BIN_SRC=/path/to/ssg or build sigmashake-gov first (dist/ssg-linux-x64)"
  return 1
}

ssg_expected_version() {
  local mono="${1:?mono dir}" v=""
  if [ -f "$mono/sigmashake-gov/package.json" ]; then
    v="$(sed -nE 's/^[[:space:]]*"version"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/p' "$mono/sigmashake-gov/package.json" | head -1)"
  fi
  if [ -z "$v" ] && [ -f "$mono/sigmashake-gov/dist/ssg.version" ]; then
    v="$(tr -d ' \t\r\n' < "$mono/sigmashake-gov/dist/ssg.version")"
  fi
  [ -n "$v" ] || return 1
  printf '%s' "$v"
}

ssg_verify_release() {
  local bin="${1:?bundled ssg}" mono="${2:?mono dir}" want got first sidecar sha_want sha_got
  first="$(timeout 20 "$bin" --version 2>/dev/null </dev/null | head -1 | tr -d '\r' || true)"
  got="${first#ssg }"; got="$(printf '%s' "$got" | tr -d ' \t')"
  if ! ssg_is_release; then
    echo "  bundled ssg version: ${got:-<unknown>} (dev build: not checked against the release version)"; return 0
  fi
  want="$(ssg_expected_version "$mono")" || {
    echo "ERROR: release build cannot read the release version (sigmashake-gov/package.json or dist/ssg.version) — refusing to bundle an unchecked ssg"; return 1
  }
  if [ "$got" != "$want" ]; then
    echo "ERROR: bundled ssg ($SSG_SRC) reports version '${got:-<none>}', the release is '$want' — refusing to package a stale or dev ssg"; return 1
  fi
  echo "  bundled ssg version: $got (matches sigmashake-gov/package.json)"
  sidecar="$mono/sigmashake-gov/dist/ssg-linux-x64.sha256"
  if [ -f "$sidecar" ]; then
    sha_want="$(head -1 "$sidecar" | awk '{print $1}' | tr -d '\r')"
    sha_got="$(sha256sum "$bin" | awk '{print $1}')"
    if [ "$sha_got" != "$sha_want" ]; then
      echo "ERROR: bundled ssg sha256 $sha_got differs from $sidecar ($sha_want) — refusing to package"; return 1
    fi
    echo "  bundled ssg sha256: ${sha_got:0:16}... (matches ssg-linux-x64.sha256)"
  fi
  return 0
}
