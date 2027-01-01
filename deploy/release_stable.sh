#!/usr/bin/env bash
# Publish a Stable release (docs/RELEASING.md, "A Stable release"): the
# change log pull request for VERSION has merged, and this tags the commit,
# publishes the release as "latest", builds the macOS, Linux and Windows apps
# for it on the stable channel, and waits until every build is attached and
# the fixed macos, linux and windows releases carry it.
#
# Steps: checks (the commit is on the branch and builds the Go version, its
# required CI checks passed, CHANGELOG.md at the commit starts with
# "## VERSION (date)" and every pull request merged since the newest Stable
# release is named in that section or, where that release was cut from a
# branch of its own, in that release's, the version is free and newer than the
# newest Stable, the signing secrets are set); an annotated tag pushed to
# origin; the GitHub release created with --verify-tag --latest and the
# notes file; a wait of PUBLISH_WAIT seconds (a workflow dispatched at once
# can fail with "release not found"); mac-app, linux-app and windows-app
# dispatched on the tag with release=VERSION and channel=stable; then it
# watches mac-app, linux-app, windows-app, extractor (started by the release)
# and container-go (started by linux-app) to success, and runs the checks of
# --check.
#
# Usage: deploy/release_stable.sh VERSION NOTES_FILE [COMMIT]
#        deploy/release_stable.sh VERSION --check
#   VERSION     vMAJOR.MINOR, newer than the newest Stable release
#   NOTES_FILE  the release notes (Markdown), as gh release create --notes-file
#   COMMIT      default the tip of the branch (origin/main): the change log
#               pull request's commit
#   --check     check a published release only, change nothing: it is
#               latest, not a prerelease, carries every asset, its manifests
#               are not signed for Preview, the macos, linux and windows
#               releases' manifests name it, and the newest run of each of its
#               five workflows passed
# Environment:
#   RELEASE_BRANCH  the branch the commit must be on (default main)
#   DRY_RUN=1       print what it would do after the checks, change nothing
#   WAIT=0          dispatch the builds and stop; run --check when they pass
#   PUBLISH_WAIT    seconds between publishing and dispatching (default 60)
#   CI_WAIT, CI_GATE, ALLOW_UNSIGNED, REQUIRED_CHECKS: as in
#                   deploy/release_preview.sh (deploy/release_common.sh)
# Needs git and gh, signed in with rights to push tags, create releases and
# run workflows.
set -euo pipefail

REPO="${STUDIO_RELEASE_REPO:-parallelworks/activate-studio}"
BRANCH="${RELEASE_BRANCH:-main}"
fail() { echo "release_stable: $*" >&2; exit 1; }
say() { echo "== $*"; }
run() { if [ "${DRY_RUN:-0}" = 1 ]; then echo "   would run: $*"; else "$@"; fi; }

