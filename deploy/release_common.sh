# Shared by deploy/release_preview.sh and deploy/release_stable.sh (sourced,
# not run): the checks both make before they tag. The caller sets REPO and
# BRANCH and defines fail and say.

# The checks main's ruleset requires ("main: required checks"). Keep this
# list and the ruleset the same.
REQUIRED_CHECKS="${REQUIRED_CHECKS:-build-and-test macos build-test zizmor}"

# The commit builds the Go version by default, and the workflows at REF sign
# for a channel.
require_go_build() { # COMMIT REF
  local w
  # grep -c reads to the end: grep -q would quit early and, under pipefail, git show's SIGPIPE would fail the check.
  git show "$1:deploy/linux/build_app.sh" | grep -c 'STUDIO_SERVER:-go-only' >/dev/null ||
    fail "deploy/linux/build_app.sh at $1 does not build the Go version by default"
  git show "$1:deploy/mac/build_app.sh" | grep -c 'STUDIO_SERVER:-go-only' >/dev/null ||
    fail "deploy/mac/build_app.sh at $1 does not build the Go version by default"
  for w in linux-app mac-app windows-app; do
    git show "$2:.github/workflows/$w.yml" 2>/dev/null | grep -c '^      channel:' >/dev/null ||
      fail ".github/workflows/$w.yml at $2 has no channel input"
  done
}

# ok, fail, cancelled or wait: the newest run of each required check on a
# commit. A push to main cancels the runs still queued for the push before
# it, so a commit in the middle of a series of merges is often cancelled.
ci_state() {
  local runs name state=ok line
  runs="$(gh api --paginate "repos/$REPO/commits/$1/check-runs?per_page=100" \
    -q '.check_runs[] | [.name, (.id | tostring), .status, (.conclusion // "")] | @tsv' 2>/dev/null)" || { echo wait; return; }
  for name in $REQUIRED_CHECKS; do
    line="$(awk -F'\t' -v n="$name" '$1 == n' <<<"$runs" | sort -t$'\t' -k2,2n | tail -n 1)"
    case "$(cut -f3 <<<"$line")/$(cut -f4 <<<"$line")" in
      completed/success|completed/skipped|completed/neutral) ;;
      completed/cancelled) echo cancelled; return ;;
      completed/*) echo fail; return ;;
      *) state=wait ;;
    esac
  done
  echo "$state"
}

# The commit's CI: each required check passed on the commit, or on the head
# of the pull request it was merged from when that head has the same tree,
# which is the case when the branch was up to date with main at the squash:
# main's own run of those checks then repeats one already done on the same
# files. Otherwise this waits for main's run (CI_WAIT=0 fails at once
# instead; CI_GATE=0 skips the check).
require_ci() { # COMMIT
  [ "${CI_GATE:-1}" = 1 ] || { echo "warning: CI_GATE=0, the required checks on ${1:0:7} were not looked at" >&2; return 0; }
  local commit="$1" tree heads deadline via state h
  tree="$(git rev-parse "$commit^{tree}")"
  heads=
  deadline=$(( $(date +%s) + 45 * 60 ))
  while :; do
    via=; state="$(ci_state "$commit")"
    if [ "$state" != ok ]; then
      # Seconds after a merge GitHub names no pull request for the commit
      # yet, so it is asked again each time round until it names one.
      [ -n "$heads" ] || heads="$(gh api "repos/$REPO/commits/$commit/pulls" -q '.[].head.sha' 2>/dev/null || true)"
      for h in $heads; do
        [ "$(gh api "repos/$REPO/git/commits/$h" -q .tree.sha 2>/dev/null)" = "$tree" ] || continue
        [ "$(ci_state "$h")" = ok ] && { state=ok; via=" (on the pull request's head ${h:0:7}, the same tree)"; break; }
      done
    fi
    case "$state" in
      ok) say "required checks passed for ${commit:0:7}$via"; return 0 ;;
      fail) fail "a required check ($REQUIRED_CHECKS) failed on ${commit:0:7}; see gh run list --commit $commit" ;;
      cancelled) fail "a required check on ${commit:0:7} was cancelled, usually by a newer push to $BRANCH: release the newer commit, or rerun the cancelled run" ;;
    esac
    [ "${CI_WAIT:-1}" = 1 ] || fail "the required checks on ${commit:0:7} are still running (CI_WAIT=1 waits for them)"
    [ "$(date +%s)" -lt "$deadline" ] || fail "the required checks on ${commit:0:7} did not finish within 45 minutes"
    echo "   waiting for the required checks on ${commit:0:7}..."
    sleep 30
  done
}

# The newest Stable release: not a prerelease, not a draft, a version tag.
newest_stable() {
  gh release list -R "$REPO" --exclude-pre-releases --exclude-drafts -L 50 --json tagName -q '.[].tagName' |
    grep -E '^v[0-9]+\.[0-9]+(\.[0-9]+)?$' | sort -V | tail -n 1
}

# The version is free: no tag here or on origin, no release.
require_free() { # VERSION
  git rev-parse -q --verify "refs/tags/$1" >/dev/null && fail "the tag $1 exists"
  git ls-remote --exit-code --tags origin "refs/tags/$1" >/dev/null 2>&1 && fail "the tag $1 exists on origin"
  gh release view "$1" -R "$REPO" >/dev/null 2>&1 && fail "the release $1 exists"
  return 0
}

# What signing needs: names only, never values. Without the update key
# nothing can be released; without the macOS ones the app is signed ad hoc
# only, which needs ALLOW_UNSIGNED=1.
require_signing() {
  local secrets missing= s
  secrets="$(gh secret list -R "$REPO" --json name -q '.[].name')"
  for s in STUDIO_UPDATE_SIGNING_KEY MACOS_SIGNING_P12 MACOS_SIGNING_P12_PASSWORD NOTARY_KEY_P8 NOTARY_KEY_ID NOTARY_ISSUER_ID; do
    grep -qx "$s" <<<"$secrets" || missing="$missing $s"
  done
  gh variable get APPLE_TEAM_ID -R "$REPO" >/dev/null 2>&1 || missing="$missing APPLE_TEAM_ID(variable)"
  case "$missing" in
    *STUDIO_UPDATE_SIGNING_KEY*) fail "the repository has no STUDIO_UPDATE_SIGNING_KEY secret" ;;
  esac
  if [ -n "$missing" ]; then
    [ "${ALLOW_UNSIGNED:-0}" = 1 ] || fail "the macOS app would not be signed and notarized; missing:$missing (ALLOW_UNSIGNED=1 goes on)"
    echo "warning: missing$missing; the macOS app will be signed ad hoc only" >&2
  fi
  return 0
}
