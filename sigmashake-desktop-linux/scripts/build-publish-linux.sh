#!/usr/bin/env bash
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
WAILS_DIR="$(dirname "$HERE")"
cd "$WAILS_DIR"
# shellcheck source=lib/ssgbundled-check.sh
source "$HERE/lib/ssgbundled-check.sh"
# shellcheck source=lib/ssg-stage.sh
source "$HERE/lib/ssg-stage.sh"
# shellcheck source=lib/vulngate.sh
source "$HERE/lib/vulngate.sh"
# shellcheck source=lib/go-toolchain.sh
source "$HERE/lib/go-toolchain.sh"

CHANNEL="${SSG_DESKTOP_CHANNEL:-stable}"
PLATFORM="linux"; ARCH="x64"
APP="SigmaShakeDesktop"
RELEASE_REPO="sigmashakeinc/sigmashake"
UPDATES_TAG="updates"
MANIFEST_NAME="desktop-linux-update.json"
SIG_NAME="desktop-linux-update.sig.json"
LATEST_NAME="desktop-linux-latest.json"
NOTICE_JSON='{"id":"oss-2026-12","text":"SigmaShake is now open source (Apache-2.0) and free. No license or subscription is needed. Source and releases: https://github.com/sigmashakeinc/sigmashake","url":"https://github.com/sigmashakeinc/sigmashake"}'
VERSION="${SSG_DESKTOP_VERSION:-}"
WAILS_PIN="v2.13.0"
WAILS=""

MODE="build"
case "${1:-}" in
  ""|--build)  MODE="build" ;;
  --build-quick) MODE="build-quick" ;;
  --stage)     MODE="stage" ;;
  --promote)   MODE="promote" ;;
  --publish)   MODE="publish" ;;
  *) echo "ERROR: unknown mode '$1' (want --build|--build-quick|--stage|--promote|--publish)"; exit 2 ;;
esac

case "$MODE" in
  stage|promote|publish)
    if [ "${SSG_DESKTOP_SSFW_LEAF:-}" != "1" ]; then
      echo "ERROR: --$MODE publishes to GitHub Releases and is refused outside the ssfw release path."
      echo "       Use: bun run release:desktop:linux   (or: bun run ssfw publish --plan --legs linux)"
      echo "       --build and --build-quick (no upload) stay allowed."
      exit 2
    fi ;;
esac

[ -n "$VERSION" ] || { echo "ERROR: set SSG_DESKTOP_VERSION=x.y.z"; exit 2; }

OUT="artifacts"
BASE="${CHANNEL}-${PLATFORM}-${ARCH}-${APP}"
TARBALL="$OUT/${BASE}.tar.gz"
UPDATE_JSON="$OUT/$MANIFEST_NAME"
LATEST_JSON="$OUT/$LATEST_NAME"
IMMUTABLE_TARBALL="${APP}-${VERSION}-${PLATFORM}-${ARCH}.tar.gz"
RELEASE_TAG="desktop-linux-v${VERSION}"
RELEASE_ASSET_URL="https://github.com/${RELEASE_REPO}/releases/download/${RELEASE_TAG}/${IMMUTABLE_TARBALL}"

