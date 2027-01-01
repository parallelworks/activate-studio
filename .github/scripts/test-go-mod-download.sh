#!/usr/bin/env bash
# Tests go-mod-download.sh with a stand-in for go that fails as asked: a
# failure of the network is tried again until it passes or the waits run
# out; any other failure is not tried again.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$tmp/bin" "$tmp/mod"
# The stand-in fails with FAIL_WITH for its first FAIL_TIMES calls, and
# counts its calls in $tmp/calls.
cat >"$tmp/bin/go" <<EOF
#!/usr/bin/env bash
n=\$((\$(cat "$tmp/calls" 2>/dev/null || echo 0) + 1))
echo "\$n" >"$tmp/calls"
if [ "\$n" -le "\$FAIL_TIMES" ]; then
	echo "\$FAIL_WITH" >&2
	exit 1
fi
EOF
chmod +x "$tmp/bin/go"
fails=0
# case name, failure, times it fails, exit wanted, calls wanted
check() {
	rm -f "$tmp/calls"
	code=0
	PATH="$tmp/bin:$PATH" GO_DOWNLOAD_WAITS="0 0 0" FAIL_WITH="$2" FAIL_TIMES="$3" \
		bash "$here/go-mod-download.sh" "$tmp/mod" >"$tmp/out" 2>&1 || code=$?
	calls=$(cat "$tmp/calls")
	if [ "$code" -ne "$4" ] || [ "$calls" -ne "$5" ]; then
		echo "FAIL $1: exit $code after $calls calls, want exit $4 after $5"
		cat "$tmp/out"
		fails=$((fails + 1))
	else
		echo "ok   $1"
	fi
}
lookup='go: github.com/x/y@v1.0.0: Get "https://proxy.golang.org/github.com/x/y/@v/v1.0.0.mod": dial tcp: lookup proxy.golang.org: no such host'
check "a name that does not resolve, twice" "$lookup" 2 0 3
check "a 503, once" 'go: reading https://proxy.golang.org/github.com/x/y/@v/v1.0.0.zip: 503 Service Unavailable' 1 0 2
check "a connection reset, once" 'go: github.com/x/y@v1.0.0: read tcp 10.0.0.1:443: read: connection reset by peer' 1 0 2
check "the network failing past the waits" "$lookup" 9 1 4
check "a checksum that does not match" 'verifying github.com/x/y@v1.0.0: checksum mismatch' 9 1 1
check "a module not found" 'go: reading https://proxy.golang.org/github.com/x/y/@v/v9.mod: 404 Not Found' 9 1 1
check "no failure" '' 0 0 1
exit "$fails"
