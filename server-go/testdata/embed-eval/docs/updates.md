# Updates: channels, versions and state

This is the contract between a release and the updater that installs it, for the macOS app and the per-user Linux app. The Node server implements it in `server/src/updates.ts` and `server/src/stateFormat.ts`; the Go server implements the same rules. [`MACOS.md`](MACOS.md) and [`LINUX-APP.md`](LINUX-APP.md) describe the platform parts: the bundle and payload layout, the swap, the run loop and the rollback after a failed start.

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

Unknown fields are ignored, so releases with the new fields install on versions from before them. `deploy/mac/sign_release.sh` and `deploy/linux/sign_release.sh` write the optional fields from `STUDIO_RELEASE_CHANNEL`, `STUDIO_STATE_FORMAT` and `STUDIO_REQUIRES_RELAUNCH=1`; without them the manifest is as before.

## Which versions install

A release is installable when it is on the channel and carries the platform's archive, manifest and signature. Every download is checked the same way, whatever the direction: the manifest's signature with the install's own key, its `asset`, its version against the release's tag, the channel, the system minimum, and then the archive against `size` and `sha256` as it arrives, and the unpacked copy's own version.

**Update now** and the automatic install go to the newest installable release, and only when it is newer than the running version. An older version is installed only when a person picks it:

