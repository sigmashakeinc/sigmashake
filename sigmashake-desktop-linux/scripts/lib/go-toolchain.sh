#!/usr/bin/env bash
pinned_go_toolchain() {
  awk '$1 == "toolchain" && $2 ~ /^go[0-9][0-9.]*\r?$/ { sub(/\r$/, "", $2); print $2 "+auto"; exit }' "$1"
}
