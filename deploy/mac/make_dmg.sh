#!/usr/bin/env bash
# Make the disk image for "ACTIVATE Studio.app": the app beside a short note
# on installing it, on a volume named after the app that shows the app's
# icon, compressed (UDZO). There is no link to /Applications to drag it to:
# the app is per user (its data, server and LaunchAgent are the user's), and
# double-clicking it on the image installs it in ~/Applications, which needs
# no administrator rights and where it updates itself (launcher.sh
# --install). Needs macOS (hdiutil). build_app.sh
# makes one of the ad hoc signed app; the release's signing job makes one
# of the app it signed, and notarize.sh signs and notarizes it.
#
# Usage: deploy/mac/make_dmg.sh APP OUT.dmg
set -euo pipefail

fail() { echo "make_dmg: $*" >&2; exit 1; }

[ $# -eq 2 ] || fail "usage: make_dmg.sh APP OUT.dmg"
[ -f "$1/Contents/Info.plist" ] || fail "$1 is not an app bundle"
command -v hdiutil >/dev/null 2>&1 || fail "hdiutil is needed (macOS)"
APP="$(cd "$1" && pwd -P)"
NAME="$(basename "$APP" .app)"
mkdir -p "$(dirname "$2")"
OUT="$(cd "$(dirname "$2")" && pwd -P)/$(basename "$2")"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/make-dmg.XXXXXX")"
cleanup() {
  local i d
  for i in "$WORK/rw.dmg" "$OUT"; do
    d="$(image_disk "$i")"
    [ -z "$d" ] || hdiutil detach -force "$d" >/dev/null 2>&1 || true
  done
  rm -rf "$WORK"
}
trap cleanup EXIT

# The disk an image file is attached as (/dev/disk5), or nothing. hdiutil
# info gives each image a block: its path, as image-path and image-alias (the
# /private/var form of /var/...), then its disks, the whole one first.
image_disk() {
  local dir
  dir="$(cd "$(dirname "$1")" 2>/dev/null && pwd -P)" || return 0
  hdiutil info 2>/dev/null | P="$dir/$(basename "$1")" awk '
    /^=====/ { on = 0 }
    /^image-(path|alias)/ && index($0, ENVIRON["P"]) { on = 1 }
    on && disk == "" && $1 ~ /^\/dev\/disk[0-9]+$/ { disk = $1 }
    END { if (disk != "") print disk }' || true
}

# Detach an image by its disk, until hdiutil lists it no more. A detach can
# unmount the volume and then fail ("Resource busy") while the system, such as
# Spotlight, still reads from it: the mount point is gone, the disk stays and
# holds the image file, and convert fails for as long as it does. It can also
# report a failure and still go through, so what counts is the list. The last
# tries are forced.
eject() {
  local n d out=''
  for n in 1 2 3 4 5 6 7 8; do
    d="$(image_disk "$1")"
    [ -n "$d" ] || return 0
    if [ "$n" -le 5 ]; then
      out="$(hdiutil detach "$d" 2>&1)" || sleep "$((n * 2))"
    else
      out="$(hdiutil detach -force "$d" 2>&1)" || sleep 5
    fi
  done
  d="$(image_disk "$1")"
  [ -n "$d" ] || return 0
  fail "$(basename "$1") is still attached as $d: $out"
}

# hdiutil fails now and then on CI runners ("Resource busy"): each call is
# tried a few times, and the message shows if it gives up.
hdi() {
  local n out
  for n in 1 2 3 4 5; do
    if out="$(hdiutil "$@" 2>&1)"; then return 0; fi
    [ "$n" = 5 ] || sleep "$((n * 2))"
  done
  echo "make_dmg: hdiutil $1 failed: $out" >&2
  return 1
}

ICON="$(/usr/libexec/PlistBuddy -c 'Print :CFBundleIconFile' "$APP/Contents/Info.plist" 2>/dev/null || true)"
ICNS=
[ -n "$ICON" ] && ICNS="$APP/Contents/Resources/${ICON%.icns}.icns"
[ -z "$ICNS" ] || [ -f "$ICNS" ] || fail "the app names the icon $ICON, which it does not have"

rm -f "$OUT"
mkdir -p "$WORK/dmg"
ditto "$APP" "$WORK/dmg/$NAME.app"
cat >"$WORK/dmg/Installing $NAME.txt" <<NOTE
Installing $NAME

Double-click $NAME and choose Install. macOS may first ask whether to open an app downloaded from the internet; choose Open.

Install copies it to the Applications folder in your home folder and opens it from there. No administrator rights are needed, and it updates itself there. Spotlight finds it there, and you can keep it in the Dock.

Eject this disk image afterwards.

An administrator who prefers /Applications can drag the app there instead. That copy updates itself only for users who can write to /Applications.
NOTE
if [ -n "$ICNS" ]; then
  # The volume's own icon, which Finder shows in the window's title bar
  # and the sidebar: .VolumeIcon.icns at its root, used once the root has
  # the custom-icon Finder flag. The flag is set on the mounted volume, so
  # the image is made writable first and compressed after.
  cp "$ICNS" "$WORK/dmg/.VolumeIcon.icns"
  hdi create -volname "$NAME" -srcfolder "$WORK/dmg" -ov -format UDRW "$WORK/rw.dmg"
  mkdir -p "$WORK/mnt"
  hdi attach -nobrowse -noautoopen -mountpoint "$WORK/mnt" "$WORK/rw.dmg"
  # Finder info: 32 bytes, with kHasCustomIcon (0x0400) in the flags at byte 8.
  xattr -wx com.apple.FinderInfo 0000000000000000040000000000000000000000000000000000000000000000 "$WORK/mnt"
  eject "$WORK/rw.dmg"
  # Convert a fresh inode in case DiskImages still holds the detached image open.
  cp -c "$WORK/rw.dmg" "$WORK/convert.dmg"
  rm -f "$WORK/rw.dmg"
  hdi convert "$WORK/convert.dmg" -format UDZO -ov -o "$OUT"
  rm -f "$WORK/convert.dmg"
  # Checked on the finished image, read only.
  hdi attach -nobrowse -noautoopen -readonly -mountpoint "$WORK/mnt" "$OUT"
  flags="$(xattr -px com.apple.FinderInfo "$WORK/mnt" 2>/dev/null | tr -d ' \n' | cut -c17-20 || true)"
  have_icon=0
  [ -f "$WORK/mnt/.VolumeIcon.icns" ] && have_icon=1
  eject "$OUT"
  rmdir "$WORK/mnt"
  if [ "$have_icon" != 1 ] || [ "$((0x${flags:-0} & 0x0400))" = 0 ]; then
    fail "the disk image's volume icon did not take (icon file $have_icon, Finder flags ${flags:-none})."
  fi
else
  hdi create -volname "$NAME" -srcfolder "$WORK/dmg" -ov -format UDZO "$OUT"
fi
echo "  $OUT ($(du -h "$OUT" | cut -f1))"
