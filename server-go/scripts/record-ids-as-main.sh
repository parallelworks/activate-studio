#!/bin/sh
# Records the answers TestLibraryIDsAnswerAsBefore (internal/server) and
# TestToolLibraryIDsAnswerAsBefore (internal/chat) compare with: each
# route and tool that takes a library, asked with many spellings of an id,
# on the Studio before the shared library could follow its folders'
# permissions. With the setting off the Studio must answer as it did.
#
#	sh scripts/record-ids-as-main.sh [commit]
#
# commit is a commit of main from before the setting; the one in
# internal/server/testdata/ids-as-main/BASE when none is given. The tests,
# their route and tool lists and this tree's Go are used there, in a
# worktree of their own that is removed after; answers.txt and BASE are
# written back here. The Studio before the setting has nothing that keeps
# a test from reaching a platform, so the tests run in a network of their
# own, where nothing but loopback is up; making it needs sudo. The tests
# use GUFI at /opt/gufi, as CI does. Where it does not run there (a tool
# that does not start answers otherwise, and the recording with it),
# STUDIO_GUFI_TREE names a GUFI install folder to put over /opt/gufi in
# that network's own view of the folders; the script stops where neither
# runs.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
gufi=${STUDIO_GUFI_TREE:-/opt/gufi}
for tool in gufi_query gufi_dir2index; do
	if ! "$gufi/bin/$tool" -h 2>&1 | grep -q '^usage:'; then
		echo "$gufi/bin/$tool does not run here; set STUDIO_GUFI_TREE to a GUFI install folder that does" >&2
		exit 1
	fi
done
gufi=$(cd "$gufi" && pwd -P)
base=${1:-$(cat "$here/internal/server/testdata/ids-as-main/BASE")}
base=$(git -C "$here" rev-parse --verify "$base^{commit}")
tmp=$(mktemp -d)
tree=$tmp/tree
cleanup() {
	git -C "$here" worktree remove --force "$tree" 2>/dev/null || true
	rm -rf "$tmp"
}
trap cleanup EXIT
git -C "$here" worktree add -q --detach "$tree" "$base"
for pkg in server chat; do
	from=$here/internal/$pkg
	to=$tree/server-go/internal/$pkg
	mkdir -p "$to/testdata/ids-as-main"
	cp "$from/idsasmain_test.go" "$to/"
	for list in routes.txt tools.txt; do
		if [ -f "$from/testdata/ids-as-main/$list" ]; then
			cp "$from/testdata/ids-as-main/$list" "$to/testdata/ids-as-main/"
		fi
	done
	# The test ends with quietAtEnd (quiet_test.go), which waits for what
	# the Studio runs in the background now; the Studio before the setting
	# is given one that waits for nothing.
	if grep -q quietAtEnd "$to/idsasmain_test.go" && ! grep -q 'func quietAtEnd' "$to"/*_test.go; then
		printf 'package %s\n\nimport (\n\t"testing"\n\n\t"github.com/parallelworks/activate-studio/server-go/internal/app"\n)\n\nfunc quietAtEnd(*testing.T, *app.App) {}\n' "$pkg" >"$to/quietatbase_test.go"
	fi
	# A request at the Studio's own address (main_test.go or beside it), which
	# the Studio before the setting does not ask for, made the same way.
	if grep -q 'localRequest(' "$to/idsasmain_test.go" && ! grep -q 'func localRequest' "$to"/*_test.go; then
		printf 'package %s\n\nimport (\n\t"io"\n\t"net/http"\n\t"net/http/httptest"\n)\n\nfunc localRequest(method, target string, body io.Reader) *http.Request {\n\treturn httptest.NewRequest(method, target, body)\n}\n' "$pkg" >"$to/localatbase_test.go"
	fi
done
cd "$tree/server-go"
# No network but loopback, and the tests run as this account: a user
# namespace (unshare -r) would show / and /tmp as another account's, and
# the Studio before the setting answers otherwise there (an export is
# refused). So the network namespace is made with sudo, and setpriv
# returns to this account before anything is run.
sudo -n unshare -m -n --propagation private sh -c 'ip link set lo up || exit 1
if [ "$6" != /opt/gufi ]; then mount --bind "$6" /opt/gufi || exit 1; fi
exec setpriv --reuid="$1" --regid="$2" --init-groups env -i HOME="$3" PATH="$4" LANG=C.UTF-8 \
	GOPROXY=off STUDIO_IDS_AS_MAIN=record STUDIO_GUFI_BIN="$5" sh -c "
	go test -count=1 -timeout 30m -run ^TestLibraryIDsAnswerAsBefore\$ ./internal/server &&
	go test -count=1 -timeout 30m -run ^TestToolLibraryIDsAnswerAsBefore\$ ./internal/chat"' \
	_ "$(id -u)" "$(id -g)" "$HOME" "$PATH" /opt/gufi/bin "$gufi"
for pkg in server chat; do
	cp "internal/$pkg/testdata/ids-as-main/answers.txt" "$here/internal/$pkg/testdata/ids-as-main/"
	echo "$base" >"$here/internal/$pkg/testdata/ids-as-main/BASE"
done
echo "recorded at $base"