power_gate() {
  local cpumax cpuhw pl line v gpus=0
  cpumax=$(cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq 2>/dev/null || echo '?')
  cpuhw=$(cat /sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq 2>/dev/null || echo '?')
  for v in "$cpumax" "$cpuhw"; do
    case "$v" in
      ''|*[!0-9]*|0) echo "REFUSE: scaling_max_freq=$cpumax cpuinfo_max_freq=$cpuhw — CPU frequency not readable"; exit 3 ;;
    esac
  done
  [ "$cpumax" -le "$cpuhw" ] || { echo "REFUSE: scaling_max_freq=$cpumax exceeds cpuinfo_max_freq=$cpuhw — invalid CPU reading"; exit 3; }
  pl=$(nvidia-smi --query-gpu=power.limit --format=csv,noheader 2>/dev/null || true)
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    line="${line% W}"
    case "$line" in
      ''|*[!0-9.]*|.*|*.|*.*.*) echo "REFUSE: gpu power.limit='$line' is not a number — cannot verify the 300 W cap"; exit 3 ;;
    esac
    LC_ALL=C awk -v v="$line" 'BEGIN { exit !(v + 0 > 0 && v + 0 <= 300) }' || { echo "REFUSE: gpu power.limit=$line W (want > 0 and <= 300 W) — GPU cap lifted or reading invalid"; exit 3; }
    gpus=$((gpus + 1))
  done <<< "$pl"
  [ "$gpus" -eq 1 ] || { echo "REFUSE: expected one GPU power.limit row, got $gpus — cannot verify the 300 W cap"; exit 3; }

  local busy=0 u
  ss -tn 2>/dev/null | grep -q ':1935' && { echo "NOTE: RTMP :1935 active (streaming)"; busy=1; }
  systemctl --user is-active super-saiyan-vfx-face >/dev/null 2>&1 && { echo "NOTE: VFX face tracker active"; busy=1; }
  for u in sigmashake-ollama sigmashake-navi-tts; do
    systemctl --user is-active "$u" >/dev/null 2>&1 && { echo "NOTE: $u active (GPU inference)"; busy=1; }
  done
  if [ "$busy" = 1 ]; then
    if [ "${SSG_DESKTOP_ALLOW_HOT:-0}" = "1" ]; then
      echo "Box is BUSY but SSG_DESKTOP_ALLOW_HOT=1 set — proceeding (bounded build only)."
    else
      echo "Box is BUSY (streaming/inference) — deferring to protect the PSU."
      echo "Re-run when idle, or set SSG_DESKTOP_ALLOW_HOT=1 + taskset bounding to override."
      exit 96
    fi
  fi
}

