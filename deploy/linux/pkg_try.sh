#!/usr/bin/env bash
# apt-get, dnf and yum with a time limit on each try, for CI. A mirror can
# send so slowly that apt's own timeout (no data for 30 s) never fires, and
# a job of 2 to 4 minutes then waits for twenty; or Azure's Ubuntu mirror,
# which the runners and ci_mirrors.sh use, cannot be reached.
#
#   pkg_try.sh apt-get|dnf|yum ARGS...   the command, as below
#   pkg_try.sh --wrap COMMAND...         in a container: links named after
#                                        the image's apt-get, dnf and yum,
#                                        put first on the PATH
#                                        (/usr/local/sbin), so that every
#                                        call of them goes through this
#                                        script; then COMMAND
#
# linux-app's containers run with --wrap. It goes around whatever scripts
# the run checked out, so a run that builds or tests an earlier release
# with its own scripts has the limits too. The workflows' apt steps run the
# first form.
#
# Each try has a limit, 120 s for apt-get and 240 s for dnf and yum, whose
# metadata is larger (PKG_TRY_SECS to set another). At the limit, every
# process of the try is stopped (TERM, then KILL 15 s later): the command
# and all its descendants, found then through their parents. A process
# group would not do: apt-get runs dpkg in a session of its own, so
# timeout's signal to the group leaves dpkg, and dpkg's lock, behind. apt's
# and dpkg's locks are fcntl locks, which end with the process that holds
# them, and dnf takes over a lock whose process is gone. A dpkg cut off part
# way is finished with dpkg --configure -a. A stopped try is tried again, up to 3
# tries. On a host or in a container on Azure's Ubuntu mirror, a stopped
# try, or an apt-get that fails, also moves apt to archive.ubuntu.com, which
# serves the security pocket too, and updates its lists from there before
# the next try. Any other failure is the command's own, returned as it is,
# for the caller's own retries to see.

# For every apt-get: a download that stalls for 30 s is dropped and tried
# again, three times (as ci_mirrors.sh sets in a container), and a lock that
# another apt-get still holds is waited for, up to 60 s.
PKG_APT_OPTS=(-o Acquire::Retries=3 -o Acquire::http::Timeout=30 -o Acquire::https::Timeout=30 -o DPkg::Lock::Timeout=60)

pkg_note() { echo "  pkg_try: $*" >&2; }

# pkg_real NAME: the image's own NAME, not a link to this script.
pkg_real() {
  local d self dirs
  self="$(readlink -f "${BASH_SOURCE[0]}")"
  IFS=: read -r -a dirs <<<"$PATH"
  for d in "${dirs[@]}"; do
    [ -x "$d/$1" ] && [ ! -d "$d/$1" ] || continue
    [ "$(readlink -f "$d/$1")" = "$self" ] && continue
    echo "$d/$1"
    return 0
  done
  return 1
}

# pkg_tree PID...: those processes and all their descendants.
pkg_tree() {
  local have=" $* " grew=1 st p rest ppid
  while [ "$grew" = 1 ]; do
    grew=0
    for st in /proc/[0-9]*/stat; do
      p="${st#/proc/}"; p="${p%/stat}"
      case "$have" in *" $p "*) continue ;; esac
      { read -r rest <"$st"; } 2>/dev/null || continue
      rest="${rest##*) }"   # after the command name, which may hold spaces
      read -r _ ppid _ <<<"$rest"   # state, parent, ...
      case "$have" in *" $ppid "*) have="$have$p "; grew=1 ;; esac
    done
  done
  # shellcheck disable=SC2086  # the list, without its outer spaces
  echo $have
}

