#!/usr/bin/env bash
# Tests deploy/mac/codesign_retry.sh against a stand-in codesign on PATH
# (CI's gufi job runs it, on Linux): Apple's timestamp service not
# answering is tried again, up to three times; any other failure is final
# at once, and what codesign said is shown.
#
# Usage: deploy/mac/test_codesign_retry.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=codesign_retry.sh
. "$HERE/codesign_retry.sh"
CODESIGN_WAITS="0 0 0"

T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
mkdir "$T/bin"
# The stand-in answers each call with the next line of the plan: ok, or a
# message to fail with (the last line repeats); it counts its calls.
cat >"$T/bin/codesign" <<'SH'
#!/usr/bin/env bash
n=$(( $(cat "$T/calls" 2>/dev/null || echo 0) + 1 ))
echo "$n" >"$T/calls"
line="$(sed -n "${n}p" "$T/plan")"
[ -n "$line" ] || line="$(tail -n 1 "$T/plan")"
echo "$*: replacing existing signature" >&2
[ "$line" = ok ] && exit 0
echo "$*: $line" >&2
exit 1
SH
chmod +x "$T/bin/codesign"
export PATH="$T/bin:$PATH" T

failures=0
check() {
  local what="$1" want_status="$2" want_calls="$3" status=0
  rm -f "$T/calls"
  codesign_retry --sign - prog 2>"$T/err" || status=$?
  local calls; calls="$(cat "$T/calls")"
  if [ "$status" -ne "$want_status" ] || [ "$calls" != "$want_calls" ]; then
    echo "  FAIL  $what: status $status after $calls calls (want $want_status after $want_calls)" >&2
    sed 's/^/        /' "$T/err" >&2
    failures=$((failures + 1))
  else
    echo "  ok    $what"
  fi
}

printf 'ok\n' >"$T/plan"
check "signed at once" 0 1

printf 'The timestamp service is not available.\nThe timestamp service is not available.\nok\n' >"$T/plan"
check "the timestamp service back on the third try" 0 3

printf 'A timestamp was expected but was not found.\nok\n' >"$T/plan"
check "an answer without a timestamp is tried again" 0 2

printf 'The timestamp service is not available.\n' >"$T/plan"
check "the timestamp service down: three more tries, then it fails" 1 4
grep -q "The timestamp service is not available" "$T/err" || { echo "  FAIL  codesign's words are not shown" >&2; failures=$((failures + 1)); }

printf 'errSecInternalComponent\n' >"$T/plan"
check "any other failure: no second try" 1 1
grep -q "errSecInternalComponent" "$T/err" || { echo "  FAIL  codesign's words are not shown" >&2; failures=$((failures + 1)); }

printf 'The timestamp service is not available.\nerrSecInternalComponent\nok\n' >"$T/plan"
check "another failure after a timestamp one ends the tries" 1 2

[ "$failures" -eq 0 ] || { echo "$failures failed" >&2; exit 1; }
echo "codesign_retry: all passed"
