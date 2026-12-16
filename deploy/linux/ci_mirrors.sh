#!/usr/bin/env bash
# Runs first in each of linux-app's build and test containers, then the
# script it is given: ci_mirrors.sh SCRIPT [ARGS...]. It sets the container's
# package mirrors, never a machine's own, so the scripts are left as they are.
#
# A mirror that crawls makes a job of a few minutes take twenty: dnf keeps a
# slow mirror (it leaves one only below 1 KB/s), and the Ubuntu images use
# archive.ubuntu.com and security.ubuntu.com, which have stalled for minutes
# and listed packages they then did not have. So dnf takes the fastest of its
# mirrors and leaves one that sends under 512 KB/s for 30 s for the next; apt
# drops a download that stalls and tries it again; and Ubuntu's packages come
# from Azure's mirror, near GitHub's runners (UBUNTU_MIRROR to use another).
set -euo pipefail
# Only ID is wanted: sourcing os-release here would also replace the build's own VERSION.
os_id=$(. /etc/os-release && echo "${ID:-}")
if [ -f /etc/dnf/dnf.conf ]; then
  printf 'fastestmirror=True\nminrate=512k\ntimeout=30\n' >>/etc/dnf/dnf.conf
fi
if [ -d /etc/apt/apt.conf.d ]; then
  # apt has no lowest speed; a download that stalls for 30 s is dropped and
  # tried again, on Debian's mirrors as on Ubuntu's.
  printf 'Acquire::http::Timeout "30";\nAcquire::https::Timeout "30";\nAcquire::Retries "3";\n' >/etc/apt/apt.conf.d/99ci-mirrors
fi
if [ "$os_id" = ubuntu ]; then
  mirror="${UBUNTU_MIRROR:-http://azure.archive.ubuntu.com/ubuntu}"
  for f in /etc/apt/sources.list /etc/apt/sources.list.d/ubuntu.sources; do
    if [ -f "$f" ]; then sed -i -E "s#https?://(archive|security)\.ubuntu\.com/ubuntu/?#$mirror/#g" "$f"; fi
  done
fi
exec bash "$@"
