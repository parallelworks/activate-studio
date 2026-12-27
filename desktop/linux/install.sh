#!/bin/bash
# Installs ACTIVATE Studio for the current user, with no administrator rights:
# from the unpacked tarball (this script is at its top),
#
#   tar -xzf activate-studio-linux-x86_64.tar.gz
#   activate-studio/install.sh
#
# The program goes to ~/.local/lib/activate-studio (a real directory, the
# same path for every version: the Studio's updater replaces it in place and
# keeps the old copy beside it as .activate-studio.previous), a command at
# ~/.local/bin/activate-studio, and a menu entry and icons under
# ~/.local/share. The file install-kind in that directory says "user", which
# is what lets the Studio update itself there. Your documents, index and
# settings are not touched; they stay in ~/.local/share/activate-studio-data
# and your documents folder.
#
#   install.sh            copy this tree, and leave it where it is
#   install.sh --move     move it instead of copying (no second copy on the disk)
#
# A first install run at a terminal asks two questions, Enter taking the
# answer in capitals: whether to add ~/.local/bin to your PATH, where it is not
# there yet (one marked line in the file your shell reads), and whether to put
# an icon on the desktop. These answer them ahead, and also work for an
# install that is there already (as does activate-studio with the same flag):
#
#   --path, --no-path                   add the PATH line, or remove it
#   --desktop-icon, --no-desktop-icon   put the icon on the desktop, or remove it
#
# With no terminal, in a container or on CI, nothing is asked and neither is
# added. Installing over an earlier install asks nothing either, and adds
# neither back.
#
# Needs WebKitGTK for the Studio's own window (libwebkit2gtk-4.1-0 on Ubuntu 22.04 and
# later, webkit2gtk3 on RHEL 8 and 9 and their rebuilds, libwebkit2gtk-4.0-37 on Debian 11); without it the
# Studio opens in the default browser. A system package manager installs that;
# this script installs nothing outside your home folder.
#
# STUDIO_INSTALL_DIR overrides the install folder (a test setting).
set -euo pipefail

SRC="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
MOVE=0 WANT_PATH="" WANT_ICON=""
while [ $# -gt 0 ]; do
  case "$1" in
    --move) MOVE=1 ;;
    --path) WANT_PATH=yes ;;
    --no-path) WANT_PATH=no ;;
    --desktop-icon) WANT_ICON=yes ;;
    --no-desktop-icon) WANT_ICON=no ;;
    -h|--help) sed -n '2,/^set -euo/p' "${BASH_SOURCE[0]}" | sed '$d; s/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option $1" >&2; exit 2 ;;
  esac
  shift
done
[ -f "$SRC/studio-run.sh" ] && [ -f "$SRC/manifest.json" ] || { echo "run this from the unpacked activate-studio folder" >&2; exit 1; }
if [ "$(id -u)" = 0 ]; then
  echo "This installs for one user, in their home folder. Run it as that user; a system-wide install is the .deb or .rpm package." >&2
  exit 1
fi
case "$(cut -d' ' -f1 "$SRC/install-kind" 2>/dev/null || true)" in deb|rpm) echo "this tree belongs to a package; nothing to install" >&2; exit 1 ;; esac

VERSION="$(sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' "$SRC/manifest.json" | head -n 1)"
[ -n "$VERSION" ] || { echo "no version in manifest.json" >&2; exit 1; }
DATA_HOME="${XDG_DATA_HOME:-$HOME/.local/share}"
TREE="${STUDIO_INSTALL_DIR:-$HOME/.local/lib/activate-studio}"
PARENT="$(dirname "$TREE")"
NAME="$(basename "$TREE")"
BIN_DIR="$HOME/.local/bin"
APPS_DIR="$DATA_HOME/applications"
ICON_DIR="$DATA_HOME/icons/hicolor"
[ "$SRC" != "$TREE" ] || { echo "this is the installed copy already" >&2; exit 1; }

FRESH=1
[ ! -e "$TREE" ] || FRESH=0
mkdir -p "$PARENT" "$BIN_DIR" "$APPS_DIR"
# Something running from the copy about to be replaced is stopped first.
if [ -x "$TREE/bin/activate-studio" ]; then STUDIO_TREE="$TREE" "$TREE/bin/activate-studio" --stop >/dev/null 2>&1 || true; fi

