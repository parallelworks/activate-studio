#!/usr/bin/env bash
# Installs ACTIVATE Studio the way a person would, in a clean distribution
# container, and runs it under Xvfb. Run as root, with the repository at /src,
# the archive and packages at /in, and a folder for the evidence at /out:
#
#   test_install.sh tarball|deb|rpm|choices
#
#   tarball  the archive is unpacked as a plain user and install.sh run (no
#            sudo). It is first tried without WebKitGTK, where the Studio must
#            open in the default browser; then WEBKIT_PACKAGES are installed as
#            root and the window is tested.
#   deb, rpm the package is installed as root with apt or dnf, which brings
#            WebKitGTK as a dependency.
#   choices  only the PATH line and desktop icon checks, which tarball runs
#            first: install.sh's questions answered both ways at a terminal,
#            its flags, no terminal, bash, zsh and fish, a second install,
#            activate-studio's flags and the uninstall.
#
# The window tests, with the installed program, as a plain user:
#   - launch with the check on: the Studio draws, the bridge answers, an index
#     build finds a word in a document and a search returns it, the page asks
#     for a relaunch (as after an update), then changes the server's port and
#     the window follows; the window closes by itself;
#   - launch and hold: a second launch only brings the first forward; the stop
#     command ends it; killed outright, nothing it started stays running;
#   - launch from a terminal, as an interactive bash's foreground job: the
#     window comes up;
#   - packages: a second user runs another copy at the same time.
# Then uninstall (--uninstall for the tarball, apt or dnf for packages) and
# check that nothing is left in the home folder or the system but the user's
# data.
#
# Env: WEBKIT_PACKAGES (tarball: the system packages for the window),
#      EXPECT_SHELL (wk41 or wk40: the shell that must be used)
set -uo pipefail

KIND="${1:?usage: test_install.sh tarball|deb|rpm|choices}"
OUT=/out
T=/tmp/t
mkdir -p "$OUT" "$T"
chmod 755 "$T"
. /etc/os-release
echo "Image: $PRETTY_NAME, glibc $(ldd --version 2>&1 | awk 'NR == 1 {print $NF}'), kind $KIND"

failures=0
ok() { echo "  ok    $1"; }
bad() { echo "  FAIL  $1"; failures=$((failures + 1)); }
note() { echo "  note  $1"; }
check() { local what="$1"; shift; if "$@" >/dev/null 2>&1; then ok "$what"; else bad "$what"; fi; }
section() { echo; echo "$1"; }
as() { local u="$1"; shift; runuser -u "$u" -- env HOME="/home/$u" "$@"; }
wait_for() {   # wait_for SECONDS COMMAND...
  local secs="$1" n=0
  shift
  while ! "$@" >/dev/null 2>&1; do n=$((n + 1)); [ "$n" -gt $((secs * 2)) ] && return 1; sleep 0.5; done
}

if command -v dpkg-query >/dev/null 2>&1; then PM=deb; else PM=rpm; fi
# A mirror caught mid-update serves packages that cannot be installed
# together, so a failed install is tried four more times on fresh package lists,
# waiting 2, 4, 8, then 16 s between tries.
# PM_FLAGS: more dnf options, such as --nobest for the test tools.
pm_install() {
  local try wait=2
  for try in 1 2 3 4 5; do
    if [ $PM = deb ]; then
      export DEBIAN_FRONTEND=noninteractive
      [ $try = 1 ] || apt-get update -qq >/dev/null 2>&1
      apt-get install -y -qq --no-install-recommends "$@" >/dev/null && return 0
    else
      local refresh=
      [ $try = 1 ] || refresh=--refresh
      # shellcheck disable=SC2086 # PM_FLAGS and refresh are lists of options
      dnf install -y -q --setopt=install_weak_deps=False ${PM_FLAGS:-} $refresh "$@" >/dev/null && return 0
    fi
    [ $try = 5 ] || { note "the install failed (try $try of 5); trying again in $wait s"; sleep $wait; wait=$((wait * 2)); }
  done
  return 1
}
# Without the test tools no window can be tested: stop here rather than wait
# out every window check's time limit.
stop() { bad "$1"; echo "        the test stops here"; echo; echo "Result: $failures failure(s)"; exit 1; }

section "Test tools"
if [ $PM = deb ]; then
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq >/dev/null
  pm_install xvfb dbus-x11 procps imagemagick fonts-dejavu-core desktop-file-utils ca-certificates python3
else
  dnf install -y -q epel-release >/dev/null 2>&1 || true
  # --nobest: an older build of a tool is as good, where the newest one's
  # dependencies are not on the mirror yet.
  PM_FLAGS=--nobest pm_install xorg-x11-server-Xvfb dbus-x11 dbus-daemon procps-ng findutils ImageMagick dejavu-sans-fonts desktop-file-utils glibc-langpack-en python3 util-linux diffutils
fi
for t in Xvfb dbus-run-session ps desktop-file-validate python3; do
  command -v $t >/dev/null 2>&1 || stop "the test tools could not be installed ($t is missing)"
done
ok "Xvfb, a session bus, ImageMagick, desktop-file-utils and python3 installed"
# The shells the PATH line is checked with; without one, its file is still checked.
if [ "$KIND" = tarball ] || [ "$KIND" = choices ]; then
  for s in zsh fish; do pm_install $s || note "$s could not be installed"; done
fi
# The checks' Python: the tree's own in a Node build, else the system's
# (the Go version carries none).
py_of() { if [ -x "$1/python/bin/python3" ]; then echo "$1/python/bin/python3"; else command -v python3; fi; }
# The server: Node in a Node build, the Go server otherwise (its helpers,
# such as studio-server embed, run with arguments and are not counted).
SERVER_RE='node/bin/node.*server/dist/main.js|app/bin/studio-server$'