- **Install a version** in Settings lists the installable releases on the channel, newest first, and installs the one chosen, newer or older (`POST /api/updates/install` with `{ "version": "v1.145" }`). Before it asks, the page reads what the change would do (`POST /api/updates/inspect`, which verifies the manifest's signature and answers whether the version is older, the state formats, and the snapshot it would need).
- **Move to Stable** appears when the channel is Stable and the running version is newer than every Stable release (it is a Preview). It installs the newest Stable through the same path.

The Go version lists, inspects and installs only Go releases, those after v1.188 (`updates.LastNodeRelease`; the first Go Preview is v1.188.1): a Node release is not in **Install a version**, `install` and `inspect` refuse one as not installable, and **Move to Stable** from a Go Preview goes to v1.189 or later, never to v1.188. Releases carry no mark of their server in the signed manifest, so the version is the mark.

The automatic install never goes to an older version and never installs a release with `requiresRelaunch`.

## The copy kept beside the app, and Roll back

An update moves the running copy to `.activate-studio.previous` (Linux) or `.ACTIVATE Studio.app.previous` (macOS) and keeps it only until the new version's first clean start: `updates/pending.json` cleared after a minute up, and no process left running from the copy (the window of the old copy runs from it until it is reopened; the Go server looks in `/proc` on Linux and asks `lsof` on macOS, and keeps the copy when it cannot tell). Then it removes the copy, with the files in the data folder that only the Node version made and that its run loop makes again (below), and writes the version the copy held to `updates/previous.json`. Until the clean start the run loop's rollback after three failed starts puts the copy back, offline too.

**Roll back** in Settings, Updates goes to that version by downloading it again, when it is a Go release: the same path as **Install a version** (the manifest's signature, the size and SHA-256 of the download, the swap with the running copy kept beside it and `pending.json` written, a state snapshot first, and the snapshot the version needs put back when it cannot read the state as it is), reported as a rollback in `updates/rolled-back.json`. The status gives `previous: { version, size }`, the size of that download, which the confirmation shows. Offline, the rollback fails before anything changes and says that the version is still installed. The version must be a signed release on the channel. When the copy held a Node release (the move from v1.188 or earlier), `previous` is null, **Roll back** is not shown, and `POST /api/updates/rollback` answers 409 naming the version as one that runs the Node server. The move from Node to Go is not undone by choice; until the first clean start the run loop's rollback still puts the Node copy back when the Go version keeps failing to start.

What only the Node or Python versions used in the data folder (`INDEX_BASE`, `<data>` on Linux `~/.local/share/activate-studio-data`, on macOS `~/Library/Application Support/ACTIVATE Studio`) and in `~/.cache/activate-studio`, checked against `server/src`, `indexer/` and the run loops of v1.188 and against `server-go`:

| Path | Node or Python | Go | With the copy |
| --- | --- | --- | --- |
| `models/minilm384.gguf` | a link into the app's GGUF model, made by the run loop at each start, for sqlite-lembed | reads it only with the full GUFI, which the Go build does not carry | removed when the link leads nowhere |
| `models/minilm-l6` | a link into the app's ONNX model | the same link | kept |
| `extract`, `embed-cache.db`, `pdf-preview`, `pdf-pages`, `model-cache`, `semantic-map`, `.soffice`, `embed-wheels`, `workflow.schema.json` | caches | the same names and formats | kept |
| `~/.cache/activate-studio`, `<data>/webview` | the Linux window's web view (cache, storage) | the same window | kept |
| Python bytecode | none: the run loops set `PYTHONDONTWRITEBYTECODE=1`, and the indexer runs from the app | none | nothing to remove |

Never touched: the libraries and their indexes, conversations, keys and the credential vault, settings, `studio.env`, logs and the snapshots, which keep their own rule. Nothing is removed before the first clean start, so the run loop's rollback finds the Node copy and its files as they were. On macOS the LaunchAgent (`~/Library/LaunchAgents/com.parallelworks.activate-studio.plist`) names the app's `Resources/studio-run.sh` by its fixed path, which the Go app keeps, and the Go app's `launcher.sh` is the same script and rewrites the agent when its contents differ; the Swift window's own files outside the bundle (its preferences and WebKit data under the bundle identifier) are left in place, since the Wails window shares them.

## State

The state is what a newer version might migrate: everything at the top of `INDEX_BASE` except caches and locks (`settings.json`, `conversations.json`, the credential vault `user-credentials.json` and `.credentials-secret`, `libraries.json`, `access.json` and the like), the directories `users` (without `users/*/maps`), `tasks`, `fleet`, `extensions`, `branding` and `ssh`, the JSON files directly inside each `libraries/<id>`, and the launcher's `studio.env`. Indexes (`gufi`, a library's index), caches (`extract`, `embed-cache.db`, `semantic-map`, `model-cache`, `pdf-*`), models, logs and agent workspaces are not state: they carry their own format or are rebuilt.

`INDEX_BASE/state-format.json` holds `{ "format": N, "writtenBy": "<version>", "at": "<time>" }`. State with no marker is format 1. The Node server reads and writes format 1.

Before every change of version (an update, an older version, a rollback) the updater copies the state to `<data>/updates/state-snapshots/<id>/` (`files/`, and `snapshot.json` with `from`, `to`, `reason`, `format`, `at` and the list of files), mode 0700. If the copy fails, nothing is changed. It keeps the three newest snapshots and the newest of each format, so the snapshot taken before a first move to a newer format survives later updates.

The rules every version follows:

1. At start, before anything reads the state: no marker, write one with the version's format. A marker at or below the version's format: run, migrating if needed. A marker above it: put back the newest snapshot whose format the version reads; with none, say so in the log and leave the state alone.
2. A version that migrates the state to a higher format takes a snapshot first (in the old format), then migrates, then writes the marker. It never changes the format without that snapshot.
3. Installing a version whose `stateFormat` is below the marker needs a snapshot in a format it reads. With one, the person is told which (its date and the versions it was taken between) and the install puts it back after the swap; with none, the install is refused.
4. Putting a snapshot back first saves what is there as a snapshot of its own, removes state files the snapshot does not hold, copies the snapshot's files in, keeps the current `updates` policy in `settings.json` (it chose the move), and writes the marker with the snapshot's format.

Changes made after a snapshot (conversations from a Preview, say) are not in the version it is put back for. They stay in the snapshot taken when it was replaced.

## Relaunch

A release with `requiresRelaunch: true` replaces the whole app. The updater verifies and swaps it in as usual (the previous copy kept until the first clean start, `updates/pending.json` written), then writes `updates/reopen` and `updates/relaunch.json` (`from`, `to`, `at`) and does not restart the server into the new copy: its status is `relaunch` and the server keeps running from the moved copy until the app reopens. The page asks the window to reopen at once when the person started the install, and offers **Reopen now** otherwise.

- macOS: the window reopens the app bundle. The launcher of the new copy finds `relaunch.json`, removes it, and starts the background server again from its own copy.
- Linux: the window shell treats `relaunch.json` as a changed window program: it stops the server, starts the install's `bin/activate-studio`, and quits.
- The old run loop, if its server stops in the meantime and the copy at its path has no `node/bin/node`, stops instead of restarting.
- The new version removes `relaunch.json` when it starts.

## Publishing a Preview release