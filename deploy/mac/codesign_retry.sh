#!/usr/bin/env bash
# codesign_retry ARGS...: codesign ARGS, tried again after a pause where
# Apple's timestamp service did not answer ("The timestamp service is not
# available.") or answered without one ("A timestamp was expected but was
# not found."), up to three times; any other failure is final at once, with
# what codesign said on standard error. Sourced by sign_app.sh and
# notarize.sh.
#
# CODESIGN_WAITS: the pause before each further try, in seconds.
CODESIGN_WAITS="${CODESIGN_WAITS:-15 30 60}"

codesign_retry() {
  local out wait
  if out="$(codesign "$@" 2>&1)"; then
    return 0
  fi
  for wait in $CODESIGN_WAITS; do
    case "$out" in
      *"The timestamp service is not available"* | *"A timestamp was expected but was not found"*) ;;
      *) break ;;
    esac
    echo "codesign: Apple's timestamp service gave no timestamp; trying again in ${wait} s" >&2
    sleep "$wait"
    if out="$(codesign "$@" 2>&1)"; then
      return 0
    fi
  done
  printf '%s\n' "$out" >&2
  return 1
}