# pkg_limit SECS COMMAND...: COMMAND, stopped with all its descendants
# when it runs past SECS. Returns its status, or 124 when it was stopped.
pkg_limit() {
  local secs="$1" pid rc=0 end live p
  shift
  "$@" &
  pid=$!
  end=$((SECONDS + secs))
  while kill -0 "$pid" 2>/dev/null; do
    if [ "$SECONDS" -ge "$end" ]; then
      live="$(pkg_tree "$pid")"
      # In a group with stderr to /dev/null: bash 4.4 prints "Terminated"
      # for the job when it sees it end.
      {
        # shellcheck disable=SC2086  # a list of process IDs
        kill -TERM $live 2>/dev/null
        end=$((SECONDS + 15))
        while [ "$SECONDS" -lt "$end" ]; do
          for p in $live; do kill -0 "$p" 2>/dev/null && break; p=; done
          [ -n "$p" ] || break
          sleep 0.5
        done
        # shellcheck disable=SC2086
        kill -KILL $(pkg_tree $live) 2>/dev/null
        wait "$pid"
      } 2>/dev/null
      return 124
    fi
    sleep 0.25
  done
  wait "$pid" || rc=$?
  return "$rc"
}

# pkg_azure: whether apt's sources name Azure's Ubuntu mirror.
pkg_azure() {
  grep -qs 'azure\.archive\.ubuntu\.com' /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources
}

# pkg_leave_azure: apt's sources moved from Azure's mirror to
# archive.ubuntu.com.
pkg_leave_azure() {
  local f
  for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.list /etc/apt/sources.list.d/*.sources; do
    grep -qs 'azure\.archive\.ubuntu\.com' "$f" || continue
    sed -i -E 's#https?://azure\.archive\.ubuntu\.com/ubuntu#http://archive.ubuntu.com/ubuntu#g' "$f"
  done
  pkg_note "apt now uses archive.ubuntu.com in place of Azure's mirror"
}

# pkg_run NAME ARGS...: NAME (apt-get, dnf or yum, found by pkg_real) in up
# to 3 tries, as described at the top.
pkg_run() {
  local name="$1" real secs try=1 rc
  shift
  real="$(pkg_real "$name")" || { echo "pkg_try: no $name here" >&2; return 127; }
  local cmd=("$real")
  if [ "$name" = apt-get ]; then cmd+=("${PKG_APT_OPTS[@]}"); secs="${PKG_TRY_SECS:-120}"; else secs="${PKG_TRY_SECS:-240}"; fi
  while :; do
    rc=0
    pkg_limit "$secs" "${cmd[@]}" "$@" || rc=$?
    [ "$rc" != 0 ] || return 0
    if [ "$rc" = 124 ]; then
      pkg_note "$name $* did not finish in $secs s (try $try of 3) and was stopped"
      if command -v dpkg >/dev/null 2>&1; then
        pkg_limit 120 dpkg --configure -a >/dev/null 2>&1 || true
      fi
    elif ! { [ "$name" = apt-get ] && pkg_azure; }; then
      return "$rc"
    fi
    [ "$try" -lt 3 ] || return "$rc"
    if [ "$name" = apt-get ] && pkg_azure; then
      pkg_leave_azure
      if [ "${1:-}" != update ]; then
        pkg_limit "$secs" "${cmd[@]}" -qq update >/dev/null || true
      fi
    fi
    sleep $((try * 2))
    try=$((try + 1))
  done
}

# pkg_wrap COMMAND...: links in /usr/local/sbin, for each of apt-get, dnf and
# yum the image has, to this script; then COMMAND.
pkg_wrap() {
  local name self
  self="$(readlink -f "${BASH_SOURCE[0]}")"
  mkdir -p /usr/local/sbin
  for name in apt-get dnf yum; do
    if pkg_real "$name" >/dev/null; then ln -sf "$self" "/usr/local/sbin/$name"; fi
  done
  case ":$PATH:" in *:/usr/local/sbin:*) ;; *) export PATH="/usr/local/sbin:$PATH" ;; esac
  exec "$@"
}

case "$(basename "$0")" in
  apt-get | dnf | yum) pkg_run "$(basename "$0")" "$@"; exit ;;
esac
if [ "${BASH_SOURCE[0]}" = "$0" ]; then
  case "${1:-}" in
    --wrap) shift; pkg_wrap "$@" ;;
    apt-get | dnf | yum) pkg_run "$@"; exit ;;
    *) echo "usage: pkg_try.sh apt-get|dnf|yum ARGS... | pkg_try.sh --wrap COMMAND..." >&2; exit 2 ;;
  esac
fi
