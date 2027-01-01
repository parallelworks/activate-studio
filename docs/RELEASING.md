# Landing changes and releasing

How a change gets into `main`, and how `main` reaches installed apps and deployments. Setup, tests and the repository's layout are in [`CONTRIBUTING.md`](../CONTRIBUTING.md); what an installed app does with a release is in [`UPDATES.md`](UPDATES.md).

## Landing a change

1. Branch from `main`, one branch per change:

   ```
   git fetch origin
   git switch -c fix/short-name origin/main
   ```

2. One pull request per change. A further fix to the same files goes on the open pull request's branch, not in a second pull request: two on the same lines conflict, and each costs a full CI run.
3. Title it as a [Conventional Commit](https://www.conventionalcommits.org/) (`fix: …`, `feat(scope): …`, `docs: …`). The title becomes the squashed commit's subject, and GitHub ends that subject with ` (#N)`; the release scripts find pull requests by that suffix, so never edit it off.
4. Write the description as the change note a reader will see: what was wrong or missing, what changed, how you verified it. The change log entry is made from it.
5. Documentation goes in the same pull request as the change people will see: `docs/HELP.md`, the topic document it touches (`docs/REFERENCE-*.md`, `docs/LIBRARIES.md`, …), and `README.md` when it adds or removes a part of the app or changes how to get started ([`CONTRIBUTING.md`](../CONTRIBUTING.md), "The user guide"). `docs/HELP.md`'s paragraphs are single long lines: edit only the paragraph about your change, and never re-wrap, reorder or retitle the ones around it. Leave `CHANGELOG.md` to the release.
6. Wait for the required checks. They are `build-and-test`, `macos` (ci.yml), `build-test` (container.yaml; skipped, which counts as passing, when only `web/` or `docs/` changed) and `zizmor`, set by the ruleset "main: required checks" and listed in `REQUIRED_CHECKS` in [`deploy/release_common.sh`](../deploy/release_common.sh); keep the two the same. `go` (with its GUFI from `gufi`), `go-crossvet`, `mac-app` and `windows-app` (on a change to `server-go`, `desktop/wails`, `deploy/mac`, `deploy/windows` or `deploy/common`) are not required, but a red one is a bug to fix before merging.

   ```
   gh pr checks N --watch --required
   ```

7. Update the branch from `main` only when GitHub reports a conflict, or when the change needs something merged since: the ruleset does not ask for an up-to-date branch, and a rebase starts every check again. A check that failed on a known flake (below) is rerun alone: `gh run rerun RUN_ID --failed`.
8. Squash-merge on green. The ruleset asks for two approving reviews; a repository admin may merge without them with `--admin`, and only once every required check has passed:

   ```
   gh pr merge N --squash --admin --delete-branch
   ```

Commit messages carry no automated-assistant attribution (the organization's rules reject it), and no code, test or text names a host, site or the people a deployment serves.

## The two channels

| | Preview | Stable |
|---|---|---|
| Version | `vX.Y.N`, after the newest Stable `vX.Y` | `vX.Y` |
| GitHub release | prerelease, never "latest" | "latest" |
| Manifests | signed with `"channel": "preview"` | no channel field |
| Fixed `macos`, `linux` and `windows` releases (new installs, deployments that follow Stable) | left alone | updated to it |
| Container image on ghcr.io | `:vX.Y.N` | `:vX.Y` and `:latest` |
| Made by | `deploy/release_preview.sh` | a change log pull request, then `deploy/release_stable.sh` |

Preview is the integration channel. Merged work goes out as Previews for the team to use on their installed apps; once a group of Previews has been used and tested, it goes to Stable in one release whose change log section lists those pull requests. A Preview install moves on to that Stable release by itself, since it is newer.

- **Who is on Preview:** everyone who merges to `main` or tests it. Everyone else stays on Stable.
- **Switching channel, going back:** Settings, General, Updates. What each choice does (the channel, Install a version, Move to Stable, Roll back) is in [`UPDATES.md`](UPDATES.md), "Channels", "Which versions install" and "The copy kept beside the app, and Roll back".
- **Before a group of Previews goes to Stable:** run the libraries bed and the multi-user bed on the newest Preview's Linux build ([Before a Preview goes to Stable](#before-a-preview-goes-to-stable)).
- **Hosted deployments that run the release payload** ([`DEPLOY.md`](DEPLOY.md), "On ACTIVATE"): one launched from a GitHub release with Release `main` takes the newest Stable Linux app (the `linux` release) at its next relaunch; one pinned to a tag keeps that tag. The person who launched it can also update it in place from Settings, General, Updates, on either channel. Bundle and container deployments change only when relaunched with a new bundle (`deploy/make_bundle.sh`) or image.

## A Preview release

```
DRY_RUN=1 deploy/release_preview.sh    # the checks, and what it would do
WAIT=1 deploy/release_preview.sh       # origin/main's tip as the next vX.Y.N, then wait for its builds
```

`deploy/release_preview.sh [COMMIT] [VERSION]` releases a commit on `main` (default `origin/main`; `PREVIEW_BRANCH` names another branch). It checks that the commit is on the branch and builds the Go version, that its required checks passed, that the version is free, and that the signing and notary secrets are set. The version is the next `vX.Y.N` after the newest Stable release (`v1.188.1` after `v1.188`): the Node updaters of v1.180 to v1.188 and the Go one compare MAJOR, MINOR and PATCH as numbers, so it orders after `v1.188` and before `v1.189`. It then pushes an annotated tag, creates the release with `--prerelease --latest=false` and standard notes (`PREVIEW_NOTES` adds text above them), checks that "latest" did not move, and dispatches `linux-app`, `mac-app` and `windows-app` with `release=VERSION` and `channel=preview`. Those runs sign the manifests with `STUDIO_RELEASE_CHANNEL=preview`, sign and notarize the macOS app, and leave the fixed `linux`, `macos` and `windows` releases (the addresses new installs come from) at the newest Stable build. When `linux-app` has attached the Linux app it starts `container-go.yml`, which publishes the image tagged with the version and leaves `:latest` alone for a prerelease. `DRY_RUN=1` prints the steps after the checks; `WAIT=1` waits for the runs and then runs `deploy/mark_preview.sh VERSION --check`. No change log pull request. The script's header lists its other options. Tell the team the version and the pull requests in it.

By hand, the same release is:

1. Build each platform as usual, and sign each manifest with `STUDIO_RELEASE_CHANNEL=preview` (and `STUDIO_STATE_FORMAT` and `STUDIO_REQUIRES_RELAUNCH=1` where they apply).
2. Publish the GitHub release as a prerelease, not marked latest.
3. Run `deploy/mark_preview.sh vX.Y.N`, which checks that every attached manifest says `preview` and sets the prerelease flag if it is missing; `--check` only checks.

A Preview must always be a GitHub prerelease: versions before channels go by the flag alone ([`UPDATES.md`](UPDATES.md#channels)). Promoting a Preview to Stable is a new release with a new version, signed without the channel or with `stable`. A published manifest cannot be edited, since the signature covers its bytes.

### Before a Preview goes to Stable

Run the libraries bed on its Linux build: `testdata/libraries-bed/run.sh VERSION`, with `WALK=1` for the browser walk ([testdata/libraries-bed/README.md](../testdata/libraries-bed/README.md)). It adds libraries through the HTTP API as ten people on one cluster, with bash, sh, zsh, csh and tcsh logins, a key the platform refuses, a login that runs only gufi_query, and a person the cluster is not shared with. Every check must pass. CI runs a smaller slice of it, in Go, on every pull request (`server-go/internal/userlibs/matrix_test.go`).

Run the multi-user bed on it too: `testdata/multiuser-bed/run.sh VERSION`, with `WALK=1` for the browser walk ([testdata/multiuser-bed/README.md](../testdata/multiuser-bed/README.md)). Several people are signed in at once, with pw on each machine signed in, not signed in, expired, or signed in after piko's daemon started, and the Studio's address behind TLS that an old OpenSSL or a client-certificate proxy cannot open. They chat through piko, add the Studio's tools, call one, and search and share libraries. No check may fail; one marked as pending may fail until the work it names merges. The workflow `multiuser-bed.yml` runs its fast scenarios on pull requests that touch those paths, and all of them every night.

## A Stable release

One person releases at a time. Tell the others before you start: nothing else merges from the change log pull request until the tag is out.

1. **Check what `main` holds** since the last Stable release, and that every pull request in it is meant to ship. Take out one that is not, with a revert pull request, before writing the change log.

   ```
   git fetch --tags origin
   git log --oneline "$(gh release view --json tagName -q .tagName)..origin/main"
   ```

2. **Open the change log pull request** on `main`'s tip:

   ```
   git switch -c changelog-vX.Y origin/main
   $EDITOR CHANGELOG.md
   git commit -am "Change log through vX.Y"
   git push -u origin changelog-vX.Y
   gh pr create --title "Change log through vX.Y" --body "Change log through vX.Y."
   ```

   The new section goes above the previous one:

   ```
   ## v1.221 (2026-12-04)

   ### Search: faster on large libraries (#1101)

   The pull request's description, cut to what a user needs.

   ### Fixes (#1102, #1104, #1107)

   Each fix in a sentence.
   ```

   - The heading is `## vX.Y (YYYY-MM-DD)`.
   - Each entry is `### Title (#N)`, or `### Title (#N, #M, …)` for several pull requests under one entry (fixes, dependency bumps). What's new links each pull request the heading names.
   - Every pull request merged since the last Stable release is named in the section (dependency bumps under one entry), and the section has at least one entry. `deploy/release_stable.sh` checks both.
   - "Change log through …" is never an entry. Two tests read the file. `server/test/changelog.test.mjs` checks that every `## v` heading parses and that every entry carries a pull request number: `pnpm --filter @activate-studio/server build && node --import ./server/test/setup.mjs --test server/test/changelog.test.mjs`. `server-go/internal/updates/changelog_test.go` checks that the Go server's parser, which serves What's new, reads the v1.219 and v1.220 sections, whose headings list several pull requests: `cd server-go && go test ./internal/updates -run Changelog`.

3. **Merge it on green, and never ahead of its checks.** Merged up to date with `main`, its commit has the same tree as the pull request's head, so the release script takes the pull request's passed checks and does not wait for `main`'s run. GitHub names the pull request a commit came from only some seconds after the merge; the script asks again each time it looks until it does (`deploy/test_require_ci.sh`).

   ```
   gh pr checks N --watch --required && gh pr merge N --squash --admin --delete-branch
   ```

4. **Write the release notes** to a file: one line per entry, user words, pull request numbers at the end.

   ```
   ACTIVATE Studio v1.221, Stable.

   ## Since v1.220

   - Search is faster on large libraries (#1101).
   - Fixes for … (#1102, #1104, #1107).
   ```

5. **Release:**

   ```
   DRY_RUN=1 deploy/release_stable.sh vX.Y notes.md    # the checks and the commands, nothing changed
   deploy/release_stable.sh vX.Y notes.md
   ```

   It releases `origin/main`'s tip (or the COMMIT given as a third argument), after checking that `CHANGELOG.md` there starts with the `vX.Y` section and that it names every pull request since the last Stable release, the commit's required checks, and the signing secrets. It lists the pull requests it releases. Then it tags (annotated), runs `gh release create vX.Y --verify-tag --latest --title vX.Y --notes-file notes.md`, waits a minute (a build dispatched sooner fails with "release not found"), dispatches `mac-app`, `linux-app` and `windows-app` on the tag with `channel=stable`, watches `mac-app`, `linux-app`, `windows-app`, `extractor` (started by the release) and `container-go` (started by `linux-app`) to success, and runs the checks below. That takes 45 minutes to an hour; the Windows build and its two install tests take about half an hour of it.

6. **Announce it only when this passes:**

   ```
   deploy/release_stable.sh vX.Y --check
   ```

   It checks that the release is "latest" and not a prerelease; carries the macOS, Linux and Windows apps with their signed manifests (none signed for Preview), the two Windows setup exes, and `index-extract-linux-x86_64` and `-aarch64`; that the `macos`, `linux` and `windows` releases' manifests name `vX.Y`; and that the newest run of each of the five workflows for the tag passed.

   The published Mac app, on a runner's desktop, for a Stable or a Preview release once its `mac-app` run has attached the app: `gh workflow run mac-install-e2e.yml -f release=vX.Y`. It installs from the disk image through macOS's prompt and the app's Install dialog, updates to it from an older release (`from_release`, v1.239) with a terminal open, and restarts a library's rebuild (about 12 minutes in all).

The same steps by hand, to redo one:

```
git tag -a vX.Y COMMIT -m "ACTIVATE Studio vX.Y" && git push origin refs/tags/vX.Y
gh release create vX.Y --verify-tag --latest --title vX.Y --notes-file notes.md
sleep 60
gh workflow run mac-app.yml --ref vX.Y -f release=vX.Y -f channel=stable
gh workflow run linux-app.yml --ref vX.Y -f release=vX.Y -f channel=stable
gh workflow run windows-app.yml --ref vX.Y -f release=vX.Y -f channel=stable
gh run list --branch vX.Y            # mac-app, linux-app, windows-app, extractor, container-go
gh workflow run extractor.yml -f release=vX.Y       # only if the release did not start it
gh workflow run container-go.yml --ref vX.Y -f release=vX.Y   # only if linux-app's release job did not
```

A published tag is never moved or deleted: installs may already have it. A fix is a new version.

### A Stable release without what `main` holds

Where a fix goes to Stable and what `main` holds since does not, the release is cut from a branch of its own:

1. Push `release-X.Y` at the last Stable release's tag, and open the pull request against it: the changes, and the `vX.Y` section of `CHANGELOG.md`. Where a Preview's commit of `main` goes to Stable, the branch may start at that commit instead. A fix merged to `main` since then comes in first as a pull request of its own, its commit picked from `main`, and the change log's pull request after it names both numbers.
2. Merge it on green, then run `RELEASE_BRANCH=release-X.Y deploy/release_stable.sh vX.Y notes.md`, with the script as it is on that branch.
3. Bring the same changes and the same change log section to `main` as a pull request, its number added to the section's headings. The next release from `main` needs that section: `vX.Y` is not an ancestor of `main`, and the script takes what the section names as released.

## When a build fails

Read the failed step's log first (`gh run view RUN_ID --log-failed`). Then:

| Symptom | What to do |
|---|---|
| A runner could not reach github.com, a mirror or a download (resolve, reset, timeout, 502), or ghcr.io refused a pull or push | `gh run rerun RUN_ID --failed` |
| `make_dmg.sh`: `hdiutil` "Resource busy" or "Resource temporarily unavailable" on convert or detach (issue #851) | `gh run rerun RUN_ID --failed` |
| `linux-app`, Rocky Linux 8: "nothing provides libgcc…" (its mirrors out of step) | wait a few minutes, then `gh run rerun RUN_ID --failed` |
| `mac-app` `sign` job, notarization: "HTTP 403 A required agreement is missing" | the Apple Developer account holder accepts the new agreement in the developer account; then `gh run rerun RUN_ID --failed` |
| `mac-app`, `linux-app` or `windows-app` fails at once with "release not found" | it was dispatched too soon: dispatch it again |
| A required check fails on the change log pull request | fix it or rerun it; the change log pull request never merges ahead of its checks |

Rerunning `linux-app` starts `container-go` again when its release job passes. After the reruns pass, run `deploy/release_stable.sh vX.Y --check` again.