echo "Installing ACTIVATE Studio $VERSION in $TREE ..."
NEW="$PARENT/.$NAME.new"
chmod -R u+w "$NEW" 2>/dev/null || true
rm -rf "$NEW"
if [ "$MOVE" = 1 ] && mv "$SRC" "$NEW" 2>/dev/null; then :; else cp -a "$SRC" "$NEW"; fi
# The marker the Studio's updater reads (docs/LINUX-APP.md, Updates).
printf 'user\n' >"$NEW/install-kind"
# An earlier install is replaced; its copy is kept until the new one is in
# place, then removed (an update, not this script, keeps a .previous).
OLD=
if [ -e "$TREE" ]; then OLD="$PARENT/.$NAME.old"; chmod -R u+w "$OLD" 2>/dev/null || true; rm -rf "$OLD"; mv "$TREE" "$OLD"; fi
mv "$NEW" "$TREE"
if [ -n "$OLD" ]; then chmod -R u+w "$OLD" 2>/dev/null || true; rm -rf "$OLD"; fi

# The command: a small script that names the install's path, which an update
# keeps (it replaces the directory, not this file).
cat >"$BIN_DIR/activate-studio" <<WRAPPER
#!/bin/sh
# ACTIVATE Studio command (written by install.sh; uninstall removes it).
STUDIO_TREE="$TREE"
export STUDIO_TREE
# An update that was cut off between its two directory moves leaves no
# payload at its path; this is the one entry point outside it, so it asks the
# recovery script of the staged or the previous copy beside it to finish the
# update or put the previous payload back (docs/LINUX-APP.md, Updates).
if [ ! -f "\$STUDIO_TREE/studio-run.sh" ]; then
  beside="\$(dirname "\$STUDIO_TREE")/.\$(basename "\$STUDIO_TREE")"
  for copy in "\$beside.new" "\$beside.previous"; do
    if [ -f "\$copy/studio-recover.sh" ]; then
      /bin/bash "\$copy/studio-recover.sh" "\$STUDIO_TREE" "\${STUDIO_DATA_DIR:-\${XDG_DATA_HOME:-\$HOME/.local/share}/activate-studio-data}" >/dev/null 2>&1
      break
    fi
  done
  # A payload that predates the script: put the previous one back.
  [ -f "\$STUDIO_TREE/studio-run.sh" ] || [ ! -d "\$beside.previous" ] || mv "\$beside.previous" "\$STUDIO_TREE" 2>/dev/null
fi
exec "\$STUDIO_TREE/bin/activate-studio" "\$@"
WRAPPER
chmod 755 "$BIN_DIR/activate-studio"