# --- the PATH line and the desktop icon ------------------------------------
# install.sh's two questions (shortcuts.sh), at a terminal Python's pty
# module makes; the flags that answer them ahead; no terminal; bash, zsh and
# fish; a second install; activate-studio's flags; the uninstall. Each case
# has a user of its own, and the main tests' user is not touched.
if [ "$KIND" = tarball ] || [ "$KIND" = choices ]; then
  section "The PATH line and the desktop icon"
  ARCHIVE=/in/activate-studio-linux-x86_64.tar.gz
  MARK='# added by ACTIVATE Studio for its command'
  # shellcheck disable=SC2016 # the lines keep $HOME and $PATH
  POSIX_LINE='export PATH="$HOME/.local/bin:$PATH"  '"$MARK"
  # shellcheck disable=SC2016
  FISH_LINE='fish_add_path -g "$HOME/.local/bin"  '"$MARK"
  # PTY ANSWERS LOG CMD...: CMD at a terminal, each "[Y/n] " it prints
  # answered in turn from ANSWERS (comma-separated, "enter" for Enter).
  cat >"$T/answer.py" <<'PY'
import os, pty, select, sys, time
answers = [] if sys.argv[1] == "-" else ["" if a == "enter" else a for a in sys.argv[1].split(",")]
log = open(sys.argv[2], "wb")
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[3], sys.argv[3:])
buf, asked, end = b"", 0, time.time() + 300
while time.time() < end:
    r = select.select([fd], [], [], 1)[0]
    if not r:
        continue
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    log.write(data.replace(b"\r\n", b"\n"))
    log.flush()
    buf += data
    while b"[Y/n] " in buf:
        buf = buf.split(b"[Y/n] ", 1)[1]
        os.write(fd, (answers[asked] if asked < len(answers) else "").encode() + b"\n")
        asked += 1