do_build() {
  local quick="${1:-0}"
  if [ "${SSG_DESKTOP_POWER_GATE:-0}" = "1" ]; then
    power_gate
  fi
  command -v go >/dev/null || { echo "ERROR: go not found"; exit 2; }
  GOTOOLCHAIN="${GOTOOLCHAIN:-$(pinned_go_toolchain "$WAILS_DIR/go.mod")}"
  export GOTOOLCHAIN
  echo "== go toolchain: $(go env GOVERSION) (GOTOOLCHAIN=${GOTOOLCHAIN:-default}) =="

  local wails_tool_dir="$WAILS_DIR/build/toolchain/wails-${WAILS_PIN}"
  WAILS="$wails_tool_dir/wails"
  if [ ! -x "$WAILS" ]; then
    echo "== installing wails CLI ${WAILS_PIN} into $wails_tool_dir =="
    mkdir -p "$wails_tool_dir"
    GOBIN="$wails_tool_dir" GOFLAGS= go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
  fi
  local wails_got
  wails_got="$("$WAILS" version 2>/dev/null | tr -d '\r' | sed -n '1p')" || true
  if [ "$wails_got" != "$WAILS_PIN" ]; then
    echo "ERROR: wails CLI at $WAILS reports '${wails_got:-unreadable}', want ${WAILS_PIN} (the version of go.mod); delete $wails_tool_dir and re-run" >&2
    exit 2
  fi
  echo "== wails CLI ${WAILS_PIN} (lane-private: $WAILS) =="
  rm -f "$TARBALL" "$OUT/${BASE}.tar.gz.sha256" "$UPDATE_JSON" "$LATEST_JSON" "$OUT/${BASE}".govulncheck.* "$OUT/${BASE}.provenance.json" "$OUT/${BASE}.tar.gz.intoto.jsonl"
  if [ "$quick" = "1" ]; then
    echo "== wails doctor SKIPPED (--build-quick) =="
  else
    echo "== wails doctor (Linux needs libwebkit2gtk-4.1-dev + libgtk-3-dev) =="
    "$WAILS" doctor || echo "  (doctor warned — install the GTK/WebKit dev libs if the build fails)"
  fi

  _needs_tidy=1
  if command -v git >/dev/null 2>&1 && git -C "$WAILS_DIR" rev-parse --git-dir >/dev/null 2>&1; then
    if git -C "$WAILS_DIR" diff --quiet HEAD -- go.mod go.sum 2>/dev/null \
        && git -C "$WAILS_DIR" diff --cached --quiet -- go.mod go.sum 2>/dev/null; then
      _needs_tidy=0
    fi
  fi
  if [ "$_needs_tidy" = "1" ]; then
    echo "== go mod tidy (go.mod/go.sum changed or git unavailable) =="
    go mod tidy
  else
    echo "== go mod tidy SKIPPED (go.mod + go.sum unchanged vs HEAD) =="
  fi
  export GOCACHE="${GOCACHE:-$HOME/.cache/sigmashake-wails-go}"
  export GOMAXPROCS="${GOMAXPROCS:-6}"

  if [ "$quick" = "1" ]; then
    echo "== govulncheck SKIPPED (--build-quick; this tarball cannot be staged) =="
  else
    mkdir -p "$OUT"
    _vuln_gate_all "$OUT" "$BASE" .pending || exit $?
  fi
  echo "== wails build (linux/amd64; GOCACHE=$GOCACHE GOMAXPROCS=$GOMAXPROCS) =="
  local clean_arg=("-clean")
  if [ "$quick" = "1" ]; then
    echo "== wails -clean SKIPPED (--build-quick) =="
    clean_arg=()
  fi

  local obf_args=()
  if [ "${SSG_NO_OBFUSCATE:-0}" = "1" ]; then
    echo "== obfuscation mode: OFF (SSG_NO_OBFUSCATE=1 forces plain build) =="
  elif [ "$quick" = "1" ]; then
    echo "== obfuscation mode: OFF (--build-quick dev loop; release builds only) =="
  elif [ "${SSG_GARBLE:-0}" = "1" ]; then
    command -v garble >/dev/null 2>&1 || {
      echo "ERROR: garble not found (go install mvdan.cc/garble@v0.17.0 — must support the toolchain of go env GOVERSION)." >&2
      echo "        Unset SSG_GARBLE, or set SSG_NO_OBFUSCATE=1, to build a plain binary instead." >&2
      exit 2
    }
    local seed_dir="${SSG_DESKTOP_SEED_DIR:-}"
    [ -n "$seed_dir" ] || {
      echo "ERROR: SSG_GARBLE=1 needs SSG_DESKTOP_SEED_DIR, a directory that keeps one garble seed for each version." >&2
      echo "        Set it, or unset SSG_GARBLE to build a plain binary." >&2
      exit 2
    }
    local seed_file="$seed_dir/desktop-linux-${VERSION}.seed"
    mkdir -p "$seed_dir"
    local seed
    if [ -f "$seed_file" ]; then
      seed="$(cat "$seed_file")"
      echo "== obfuscation mode: ON (SSG_GARBLE=1) — reusing saved seed: $seed_file =="
    else
      seed="$(head -c32 /dev/urandom | base64)"
      printf '%s' "$seed" > "$seed_file"
      chmod 600 "$seed_file"
      echo "== obfuscation mode: ON (SSG_GARBLE=1) — generated new seed: $seed_file =="
    fi
    obf_args=(-obfuscated -garbleargs "-seed=${seed}")
  else
    echo "== obfuscation mode: OFF (default; set SSG_GARBLE=1 to opt in) =="
  fi

  "$WAILS" build -platform linux/amd64 "${clean_arg[@]}" -nosyncgomod -trimpath -tags "$WAILS_USER_TAGS" \
    -ldflags "-s -w -X main.Version=${VERSION}" "${obf_args[@]}"

  local BIN="build/bin/${APP}"
  [ -f "$BIN" ] || BIN="$(find build/bin -maxdepth 1 -type f -perm -u+x 2>/dev/null | head -1)"
  [ -f "$BIN" ] || { echo "ERROR: wails build produced no binary under build/bin/"; exit 1; }
  echo "  binary: $BIN"

  mkdir -p "$OUT"
  local STAGEROOT="build/pkg" STAGE="build/pkg/$APP"
  mkdir -p "$STAGE"
  cp "$BIN" "$STAGE/$APP"

  local SSG_SRC=""
  ssg_resolve_source "$(dirname "$WAILS_DIR")" || exit $?
  mkdir -p "$STAGE/binaries"
  cp "$SSG_SRC" "$STAGE/binaries/ssg"
  chmod 755 "$STAGE/binaries/ssg"
  local SSG_MAGIC; SSG_MAGIC="$(od -An -tx1 -N4 "$STAGE/binaries/ssg" 2>/dev/null | tr -d ' \n')"
  if [ "$SSG_MAGIC" != "7f454c46" ]; then
    echo "ERROR: bundled ssg ($SSG_SRC) is not a Linux ELF (magic=$SSG_MAGIC) — pass the native file via SSG_BIN_SRC"; exit 1
  fi
  ssg_verify_release "$STAGE/binaries/ssg" "$(dirname "$WAILS_DIR")" || exit 1
  echo "  bundled ssg: $STAGE/binaries/ssg ($(du -h "$STAGE/binaries/ssg" | cut -f1))"

  local MONO_DIR; MONO_DIR="$(dirname "$WAILS_DIR")"
  local CHILD_BIN CHILD_VAR CHILD_DIR CHILD_PKG CHILD_OUT CHILD_MAGIC
  for CHILD_BIN in sigmashake-vitals openrigd; do
    case "$CHILD_BIN" in
      sigmashake-vitals) CHILD_VAR="${SSG_VITALS_BIN_SRC:-}";   CHILD_DIR="$MONO_DIR/sigmashake-vitals/go"; CHILD_PKG="./cmd/sigmashake-vitals" ;;
      openrigd)          CHILD_VAR="${SSG_OPENRIGD_BIN_SRC:-}"; CHILD_DIR="$MONO_DIR/sigmashake-openrig";    CHILD_PKG="./cmd/openrigd" ;;
    esac
    CHILD_OUT="$WAILS_DIR/$STAGE/binaries/$CHILD_BIN"
    if [ -n "$CHILD_VAR" ]; then
      if [ "$quick" != "1" ]; then
        echo "ERROR: a release --build compiles $CHILD_BIN from source so the dependency gate covers it; unset the prebuilt variable"
        exit 2
      fi
      [ -f "$CHILD_VAR" ] || { echo "ERROR: prebuilt $CHILD_BIN not found: $CHILD_VAR"; exit 1; }
      cp "$CHILD_VAR" "$CHILD_OUT"
      echo "  $CHILD_BIN source: prebuilt $CHILD_VAR"
    else
      [ -d "$CHILD_DIR" ] || { echo "ERROR: no source for $CHILD_BIN at $CHILD_DIR — set the prebuilt variable or build from the monorepo"; exit 1; }
      ( cd "$CHILD_DIR" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags ssgbundled -trimpath -ldflags "-s -w" -o "$CHILD_OUT" "$CHILD_PKG" ) \
        || { echo "ERROR: go build of $CHILD_BIN failed"; exit 1; }
      echo "  $CHILD_BIN source: built from $CHILD_DIR"
    fi
    chmod 755 "$CHILD_OUT"
    assert_ssgbundled "$CHILD_OUT" || { echo "ERROR: refusing to stage $CHILD_BIN without the ssgbundled build tag"; rm -f "$CHILD_OUT"; exit 1; }
    CHILD_MAGIC="$(od -An -tx1 -N4 "$CHILD_OUT" 2>/dev/null | tr -d ' \n')"
    [ "$CHILD_MAGIC" = "7f454c46" ] || { echo "ERROR: bundled $CHILD_BIN is not a Linux ELF (magic=$CHILD_MAGIC)"; exit 1; }
    echo "  bundled $CHILD_BIN: $CHILD_OUT ($(du -h "$CHILD_OUT" | cut -f1))"
  done

  cat > "$STAGE/$APP.desktop" <<DESK
