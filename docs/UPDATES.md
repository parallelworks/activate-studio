# Updates: channels, versions and state

This is the contract between a release and the updater that installs it, for the macOS app, the per-user Linux app and the Windows app. The Node server implements it in `server/src/updates.ts` and `server/src/stateFormat.ts`; the Go server implements the same rules. [`MACOS.md`](MACOS.md), [`LINUX-APP.md`](LINUX-APP.md) and [`WINDOWS-NATIVE.md`](WINDOWS-NATIVE.md) describe the platform parts: the bundle and payload layout, the swap, the run loop and the rollback after a failed start.

## Channels

There are two channels, Stable and Preview. Settings, General, Updates stores the choice as `updates.channel`, `stable` or `preview`, in `settings.json`. The value `prerelease`, which versions before channels wrote, is read as `preview`. Stable takes stable releases only; Preview takes both, so a Preview install moves on to a Stable release that is newer than its version.

A release's channel comes from two places:

| GitHub prerelease flag | `channel` in the signed manifest | Channel |
|---|---|---|
| no | absent or `stable` | Stable |
| yes | absent, `stable` or `preview` | Preview |
| no | `preview` | refused at install |

The list of releases (the GitHub API) shows only the flag, so the updater lists releases by the flag and checks the signed field when it downloads the manifest. A manifest that says `preview` on a release published as stable is refused, and a Stable install refuses any Preview manifest. Any other `channel` value is refused.

Versions before channels go by the flag alone and skip prereleases unless set to follow them, which is why a Preview release must always be a GitHub prerelease. Such a version set to follow prereleases takes Preview releases, as it did before.

## The manifest

The signed manifest (`activate-studio-<platform>.manifest.json`, with its Ed25519 signature in `.manifest.json.sig`, signed by the release key whose public half every install carries as `update-signing.pub`) holds:

| Field | Meaning |
|---|---|
| `version`, `asset`, `sha256`, `size` | the release, the archive's name, its SHA-256 and size in bytes |
| `minMacos` or `minGlibc` | the oldest system the build runs on |
| `builtAt` | when it was built |
| `channel` | optional; `stable` or `preview` |
| `stateFormat` | optional; the newest state format the version reads, a whole number; absent is 1 |
| `requiresRelaunch` | optional; `true` when the version replaces the whole app, window included |

Unknown fields are ignored, so releases with the new fields install on versions from before them. `deploy/mac/sign_release.sh`, `deploy/linux/sign_release.sh` and `deploy/windows/sign_release.sh` write the optional fields from `STUDIO_RELEASE_CHANNEL`, `STUDIO_STATE_FORMAT` and `STUDIO_REQUIRES_RELAUNCH=1`; without them the manifest is as before. The Windows manifest has no `minMacos` or `minGlibc`, and names the one architecture its archive is for (`activate-studio-windows-x64.zip` or `-arm64.zip`, chosen as the Linux asset is).

## Which versions install

A release is installable when it is on the channel and carries the platform's archive, manifest and signature. Every download is checked the same way, whatever the direction: the manifest's signature with the install's own key, its `asset`, its version against the release's tag, the channel, the system minimum, and then the archive against `size` and `sha256` as it arrives, and the unpacked copy's own version.

**Update now** and the automatic install go to the newest installable release, and only when it is newer than the running version. An older version is installed only when a person picks it:

- **Install a version** in Settings lists the installable releases on the channel, newest first, and installs the one chosen, newer or older (`POST /api/updates/install` with `{ "version": "v1.145" }`). Before it asks, the page reads what the change would do (`POST /api/updates/inspect`, which verifies the manifest's signature and answers whether the version is older, the state formats, and the snapshot it would need).
- **Move to Stable** appears when the channel is Stable and the running version is newer than every Stable release (it is a Preview). It installs the newest Stable through the same path.

The Go version lists, inspects and installs only Go releases, those after v1.188 (`updates.LastNodeRelease`; the first Go Preview is v1.188.1): a Node release is not in **Install a version**, `install` and `inspect` refuse one as not installable, and **Move to Stable** from a Go Preview goes to v1.189 or later, never to v1.188. Releases carry no mark of their server in the signed manifest, so the version is the mark.

The automatic install never goes to an older version and never installs a release with `requiresRelaunch`. It does not install the version rolled back from (`updates/rolled-back.json`'s `from`), and while that file is there but cannot be read, is empty or is not JSON it installs nothing, since it cannot tell which version that was. The log says so once, and Settings, Updates says so beside the version available (the status's `autoHeld`), with what to do: **Update now** installs it and removes the file, after which updates install by themselves again. The launcher writes the file with a plain redirect, so an empty one is likely after a full disk.

### Going back to an older version

While the main library's index follows its folders' permissions ([`ACCESS-CONTROL.md`](ACCESS-CONTROL.md#the-main-librarys-index-with-its-folders-permissions)), or is saved to from the next start, or whether it does is not known, the updater does not install a version older than the first release with that setting (`updates.FirstFolderPermissionsRelease`; while it is empty, any version older than the one running): **Install a version**, **Roll back** and **Move to Stable** answer 409, and a download by any other path is refused before it is put in, saying to turn the setting off first. Such a version uses the plain index whatever the setting says, so the whole library would open to everyone who signs in, and the index with the permissions would no longer be synced.

Going back by hand (unpacking an older copy, or starting one from a clone) does the same: the older version builds and serves the plain index, and does not keep the protected one in step. Coming back to a version with the setting, the record of what the syncs saw is the older version's, so the protected index is built again whole before it is in use, and until then nothing of the main library's index is synced or opened. To go back by hand, turn the setting off first and wait for the plain index to be built and in use. Putting a state snapshot back leaves the setting as it is now (`index-access.json` and `index-access-groups.json` are kept).

## The copy kept beside the app, and Roll back

An update moves the running copy to `.activate-studio.previous` (Linux) or `.ACTIVATE Studio.app.previous` (macOS) and keeps it only until the new version's first clean start: `updates/pending.json` cleared after a minute up, and no process left running from the copy (the window of the old copy runs from it until it is reopened; the Go server looks in `/proc` on Linux and asks `lsof` on macOS, and keeps the copy when it cannot tell). The server itself counts too: when its own program is in the copy, as after an update whose restart has not happened, the copy stays until the next start, and another install is refused until the Studio restarts, since it would remove that copy first. The minute after a start clears only the `pending.json` that start found; one written by an install since then belongs to the version it installed. Then it removes the copy, with the files in the data folder that only the Node version made and that its run loop makes again (below), and writes the version the copy held to `updates/previous.json`. Until the clean start the run loop's rollback after three failed starts puts the copy back, offline too.

**Roll back** in Settings, Updates goes to that version by downloading it again, when it is a Go release: the same path as **Install a version** (the manifest's signature, the size and SHA-256 of the download, the swap with the running copy kept beside it and `pending.json` written, a state snapshot first, and the snapshot the version needs put back when it cannot read the state as it is), reported as a rollback in `updates/rolled-back.json`. The status gives `previous: { version, size }`, the size of that download, which the confirmation shows. It logs `update: downloading vX to roll back`. The copy kept beside the app is not used for it: nothing signed says what that unpacked copy should hold. Offline, the rollback fails before anything changes and says that it could not download the version and that nothing was changed; the status then has `rollbackFailed: true`, so the page says it beside **Roll back** and the sidebar reads **Roll back failed**, and Roll back can be pressed again. Past the download (unpacking, the checks, a write on this computer, a rename of the swap) it says that it could not install the version and that nothing was changed, and only a connection's failure asks to try again online. These hold for an update too. If `pending.json` cannot be written after the swap, the swap is undone, since without it a version that keeps stopping is not put back and the next start would retire the copy beside the app. If the snapshot a version needs cannot be put back after the swap, the version stays in place and the error says so: the version puts the snapshot back when it starts, since the marker still says the newer format. A size the updater says counts in 1024s, as the page does (140.69 MB, not 148 MB). The version must be a signed release on the channel. When the copy held a Node release (the move from v1.188 or earlier), `previous` is null, **Roll back** is not shown, and `POST /api/updates/rollback` answers 409 naming the version as one that runs the Node server. The move from Node to Go is not undone by choice; until the first clean start the run loop's rollback still puts the Node copy back when the Go version keeps failing to start.

A library in GUFI's common external database format goes back with the app: v1.235 and earlier keep it up to date in an artifact under the name they know, and a later version takes what they read when it next starts (docs/EXTDB-PREVIEW.md, "Going back to an earlier version"). After going back, rebuild such a library before changing its embedding model.

What only the Node or Python versions used in the data folder (`INDEX_BASE`, `<data>` on Linux `~/.local/share/activate-studio-data`, on macOS `~/Library/Application Support/ACTIVATE Studio`) and in `~/.cache/activate-studio`, checked against `server/src`, `indexer/` and the run loops of v1.188 and against `server-go`:

| Path | Node or Python | Go | With the copy |
| --- | --- | --- | --- |
| `models/minilm384.gguf` | a link into the app's GGUF model, made by the run loop at each start, for sqlite-lembed | reads it only with the full GUFI, which the Go build does not carry | removed when the link leads nowhere |
| `models/minilm-l6` | a link into the app's ONNX model | the same link | kept |
| `pdf-preview`, `pdf-pages`, `model-cache` | caches of previews | `renderings`, by library, then path | removed when the Studio starts |
| `extract`, `embed-cache.db`, `semantic-map`, `embed-wheels`, `workflow.schema.json` | caches | the same names and formats | kept |
| `~/.cache/activate-studio`, `<data>/webview` | the Linux window's web view (cache, storage) | the same window | kept |
| Python bytecode | none: the run loops set `PYTHONDONTWRITEBYTECODE=1`, and the indexer runs from the app | none | nothing to remove |

Never touched: the libraries and their indexes, conversations, keys and the credential vault, settings, `studio.env`, logs and the snapshots, which keep their own rule. Nothing is removed before the first clean start, so the run loop's rollback finds the Node copy and its files as they were. On macOS the LaunchAgent (`~/Library/LaunchAgents/com.parallelworks.activate-studio.plist`) names the app's `Resources/studio-run.sh` by its fixed path, which the Go app keeps, and the Go app's `launcher.sh` is the same script and rewrites the agent when its contents differ; the Swift window's own files outside the bundle (its preferences and WebKit data under the bundle identifier) are left in place, since the Wails window shares them.

## State

The state is what a newer version might migrate: everything at the top of `INDEX_BASE` except caches and locks (`settings.json`, `conversations.json`, the credential vault `user-credentials.json` and `.credentials-secret`, `libraries.json`, `access.json` and the like), the directories `users` (without `users/*/maps`), `tasks`, `fleet`, `extensions`, `branding` and `ssh`, the JSON files directly inside each `libraries/<id>`, and the launcher's `studio.env`. Indexes (`gufi`, a library's index), caches (`extract`, `embed-cache.db`, `semantic-map`, `renderings`), models, logs and agent workspaces are not state: they carry their own format or are rebuilt. Nor is the folder `conversations.json.unread`, the chats files the Studio could not read and moved aside: a snapshot does not take it and putting one back leaves it as it is, so the files stay where the log says.

`INDEX_BASE/state-format.json` holds `{ "format": N, "writtenBy": "<version>", "at": "<time>" }`. State with no marker is format 1. The Node server reads and writes format 1.

Before every change of version (an update, an older version, a rollback) the updater copies the state to `<data>/updates/state-snapshots/<id>/` (`files/`, and `snapshot.json` with `from`, `to`, `reason`, `format`, `at` and the list of files), mode 0700. If the copy fails on the writing side (a full, read-only or failing disk), the snapshot fails, nothing of it is left, nothing is changed, and the person is told why. A state file or folder that cannot be read (its mode, its owner) does not stop it, since updates are how fixes arrive: `snapshot.json` lists it under `notCopied` (a folder as `<folder>/`), the log names it, and a restore leaves it as it is. `notCopied` is always written, `[]` when everything was copied, so a snapshot without it was taken by an earlier version, which did not say what it could not copy. Versions before this one ignore `notCopied`. A copy whose source fails half way leaves no part of the file in the snapshot. It keeps the three newest snapshots and the newest of each format, so the snapshot taken before a first move to a newer format survives later updates.

The rules every version follows:

1. At start, before anything reads the state: no marker, write one with the version's format. A marker at or below the version's format: run, migrating if needed. A marker above it: put back the newest snapshot whose format the version reads; with none, say so in the log and leave the state alone.
2. A version that migrates the state to a higher format takes a snapshot first (in the old format), then migrates, then writes the marker. It never changes the format without that snapshot.
3. Installing a version whose `stateFormat` is below the marker needs a snapshot in a format it reads. With one, the person is told which (its date and the versions it was taken between) and the install puts it back after the swap; with none, the install is refused.
4. Putting a snapshot back first saves what is there as a snapshot of its own, and stops if that fails. It then copies each of the snapshot's files beside its place, so a copy that fails leaves the state as it was, renames them in, and removes the state files the snapshot does not hold. It never removes or replaces a file that the snapshot it took first could not copy, and never removes one the snapshot being put back lists as not copied: the log names what it left. A snapshot from an earlier version has no `notCopied`, so a file it could not copy then cannot be told from a newer one and is removed; when that happens the snapshot taken first, which holds it, is kept out of pruning (`snapshot.json` has `kept` saying why), the log names it and the files, and putting it back brings them back. No version has put a snapshot back yet, since the format has been 1 in every release, so the first restores will be of snapshots from such earlier versions: whoever raises the format has to decide this case (at `const Format` in `server-go/internal/state`). It keeps the current `updates` policy in `settings.json` (it chose the move) and the setting of the main library's index as it is now (`index-access.json`, `index-access-groups.json`, there or not), and writes the marker with the snapshot's format.

Changes made after a snapshot (conversations from a Preview, say) are not in the version it is put back for. They stay in the snapshot taken when it was replaced.

## Relaunch

A release with `requiresRelaunch: true` replaces the whole app. The updater verifies and swaps it in as usual (the previous copy kept until the first clean start, `updates/pending.json` written), then writes `updates/reopen` and `updates/relaunch.json` (`from`, `to`, `at`) and does not restart the server into the new copy: its status is `relaunch` and the server keeps running from the moved copy until the app reopens. The page asks the window to reopen at once when the person started the install, and offers **Reopen now** otherwise.

- macOS: the window reopens the app bundle. The launcher of the new copy finds `relaunch.json`, removes it, and starts the background server again from its own copy.
- Linux: the window shell treats `relaunch.json` as a changed window program: it stops the server, starts the install's `bin/activate-studio`, and quits.
- Windows: the app is one folder that holds the program that is running, which Windows keeps locked, so the server starts a PowerShell helper outside it (`updates\swap.ps1`) and exits 76; the window quits on that, the helper waits for it, renames the folder to `.<name>.previous`, renames the new copy in, starts its `ACTIVATE Studio.exe`, and the new server removes the previous copy after its first clean start (a minute), recording the version in `updates/previous.json`. A helper that could not swap leaves the app as it was and removes the marks.
- The old run loop, if its server stops in the meantime and the copy at its path has no `node/bin/node`, stops instead of restarting.
- The new version removes `relaunch.json` when it starts.

## Publishing a Preview release

1. Build each platform as usual, and sign each manifest with `STUDIO_RELEASE_CHANNEL=preview` (and `STUDIO_STATE_FORMAT` and `STUDIO_REQUIRES_RELAUNCH=1` where they apply).
2. Publish the GitHub release as a prerelease, not marked latest.
3. Run `deploy/mark_preview.sh vX.Y`, which checks that every attached manifest says `preview` and sets the prerelease flag if it is missing; `--check` only checks.

`deploy/release_preview.sh [COMMIT] [VERSION]` does this for a commit on `main` (default `origin/main`; `PREVIEW_BRANCH` names another branch): it checks that the commit builds the Go version, picks the next `vMAJOR.MINOR.N` after the newest Stable release (`v1.188.1` after `v1.188`; the Node updaters of v1.180 to v1.188 and the Go one compare MAJOR, MINOR and PATCH as numbers, so it orders after `v1.188` and before `v1.189`), refuses without the signing and notary secrets, pushes an annotated tag, creates the release with `--prerelease --latest=false` and checks that "latest" did not move, and dispatches `linux-app`, `mac-app` and `windows-app` with `release=VERSION` and `channel=preview`. Those runs sign the manifests with `STUDIO_RELEASE_CHANNEL=preview`, sign and notarize the macOS app, and leave the fixed `linux`, `macos` and `windows` releases (the addresses new installs come from) at the newest Stable build. `DRY_RUN=1` prints the steps after the checks; `WAIT=1` waits for the runs and then runs `deploy/mark_preview.sh VERSION --check`. A Preview install moves on to the next Stable release when it is published, since that version is newer. When `linux-app` has attached the Linux app it starts `container-go.yml`, which publishes the image tagged with the version and leaves `:latest` alone for a prerelease.

Promoting a Preview to Stable is a new release with a new version, signed without the channel or with `stable`. A published manifest cannot be edited, since the signature covers its bytes.

Before a Preview becomes Stable, run the libraries bed on its Linux build: `testdata/libraries-bed/run.sh VERSION`, with `WALK=1` for the browser walk ([testdata/libraries-bed/README.md](../testdata/libraries-bed/README.md)). It adds libraries through the HTTP API as ten people on one cluster, with bash, sh, zsh, csh and tcsh logins, a key the platform refuses, a login that runs only gufi_query, and a person the cluster is not shared with. Every check must pass. CI runs a smaller slice of it, in Go, on every pull request (`server-go/internal/userlibs/matrix_test.go`).

Run the multi-user bed on it too: `testdata/multiuser-bed/run.sh VERSION`, with `WALK=1` for the browser walk ([testdata/multiuser-bed/README.md](../testdata/multiuser-bed/README.md)). Several people are signed in at once, with pw on each machine signed in, not signed in, expired, or signed in after piko's daemon started, and the Studio's address behind TLS that an old OpenSSL or a client-certificate proxy cannot open. They chat through piko, add the Studio's tools, call one, and search and share libraries. No check may fail; one marked as pending may fail until the work it names merges. The workflow `multiuser-bed.yml` runs its fast scenarios on pull requests that touch those paths, and all of them every night.

## The Go version

The Go version runs the Go server (`app/bin/studio-server`) with no Node and no Python, here or on the other systems it builds libraries on: there it sends its helper (`app/bin/remote`) and, for search by meaning, ONNX Runtime from the onnxruntime wheel pinned in `indexer/embed_deps.json`, which it downloads and checks in Go. It ships to Preview first, as an ordinary update, and every install can move between it and the Node versions.

No bridge release is needed. The updaters of the releases already installed accept a Go build as it is. The macOS app and its updater exist from v1.141 (no release before it carries a macOS app); its bundle check is the same from v1.141 to v1.188: `Info.plist` with the bundle identifier and version, the executable, `Resources/studio-run.sh`, `Resources/node/bin/node` and `Resources/app/server/dist/main.js`. The Linux updater of v1.187 and v1.188 (the only Linux releases) checks for an executable `node/bin/node`, `app/server/dist/main.js`, `update-signing.pub` and `manifest.json`. Neither checks a signature on the bundle beyond the manifest's. The updaters of v1.141 to v1.144 take the newest release whether or not it carries the app yet, so they install v1.189 once its macOS build is attached. The Go build carries stand-ins at those paths, marked by `node/PLACEHOLDER`.

After the swap the old server restarts its run loop, and the new copy's `studio-run.sh`, which reads `"server": "go"` in `manifest.json` and starts the Go server, takes over in one of three ways:

- With a LaunchAgent (every macOS release before v1.170, and later ones where the agent loads), `launchctl kickstart -k` restarts the agent, whose `studio-run.sh` path is now the new copy's.
- Without one (`STUDIO_SUPERVISOR=detached`, set by `launcher.sh` from v1.170) and on Linux, the server exits 76 and the old run loop executes the new copy's `studio-run.sh`.
- When kickstart fails, the server exits 75 and the old run loop starts what it takes for Node: the new copy's `node/bin/node` with `app/server/dist/main.js`. On macOS that stand-in runs `studio-run.sh --serve`, which starts the Go server once under the old loop; the old loop keeps restarting it and applies the three-stop rule. Before v1.170 this is the only way a failed kickstart becomes an update; from v1.170 a run loop without an agent runs detached and uses exit 76. The Linux stand-in exits 1, since the Linux updater always uses exit 76.

`requiresRelaunch` is not needed for this move. A person on a release before v1.141 has no macOS app to update; they install the current app from the macos release (the disk image or `install.sh`), which keeps the data folder.

The updater of the old release writes `updates/reopen` because the window program changed (Swift to Wails). The Go server reports `reopen: true`, so Settings, Updates shows "The update also changed the app's window" with **Reopen now**, and the footer shows an "Update ready" line with the same button. A Swift window from v1.156 quits and opens the new app on that click; an older one has no such request, and the button gives way to "Quit and reopen ACTIVATE Studio to finish." A person who never reopens keeps a working Studio: the Swift window loads the page from the Go server, its menu actions run the new copy's `launcher.sh`, the copy of the old app is kept until that window quits, and the next start opens the Wails window.

What the bridge jobs prove, each from the release's own assets with a throwaway key on 127.0.0.1 (`deploy/mac/test_go_bridge_e2e.sh` and `deploy/linux/test_go_bridge_e2e.sh`): the old release is installed and started, given settings, a label, a second library and a conversation, and indexed; a Go build whose server exits at once is installed by the old updater and put back by the run loop after three failed starts, with the data intact; the Go build is then installed by the old updater, runs the Go server with the data intact, offers no Roll back to the Node release and refuses one, and removes the old copy after the first clean start. `mac-app.yml` runs v1.169 with its own `launcher.sh` and LaunchAgent and v1.188 detached on every check run, and on the `bridge` input `all` also v1.141 with its LaunchAgent, v1.169 with no agent (exit 75 through the stand-in), and v1.170, v1.180 and v1.188 both with their LaunchAgent and detached. A GitHub macOS runner bootstraps, kickstarts and boots out an agent in `gui/501` (its console user), so the LaunchAgent cases run as on a Mac. `linux-app.yml` runs v1.187 and v1.188 on Stable and Preview.

- **Assets and signing.** The same asset names, manifest fields and release key; `update-signing.pub` stays where the Node versions look for it (`Contents/Resources/` in the bundle, the payload's top directory on Linux), so a Go install can go back to a Node release.
- **Paths.** The same bundle identifier, app path and data folder on macOS; the same payload path and `bin/activate-studio` launcher on Linux; `app/build-info.json` with the version; the same `INDEX_BASE`, `updates` folder, `studio.env`, and the `pending.json`, `rolled-back.json`, `swap.json` and `reopen` files.
- **Updater.** The rules above, identically: channels and the `prerelease` alias, the checks on every download, newer-only automatic installs, the version picker with `inspect`, Move to Stable, snapshots before every change (without agent workspaces, `tasks/work`, or the index's history), the marker rules, and `requiresRelaunch`. While the Go server runs Node behind it (`STUDIO_SERVER=go` builds), it asks Node whether an index is running before it installs.
- **The window.** On Linux the window shell decides the server from the payload at each start (`STUDIO_GO_SERVER`: `1` on, `0` off, unset: on when `manifest.json` says `"server": "go"`; a payload with `node/PLACEHOLDER` always runs Go), so a rollback under a running window starts Node again. An update that changes the window program sets `reopen`; the page reopens the window when the person started the install there, and offers **Reopen now** otherwise. On macOS the Go build's window is the Wails one (`desktop/wails`, see [MACOS.md](MACOS.md)); like the Swift window it runs `launcher.sh`, which restarts a server whose `builtAt` differs from its own copy, so the first start of the new window takes over cleanly from the old LaunchAgent server.
- **Rolling back.** The Go version never goes back to a Node release by choice: **Install a version**, **Move to Stable** and **Roll back** offer only releases after v1.188 (above). Until the first clean start the run loop puts the Node copy back when the Go version keeps failing to start, and the state snapshot taken before the move is there for it.
- **State.** It raises `stateFormat` only with a migration and a snapshot first.

The Go version is the default build: `deploy/linux/build_app.sh` and `deploy/mac/build_app.sh` build it unless `STUDIO_SERVER` says otherwise (`node` for the payload of v1.188 and earlier, `go` for the Go server with Node behind it), and it is what the release jobs of `linux-app.yml` and `mac-app.yml` build, check, sign and attach. On macOS the release signs and notarizes it with the Developer ID certificate; `deploy/mac/sign_app.sh` signs every Mach-O file in it, the Go server with `allow-unsigned-executable-memory` (`deploy/mac/entitlements/server.plist`, for the STEP preview's WebAssembly) and the Wails window with `app.plist`. The earlier builds stay buildable through the workflows' `legacy` input and do not fail a run.

What the Go build carries, by platform (`STUDIO_SERVER=go-only`, the default, in `deploy/linux/build_app.sh` and `deploy/mac/build_app.sh`; `deploy/app-go.def` for the container):

| Part | Where | Notes |
| --- | --- | --- |
| `studio-server`, `semantic-map` | `app/bin/` | built without cgo; `studio-server` also runs `extract`, `embed`, `embed-query` and `routes` |
| `studio-remote` for Linux x86_64 and aarch64 and macOS arm64 | `app/bin/remote/<platform>/` | built without cgo (`server-go/scripts/build_remote.sh`), about 25 MB each (33 MB for the three, compressed); sent to the systems libraries are built on; `app/indexer/embed_deps.json` pins what goes with it |
| `studio-write` for Linux x86_64 and aarch64 | `app/bin/remote/<platform>/` | built without cgo, about 2 MB each; sent to the systems libraries are written on, which every write there runs through ([LIBRARIES.md](LIBRARIES.md)) |
| ONNX Runtime 1.31.0 | `app/lib/` | The C library from Microsoft's onnxruntime wheel on PyPI, pinned by SHA-256 in `indexer/embed_deps.json`; found beside `app/bin` and named in `STUDIO_ORT_LIB` |
| MiniLM model and tokenizer | `models/minilm-l6/` | `indexer/fetch_embed.py --model`, pinned; no GGUF model |
| STEP preview modules | `app/occt/` | `server-go/scripts/occt/build.sh`; separate LGPL files, named in `STUDIO_OCCT_WASM` |
| GUFI | `gufi/` | the lean build (sqlite-vec, no llama.cpp): `build_gufi.sh` with `GUFI_LEMBED=0` |
| tesseract | `ocr/` | as before |
| poppler | not bundled | the Go PDF renderer reads PDFs without it; the container image installs it |
