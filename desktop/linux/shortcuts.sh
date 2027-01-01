# The PATH line and the desktop icon of a per-user install, sourced by
# install.sh (which asks for them), uninstall.sh (which removes them) and
# bin/activate-studio (--path, --no-path, --desktop-icon, --no-desktop-icon).
# Everything here writes in the home folder only.
#
# The PATH line is the one piko's install in the Studio writes for the same
# folder (server-go/internal/pikoinstall/path.go), with a mark of its own:
# zsh's in $ZDOTDIR/.zshrc or ~/.zshrc, bash's in ~/.bashrc, fish's in a file
# of its own in ~/.config/fish/conf.d. A link, or a file this account cannot
# write, is left alone, and for other shells the line is only shown. Where
# piko's line for ~/.local/bin is there, none is added, and the Studio's
# install recognizes this one the same way, so the folder is never added twice.
# shellcheck shell=bash
# The ~ in what is shown is meant as text:
# shellcheck disable=SC2088

SC_MARK="# added by ACTIVATE Studio for its command"
SC_PIKO_MARK="# added by ACTIVATE Studio for piko"
SC_BIN="$HOME/.local/bin"
SC_ICON_KEY="X-ActivateStudio-DesktopIcon=true"

sc_tilde() { case "$1" in "$HOME"/*) printf '~/%s' "${1#"$HOME"/}" ;; *) printf '%s' "$1" ;; esac; }

# The login shell: $SHELL, else the account's.
sc_login_shell() {
  if [ -n "${SHELL:-}" ]; then printf '%s' "$SHELL"; return; fi
  getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7 || true
}

# A plain file this account can write, or none yet where the nearest folder
# can take one. A link is never written through.
sc_writable() {
  local d
  if [ -L "$1" ]; then return 1; fi
  if [ -e "$1" ]; then [ -f "$1" ] && [ -w "$1" ]; return; fi
  d="$(dirname "$1")"
  while [ ! -e "$d" ] && [ ! -L "$d" ]; do d="$(dirname "$d")"; done
  [ -d "$d" ] && [ ! -L "$d" ] && [ -w "$d" ]
}

# sc_where: the line and the file for the login shell, in SC_LINE, SC_FILE
# (absolute, "" when the line is only shown), SC_SHOW (the file with ~, ""
# when which file the shell reads is not certain) and SC_SHELL.
sc_where() {
  local posix z
  # shellcheck disable=SC2016 # the line keeps $HOME and $PATH for the shell
  posix='export PATH="$HOME/.local/bin:$PATH"  '"$SC_MARK"
  SC_SHELL="$(basename "$(sc_login_shell)")" SC_FILE="" SC_SHOW="" SC_LINE="$posix"
  case "$SC_SHELL" in
    fish)
      SC_FILE="$HOME/.config/fish/conf.d/activate-studio.fish"
      # shellcheck disable=SC2016
      SC_LINE='fish_add_path -g "$HOME/.local/bin"  '"$SC_MARK" ;;
    zsh)
      z="$HOME"
      case "${ZDOTDIR:-}" in /*) z="$ZDOTDIR" ;; esac
      SC_FILE="$z/.zshrc" ;;
    bash) SC_FILE="$HOME/.bashrc" ;;
    tcsh|csh)
      SC_LINE="set path = ( ~/'.local/bin' \$path )  $SC_MARK"
      SC_SHOW="~/.cshrc"
      if [ "$SC_SHELL" = tcsh ] && { [ -e "$HOME/.tcshrc" ] || [ ! -e "$HOME/.cshrc" ]; }; then SC_SHOW="~/.tcshrc"; fi ;;
  esac
  if [ -n "$SC_FILE" ]; then
    SC_SHOW="$(sc_tilde "$SC_FILE")"
    if ! sc_writable "$SC_FILE"; then
      SC_FILE=
      [ "$SC_SHELL" != fish ] || SC_SHOW="~/.config/fish/config.fish"
    fi
  fi
  return 0
}

# piko's line for the same folder, and the file it is in.
sc_piko_line() { printf '%s%s' "${SC_LINE%"$SC_MARK"}" "$SC_PIKO_MARK"; }
sc_piko_file() {
  if [ "$SC_SHELL" = fish ]; then printf '%s' "$HOME/.config/fish/conf.d/activate-studio-piko.fish"; else printf '%s' "$SC_FILE"; fi
}

sc_on_path() { case ":$PATH:" in *":$SC_BIN:"*|*":$SC_BIN/:"*) return 0 ;; esac; return 1; }

# sc_shell_path SHELL [-l]: the PATH a new shell of that kind starts with
# (interactive, as a terminal's; -l a login shell too, as over ssh), "" where
# it cannot be asked. It runs in a session of its own, as piko's install asks
# it: an interactive shell would otherwise try to take this terminal. The
# output goes to a file, not a pipe, so that something a start file leaves
# running cannot hold it open.
sc_shell_path() {
  local sh="$1" out p
  command -v "$sh" >/dev/null 2>&1 || return 0
  command -v setsid >/dev/null 2>&1 || return 0
  # fish makes its folder on a first run, and zsh offers to write a .zshrc:
  # neither runs where it has no start files yet.
  case "$(basename "$sh")" in
    fish) [ -d "${XDG_CONFIG_HOME:-$HOME/.config}/fish" ] || return 0 ;;
    zsh) [ -e "${ZDOTDIR:-$HOME}/.zshrc" ] || [ -e "${ZDOTDIR:-$HOME}/.zshenv" ] || [ -e "$HOME/.zshenv" ] || return 0 ;;
  esac
  out="$(mktemp "${TMPDIR:-/tmp}/activate-studio-path.XXXXXX")" || return 0
  # shellcheck disable=SC2016 # $PATH is the new shell's
  case "$(basename "$sh")" in
    fish) setsid -w timeout -k 1 5 "$sh" ${2:+"$2"} -i -c 'printf "\n%s" (string join : $PATH)' </dev/null >"$out" 2>/dev/null ;;
    bash|zsh) setsid -w timeout -k 1 5 "$sh" ${2:+"$2"} -i -c 'printf "\n%s" "$PATH"' </dev/null >"$out" 2>/dev/null ;;
  esac
  p="$(tail -n 1 "$out")"
  rm -f "$out"
  printf '%s' "$p"
}

# Whether the shell's own start files put the folder on the PATH (as the
# ~/.bashrc of RHEL and its rebuilds does): then no line is added. Asked once.
SC_SHELL_ADDS=""
sc_shell_adds() {
  if [ -z "$SC_SHELL_ADDS" ]; then
    SC_SHELL_ADDS=no
    case ":$(sc_shell_path "$(sc_login_shell)"):" in *":$SC_BIN:"*|*":$SC_BIN/:"*) SC_SHELL_ADDS=yes ;; esac
  fi
  [ "$SC_SHELL_ADDS" = yes ]
}

# Whether a new terminal finds the command: "ours" (this line is in the
# file), "piko" (piko's line for the folder is), or "".
sc_line_state() {
  local pf
  if [ -n "$SC_FILE" ] && [ -f "$SC_FILE" ] && grep -qF -- "$SC_LINE" "$SC_FILE"; then echo ours; return; fi
  pf="$(sc_piko_file)"
  if [ -n "$pf" ] && [ -f "$pf" ] && grep -qF -- "$(sc_piko_line)" "$pf"; then echo piko; return; fi
  echo
}

# sc_path_add: the line in its file, once. Says what it did on stdout.
sc_path_add() {
  sc_where
  if [ -z "$SC_FILE" ]; then
    if [ -n "$SC_SHOW" ]; then echo "Your shell ($SC_SHELL) reads $SC_SHOW, which the installer does not write. Add this line to it:"; else echo "Your shell ($SC_SHELL) is not one the installer writes for. Add this line to the file it reads at its start:"; fi
    echo "  $SC_LINE"
    return 1
  fi
  case "$(sc_line_state)" in
    ours) echo "$SC_SHOW has the line already."; return 0 ;;
    piko) echo "$(sc_tilde "$(sc_piko_file)") has piko's line for $(sc_tilde "$SC_BIN") already, so none was added."; return 0 ;;
  esac
  if sc_on_path; then echo "$(sc_tilde "$SC_BIN") is on your PATH already."; return 0; fi
  if sc_shell_adds; then echo "Your shell's start files put $(sc_tilde "$SC_BIN") on the PATH already, so no line was added."; return 0; fi
  mkdir -p "$(dirname "$SC_FILE")" || return 1
  local nl=$'\n' add
  if [ -s "$SC_FILE" ] && grep -q $'\r$' "$SC_FILE"; then nl=$'\r\n'; fi
  add="$SC_LINE$nl"
  if [ -s "$SC_FILE" ] && [ -n "$(tail -c 1 "$SC_FILE")" ]; then add="$nl$add"; fi
  printf '%s' "$add" >>"$SC_FILE" || return 1
  echo "Added $(sc_tilde "$SC_BIN") to your PATH in $SC_SHOW."
}

# The files a line of ours can be in, whatever the shell is now.
sc_line_files() {
  local f seen=" "
  for f in "$HOME/.bashrc" "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.zshrc" "$HOME/.config/fish/conf.d/activate-studio.fish"; do
    case "$seen" in *" $f "*) continue ;; esac
    seen="$seen$f "
    if [ -f "$f" ] && [ ! -L "$f" ] && grep -q -- "${SC_MARK}[[:space:]]*$" "$f"; then printf '%s\n' "$f"; fi
  done
}

# piko keeps using the folder: pw (and its piko link) is in it, and no line
# of piko's own puts it on the PATH.
sc_piko_needs() {
  [ -e "$SC_BIN/pw" ] || [ -e "$SC_BIN/piko" ] || return 1
  local f pl
  for f in "$HOME/.bashrc" "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.zshrc" "$HOME/.config/fish/conf.d/activate-studio-piko.fish"; do
    [ -f "$f" ] || continue
    for pl in 'export PATH="$HOME/.local/bin:$PATH"  ' 'fish_add_path -g "$HOME/.local/bin"  '; do
      grep -qF -- "$pl$SC_PIKO_MARK" "$f" && return 1
    done
  done
  return 0
}

# sc_path_remove FILE: the line of ours goes, and nothing else; a file of
# ours with nothing else in it goes too.
sc_path_remove() {
  local f="$1" tmp
  [ -f "$f" ] && [ ! -L "$f" ] || return 0
  if [ "$(basename "$f")" = activate-studio.fish ] && ! grep -qv -- "${SC_MARK}[[:space:]]*$" "$f"; then
    rm -f -- "$f"
    return
  fi
  tmp="$(mktemp "$(dirname "$f")/.activate-studio-path.XXXXXX")" || return 1
  grep -v -- "${SC_MARK}[[:space:]]*$" "$f" >"$tmp"
  chmod --reference="$f" "$tmp" 2>/dev/null || true
  mv -f -- "$tmp" "$f"
}

# sc_path_off: every line of ours goes, unless piko needs it. Says what it
# did on stdout.
sc_path_off() {
  local f files
  files="$(sc_line_files)"
  if [ -z "$files" ]; then echo "No PATH line of the Studio's was there."; return 0; fi
  if sc_piko_needs; then
    while IFS= read -r f; do echo "The PATH line in $(sc_tilde "$f") stays: piko in $(sc_tilde "$SC_BIN") uses it."; done <<<"$files"
    return 0
  fi
  while IFS= read -r f; do sc_path_remove "$f" && echo "Removed the PATH line from $(sc_tilde "$f")."; done <<<"$files"
}

# For bash: the start file a login shell (as over ssh) reads, where that
# shell does not find the folder with the line in ~/.bashrc; "" otherwise.
# As piko's install does, the shell is asked, and no second file is written.
sc_login_misses() {
  [ "$SC_SHELL" = bash ] || return 0
  local p f
  p="$(sc_shell_path bash -l)"
  [ -n "$p" ] || return 0
  case ":$p:" in *":$SC_BIN:"*|*":$SC_BIN/:"*) return 0 ;; esac
  for f in .bash_profile .bash_login .profile; do
    if [ -e "$HOME/$f" ]; then echo "~/$f"; return 0; fi
  done
  echo "~/.profile"
}

# The desktop folder the desktop names, where there is one.
sc_desktop_dir() {
  local d="" cfg="${XDG_CONFIG_HOME:-$HOME/.config}/user-dirs.dirs"
  if command -v xdg-user-dir >/dev/null 2>&1; then
    d="$(xdg-user-dir DESKTOP 2>/dev/null)"
  else
    # What xdg-user-dir does, where it is not installed.
    # shellcheck disable=SC1090
    d="$( [ -f "$cfg" ] && . "$cfg" >/dev/null 2>&1; printf '%s' "${XDG_DESKTOP_DIR:-$HOME/Desktop}")"
  fi
  d="${d%/}"
  case "$d" in ''|"$HOME") return 1 ;; esac
  [ -d "$d" ] && printf '%s\n' "$d"
}

# Whether the desktop shows icons: not GNOME without its desktop icons
# extension. Where that cannot be asked, it is taken to.
sc_desktop_shows_icons() {
  case ":${XDG_CURRENT_DESKTOP:-}:" in
    *:GNOME:*)
      command -v gnome-extensions >/dev/null 2>&1 || return 0
      local on
      on="$(timeout 5 gnome-extensions list --enabled 2>/dev/null)" || return 0
      printf '%s\n' "$on" | grep -qE '^(ding@rastersoft\.com|gtk4-ding@smedius\.gitlab\.com|desktop-icons@csoriano)$' ;;
    *) return 0 ;;
  esac
}

sc_icon_file() { local d; d="$(sc_desktop_dir)" || return 1; printf '%s/activate-studio.desktop' "$d"; }

# sc_icon_add MENU_ENTRY: a copy of the menu entry on the desktop, which may
# be run, and trusted where the desktop asks for that (GNOME's desktop icons,
# XFCE 4.18 and later). Says what it did on stdout.
sc_icon_add() {
  local f
  if ! f="$(sc_icon_file)"; then
    echo "There is no desktop folder here, so no icon was put on the desktop."
    return 1
  fi
  if [ -e "$f" ] && ! grep -qx "$SC_ICON_KEY" "$f"; then
    echo "$f is there already and is not the Studio's; it was left as it is."
    return 1
  fi
  { cat "$1"; echo "$SC_ICON_KEY"; } >"$f.tmp" && chmod 755 "$f.tmp" && mv -f "$f.tmp" "$f" || { rm -f "$f.tmp"; return 1; }
  if command -v gio >/dev/null 2>&1; then
    gio set "$f" metadata::trusted true >/dev/null 2>&1 || true
    gio set -t string "$f" metadata::xfce-exe-checksum "$(sha256sum "$f" | cut -d' ' -f1)" >/dev/null 2>&1 || true
  fi
  echo "Put an ACTIVATE Studio icon on the desktop ($f)."
  if ! sc_desktop_shows_icons; then
    echo "This desktop shows no icons (GNOME's desktop icons extension is off); open ACTIVATE Studio from the applications menu."
  fi
}

# The icon, when it is the Studio's.
sc_icon_ours() { local f; f="$(sc_icon_file)" && [ -f "$f" ] && grep -qx "$SC_ICON_KEY" "$f" && printf '%s\n' "$f"; }

sc_icon_off() {
  local f
  if f="$(sc_icon_ours)"; then rm -f -- "$f" && echo "Removed the desktop icon ($f)."; else echo "No desktop icon of the Studio's was there."; fi
}

# Asked only at a terminal, and not in a container or on CI, where nobody
# answers: STUDIO_INSTALL_ASK=1 asks there too (a test setting).
sc_can_ask() {
  [ -t 0 ] || return 1
  [ "${STUDIO_INSTALL_ASK:-}" = 1 ] && return 0
  [ -z "${CI:-}" ] && [ -z "${container:-}" ] && [ ! -e /.dockerenv ] && [ ! -e /run/.containerenv ] && [ -z "${KUBERNETES_SERVICE_HOST:-}" ]
}

# sc_ask QUESTION: yes on Enter, y or yes; no on n, no, or the end of input.
sc_ask() {
  local a n=0
  while [ "$n" -lt 3 ]; do
    printf '%s [Y/n] ' "$1"
    if ! IFS= read -r a; then echo; return 1; fi
    case "$a" in ''|[yY]|[yY][eE][sS]) return 0 ;; [nN]|[nN][oO]) return 1 ;; esac
    n=$((n + 1))
  done
  return 0
}