[Desktop Entry]
Name=SigmaShake Desktop
Comment=AI governance and guardrails desktop app
Exec=$APP %u
Icon=$APP
Type=Application
MimeType=application/x-sigmashake-rules;x-scheme-handler/sigmashake;
Categories=Development;Utility;
DESK
  local ICON_SRC="internal/appicon/$APP.png"
  [ -f "$ICON_SRC" ] || { echo "ERROR: app icon $ICON_SRC is missing — the bundle would have no icon"; exit 1; }
  cp "$ICON_SRC" "$STAGE/$APP.png"
  mkdir -p "$STAGE/share/icons/hicolor/256x256/apps"
  cp "$ICON_SRC" "$STAGE/share/icons/hicolor/256x256/apps/$APP.png"
  mkdir -p "$STAGE/Resources"
  cp "$ICON_SRC" "$STAGE/Resources/tray-icon.png"
  local MIME_SRC="internal/fileassoc/sigmashake-rules.xml"
  [ -f "$MIME_SRC" ] || { echo "ERROR: MIME file $MIME_SRC is missing — the bundle could not register .rules"; exit 1; }
  mkdir -p "$STAGE/share/mime/packages"
  cp "$MIME_SRC" "$STAGE/share/mime/packages/sigmashake-rules.xml"
  [ -f "scripts/uninstall-linux.sh" ] || { echo "ERROR: scripts/uninstall-linux.sh is missing — the bundle would have no uninstaller"; exit 1; }
  cp "scripts/uninstall-linux.sh" "$STAGE/uninstall.sh"
  chmod 755 "$STAGE/uninstall.sh"

  tar -C "$STAGEROOT" -czf "$TARBALL" "$APP"
  local SHA; SHA=$(sha256sum "$TARBALL" | cut -d' ' -f1)
  printf '%s  %s\n' "$SHA" "$(basename "$TARBALL")" > "$OUT/${BASE}.tar.gz.sha256"
  if [ "$quick" != "1" ]; then
    _vuln_promote_pending "$OUT" "$BASE" "$SHA" || exit 1
  fi

  printf '{"version":"%s","hash":"%s","platform":"%s","arch":"%s","url":"%s","notice":%s}\n' \
    "$VERSION" "$SHA" "$PLATFORM" "$ARCH" "$RELEASE_ASSET_URL" "$NOTICE_JSON" > "$UPDATE_JSON"
  printf '{"version":"%s","url":"%s","sha256":"%s","notes":"SigmaShake Desktop %s (native Linux / Go + Wails).","notice":%s}\n' \
    "$VERSION" "$RELEASE_ASSET_URL" "$SHA" "$VERSION" "$NOTICE_JSON" > "$LATEST_JSON"

  echo "== built $VERSION =="
  echo "  $TARBALL (sha256=$SHA)"
  echo "  $UPDATE_JSON"
}

