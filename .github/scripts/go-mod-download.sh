#!/usr/bin/env bash
# Downloads the Go modules of each module folder given, before a job's
# first go build or test, and tries again when the module proxy's host
# fails for a moment: a name that does not resolve, a connection refused,
# reset or timed out, a TLS or HTTP/2 error, or an answer of 5xx or 429.
# The waits are those of deploy/common/download.sh (5, 10, 20, 40, 80 and
# 80 s, about four minutes). Any other failure (a module not found, a
# checksum that does not match) fails at once.
#
#	bash .github/scripts/go-mod-download.sh server-go [desktop/wails ...]
#
# GO_DOWNLOAD_WAITS replaces the waits (the test, test-go-mod-download.sh).
set -uo pipefail
read -r -a waits <<<"${GO_DOWNLOAD_WAITS:-5 10 20 40 80 80}"
moment='no such host|server misbehaving|[Tt]emporary failure in name resolution|connection refused|connection reset|network is unreachable|i/o timeout|TLS handshake timeout|unexpected EOF|context deadline exceeded|http2: |: (429|5[0-9][0-9]) '
for dir in "$@"; do
	try=0
	while :; do
		out=$(cd "$dir" && go mod download 2>&1)
		code=$?
		if [ -n "$out" ]; then
			printf '%s\n' "$out"
		fi
		if [ "$code" -eq 0 ]; then
			break
		fi
		if ! grep -Eq "$moment" <<<"$out"; then
			echo "go mod download in $dir failed, not for the network's sake: not tried again" >&2
			exit "$code"
		fi
		if [ "$try" -ge "${#waits[@]}" ]; then
			echo "go mod download in $dir failed for the network's sake $((try + 1)) times: giving up" >&2
			exit "$code"
		fi
		echo "go mod download in $dir failed for the network's sake: trying again in ${waits[$try]} s" >&2
		sleep "${waits[$try]}"
		try=$((try + 1))
	done
done
