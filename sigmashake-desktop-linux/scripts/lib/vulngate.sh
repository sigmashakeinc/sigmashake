#!/usr/bin/env bash

WAILS_USER_TAGS="webkit2_41"
WAILS_SCAN_TAGS="desktop,production,${WAILS_USER_TAGS}"
WAILS_FRONTEND_DEP="github.com/wailsapp/wails/v2/internal/frontend/desktop/linux"

_vuln_targets() {
  printf '%s\n' \
    "app|.|${WAILS_SCAN_TAGS}|.|${WAILS_FRONTEND_DEP}" \
    "sigmashake-vitals|../sigmashake-vitals/go|ssgbundled|./cmd/sigmashake-vitals|" \
    "openrigd|../sigmashake-openrig|ssgbundled|./cmd/openrigd|"
}

_vuln_names() {
  local line
  while IFS= read -r line; do
    printf '%s\n' "${line%%|*}"
  done < <(_vuln_targets)
}

_vuln_gate_all() {
  local outdir="${1:-}" base="${2:-}" suffix="${3-}"
  if [ -z "$outdir" ] || [ -z "$base" ]; then
    echo "ERROR: _vuln_gate_all needs <outdir> <base> <suffix>" >&2
    return 2
  fi
  mkdir -p "$outdir" || { echo "ERROR: cannot create $outdir" >&2; return 2; }

  local gopath
  gopath="$(go env GOPATH 2>/dev/null)" || gopath=""
  if [ -n "$gopath" ]; then
    PATH="$PATH:$gopath/bin"
    export PATH
  fi

  local -a targets=()
  mapfile -t targets < <(_vuln_targets)

  local line name dir tags pkg dep rc worst=0
  local -a args
  for line in "${targets[@]}"; do
    IFS='|' read -r name dir tags pkg dep <<< "$line"
    args=(vulncheck --name "$name" --dir "$dir" --tags "$tags" --pkg "$pkg")
    if [ -n "$dep" ]; then
      args+=(--require-dep "$dep")
    fi
    args+=(--vex-dir docs/security/vex --out "$outdir/${base}.govulncheck.${name}.json${suffix}")
    echo "== govulncheck: $name =="
    if go run ./cmd/supplychain "${args[@]}" < /dev/null; then
      rc=0
    else
      rc=$?
    fi
    if [ "$rc" -eq 2 ]; then
      worst=2
    elif [ "$rc" -ne 0 ] && [ "$worst" -ne 2 ]; then
      worst=1
    fi
  done

  case "$worst" in
    0)
      echo "== govulncheck: pass (all scan targets) =="
      ;;
    1)
      {
        echo "ERROR: the dependency gate failed: a reachable vulnerability, or a scan that did not complete."
        echo "  Fix order:"
        echo "  (a) stdlib findings: a newer Go toolchain. The scan runs in the target module directory and uses its go.mod toolchain line. Pin 'toolchain goX.Y.Z' in that go.mod, or set GOTOOLCHAIN for the release run."
        echo "  (b) module findings: the operator runs go get <module>@<fixed_version> in the module that lists it."
        echo "  (c) last resort: a VEX file signed by the operator under docs/security/vex/."
      } >&2
      ;;
    *)
      {
        echo "ERROR: the dependency gate could not run (scanner missing or bad usage)."
        echo "  Install the scanner: go install golang.org/x/vuln/cmd/govulncheck@v1.5.0"
      } >&2
      ;;
  esac
  return "$worst"
}

_vuln_promote_pending() {
  local outdir="${1:-}" base="${2:-}" sha="${3:-}" name f
  if [ -z "$outdir" ] || [ -z "$base" ]; then
    echo "ERROR: _vuln_promote_pending needs <outdir> <base> <tarball_sha>" >&2
    return 1
  fi
  if ! [[ "$sha" =~ ^[0-9a-f]{64}$ ]]; then
    echo "ERROR: the tarball sha256 is not 64 lowercase hex characters" >&2
    return 1
  fi
  local -a names=()
  mapfile -t names < <(_vuln_names)
  for name in "${names[@]}"; do
    f="$outdir/${base}.govulncheck.${name}.json.pending"
    if [ ! -f "$f" ]; then
      echo "ERROR: missing scan summary $f" >&2
      return 1
    fi
  done
  for name in "${names[@]}"; do
    f="$outdir/${base}.govulncheck.${name}.json"
    mv -f "$f.pending" "$f" || return 1
  done
  printf '%s\n' "$sha" > "$outdir/${base}.govulncheck.tarball-sha256" || return 1
  return 0
}

_require_vuln_pass() {
  local outdir="${1:-}" base="${2:-}" tarball="${3:-}" name f bind want have why=""
  local -a files=()
  local -a names=()
  mapfile -t names < <(_vuln_names)
  for name in "${names[@]}"; do
    f="$outdir/${base}.govulncheck.${name}.json"
    if [ ! -f "$f" ]; then
      why="missing scan summary $f"
      break
    fi
    files+=(--summary "$f")
  done
  bind="$outdir/${base}.govulncheck.tarball-sha256"
  if [ -z "$why" ]; then
    if [ -z "$tarball" ] || [ ! -f "$tarball" ]; then
      why="tarball not found: ${tarball:-<empty>}"
    elif [ ! -f "$bind" ]; then
      why="missing $bind"
    else
      want="$(sha256sum "$tarball" 2>/dev/null | cut -d' ' -f1)" || want=""
      have="$(tr -d '[:space:]' < "$bind" 2>/dev/null)" || have=""
      if [ -z "$want" ] || [ "$want" != "$have" ]; then
        why="the scan summaries were made for another tarball (binding sha256 does not match)"
      fi
    fi
  fi
  if [ -z "$why" ]; then
    if ! go run ./cmd/supplychain vulncheck-verdict "${files[@]}" < /dev/null; then
      why="a scan summary is not a pass"
    fi
  fi
  if [ -n "$why" ]; then
    {
      echo "ERROR: refusing to stage: stage only a tarball from a full --build that passed the dependency gate"
      echo "       reason: $why"
    } >&2
    return 1
  fi
  return 0
}