_require_gh() {
  command -v gh >/dev/null 2>&1 || { echo "ERROR: gh not found (needed to upload GitHub Release assets)"; exit 2; }
}

_ensure_release() {
  local tag="$1" title="$2" notes="$3"
  if ! gh release view "$tag" --repo "$RELEASE_REPO" >/dev/null 2>&1; then
    gh release create "$tag" --repo "$RELEASE_REPO" --latest=false --title "$title" --notes "$notes"
  fi
}

_assert_immutable_not_drifted() {
  local local_sha sidecar_url observed
  local_sha="$(sha256sum "$TARBALL" | cut -d' ' -f1)"
  sidecar_url="${RELEASE_ASSET_URL}.sha256"
  observed="$(curl -fsSL --max-time 30 "${sidecar_url}" 2>/dev/null | awk 'NR==1 {print tolower($1)}' || true)"

  if [ -z "$observed" ]; then
    if curl -fsIL --max-time 30 "$RELEASE_ASSET_URL" >/dev/null 2>&1; then
      echo "ERROR: immutable Wails artifact already exists without a reachable sha256 sidecar: $RELEASE_ASSET_URL" >&2
      echo "       Refusing to overwrite a version-pinned release asset." >&2
      exit 1
    fi
    return 0
  fi

  if ! printf '%s' "$observed" | grep -Eq '^[0-9a-f]{64}$'; then
    echo "ERROR: immutable Wails sidecar exists but is not a sha256 hex: $sidecar_url" >&2
    exit 1
  fi
  if [ "$observed" != "$local_sha" ]; then
    echo "ERROR: immutable Wails artifact already exists with a different sha256." >&2
    echo "       url:      $RELEASE_ASSET_URL" >&2
    echo "       existing: $observed" >&2
    echo "       local:    $local_sha" >&2
    echo "       Bump SSG_DESKTOP_VERSION; never overwrite immutable bytes." >&2
    exit 1
  fi
  echo "== immutable per-version artifact already exists with matching sha256 (idempotent) =="
}