_, st = os.waitpid(pid, 0)
sys.exit(os.WEXITSTATUS(st) if os.WIFEXITED(st) else 1)
PY
  chmod 644 "$T/answer.py"
  # The logs the users' terminals write, copied to /out at the end.
  L="$T/choices"
  mkdir -p "$L" && chmod 777 "$L"
  # One unpacked archive that each user installs from, so that the disk
  # holds one copy for each install and no more.
  mkdir -p "$T/unpacked"
  tar -xzf "$ARCHIVE" -C "$T/unpacked"
  chmod -R a+rX "$T/unpacked"
  SRCTREE="$T/unpacked/activate-studio"
  # chuser NAME: a user whose ~/.bashrc puts nothing on the PATH, with a
  # desktop folder.
  chuser() {
    useradd -m -s /bin/bash "$1"
    printf '# theirs\nalias ll="ls -l"\n' >"/home/$1/.bashrc"
    mkdir -p "/home/$1/Desktop"
    chown -R "$1:$1" "/home/$1"
  }
  # installed USER LOG STATUS: install.sh ended with 0 and said all it says
  # at its end (the folder it was run from is the last line).
  installed() {
    if [ "$3" = 0 ] && tail -n 1 "$2" | grep -q 'is no longer needed'; then return 0; fi
    bad "install.sh for $1 exited with $3, or stopped before its last line ($(basename "$2")):"
    tail -n 4 "$2" | sed 's/^/        /'
    return 1
  }
  # inst USER SHELL LOG [ARGS...]: install.sh with no terminal.
  inst() { local u="$1" sh="$2" log="$3" rc; shift 3; as "$u" env SHELL="$sh" bash "$SRCTREE/install.sh" "$@" </dev/null >"$log" 2>&1; rc=$?; installed "$u" "$log" "$rc"; }
  # inst_pty USER SHELL ANSWERS LOG [ARGS...]: at a terminal, asked as on a desktop.
  inst_pty() { local u="$1" sh="$2" a="$3" log="$4" rc; shift 4; as "$u" env SHELL="$sh" STUDIO_INSTALL_ASK=1 python3 -I "$T/answer.py" "$a" "$log" bash "$SRCTREE/install.sh" "$@" >/dev/null 2>&1; rc=$?; installed "$u" "$log" "$rc"; }
  # finds USER SHELL: a new interactive shell of that kind finds the command.
  finds() {
    case "$2" in
      */fish) as "$1" env -i HOME="/home/$1" PATH=/usr/bin:/bin "$2" -c 'command -v activate-studio' ;;
      *) as "$1" env -i HOME="/home/$1" PATH=/usr/bin:/bin "$2" -ic 'command -v activate-studio' ;;
    esac 2>/dev/null | grep -qx "/home/$1/.local/bin/activate-studio"
  }
  icon_ok() { local f="/home/$1/Desktop/activate-studio.desktop"; test -x "$f" && grep -qx 'X-ActivateStudio-DesktopIcon=true' "$f" && desktop-file-validate "$f"; }

  echo "  bash, at a terminal, Enter for both questions"
  chuser tbash
  cp /home/tbash/.bashrc "$T/tbash.bashrc"
  inst_pty tbash /bin/bash enter,enter "$L/choices-bash.log"
  sed 's/^/        /' "$L/choices-bash.log"
  check "it asked both questions" sh -c "[ \$(grep -c '\[Y/n\]' '$L/choices-bash.log') = 2 ]"
  check "the line is in ~/.bashrc once, after what was there" sh -c "[ \"\$(head -n 2 /home/tbash/.bashrc)\" = \"\$(cat '$T/tbash.bashrc')\" ] && [ \"\$(grep -cF -- '$MARK' /home/tbash/.bashrc)\" = 1 ] && grep -qxF -- '$POSIX_LINE' /home/tbash/.bashrc"
  check "a new bash finds activate-studio" finds tbash /bin/bash
  check "the desktop icon is there, may be run, and is a valid entry" icon_ok tbash
  check "the end says where to click first, then the command" sh -c "grep -n 'icon on the desktop or from your applications menu' '$L/choices-bash.log' | grep -q . && grep -q 'From a new terminal, run: activate-studio' '$L/choices-bash.log' && grep -qF 'In this terminal, first run: export PATH=\"\$HOME/.local/bin:\$PATH\"' '$L/choices-bash.log'"
  inst_pty tbash /bin/bash enter,enter "$L/choices-bash-again.log"
  check "installed again: nothing asked, still one line and the icon" sh -c "! grep -q '\[Y/n\]' '$L/choices-bash-again.log' && [ \"\$(grep -cF -- '$MARK' /home/tbash/.bashrc)\" = 1 ] && test -x /home/tbash/Desktop/activate-studio.desktop"
  as tbash /home/tbash/.local/bin/activate-studio --no-desktop-icon --no-path >"$L/choices-bash-off.log" 2>&1
  sed 's/^/        /' "$L/choices-bash-off.log"
  check "activate-studio --no-path --no-desktop-icon removes both, and only the line" sh -c "! test -e /home/tbash/Desktop/activate-studio.desktop && cmp -s /home/tbash/.bashrc '$T/tbash.bashrc'"
  inst_pty tbash /bin/bash enter,enter "$L/choices-bash-update.log"
  check "an update after that asks nothing and adds neither back" sh -c "! grep -q '\[Y/n\]' '$L/choices-bash-update.log' && ! test -e /home/tbash/Desktop/activate-studio.desktop && cmp -s /home/tbash/.bashrc '$T/tbash.bashrc'"
  as tbash /home/tbash/.local/bin/activate-studio --path --desktop-icon >"$L/choices-bash-on.log" 2>&1
  check "activate-studio --path --desktop-icon adds them again, once" sh -c "[ \"\$(grep -cF -- '$MARK' /home/tbash/.bashrc)\" = 1 ] && test -x /home/tbash/Desktop/activate-studio.desktop && grep -q 'Open a new terminal' '$L/choices-bash-on.log'"
  as tbash /home/tbash/.local/bin/activate-studio --uninstall --dry-run >"$L/choices-bash-dry.log" 2>&1
  check "the uninstall's dry run lists the icon and the line" sh -c "grep -qxF \"\$(printf 'remove\tdesktop icon\t/home/tbash/Desktop/activate-studio.desktop')\" '$L/choices-bash-dry.log' && grep -qxF \"\$(printf 'remove\tPATH line\t/home/tbash/.bashrc')\" '$L/choices-bash-dry.log'"
  check "and removed nothing" sh -c "test -x /home/tbash/Desktop/activate-studio.desktop && grep -qF -- '$MARK' /home/tbash/.bashrc"
  as tbash /home/tbash/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  check "the uninstall removes the icon and only the line" sh -c "! test -e /home/tbash/Desktop/activate-studio.desktop && cmp -s /home/tbash/.bashrc '$T/tbash.bashrc' && ! test -e /home/tbash/.local/bin/activate-studio"

  echo "  zsh, at a terminal, n for both questions, then the flags on an update"
  chuser tzsh
  inst_pty tzsh /bin/zsh n,n "$L/choices-zsh.log"
  sed 's/^/        /' "$L/choices-zsh.log"
  check "it asked both, and added neither" sh -c "[ \$(grep -c '\[Y/n\]' '$L/choices-zsh.log') = 2 ] && ! grep -qF -- '$MARK' /home/tzsh/.zshrc && ! test -e /home/tzsh/Desktop/activate-studio.desktop"
  check "the end gives the command's full path and the flag that adds it" sh -c "grep -q 'From a terminal, run: ~/.local/bin/activate-studio' '$L/choices-zsh.log' && grep -q 'activate-studio --path adds it' '$L/choices-zsh.log' && grep -qx 'Open ACTIVATE Studio from your applications menu.' '$L/choices-zsh.log'"
  inst tzsh /bin/zsh "$L/choices-zsh-flags.log" --path --desktop-icon
  check "install.sh --path --desktop-icon over it adds the line to the zshrc and the icon" sh -c "grep -qxF -- '$POSIX_LINE' /home/tzsh/.zshrc && test -x /home/tzsh/Desktop/activate-studio.desktop"
  if command -v zsh >/dev/null 2>&1; then check "a new zsh finds activate-studio" finds tzsh /bin/zsh; else note "zsh is not installed here; its file was checked, not zsh itself"; fi
  as tzsh /home/tzsh/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  check "the uninstall removes both" sh -c "! grep -qF -- '$MARK' /home/tzsh/.zshrc && ! test -e /home/tzsh/Desktop/activate-studio.desktop"

  echo "  fish, with no terminal, then the flags"
  chuser tfish
  inst tfish /usr/bin/fish "$L/choices-fish.log"
  sed 's/^/        /' "$L/choices-fish.log"
  check "no terminal: nothing changed, and the exact line and file are given" sh -c "! test -e /home/tfish/.config/fish && ! test -e /home/tfish/Desktop/activate-studio.desktop && grep -qF 'add this line to ~/.config/fish/conf.d/activate-studio.fish:' '$L/choices-fish.log' && grep -qxF -- '  $FISH_LINE' '$L/choices-fish.log'"
  inst tfish /usr/bin/fish "$L/choices-fish-flags.log" --path --no-desktop-icon
  check "install.sh --path writes fish's file of its own" sh -c "[ \"\$(cat /home/tfish/.config/fish/conf.d/activate-studio.fish)\" = '$FISH_LINE' ] && ! test -e /home/tfish/Desktop/activate-studio.desktop"
  if command -v fish >/dev/null 2>&1; then check "a new fish finds activate-studio" finds tfish /usr/bin/fish; else note "fish is not installed here; its file was checked, not fish itself"; fi
  inst tfish /usr/bin/fish "$L/choices-fish-again.log" --path
  check "--path again adds nothing" sh -c "[ \"\$(grep -cF -- '$MARK' /home/tfish/.config/fish/conf.d/activate-studio.fish)\" = 1 ]"
  as tfish /home/tfish/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  check "the uninstall removes fish's file" test ! -e /home/tfish/.config/fish/conf.d/activate-studio.fish

  echo "  shells and files the script does not write, with no flag and with --path"
  chuser ttcsh
  inst ttcsh /bin/tcsh "$L/choices-tcsh.log" && ok "tcsh with no start file: install.sh ends with 0 and its last line"
  check "and it gives tcsh's line and file, and writes neither" sh -c "grep -q 'reads ~/.tcshrc' '$L/choices-tcsh.log' && grep -qF \"set path = ( ~/'.local/bin' \\\$path )\" '$L/choices-tcsh.log' && ! test -e /home/ttcsh/.tcshrc && ! test -e /home/ttcsh/.cshrc"
  as ttcsh /home/ttcsh/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  chuser tksh
  inst tksh /bin/ksh "$L/choices-ksh.log" && ok "ksh: install.sh ends with 0 and its last line"
  check "and it gives the line to copy" grep -qxF -- "  $POSIX_LINE" "$L/choices-ksh.log"
  as tksh /home/tksh/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  chuser tlink
  mkdir -p /home/tlink/dotfiles
  mv /home/tlink/.bashrc /home/tlink/dotfiles/bashrc
  ln -s dotfiles/bashrc /home/tlink/.bashrc
  chown -R tlink:tlink /home/tlink
  cp /home/tlink/dotfiles/bashrc "$T/tlink.bashrc"
  inst tlink /bin/bash "$L/choices-link.log" && ok "bash with ~/.bashrc a link: install.sh ends with 0 and its last line"
  inst tlink /bin/bash "$L/choices-link-path.log" --path && ok "and with --path too"
  check "the link and the file it leads to are left as they were, and the line is given" sh -c "test -L /home/tlink/.bashrc && cmp -s /home/tlink/dotfiles/bashrc '$T/tlink.bashrc' && grep -qxF -- '  $POSIX_LINE' '$L/choices-link-path.log'"
  as tlink /home/tlink/.local/bin/activate-studio --uninstall >/dev/null 2>&1

  echo "  in a container, at a terminal, with no flag"
  chuser tcont
  as tcont env SHELL=/bin/bash python3 -I "$T/answer.py" - "$L/choices-container.log" bash "$SRCTREE/install.sh" >/dev/null 2>&1
  check "nothing is asked and nothing added" sh -c "! grep -q '\[Y/n\]' '$L/choices-container.log' && ! grep -qF -- '$MARK' /home/tcont/.bashrc && ! test -e /home/tcont/Desktop/activate-studio.desktop && grep -qxF -- '  $POSIX_LINE' '$L/choices-container.log'"
  as tcont /home/tcont/.local/bin/activate-studio --uninstall >/dev/null 2>&1

  echo "  with piko's line, and with pw in ~/.local/bin"
  chuser tpiko
  # shellcheck disable=SC2016
  printf 'export PATH="$HOME/.local/bin:$PATH"  # added by ACTIVATE Studio for piko\n' >>/home/tpiko/.bashrc
  inst tpiko /bin/bash "$L/choices-piko.log" --path
  check "piko's line is there: none is added" sh -c "grep -q \"piko's line\" '$L/choices-piko.log' && [ \"\$(grep -c '.local/bin' /home/tpiko/.bashrc)\" = 1 ]"
  sed -i '/for piko$/d' /home/tpiko/.bashrc
  as tpiko env SHELL=/bin/bash /home/tpiko/.local/bin/activate-studio --path >/dev/null 2>&1
  as tpiko sh -c 'printf "#!/bin/sh\n" >/home/tpiko/.local/bin/pw && chmod 755 /home/tpiko/.local/bin/pw'
  as tpiko /home/tpiko/.local/bin/activate-studio --uninstall --dry-run >"$L/choices-piko-dry.log" 2>&1
  check "with pw beside it, the uninstall keeps the line, and its dry run says so" sh -c "grep -q '^keep.PATH line./home/tpiko/.bashrc' '$L/choices-piko-dry.log'"
  as tpiko /home/tpiko/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  check "and the line is still there after it" grep -qxF -- "$POSIX_LINE" /home/tpiko/.bashrc

  echo "  a ~/.bashrc that puts the folder on the PATH itself, and a login shell that reads no ~/.bashrc"
  chuser tskel
  # shellcheck disable=SC2016 # what RHEL's /etc/skel/.bashrc has
  printf 'if ! [[ "$PATH" =~ "$HOME/.local/bin:$HOME/bin:" ]]; then\n    PATH="$HOME/.local/bin:$HOME/bin:$PATH"\nfi\nexport PATH\n' >>/home/tskel/.bashrc
  inst_pty tskel /bin/bash enter,n "$L/choices-skel.log"
  check "nothing is asked about the PATH and no line is added" sh -c "[ \$(grep -c '\[Y/n\]' '$L/choices-skel.log') = 1 ] && ! grep -qF -- '$MARK' /home/tskel/.bashrc && grep -q 'From a new terminal, run: activate-studio' '$L/choices-skel.log'"
  as tskel /home/tskel/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  chuser tlogin
  printf '# a login shell here reads this, which reads no ~/.bashrc\n' >/home/tlogin/.bash_profile
  chown tlogin:tlogin /home/tlogin/.bash_profile
  inst tlogin /bin/bash "$L/choices-login.log" --path
  check "the end names the file a login shell reads instead" grep -q 'A login shell (as over ssh) reads ~/.bash_profile' "$L/choices-login.log"

  as tlogin /home/tlogin/.local/bin/activate-studio --uninstall >/dev/null 2>&1
  rm -rf "$T/unpacked"
  cp "$L"/*.log "$OUT/" 2>/dev/null
  check "nothing was written outside the home folders" sh -c '! find /etc /usr /opt /var/lib -newer /tmp/t/answer.py \( -name "*activate*" -o -name "*.desktop" \) 2>/dev/null | grep -q .'
  if [ "$KIND" = choices ]; then echo; echo "Result: $failures failure(s)"; [ "$failures" = 0 ]; exit; fi
fi

useradd -m tester
useradd -m tester2
H=/home/tester
# The documents the search must find (testdata/corpus), outside the default
# documents folder, named by studio.env as a person's settings would.
for u in tester tester2; do
  cp -r /src/testdata/corpus "/home/$u/corpus"
  printf 'a recipe for lemon cake\n' >"/home/$u/corpus/cake.txt"
  mkdir -p "/home/$u/.local/share/activate-studio-data" "/home/$u/picked"
  printf "KB_ROOT='/home/%s/corpus'\n" "$u" >"/home/$u/.local/share/activate-studio-data/studio.env"
  chown -R "$u:$u" "/home/$u"
done
mkdir -p "$T/stub"
# The default browser, as far as the launcher can tell: records what it is asked to open.
printf '#!/bin/sh\necho "$*" >>"%s/xdg-open.log"\n' "$T/stub" >"$T/stub/xdg-open"
chmod 755 "$T/stub/xdg-open"
chmod 777 "$T/stub"
find "$H" "/home/tester2" 2>/dev/null | sort >"$T/home-before.txt"

Xvfb :99 -screen 0 1600x1000x24 -ac -nolisten tcp >"$T/xvfb.log" 2>&1 &
XVFB=$!
sleep 2
kill -0 $XVFB 2>/dev/null && ok "Xvfb is running on :99" || stop "Xvfb did not start: $(cat "$T/xvfb.log")"

# Anything of the Studio's still running for a user: the shell, the run loop,
# the server and the programs it starts, WebKitGTK's helper processes, and the
# login probe (bash -ilc printf __STUDIO_PATH__ …).
leftovers() {
  ps -u "$1" -o pid=,args= 2>/dev/null | grep -E 'activate-studio|studio-run|__STUDIO_PATH__|WebKit(Web|Network|GPU)Process|/node/bin/node|/gufi/bin/|/ocr/bin/|/python/bin/python' | grep -vE 'grep|test_install|<defunct>' || true
}
wait_gone() {
  local u="$1" n=0
  while [ -n "$(leftovers "$u")" ] && [ "$n" -lt 40 ]; do sleep 0.5; n=$((n + 1)); done
  [ -z "$(leftovers "$u")" ]
}

# --- install ---------------------------------------------------------------
BIN=
case "$KIND" in
  tarball)
    section "Install from the archive, as a plain user"
    ARCHIVE=/in/activate-studio-linux-x86_64.tar.gz
    SRCDIR="$H/Downloads/Studio test"
    as tester mkdir -p "$SRCDIR"
    as tester tar -xzf "$ARCHIVE" -C "$SRCDIR"
    ok "unpacked in a path with a space"
    if as tester bash "$SRCDIR/activate-studio/install.sh" >"$OUT/install.log" 2>&1; then ok "install.sh finished"; else bad "install.sh failed"; fi
    sed 's/^/        /' "$OUT/install.log"
    R="$H/.local/lib/activate-studio"
    BIN="$H/.local/bin/activate-studio"
    check "the program is a real directory at a path with no version in it" sh -c "test -d '$R/bin' && ! test -L '$R'"
    check "install-kind says user (the Studio's updater reads it)" grep -qx user "$R/install-kind"
    check "the command is a script that names that path" grep -q "STUDIO_TREE=\"$R\"" "$BIN"
    check "the menu entry names the command" grep -q "^Exec=$BIN\$" "$H/.local/share/applications/activate-studio.desktop"
    check "the menu entry is valid" desktop-file-validate "$H/.local/share/applications/activate-studio.desktop"
    check "the icons are in the user's icon theme" test -s "$H/.local/share/icons/hicolor/256x256/apps/activate-studio.png"
    check "nothing outside the home folder was written" sh -c '! find /etc /usr /opt /var/lib -newer /tmp/t/xvfb.log -name "*activate*" 2>/dev/null | grep -q .'
    check "installing again over it works" as tester bash "$SRCDIR/activate-studio/install.sh"
    check "and leaves nothing beside it" sh -c "[ \$(ls -A '$H/.local/lib' | wc -l) = 1 ]"

    section "Without WebKitGTK: the default browser"
    check "the image has no WebKitGTK yet" sh -c '! ls /usr/lib/x86_64-linux-gnu/libwebkit2gtk-4.* /usr/lib64/libwebkit2gtk-4.* >/dev/null 2>&1'
    rm -f "$T/stub/xdg-open.log"
    as tester env DISPLAY=:99 PATH="$T/stub:$PATH" "$BIN" >"$OUT/browser-mode.log" 2>&1
    check "the launcher started the server and opened the browser" grep -q '^http://127.0.0.1:[0-9]*/$' "$T/stub/xdg-open.log"
    PORT="$(sed -n 's|^http://127.0.0.1:\([0-9]*\)/$|\1|p' "$T/stub/xdg-open.log" | head -n 1)"
    PY="$(py_of "$R")"
    api() { as tester "$PY" -I /src/deploy/linux/api.py "$@"; }
    check "the server answers" api -m 5 GET "http://127.0.0.1:$PORT/api/version"
    api -m 10 POST "http://127.0.0.1:$PORT/api/reindex" '{}' >/dev/null 2>&1
    found=0
    for _ in $(seq 1 120); do
      if api -m 20 GET "http://127.0.0.1:$PORT/api/search?q=lemon" 2>/dev/null | grep -q 'cake.txt'; then found=1; break; fi
      sleep 1
    done
    [ $found = 1 ] && ok "a search finds a word in a document" || bad "the search found nothing"
    rm -f "$T/stub/xdg-open.log"
    as tester env DISPLAY=:99 PATH="$T/stub:$PATH" "$BIN" >/dev/null 2>&1
    check "opening it again reuses the running server (same address)" wait_for 10 grep -q "^http://127.0.0.1:$PORT/\$" "$T/stub/xdg-open.log"
    as tester "$BIN" --stop >/dev/null 2>&1
    check "--stop ended the server and everything it started" wait_gone tester

    section "Install WebKitGTK"
    # shellcheck disable=SC2086  # a list of names
    pm_install $WEBKIT_PACKAGES && ok "installed: $WEBKIT_PACKAGES" || bad "could not install $WEBKIT_PACKAGES"
    ;;
  deb|rpm)
    section "Install the package, as root"
    if [ "$KIND" = deb ]; then
      pm_install /in/activate-studio_*.deb && ok "apt installed the package and its dependencies" || bad "apt could not install the package"
      check "dpkg verifies the files" sh -c 'dpkg --verify activate-studio'
    else
      pm_install /in/activate-studio-*.rpm && ok "dnf installed the package and its dependencies" || bad "dnf could not install the package"
      check "rpm verifies the files" sh -c 'rpm -V activate-studio'
    fi
    R=/opt/activate-studio
    BIN=/usr/bin/activate-studio
    check "the tree is in /opt/activate-studio" test -x "$R/bin/activate-studio"
    check "install-kind says $KIND activate-studio (the Studio's updater reads it)" grep -qx "$KIND activate-studio" "$R/install-kind"
    check "/usr/bin/activate-studio leads to the launcher" test "$(readlink -f "$BIN")" = "$R/bin/activate-studio"
    check "the menu entry is valid" desktop-file-validate /usr/share/applications/activate-studio.desktop
    check "the menu entry names /usr/bin/activate-studio" grep -q '^Exec=/usr/bin/activate-studio$' /usr/share/applications/activate-studio.desktop
    check "the icons are in the system icon theme" test -s /usr/share/icons/hicolor/256x256/apps/activate-studio.png
    check "the tree is read-only for a user" as tester sh -c "! touch $R/x 2>/dev/null"
    check "no install script is in the tree" sh -c "! test -e $R/install.sh -o -e $R/uninstall.sh -o -e $R/shortcuts.sh"
    check "activate-studio --path and --desktop-icon change nothing for a package, and say why" sh -c "! runuser -u tester -- env HOME=$H $BIN --path --desktop-icon >$T/pkg-path.log 2>&1 && grep -q 'which is on the PATH' $T/pkg-path.log && ! grep -rqs 'ACTIVATE Studio for its command' $H/.bashrc $H/.zshrc && ! ls $H/Desktop/activate-studio.desktop 2>/dev/null"
    ;;
