#!/usr/bin/env bash
# require_ci (deploy/release_common.sh) against a stand-in gh: the pull
# request a commit was merged from, which GitHub names only some seconds
# after the merge, is asked for again until it is named, and its head's
# checks on the same tree then stand for main's.
#
#	bash deploy/test_require_ci.sh
set -uo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
T="$(mktemp -d)"
trap 'rm -rf "$T"' EXIT
fails=0
ok() { echo "ok   $1"; }
bad() { echo "FAIL $1"; fails=$((fails + 1)); }

git init -q "$T/repo"
git -C "$T/repo" -c user.name=t -c user.email=t@example.com commit -q --allow-empty -m one
commit="$(git -C "$T/repo" rev-parse HEAD)"
tree="$(git -C "$T/repo" rev-parse HEAD^{tree})"
head=1111111111111111111111111111111111111111

# GH_NONE: how many times the pull request is not named yet.
gh() {
	case "$*" in
	*"/commits/$commit/pulls"*)
		echo x >>"$T/asked"
		[ "$(wc -l <"$T/asked")" -gt "$GH_NONE" ] && echo "$head"
		;;
	*"/git/commits/$head"*) echo "$tree" ;;
	*"/commits/$head/check-runs"*) for n in $REQUIRED_CHECKS; do printf '%s\t1\tcompleted\tsuccess\n' "$n"; done ;;
	*"/commits/$commit/check-runs"*)
		# main's own run never ends here; after 20 rounds it fails, so a
		# require_ci that never finds the head fails the test, not hangs it.
		echo x >>"$T/rounds"
		state=in_progress/
		[ "$(wc -l <"$T/rounds")" -gt 20 ] && state=completed/failure
		for n in $REQUIRED_CHECKS; do printf '%s\t1\t%s\t%s\n' "$n" "${state%/*}" "${state#*/}"; done
		;;
	esac
}
sleep() { :; }
say() { echo "$*" >>"$T/said"; }
fail() { echo "$*" >>"$T/said"; exit 1; }
REPO=example/studio BRANCH=main
# shellcheck source=release_common.sh
. "$here/release_common.sh"

for none in 0 3; do
	rm -f "$T/asked" "$T/said" "$T/rounds"
	GH_NONE=$none
	(cd "$T/repo" && require_ci "$commit") >/dev/null
	rc=$?
	asked=$(wc -l <"$T/asked")
	if [ "$rc" = 0 ] && grep -q "on the pull request's head ${head:0:7}, the same tree" "$T/said" && [ "$asked" = $((none + 1)) ]; then
		ok "the pull request named after $none answers without one: its head's checks stand, asked $asked times"
	else
		bad "the pull request named after $none answers without one: exit $rc, asked $asked times, said: $(cat "$T/said" 2>/dev/null)"
	fi
done
[ "$fails" = 0 ] || exit 1