do_stage() {
  _require_gh
  [ -f "$TARBALL" ] || { echo "ERROR: $TARBALL missing — run --build first"; exit 1; }
  _require_vuln_pass "$OUT" "$BASE" "$TARBALL" || exit 1

  local SIG_JSON="$OUT/$SIG_NAME"
  echo "== sign update manifest (Ed25519) =="
  bun "$(dirname "$HERE")/scripts/sign-update.ts" \
    --update-json "$UPDATE_JSON" \
    --tarball     "$TARBALL" \
    --out         "$SIG_JSON" \
    --kid         "desktop-update-v1"

  _assert_immutable_not_drifted

  printf '%s  %s\n' "$(sha256sum "$TARBALL" | cut -d' ' -f1)" "$IMMUTABLE_TARBALL" \
    > "$OUT/${IMMUTABLE_TARBALL}.sha256"
  local IMMUTABLE_COPY="$OUT/${IMMUTABLE_TARBALL}"
  cp "$TARBALL" "$IMMUTABLE_COPY"

  echo "== stage release assets → github.com/${RELEASE_REPO} ${RELEASE_TAG} =="
  _ensure_release "$RELEASE_TAG" "SigmaShake Desktop (Linux) ${VERSION}" \
    "SigmaShake Desktop ${VERSION} for Linux. Open source (Apache-2.0) and free."
  gh release upload "$RELEASE_TAG" --repo "$RELEASE_REPO" \
    "$IMMUTABLE_COPY" "$OUT/${IMMUTABLE_TARBALL}.sha256"

  echo "== HEAD-verify the release asset is reachable =="
  curl -fsIL --max-time 60 "$RELEASE_ASSET_URL" >/dev/null \
    || { echo "ERROR: release asset not reachable — $RELEASE_ASSET_URL"; exit 1; }

  echo "== upload update manifests → ${RELEASE_REPO} release ${UPDATES_TAG} =="
  _ensure_release "$UPDATES_TAG" "SigmaShake update manifests" \
    "Update manifests that the SigmaShake apps read. Open source (Apache-2.0) and free."
  gh release upload "$UPDATES_TAG" --repo "$RELEASE_REPO" --clobber "$UPDATE_JSON" "$SIG_JSON"
  echo "== Stage complete — ${VERSION} staged (${LATEST_NAME} NOT yet written) =="
}

do_promote() {
  if [ ! -f "$LATEST_JSON" ]; then
    if [ -f "$TARBALL" ]; then
      local SHA; SHA=$(sha256sum "$TARBALL" | cut -d' ' -f1)
      printf '{"version":"%s","url":"%s","sha256":"%s","notes":"SigmaShake Desktop %s (native Linux / Go + Wails).","notice":%s}\n' \
        "$VERSION" "$RELEASE_ASSET_URL" "$SHA" "$VERSION" "$NOTICE_JSON" > "$LATEST_JSON"
    else
      echo "WARNING: $TARBALL not found — writing a version-only latest.json (no url/sha256/notes); run --build first for the full symmetric pointer." >&2
      printf '{"version":"%s"}\n' "$VERSION" > "$LATEST_JSON"
    fi
  fi
  _require_gh
  local written
  written="$(grep -o '"version"[[:space:]]*:[[:space:]]*"[^"]*"' "$LATEST_JSON" | grep -o '[0-9][0-9.]*' | head -1 || true)"
  [ "$written" = "$VERSION" ] || { echo "ERROR: $LATEST_JSON reports '${written:-<none>}' not ${VERSION}."; exit 1; }
  _ensure_release "$UPDATES_TAG" "SigmaShake update manifests" \
    "Update manifests that the SigmaShake apps read. Open source (Apache-2.0) and free."
  gh release upload "$UPDATES_TAG" --repo "$RELEASE_REPO" --clobber "$LATEST_JSON"
  echo "== promoted ${VERSION} → asset ${LATEST_NAME} of release ${UPDATES_TAG} in ${RELEASE_REPO} =="
  echo "   download: ${RELEASE_ASSET_URL}"
}

case "$MODE" in
  build)   do_build ;;
  build-quick) do_build 1 ;;
  stage)   do_stage ;;
  promote) do_promote ;;
  publish) do_build; do_stage; do_promote ;;
esac
