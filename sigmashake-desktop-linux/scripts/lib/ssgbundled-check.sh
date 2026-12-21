#!/usr/bin/env bash
assert_ssgbundled() {
  local bin="${1:-}" info line tags
  if [ -z "$bin" ] || [ ! -f "$bin" ]; then
    echo "ERROR: ssgbundled check: file not found: ${bin:-<empty>}"; return 1
  fi
  if ! command -v go >/dev/null 2>&1; then
    echo "ERROR: ssgbundled check needs the go tool to read the build info of $bin"; return 1
  fi
  info="$(go version -m "$bin" 2>/dev/null)" || {
    echo "ERROR: go version -m failed for $bin — it is not a Go binary with build info"; return 1
  }
  local re='^[[:space:]]*build[[:space:]]+-tags=([^[:space:]]+)[[:space:]]*$'
  while IFS= read -r line; do
    if [[ "$line" =~ $re ]]; then
      tags="${BASH_REMATCH[1]}"
      case ",$tags," in
        *,ssgbundled,*) return 0 ;;
      esac
    fi
  done <<< "$info"
  echo "ERROR: $bin is not built with -tags ssgbundled (the tag selects the introspect default of the bundled child)."
  echo "       Build it with: go build -tags ssgbundled ... — or pass a prebuilt file that has the tag."
  return 1
}
