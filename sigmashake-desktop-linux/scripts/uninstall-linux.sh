#!/bin/sh
set -eu

DRY=0
PURGE=0
for arg in "$@"; do
  case "$arg" in
    --dry-run) DRY=1 ;;
    --purge-data) PURGE=1 ;;
    -h|--help)
      sed -n '2,16p' "$0" | sed 's/^# \{0,1\}//'
      exit 0
      ;;
    *)
      echo "uninstall-linux: unknown option: $arg (try --help)" >&2
      exit 2
      ;;
  esac
done

die() {
  echo "uninstall-linux: $*" >&2
  exit 1
}

[ -n "${HOME:-}" ] || die "HOME is not set"

BINARY="SigmaShakeDesktop"
MARKER=".sigmashake-desktop-install"
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"
CONFIG_HOME="${XDG_CONFIG_HOME:-$HOME/.config}"
INSTALL_DIR="${SIGMASHAKE_DESKTOP_DIR:-$DATA_HOME/SigmaShakeDesktop}"
BIN_DIR="${SIGMASHAKE_DESKTOP_BIN_DIR:-$HOME/.local/bin}"
SSG_HOME="${SIGMASHAKE_HOME:-$HOME/.sigmashake}"
SYSTEMCTL="${SIGMASHAKE_SYSTEMCTL:-systemctl}"

case "$INSTALL_DIR" in
  ""|"/"|"$HOME"|"$DATA_HOME"|"$HOME/.local"|"$HOME/.local/share"|".")
    die "unsafe install directory: $INSTALL_DIR"
    ;;
  "$HOME"/*) ;;
  *) die "install directory must be under your home directory: $INSTALL_DIR" ;;
esac

REMOVED=0
SKIPPED=0

say() {
  echo "  $*"
}

rm_path() {
  if [ "$DRY" = "1" ]; then
    say "would remove $2: $1"
  else
    if [ -d "$1" ] && [ ! -L "$1" ]; then
      find "$1" -depth -delete
    else
      rm -f -- "$1"
    fi
    say "removed $2: $1"
  fi
  REMOVED=$((REMOVED + 1))
}

skip() {
  say "kept $1 ($2)"
  SKIPPED=$((SKIPPED + 1))
}

has_line() {
  grep -qF -- "$2" "$1" 2>/dev/null
}

if [ "$DRY" = "1" ]; then
  echo "SigmaShake Desktop uninstall (dry run)"
else
  echo "SigmaShake Desktop uninstall"
fi

SSG_BIN=""
if [ "$PURGE" = "1" ]; then
  if [ -x "$INSTALL_DIR/binaries/ssg" ]; then
    SSG_BIN="$INSTALL_DIR/binaries/ssg"
  elif command -v ssg >/dev/null 2>&1; then
    SSG_BIN="$(command -v ssg)"
  else
    die "--purge-data needs the ssg engine, and none was found. Run it again without --purge-data, or remove $SSG_HOME by hand"
  fi
fi

UNIT="$CONFIG_HOME/systemd/user/sigmashake-desktop.service"
if [ -f "$UNIT" ]; then
  if [ "$DRY" = "1" ]; then
    say "would disable the user unit sigmashake-desktop.service"
  else
    "$SYSTEMCTL" --user disable --now sigmashake-desktop.service >/dev/null 2>&1 || true
  fi
  rm_path "$UNIT" "systemd user unit"
fi

APPS_FILE="$DATA_HOME/applications/sigmashake-desktop.desktop"
AUTO_FILE="$CONFIG_HOME/autostart/sigmashake-desktop.desktop"
for f in "$APPS_FILE" "$AUTO_FILE"; do
  [ -e "$f" ] || [ -L "$f" ] || continue
  if has_line "$f" "Name=SigmaShake Desktop"; then
    rm_path "$f" "desktop entry"
  else
    skip "$f" "not a SigmaShake Desktop entry"
  fi
done

MIME_FILE="$DATA_HOME/mime/packages/sigmashake-rules.xml"
if [ -e "$MIME_FILE" ]; then
  rm_path "$MIME_FILE" "MIME type"
fi

for icon in "$DATA_HOME"/icons/hicolor/*/apps/"$BINARY".png; do
  [ -e "$icon" ] || continue
  rm_path "$icon" "icon"
done

LINK="$BIN_DIR/sigmashake-desktop"
if [ -L "$LINK" ]; then
  TARGET="$(readlink "$LINK")"
  case "$TARGET" in
    "$INSTALL_DIR"/*) rm_path "$LINK" "command link" ;;
    *) skip "$LINK" "points outside the install directory" ;;
  esac
elif [ -e "$LINK" ]; then
  skip "$LINK" "not a link made by the installer"
fi

if [ "$PURGE" = "1" ]; then
  if [ "$DRY" = "1" ]; then
    say "would run: $SSG_BIN uninstall --yes (removes $SSG_HOME and the ssg hooks)"
    (cd "$HOME" && "$SSG_BIN" uninstall --dry-run) || say "ssg uninstall --dry-run failed; see its output above"
  else
    (cd "$HOME" && "$SSG_BIN" uninstall --yes) || die "ssg uninstall failed; the app files were not removed. Fix it, then run this script again"
    say "ran: ssg uninstall --yes"
  fi
else
  for d in desktop-update-state desktop-legacy-backup desktop-runtime-evidence; do
    if [ -e "$SSG_HOME/$d" ] || [ -L "$SSG_HOME/$d" ]; then
      rm_path "$SSG_HOME/$d" "desktop data"
    fi
  done
fi

if [ -L "$INSTALL_DIR" ]; then
  skip "$INSTALL_DIR" "is a symlink"
elif [ -d "$INSTALL_DIR" ]; then
  if [ -f "$INSTALL_DIR/$MARKER" ]; then
    rm_path "$INSTALL_DIR" "install directory"
  else
    skip "$INSTALL_DIR" "was not made by the installer (no $MARKER)"
  fi
elif [ -e "$INSTALL_DIR" ]; then
  skip "$INSTALL_DIR" "is not a directory"
else
  say "no install directory at $INSTALL_DIR"
fi

if [ "$DRY" = "0" ] && command -v update-desktop-database >/dev/null 2>&1; then
  update-desktop-database "$DATA_HOME/applications" >/dev/null 2>&1 || true
fi

echo "done: $REMOVED removed, $SKIPPED kept"
if [ "$PURGE" = "0" ]; then
  echo "ssg data in $SSG_HOME and the ssg hooks stay. To remove them too, run this script again with --purge-data."
fi
if [ "$DRY" = "1" ]; then
  echo "dry run: nothing was changed."
fi