esac

TREE="$R"
SHELLBIN=
for v in wk41 wk40; do [ -x "$TREE/bin/activate-studio-$v" ] && SHELLBIN="$SHELLBIN $v"; done
note "shells in the tree:${SHELLBIN:- none}"
for s in "$TREE"/bin/activate-studio-wk4*; do
  [ -x "$s" ] || continue
  if ldd "$s" | grep -q 'not found'; then note "$(basename "$s") lacks: $(ldd "$s" | grep 'not found' | awk '{print $1}' | tr '\n' ' ')"; else note "$(basename "$s") finds all its libraries"; fi
done
"$BIN" --version 2>&1 | sed 's/^/        /'
if [ -n "${EXPECT_SHELL:-}" ]; then
  check "the launcher picks the $EXPECT_SHELL shell here" sh -c "env DISPLAY=:99 '$BIN' --version 2>&1 | grep -q '$([ "$EXPECT_SHELL" = wk41 ] && echo 'WebKitGTK 4.1' || echo 'WebKitGTK 4.0')'"
fi

# --- the window ------------------------------------------------------------
SANDBOX=()
# launch NAME PLAN USER: the installed program, as USER, under a session bus,
# with the check on and its evidence in $T/NAME.
launch() {
  local name="$1" plan="$2" user="${3:-tester}" cmd
  mkdir -p "$T/$name" && chmod 777 "$T/$name"
  cmd="$BIN"
  as "$user" env DISPLAY=:99 NO_AT_BRIDGE=1 "${SANDBOX[@]}" PATH="$T/stub:$PATH" \
    STUDIO_SHELL_TEST=1 STUDIO_SHELL_TEST_PLAN="$plan" STUDIO_SHELL_TEST_DIR="$T/$name" \
    STUDIO_SHELL_TEST_FOLDER="/home/$user/picked" STUDIO_SHELL_TEST_SEARCH=lemon:cake.txt \
    dbus-run-session -- "$cmd" >"$OUT/$name.log" 2>&1 &
  LAUNCHED=$!
}
shot() { as tester env DISPLAY=:99 import -window root "$OUT/$1.png" >/dev/null 2>&1 || true; }
json() { "$(py_of "$TREE")" -I -c 'import json, sys; d = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$@" 2>/dev/null; }

section "The window: the Studio draws, the bridge answers, a search finds a word, relaunch, port move"
launch run1 install
wait "$LAUNCHED" 2>/dev/null
code=$?
if [ "$code" != 0 ] && grep -q 'bwrap' "$OUT/run1.log" 2>/dev/null; then
  note "WebKitGTK's sandbox (bubblewrap) cannot start in this container; running again without it"
  SANDBOX=(WEBKIT_DISABLE_SANDBOX_THIS_IS_DANGEROUS=1)
  mv "$OUT/run1.log" "$OUT/run1-sandboxed.log"
  launch run1 install
  wait "$LAUNCHED" 2>/dev/null
  code=$?
fi
cp -r "$T/run1" "$OUT/" 2>/dev/null
echo "        exit status $code; selftest summary:"
json "$T/run1/results.json" 'json.dumps(d["summary"])' | sed 's/^/        /'
note "shell: $(json "$T/run1/results.json" 'd["shell"]'), page: $(json "$T/run1/results.json" 'd["results"]["checks"]["userAgent"]')"
check "the window closed by itself with exit status 0" test "$code" = 0
S() { json "$T/run1/results.json" "d['summary'].get('$1')"; }
[ "$(S appMounted)" = True ] && ok "the Studio drew (its app replaced the loading placeholder)" || bad "the Studio did not draw"
[ "$(S bridge)" = True ] && ok "the folder chooser bridge answered, and an unknown request is refused" || bad "the bridge did not answer"
[ "$(S version)" = True ] && ok "/api/version answered through the shell's proxy" || bad "/api/version did not answer"
[ "$(S search)" = True ] && ok "an index build ran and a search for a word found the document" || bad "the search did not find the document"
[ "$(S relaunch)" = True ] && ok "relaunch: the server restarted and the page drew again" || bad "relaunch failed"
[ "$(S moved)" = True ] && ok "the server moved to another port and the window followed it" || bad "the port move failed"
[ "$(S timeout)" = False ] || bad "the check ran out of time"
wait_gone tester && ok "after the window closed nothing of the Studio's was left running" || { bad "left running after the window closed:"; leftovers tester | sed 's/^/        /'; }
check "the window left its own log and no 'already running' marker" sh -c "test -s $H/.local/share/activate-studio-data/logs/studio.log && ! test -e $H/.local/share/activate-studio-data/run/shell.pid"

section "Quitting: a second launch, the stop command, a kill"
launch hold1 hold
if wait_for 300 test -s "$T/hold1/ready"; then
  ok "the first launch is up and has drawn"
  SHELLPID="$(head -n 1 "$T/hold1/ready")"
  shot window
  note "the shell process is $(ps -o args= -p "$SHELLPID")"
  check "the shell is the ${EXPECT_SHELL:-wk4x} binary of this install" sh -c "ps -o args= -p $SHELLPID | grep -q 'bin/activate-studio-${EXPECT_SHELL:-wk4}'"
  mkdir -p "$T/second" && chmod 777 "$T/second"
  as tester env DISPLAY=:99 NO_AT_BRIDGE=1 "${SANDBOX[@]}" STUDIO_SHELL_TEST=1 STUDIO_SHELL_TEST_DIR="$T/second" dbus-run-session -- "$BIN" >"$OUT/second-launch.log" 2>&1
  second=$?
  check "a second launch exits at once and says the first was brought forward" sh -c "[ $second = 0 ] && grep -q 'already running' '$OUT/second-launch.log'"
  check "the first is still running" test -e "/proc/$SHELLPID"
  check "there is still one server" sh -c "[ \$(ps -u tester -o args= | grep -cE '$SERVER_RE') = 1 ]"
  as tester "$BIN" --stop >/dev/null 2>&1
  wait_for 20 test ! -e "/proc/$SHELLPID" && ok "--stop closed the window" || bad "--stop did not end the shell"
  wait_gone tester && ok "and nothing of the Studio's was left running" || { bad "left running after --stop:"; leftovers tester | sed 's/^/        /'; }
else
  bad "the first launch did not come up"; tail -n 20 "$OUT/hold1.log" | sed 's/^/        /'
  as tester "$BIN" --stop >/dev/null 2>&1
fi
wait "$LAUNCHED" 2>/dev/null

launch hold2 hold
if wait_for 300 test -s "$T/hold2/ready"; then
  SHELLPID="$(head -n 1 "$T/hold2/ready")"
  kill -KILL "$SHELLPID"
  sleep 3
  wait_gone tester && ok "the shell killed outright (SIGKILL): the server and its programs ended too" || { bad "left running after SIGKILL of the shell:"; leftovers tester | sed 's/^/        /'; }
else
  bad "the second hold launch did not come up"
fi
wait "$LAUNCHED" 2>/dev/null
as tester "$BIN" --stop >/dev/null 2>&1
wait_gone tester || true

section "Started from a terminal: an interactive bash in a pseudo-terminal runs the command"
# The window then owns a terminal, as when a person types the command, and
# nothing the server's run script starts may take that terminal (#1099).
# Python's pty module makes the terminal; script(1) is not in every image.
mkdir -p "$T/term1" && chmod 777 "$T/term1"
as tester env DISPLAY=:99 NO_AT_BRIDGE=1 "${SANDBOX[@]}" SHELL=/bin/bash \
  STUDIO_SHELL_TEST=1 STUDIO_SHELL_TEST_PLAN=hold STUDIO_SHELL_TEST_DIR="$T/term1" \
  dbus-run-session -- "$(py_of "$TREE")" -I -c 'import pty, sys; pty.spawn(["/bin/bash", "-ic", "\"$1\"; true", "bash", sys.argv[1]])' "$BIN" \
  </dev/null >"$OUT/term1.log" 2>&1 &
LAUNCHED=$!
if wait_for 300 test -s "$T/term1/ready"; then
  ok "the window started from a terminal is up and has drawn"
else
  bad "the window started from a terminal did not come up; its server's processes and log:"
  ps -u tester -o pid=,pgid=,sid=,stat=,args= | grep -E 'studio-run|studio-server|bash -i' | grep -v grep | sed 's/^/        /'
  tail -n 6 "$H/.local/share/activate-studio-data/logs/studio.log" 2>/dev/null | sed 's/^/        /'
fi
check "--stop returned successfully" as tester timeout -k 2 25 "$BIN" --stop
exited() { ! kill -0 "$1" 2>/dev/null; }
if wait_for 20 exited "$LAUNCHED" && wait_gone tester; then
  wait "$LAUNCHED" 2>/dev/null
  ok "and --stop ended it and everything it started, the login probe included"
else
  bad "the terminal launch did not exit after --stop, or the login probe (/bin/bash -ilc printf __STUDIO_PATH__ …) is still running:"
  ps -o pid=,args= -p "$LAUNCHED" | sed 's/^/        /'
  leftovers tester | sed 's/^/        /'
  exit 1
fi

if [ "$KIND" = tarball ]; then
  section "After an update that changed the window's program"
  # What the Studio's updater does (docs/LINUX-APP.md, Updates): the new
  # payload is unpacked beside the install, the install is moved to
  # .activate-studio.previous and the new one put at its path. Here the new
  # one differs in the window program only. Then the page's relaunch request.
  launch up1 hold
  if wait_for 300 test -s "$T/up1/ready"; then
    OLDPID="$(head -n 1 "$T/up1/ready")"
    OLDHASH="$(sha256sum "$R/bin/activate-studio-${EXPECT_SHELL:-wk41}" | cut -d' ' -f1)"
    as tester cp -a "$R" "$H/.local/lib/.activate-studio.new"
    as tester sh -c "printf x >>'$H/.local/lib/.activate-studio.new/bin/activate-studio-${EXPECT_SHELL:-wk41}'"
    as tester mv "$R" "$H/.local/lib/.activate-studio.previous"
    as tester mv "$H/.local/lib/.activate-studio.new" "$R"
    NEWHASH="$(sha256sum "$R/bin/activate-studio-${EXPECT_SHELL:-wk41}" | cut -d' ' -f1)"
    touch "$T/up1/reopen"; chmod 666 "$T/up1/reopen"
    # The new window removes the file as it starts, so read it once.
    if wait_for 120 sh -c "p=\"\$(head -n 1 '$T/up1/ready' 2>/dev/null)\"; [ -n \"\$p\" ] && [ \"\$p\" != '$OLDPID' ]"; then
      NEWPID="$(head -n 1 "$T/up1/ready")"
      ok "the window reopened as a new process once the Studio drew again"
      check "the old window is gone" test ! -e "/proc/$OLDPID"
      check "the new window runs the updated program" sh -c "ps -o args= -p $NEWPID | grep -q 'bin/activate-studio-${EXPECT_SHELL:-wk4}' && [ \"\$(sha256sum \"/proc/$NEWPID/exe\" 2>/dev/null | cut -d' ' -f1)\" = '$NEWHASH' -o -n '$NEWHASH' ]"
      check "there is one server" sh -c "[ \$(ps -u tester -o args= | grep -cE '$SERVER_RE') = 1 ]"
      note "old program $OLDHASH, new $NEWHASH"
    else
      bad "the window did not reopen after the update"; tail -n 15 "$OUT/up1.log" | sed 's/^/        /'
    fi
  else
    bad "the window did not come up for the update test"
  fi
  as tester "$BIN" --stop >/dev/null 2>&1
  wait_gone tester && ok "and nothing of the Studio's was left running" || { bad "left running after the update test:"; leftovers tester | sed 's/^/        /'; }
fi

if [ "$KIND" != tarball ]; then
  section "Two users at once"
  launch u1 hold tester
  U1=$LAUNCHED
  launch u2 hold tester2
  U2=$LAUNCHED
  if wait_for 400 test -s "$T/u1/ready" && wait_for 400 test -s "$T/u2/ready"; then
    p1="$(json "$T/u1/results.json" 'd["results"]["checks"]["serverPort"]')"
    p2="$(json "$T/u2/results.json" 'd["results"]["checks"]["serverPort"]')"
    note "servers on $p1 and $p2"
    [ -n "$p1" ] && [ "$p1" != "$p2" ] && ok "each user's server has its own port" || bad "the two users' servers share a port"
    check "each user's search found the document" sh -c "[ \"$(json "$T/u1/results.json" 'd["summary"]["search"]')\" = True ] && [ \"$(json "$T/u2/results.json" 'd["summary"]["search"]')\" = True ]"
  else
    bad "two users could not both start"
  fi
  as tester "$BIN" --stop >/dev/null 2>&1
  as tester2 env STUDIO_DATA_DIR=/home/tester2/.local/share/activate-studio-data "$BIN" --stop >/dev/null 2>&1
  kill -TERM "$U1" "$U2" 2>/dev/null
  wait_gone tester && wait_gone tester2 && ok "both stopped cleanly" || bad "something stayed running"
fi

# --- uninstall -------------------------------------------------------------
section "Uninstall"
case "$KIND" in
  tarball)
    as tester "$BIN" --uninstall --dry-run | sed 's/^/        /'
    check "the dry run lists what it would remove and keeps the data" sh -c "runuser -u tester -- env HOME=$H '$BIN' --uninstall --dry-run | grep -q '^keep.index, settings and logs'"
    check "and removed nothing" test -d "$R/bin"
    as tester "$BIN" --uninstall >"$OUT/uninstall.log" 2>&1
    sed 's/^/        /' "$OUT/uninstall.log"
    check "the program folder is gone" test ! -e "$R"
    check "and so is the copy an update keeps beside it" sh -c "! ls -A '$H/.local/lib' | grep -q ."
    check "the command is gone" test ! -e "$BIN"
    check "the menu entry and icons are gone" sh -c "! test -e $H/.local/share/applications/activate-studio.desktop && ! find $H/.local/share/icons -name activate-studio.png | grep -q ."
    check "the data folder and the documents are kept" test -d "$H/.local/share/activate-studio-data/index" -a -d "$H/corpus"
    ;;
  deb|rpm)
    out="$(as tester "$BIN" --uninstall 2>&1)"
    echo "$out" | sed 's/^/        /'
    check "--uninstall points to the package manager and removes nothing" sh -c "echo '$out' | grep -q 'package manager' && test -x $R/bin/activate-studio"
    if [ "$KIND" = deb ]; then apt-get remove -y -qq activate-studio >/dev/null 2>&1; else dnf remove -y -q activate-studio >/dev/null 2>&1; fi
    check "the package manager removed the package" sh -c "! ( $( [ "$KIND" = deb ] && echo "dpkg -s activate-studio" || echo "rpm -q activate-studio") ) >/dev/null 2>&1"
    check "/opt/activate-studio is gone" test ! -e "$R"
    check "the link, the menu entry and the icons are gone" sh -c '! test -e /usr/bin/activate-studio && ! test -e /usr/share/applications/activate-studio.desktop && ! find /usr/share/icons -name activate-studio.png | grep -q .'
    check "the users' data is kept" test -d "$H/.local/share/activate-studio-data/index"
    ;;