usage="usage: release_stable.sh VERSION NOTES_FILE [COMMIT] | release_stable.sh VERSION --check"
[ $# -ge 2 ] && [ $# -le 3 ] || fail "$usage"
VERSION="$1"
printf '%s' "$VERSION" | grep -Eq '^v[0-9]+\.[0-9]+$' || fail "$VERSION is not a Stable version (vMAJOR.MINOR)"
command -v git >/dev/null || fail "git is needed"
command -v gh >/dev/null || fail "gh is needed"
cd "$(git rev-parse --show-toplevel)"
. deploy/release_common.sh

WORKFLOWS="mac-app linux-app windows-app extractor container-go"
ASSETS="activate-studio-macos-arm64.dmg activate-studio-macos-arm64.tar.gz activate-studio-macos-arm64.tar.gz.sha256
  activate-studio-macos-arm64.manifest.json activate-studio-macos-arm64.manifest.json.sig
  activate-studio-linux-x86_64.tar.gz activate-studio-linux-x86_64.tar.gz.sha256
  activate-studio-linux-x86_64.manifest.json activate-studio-linux-x86_64.manifest.json.sig
  activate-studio-windows-x64.zip activate-studio-windows-x64.zip.sha256
  activate-studio-windows-x64.manifest.json activate-studio-windows-x64.manifest.json.sig
  activate-studio-windows-arm64.zip activate-studio-windows-arm64.zip.sha256
  activate-studio-windows-arm64.manifest.json activate-studio-windows-arm64.manifest.json.sig
  ACTIVATE-Studio-Setup.exe ACTIVATE-Studio-Setup.exe.sha256
  ACTIVATE-Studio-Setup-arm64.exe ACTIVATE-Studio-Setup-arm64.exe.sha256
  index-extract-linux-x86_64.tar.gz index-extract-linux-x86_64.tar.gz.sha256
  index-extract-linux-aarch64.tar.gz index-extract-linux-aarch64.tar.gz.sha256"

# The version a manifest on a release names, read from stdin.
manifest_version() { sed -n 's/^ *"version": *"\([^"]*\)".*/\1/p' | head -n 1; }

# The newest run of a workflow for the tag (mac-app, linux-app, windows-app
# and container-go run on it, extractor on its release), as "id status
# conclusion"; empty while there is none.
run_of() { # WORKFLOW
  gh run list -R "$REPO" --workflow "$1.yml" --branch "$VERSION" -L 5 --json databaseId,status,conclusion,createdAt \
    -q 'sort_by(.createdAt) | last | select(. != null) | "\(.databaseId) \(.status) \(.conclusion)"'
}

check_release() {
  local bad=0 have a m v latest
  say "checking $VERSION"
  [ "$(gh release view "$VERSION" -R "$REPO" --json isPrerelease -q .isPrerelease)" = false ] ||
    { echo "  $VERSION is marked a prerelease" >&2; bad=1; }
  latest="$(gh api "repos/$REPO/releases/latest" -q .tag_name 2>/dev/null || true)"
  [ "$latest" = "$VERSION" ] || { echo "  latest is $latest, not $VERSION" >&2; bad=1; }
  have="$(gh release view "$VERSION" -R "$REPO" --json assets -q '.assets[].name')"
  for a in $ASSETS; do
    grep -qx "$a" <<<"$have" || { echo "  $VERSION has no $a" >&2; bad=1; }
  done
  for m in activate-studio-macos-arm64 activate-studio-linux-x86_64 activate-studio-windows-x64 activate-studio-windows-arm64; do
    if gh release download "$VERSION" -R "$REPO" -p "$m.manifest.json" -O - 2>/dev/null | grep -Eq '"channel": *"preview"'; then
      echo "  $m.manifest.json on $VERSION is signed for Preview" >&2; bad=1
    fi
  done
  for f in macos:activate-studio-macos-arm64 linux:activate-studio-linux-x86_64 windows:activate-studio-windows-x64 windows:activate-studio-windows-arm64; do
    v="$(gh release download "${f%%:*}" -R "$REPO" -p "${f#*:}.manifest.json" -O - 2>/dev/null | manifest_version || true)"
    if [ "$v" = "$VERSION" ]; then echo "  the ${f%%:*} release carries $VERSION (${f#*:})"
    else echo "  the ${f%%:*} release carries ${v:-nothing}, not $VERSION (${f#*:})" >&2; bad=1; fi
  done
  for w in $WORKFLOWS; do
    set -- $(run_of "$w")
    if [ "${3:-}" = success ]; then echo "  $w: run $1 passed"
    else echo "  $w: ${1:+run $1 }${2:-not started} ${3:-}" >&2; bad=1; fi
  done
  [ "$bad" = 0 ] || fail "$VERSION is not finished; rerun a failed run with gh run rerun ID --failed (docs/RELEASING.md, \"When a build fails\") and check again"
  say "$VERSION is released: latest, with the macOS, Linux and Windows apps, index-extract and the container image"
}

if [ "$2" = --check ]; then
  [ $# -eq 2 ] || fail "$usage"
  check_release
  exit 0
fi

NOTES_FILE="$2"
[ -f "$NOTES_FILE" ] && [ -s "$NOTES_FILE" ] || fail "the notes file $NOTES_FILE is missing or empty"

git fetch -q --tags origin "$BRANCH" || fail "could not fetch $BRANCH and the tags from origin"
COMMIT="$(git rev-parse --verify "${3:-origin/$BRANCH}^{commit}")" || fail "no commit ${3:-origin/$BRANCH}"
git merge-base --is-ancestor "$COMMIT" "origin/$BRANCH" || fail "$COMMIT is not on origin/$BRANCH"
require_go_build "$COMMIT" "$COMMIT"

STABLE="$(newest_stable)"
[ -n "$STABLE" ] || fail "found no Stable release"
[ "$(printf '%s\n' "$VERSION" "$STABLE" | sort -V | tail -n 1)" = "$VERSION" ] && [ "$VERSION" != "$STABLE" ] ||
  fail "$VERSION is not newer than the newest Stable release $STABLE"
require_free "$VERSION"
LOG="$(git show "$COMMIT:CHANGELOG.md")"
# A Stable release cut from a branch of its own is not an ancestor of main,
# which takes its changes as a pull request with its change log section. What
# that section names has shipped.
shipped=
if ! git merge-base --is-ancestor "$STABLE" "$COMMIT"; then
  shipped="$(awk -v v="$STABLE" '/^## v[0-9]/ { on = ($2 == v) } on' <<<"$LOG")"
  [ -n "$shipped" ] || fail "$STABLE is not an ancestor of ${COMMIT:0:7}, whose CHANGELOG.md has no section for it: bring its changes and that section to $BRANCH first"
  say "$STABLE was cut from another branch; ${COMMIT:0:7} carries its change log section"
fi

# The change log: its first version is this one, with a date and at least
# one entry, and it names every pull request merged since the last Stable
# release (the change log pull request itself aside).
SECTION="$(awk '/^## v[0-9]/ { n++ } n == 1' <<<"$LOG")"
head -n 1 <<<"$SECTION" | grep -Eq "^## ${VERSION//./\\.} \([0-9]{4}-[0-9]{2}-[0-9]{2}\)\$" ||
  fail "CHANGELOG.md at ${COMMIT:0:7} starts with \"$(head -n 1 <<<"$SECTION")\", not \"## $VERSION (YYYY-MM-DD)\"; merge the change log pull request first"
grep -Eq '^###[[:space:]]+.*\(#[0-9]+(, *#[0-9]+)*\)[[:space:]]*$' <<<"$SECTION" ||
  fail "the $VERSION section of CHANGELOG.md has no \"### Title (#N)\" or \"### Title (#N, #M)\" entry"
PRS="$(git log --format=%s "$STABLE..$COMMIT" | grep -v '^Change log through' | sed -n 's/.*(#\([0-9][0-9]*\))$/\1/p' | sort -n)"
[ -n "$PRS" ] || fail "no pull request merged between $STABLE and ${COMMIT:0:7}"
missing=
for n in $PRS; do grep -Eq "#$n([^0-9]|\$)" <<<"$SECTION$shipped" || missing="$missing #$n"; done
[ -z "$missing" ] || fail "merged since $STABLE but not in the $VERSION section of CHANGELOG.md:$missing (add them, or take them out of main before releasing)"
say "$VERSION has $(wc -w <<<"$PRS") pull requests since $STABLE:"
git log --format='   %s' "$STABLE..$COMMIT"

require_ci "$COMMIT"
require_signing

say "Stable $VERSION from $(git log -1 --format='%h %s' "$COMMIT")"
run git tag -a "$VERSION" "$COMMIT" -m "ACTIVATE Studio $VERSION"
run git push -q origin "refs/tags/$VERSION"
run gh release create "$VERSION" -R "$REPO" --verify-tag --latest --title "$VERSION" --notes-file "$NOTES_FILE"
if [ "${DRY_RUN:-0}" != 1 ]; then
  [ "$(gh api "repos/$REPO/releases/latest" -q .tag_name 2>/dev/null || true)" = "$VERSION" ] ||
    fail "$VERSION is published but is not latest; set it with gh release edit $VERSION -R $REPO --latest"
  say "published; waiting ${PUBLISH_WAIT:-60} s before dispatching the builds"
  sleep "${PUBLISH_WAIT:-60}"
fi
for w in mac-app linux-app windows-app; do
  run gh workflow run "$w.yml" -R "$REPO" --ref "$VERSION" -f release="$VERSION" -f channel=stable
done
say "dispatched mac-app, linux-app and windows-app for $VERSION (channel stable)"
[ "${DRY_RUN:-0}" = 1 ] && exit 0
if [ "${WAIT:-1}" != 1 ]; then
  echo "When mac-app, linux-app, windows-app, extractor and container-go have passed: deploy/release_stable.sh $VERSION --check"
  exit 0
fi

# extractor starts on the release, container-go at the end of linux-app.
for w in mac-app linux-app windows-app extractor container-go; do
  for _ in $(seq 1 40); do
    id="$(run_of "$w" | cut -d' ' -f1 || true)"
    [ -z "$id" ] || break
    sleep 15
  done
  [ -n "$id" ] || fail "no $w run for $VERSION started; see gh run list -R $REPO --workflow $w.yml"
  say "$w: https://github.com/$REPO/actions/runs/$id"
  gh run watch "$id" -R "$REPO" --exit-status >/dev/null ||
    fail "the $w run $id failed; rerun it with gh run rerun $id -R $REPO --failed, then deploy/release_stable.sh $VERSION --check"
done
check_release