# The menu entry and icons.
exec_path="$BIN_DIR/activate-studio"
case "$exec_path" in *" "*) exec_path="\"$exec_path\"" ;; esac
sed "s|@BIN@|$exec_path|g" "$TREE/share/applications/activate-studio.desktop" >"$APPS_DIR/activate-studio.desktop"
if [ -d "$TREE/share/icons/hicolor" ]; then
  for f in "$TREE"/share/icons/hicolor/*/apps/activate-studio.png; do
    [ -e "$f" ] || continue
    rel="${f#"$TREE"/share/icons/hicolor/}"
    mkdir -p "$ICON_DIR/$(dirname "$rel")"
    cp "$f" "$ICON_DIR/$rel"
  done
fi
update-desktop-database "$APPS_DIR" >/dev/null 2>&1 || true
gtk-update-icon-cache -q -t -f "$ICON_DIR" >/dev/null 2>&1 || true
# XFCE's menu shows the new entry at once and GNOME's within about ten
# seconds, by themselves; KDE's menu reads a cache that does not show it at
# once, so the cache is rebuilt now.
for k in kbuildsycoca6 kbuildsycoca5; do
  if command -v "$k" >/dev/null 2>&1; then timeout 30 "$k" >/dev/null 2>&1 || true; break; fi
done

# The PATH line and the desktop icon (shortcuts.sh): asked on a first
# install at a terminal, else only what a flag says.
# shellcheck source=desktop/linux/shortcuts.sh
. "$TREE/shortcuts.sh"
sc_where
ASK=0
if [ "$FRESH" = 1 ] && sc_can_ask; then ASK=1; fi
if [ -z "$WANT_PATH" ] && [ "$ASK" = 1 ] && [ -n "$SC_FILE" ] && ! sc_on_path && [ -z "$(sc_line_state)" ] && ! sc_shell_adds; then
  echo
  if sc_ask "Add $(sc_tilde "$BIN_DIR") to your PATH, so a new terminal finds activate-studio? It adds one line to $SC_SHOW."; then WANT_PATH=yes; else WANT_PATH=declined; fi
fi
ICONS_SHOWN=1
sc_desktop_shows_icons || ICONS_SHOWN=0
if [ -z "$WANT_ICON" ] && [ "$ASK" = 1 ] && sc_icon_file >/dev/null && [ "$ICONS_SHOWN" = 1 ]; then
  if sc_ask "Put an ACTIVATE Studio icon on the desktop?"; then WANT_ICON=yes; else WANT_ICON=declined; fi
fi
SAID=()
case "$WANT_PATH" in
  yes) mapfile -t -O "${#SAID[@]}" SAID < <(sc_path_add) ;;
  no) mapfile -t -O "${#SAID[@]}" SAID < <(sc_path_off) ;;
esac
case "$WANT_ICON" in
  yes) mapfile -t -O "${#SAID[@]}" SAID < <(sc_icon_add "$APPS_DIR/activate-studio.desktop") ;;
  no) mapfile -t -O "${#SAID[@]}" SAID < <(sc_icon_off) ;;
esac

echo
echo "Installed."
for l in ${SAID[@]+"${SAID[@]}"}; do echo "$l"; done
echo
# Where to click first, then the command.
if sc_icon_ours >/dev/null && [ "$ICONS_SHOWN" = 1 ]; then
  echo "Open ACTIVATE Studio from its icon on the desktop or from your applications menu."
elif [ "$ICONS_SHOWN" = 0 ]; then
  echo "Open ACTIVATE Studio from your applications menu: Activities, then type its name. This desktop shows no icons."
else
  echo "Open ACTIVATE Studio from your applications menu."
fi
cmd_line="${SC_LINE%  "$SC_MARK"}"
if sc_on_path; then
  echo "From a terminal, run: activate-studio"
elif [ -n "$(sc_line_state)" ] || sc_shell_adds; then
  echo "From a new terminal, run: activate-studio"
  echo "In this terminal, first run: $cmd_line"
  misses="$(sc_login_misses || true)"
  if [ -n "$misses" ]; then echo "A login shell (as over ssh) reads $misses here and not $SC_SHOW; add the same line to $misses for those."; fi
else
  echo "From a terminal, run: $(sc_tilde "$BIN_DIR")/activate-studio"
  if [ "$WANT_PATH" = no ] || [ "$WANT_PATH" = declined ]; then
    echo "($(sc_tilde "$BIN_DIR")/activate-studio --path adds it to your PATH later.)"
  elif [ "$WANT_PATH" != yes ] && [ -n "$SC_FILE" ]; then
    echo "To run it as activate-studio, add this line to $SC_SHOW:"
    echo "  $SC_LINE"
    echo "or run: $(sc_tilde "$BIN_DIR")/activate-studio --path"
  elif [ "$WANT_PATH" != yes ]; then
    # Only shows the line here (SC_FILE is empty), and says 1 for that.
    sc_path_add || true
  fi
fi
have=0
for l in libwebkit2gtk-4.1.so.0 libwebkit2gtk-4.0.so.37; do
  for d in /usr/lib/x86_64-linux-gnu /usr/lib64 /usr/lib /usr/local/lib; do [ -e "$d/$l" ] && have=1; done
done
if [ "$have" = 0 ]; then
  echo
  echo "WebKitGTK is not installed, so the Studio will open in your default browser. For its own window, ask your administrator to install"
  echo "libwebkit2gtk-4.1-0 (Ubuntu, Debian) or webkit2gtk3 (RHEL, Rocky, Alma)."
fi
if [ "$MOVE" = 0 ]; then echo; echo "The unpacked folder $SRC is no longer needed; you can delete it."; fi