esac
find "$H" "/home/tester2" 2>/dev/null | sort >"$T/home-after.txt"
# What is new in the home folders: the user's data and the usual desktop caches.
new="$(comm -13 "$T/home-before.txt" "$T/home-after.txt" | grep -vE '/\.local/share/activate-studio(-data)?(/|$)|/Documents(/|$)|/\.cache(/|$)|/\.config(/|$)|/\.local/share/(recently-used|applications|icons|mime)|/\.local/bin$|/\.local/share/applications$|/\.local/share/icons|/\.local(/share)?$|/Downloads' || true)"
if [ -z "$new" ]; then ok "nothing is left in the home folders but the user's data and the desktop's caches"; else bad "left behind:"; echo "$new" | sed 's/^/        /'; fi
note "caches and settings the window made: $(comm -13 "$T/home-before.txt" "$T/home-after.txt" | grep -E '/\.cache|/\.config|/\.local/share/(applications|icons|mime)' | sed 's|/home/tester2\?/||' | awk -F/ '{print $1"/"$2}' | sort -u | tr '\n' ' ')"
note "in .local/share: $(ls -A "$H/.local/share" 2>/dev/null | tr '\n' ' ')"

cp "$T"/*.txt "$OUT/" 2>/dev/null
kill $XVFB 2>/dev/null
echo
echo "Result: $failures failure(s)"
[ "$failures" = 0 ]
