# Running on a Mac

There are two ways to run the Studio on a Mac: the app, which carries
everything it needs, and a clone of this repository. The app is the short
path; the clone is for working on the Studio itself.

## The app (Apple silicon or Intel)

*Install:* in Terminal,

```
curl -fsSL https://github.com/parallelworks/activate-studio/releases/download/macos/install.sh | bash
```

This puts `ACTIVATE Studio.app` in `~/Applications`, without
administrator rights, and opens it; it takes the build for the Mac's
processor. The alternative is the disk image on the
[macOS release](https://github.com/parallelworks/activate-studio/releases/tag/macos)
page, which always holds the newest app: `activate-studio-macos-arm64.dmg`
for Apple silicon, `activate-studio-macos-x86_64.dmg` for Intel. Open it and double-click
ACTIVATE Studio, then choose Install: the app copies itself to
Applications in your home folder (`~/Applications`, created if missing)
and opens from there, with no administrator rights needed, and it updates
itself there. If a copy is there already, it asks before replacing it;
the index, settings and libraries are kept. The disk image holds the app
and a short note on installing it, with no link to `/Applications`: the
app is per user, since its data, server and LaunchAgent are the person's
own.

An administrator who prefers `/Applications` can drag the app there
instead. That copy updates itself only for users who can write to
`/Applications`.

From a terminal, `--install` does the same install without asking, into
`~/Applications` or a folder named after it, replacing a copy there, and
does not open the app:

```
"/Volumes/ACTIVATE Studio/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --install [FOLDER]
```

*First open:* the app starts the Studio's server in the background and
shows the Studio in its own window, with its own Dock icon and menus; no
browser is involved. Links to other sites open in the default browser,
downloads go to Downloads, and quitting leaves the server running so the
next open is immediate (the app menu's Stop Background Server stops it).
The window's title bar takes the color an installed web app's title bar
takes: the classification banner's when one is set, otherwise the page's
ground in its light or dark theme, following changes while the app is
open; the title and window controls switch to light or dark to read on
it. The app menu's About ACTIVATE Studio shows the version and that the
app is built and maintained by Parallel Works.
The app menu's Run Setup… opens the setup again, and in setup the folder
step uses the Mac's own folder chooser. macOS reports a new background
item, and may ask once whether the Studio
can use the Documents folder. An app built on Linux has no native window
(it is compiled on a Mac): it opens the Studio in an app window in Google
Chrome or Microsoft Edge, or a tab in the default browser, where Safari's
File, Add to Dock makes it an app.

*What runs:* the server listens on 127.0.0.1, port 4180, so nothing
outside the Mac can reach it. Its MCP endpoint is on the same port
(`http://127.0.0.1:4180/api/mcp`). Settings, General, Server changes the
port: the new one is saved to `studio.env`, the server restarts on it, and
the window follows. MCP clients set up with the old address need the new
one, and what the window remembers for itself (the theme chosen there,
open panels) starts over, since a new port is a new address. A `PORT`
written into `studio.env` by hand takes effect the next time the app is
opened, which restarts a server still on the old port. The server takes the PATH your login shell sets
(`$SHELL -ilc`, given five seconds), so programs you run by name in Terminal, the pw CLI among them, are
found by the app too. A LaunchAgent keeps it running and starts it
at login; it restarts on its own when a setting needs a restart, and after
a crash. On a managed Mac where `~/Library/LaunchAgents` is read-only, or
where launchctl refuses the agent, the app starts the server itself, as a
process of your own in a session of its own, and records it in
`server.pid` in the data folder; `logs/agent.log` says which way it
started. That server keeps running when the window closes and restarts the
same way, with one difference: it starts when the app is opened, not at
login. Neither way needs administrator rights. The app carries the Go
server, GUFI, tesseract for OCR, the ONNX runtime and the embedding model,
so nothing else needs installing; it has no Node and no Python (the app of
v1.188 and earlier carried both, see [The Go version's
window](#the-go-versions-window-wails)). No Parallel Works
account is needed; where the `pw` CLI is installed and signed in, the
platform features work too.

*Where things live:*

| | |
|---|---|
| Documents | `~/Documents/ACTIVATE Studio`, until another folder is chosen |
| Index and logs | `~/Library/Application Support/ACTIVATE Studio/index` and `logs`; Settings, Indexing, Storage and logs can keep the index elsewhere, such as on another disk |
| Index log | `~/Library/Application Support/ACTIVATE Studio/logs/indexing.log`, also shown by View log at the bottom of the navigation and in Settings, Indexing, Libraries |
| Settings | `~/Library/Application Support/ACTIVATE Studio/studio.env`: `KEY='value'` lines read before each start, such as `PORT='4180'` or a model endpoint (`OPENAI_BASE_URL`, `OPENAI_API_KEY`) |

*What it reads:* PDFs and Word, PowerPoint and Excel files are read out
of the box by the Go server's own readers (downmark for PDFs and Office
files, and readers for `.xls` and `.ppt`), and the ONNX runtime in the app
runs the embedding model, so poppler is not needed. In the app of v1.188
and earlier, Node ran downmark and the app's Python carried pypdf, xlrd,
olefile, onnxruntime, tokenizers and numpy for the same jobs. OpenDocument files are read
with the standard library. LibreOffice, when it is installed in
Applications, renders previews of Office documents and reads any file the
built-in readers cannot; the app does not include it. Text in images
and on scanned PDF pages is read by tesseract, which comes with the app
with its English model (see [OCR in the app](#ocr-in-the-app)); downmark
hands it each scanned page, so this needs no poppler either. Images are
also described by a vision model when AI features are on and one is
chosen under Settings, General, AI features.
Settings, Indexing, Building lists what this Mac reads and what is found by
name only.

*Indexing:* the first build makes every file searchable by name within
seconds, then reads documents, images and text, then makes the embeddings
for search by meaning, each phase with its own count at the bottom of the
navigation, in Settings, Indexing, Libraries and on Stats. Each phase uses one thread
per processor core unless Settings, Indexing, Building says otherwise. A build can be
stopped and resumed with Update index; the cached text and embeddings are
kept, so it continues rather than starting over, and so does choosing a
folder that was indexed before.

*Stop or uninstall:* Stop Background Server, in the app menu, stops the
server until the app is next opened. Uninstall ACTIVATE Studio…, in the same
menu, lists what it removes, and what it also removes with the data, and
offers three buttons. **Uninstall** removes the app and its background
server and keeps your indexes, settings and logs (`--uninstall`).
**Uninstall and Delete Data** removes those too (`--uninstall --purge`).
**Cancel**, the default, changes nothing. After an uninstall the app quits.
The same from Terminal:

```
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --stop
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --uninstall [--purge]
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --uninstall --dry-run [--purge]
```

*A server that was killed:* macOS does not end a program when the program
that started it dies, as Linux does. Each program the index starts carries
the Studio's data folder and its server in its environment, and so does
what it starts. At its next start, before it takes the index lock, the
Studio ends those of its own data folder whose server is no longer
running, with their process groups where the group's leader is one of
them: TERM, then KILL a second later. It never ends those of another data
folder (a Preview beside a Stable), of a server still running, or of
another account, and a server it cannot read counts as running. At its
stop, after the index's wait, it also ends its own whose parent is gone,
such as the helpers of an extraction pass that was killed. The log has
one line with their names and count.

The same command opens piko in Terminal on the Studio's chats, as `activate-studio piko` does on Linux (see LINUX-APP.md, Use): with `-r ID` one chat, by the chat's ID or piko's session ID, without it the list of chats to resume, and the rest of the line goes to piko. The Studio need not be open. The line it prints after piko, to open a chat again, names the command by this full path, and so does **Continue in a terminal**, the arrow beside a chat's terminal button. In the app's window, **Open in a terminal** opens it in Terminal: the window writes a `.command` file, holding the app's command and the chat's id only, in a new folder only you can read, and opens it with `open -a Terminal`. The file removes its folder as it starts. No permission prompt is shown, as AppleScript would need.

```
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" piko [-r ID]
```

`--uninstall` removes the background server (its LaunchAgent, or the server
the app started itself), the app and the copies of it kept for updates. An
agent file in a read-only `~/Library/LaunchAgents` stays, disabled. `--purge` also removes:

- `~/Library/Application Support/ACTIVATE Studio`: the index, settings,
  logs, conversations, and the libraries built in the Studio's own folder;
- the index moved elsewhere with Settings, Indexing (`STUDIO_INDEX_DIR`):
  only what the Studio wrote there (`gufi`, `extract`, `embed-cache.db`,
  `folders`, `indexed-root` and build leftovers), and the folder itself only
  when nothing else is in it;
- the index of each library built from a folder on this computer into a
  folder chosen for it: the index and its `.studio-index.json` manifest,
  and the folder only when nothing else is in it (a folder without the
  manifest is left alone);
- the window's own data: `~/Library/WebKit`, `~/Library/Caches`,
  `~/Library/HTTPStorages`, `~/Library/Saved Application State` and
  `~/Library/Preferences` entries for `com.parallelworks.activate-studio`.

`--dry-run` removes nothing and prints the plan, one `kind<TAB>path` line
each: `server`, `app`, `update-copy`, `data`, `index`, `library-index`,
`window-data`, and `keep-data` and `keep-documents` for what stays. The
Uninstall dialog shows this list, so it and the removal always agree. The
documents folder is never removed, and neither are indexes on other
machines.

*Updates:* the app checks this repository's releases a minute after it
starts, then once 15 minutes have passed by the clock, which counts time
the Mac was asleep; the server looks every two minutes, and when the
window asks for the status. Check for Updates in the app menu checks at
once. It takes the newest release that carries
the signed app. Not every release does: the macOS build runs only for the
releases it is asked for, so the app skips the others and What's new lists
their changes with the next one it can install. While a release published
in the last two hours has no app yet, it checks again after 5 minutes. The download
goes to `~/Library/Application Support/ACTIVATE Studio/updates` and is
installed only if the release's manifest is signed by the release key
(the app carries its public half, `Contents/Resources/update-signing.pub`),
names this app's archive and a newer version than the one running, and
matches the download's size and SHA-256. The new copy then takes the app's place, the old one is
kept beside it as `.ACTIVATE Studio.app.previous` (hidden in Finder) until
the new version has started cleanly and the old window has closed, and
the server restarts on the new version while the window reloads. The window is
part of the old copy until the app opens again, so if the update changed
it (the title bar, the Dock icon), the app reopens: on its own after an
update the person started with **Update now** or **Roll back**, and from
**Reopen now** in the footer or in Settings after one installed
automatically. The updater also has LaunchServices look at the new copy
(`lsregister -f`), so Finder and the Dock show its icon. An app in a folder
its user cannot write to, such as `/Applications` for a standard account,
reports updates without installing them. What the footer and Settings,
General, Updates show is in the user guide's Updates part ([`HELP.md`](HELP.md)),
and channels, installing a chosen version, the automatic install and which
versions install are in [`UPDATES.md`](UPDATES.md).

*Networks that inspect HTTPS, and proxies:* the server trusts the
certificate authorities macOS trusts (in Keychain Access, including one an
administrator or the Mac's management installed) as well as the list of
authorities the server carries (Mozilla's, from Go's `x509roots` bundle), so the update check, model providers and the platform work on a
network that inspects HTTPS with its own authority. Without that authority
installed, they report a certificate this computer does not trust, instead
of being offline. The server uses the proxy in System Settings, Network,
Proxies (the web and secure web proxies, and their exceptions), read each
time it starts; a proxy set by an automatic configuration (PAC) file is not
followed, and the log says so. To set a proxy for the Studio alone, put
`HTTPS_PROXY='http://host:port'` (with `user:password@` before the host if
the proxy asks for a sign-in) and, if needed, `NO_PROXY` in `studio.env`.
`STUDIO_SYSTEM_CA=0` there trusts the server's own list alone.

*Rolling back:* Settings, General, Updates offers Roll back, which
downloads the version installed before again and installs it. A new
version that stops three times within two minutes of being installed is
replaced by the copy kept beside it without asking. Both are in
[`UPDATES.md`](UPDATES.md#the-copy-kept-beside-the-app-and-roll-back), and
the state snapshot taken before every change of version is in its
[State](UPDATES.md#state) part.

*Publishing an update:* a release carries, for each architecture, the
`activate-studio-macos-<arch>.tar.gz` that `build_app.sh` writes (`arm64`,
`x86_64`), and the `.manifest.json` and `.manifest.json.sig` that
`deploy/mac/sign_release.sh activate-studio-macos-<arch>.tar.gz` writes
beside it. An installed app updates from the archive for its own
architecture. The script reads the private key from
`STUDIO_UPDATE_SIGNING_KEY` (the PEM text, as the repository secret of
that name holds it) or from the file `STUDIO_UPDATE_SIGNING_KEY_FILE`,
refuses a key that does not match `update-signing.pub`, takes the version
from the app in the archive, and needs OpenSSL 3 (`brew install openssl@3`
on a Mac).

*Signed and notarized:* a release built while the repository has the
Developer ID signing secrets (see [CONTRIBUTING.md](../CONTRIBUTING.md))
carries an app and disk image signed with Parallel Works' Developer ID
certificate and notarized by Apple, with the ticket stapled to both. It
opens from a browser download or the disk image with only macOS's usual
question about an app from the internet, and every program in it runs
under the hardened runtime.

*Opening an app signed ad hoc:* a build without those secrets, such as a
fork's or a release made before they were set, is signed ad hoc. The curl
installer does not meet this, since a download made with curl carries no
quarantine flag. An app downloaded with a browser, including from the disk
image, is blocked the first time: on macOS 15 and later, open System
Settings, Privacy & Security, and click Open Anyway; on earlier versions,
Control-click the app and choose Open. Releases up to v1.144 lack the
bundle's own signature, so macOS reports them as damaged instead and
offers no Open Anyway; clearing the flag in Terminal opens those, and
works for any release:

```
xattr -dr com.apple.quarantine "$HOME/Applications/ACTIVATE Studio.app"
```

*Requirements:* a Mac with Apple silicon or an Intel processor, and the
macOS release the app declares as its minimum, which its bundled GUFI sets: macOS 14 with GUFI
built by `deploy/mac/build_gufi.sh`, macOS 27 with GUFI's own package (see
[GUFI in the app](#gufi-in-the-app)).

*Building the app:* `deploy/mac/build_app.sh` writes the Go version by
default (`STUDIO_SERVER=go-only`, with the Wails window, which builds only
on a Mac); `STUDIO_SERVER=node` writes the app of v1.188 and earlier (Node,
Python and the Swift window, on macOS or Linux, Apple silicon only). It
builds for the Mac it runs on, or for `MACOS_ARCH` (`arm64` or `x86_64`).
The Intel app is the Go version, takes the GUFI archive from
`GUFI_TARBALL` (`deploy/mac/build_gufi.sh` on an Intel Mac, or
`GUFI_LEMBED=0` for the lean build) and ONNX Runtime 1.23.2, the last
onnxruntime with Intel macOS wheels (`macos-x86_64` in
`indexer/embed_deps.json`). It writes the app, `activate-studio-macos-<arch>.tar.gz` with its `.sha256`,
`install.sh`, and on a Mac the disk image to `deploy/mac/out`. On a Mac
it also builds tesseract with `deploy/mac/build_ocr.sh`, once per version
of that script; elsewhere, `OCR_TARBALL` gives it that archive, and without
one the app has no OCR. It checks
the app with `deploy/mac/check_app.sh`, which on a Mac also runs it with
`--run`. `install.sh` installs from a local archive too:
`bash install.sh path/to/activate-studio-macos-<arch>.tar.gz`. The app's
icon is `deploy/mac/AppIcon-1024.png`, drawn from `deploy/mac/AppIcon.svg`
on Apple's icon grid; the disk image's volume shows it too. The web icons
come from `web/icons/`.

*Signing and notarizing:* on a Mac, `deploy/mac/sign_app.sh APP IDENTITY
[KEYCHAIN]` signs every program and library in the app, then the bundle,
with the hardened runtime, a secure timestamp, and the entitlements in
`deploy/mac/entitlements` (`server.plist` for the Go server, whose STEP
preview runs WebAssembly compiled in memory; `app.plist`, the microphone for
the window's dictation and voice conversations; `node.plist`, Node's JIT, in a Node build). A file whose
signing fails because Apple's timestamp service did not answer is signed
again after 15, 30 and 60 s (`codesign_retry.sh`); any other failure stops
it at once. `deploy/mac/make_dmg.sh APP OUT.dmg` makes the disk image;
`deploy/mac/notarize.sh APP DMG` signs the image, notarizes it with an
App Store Connect API key, staples the ticket to the image and the app,
and checks both with Gatekeeper. `deploy/mac/keychain.sh` keeps the
certificate in a keychain of its own. The release workflow runs these in
that order, then packs the archive from the stapled app.

## The Go version's window (Wails)

The Go version (`STUDIO_SERVER=go-only`, the default of `deploy/mac/build_app.sh`, which then defaults to `MAC_SHELL=wails`) is the app releases ship. It replaces the Swift window (`deploy/mac/shell/StudioShell.swift`) with `desktop/wails`, built for macOS with `-tags desktop,production` into `Contents/MacOS/ACTIVATE Studio`. Like the Swift window it does not supervise the server: it runs `Resources/launcher.sh` with `STUDIO_NO_BROWSER=1`, reads the address the launcher prints, and leaves the server running when the window closes. The launcher restarts a server whose `builtAt` differs from its own copy, so the first start after the update to the Go version stops the Node server the LaunchAgent ran and starts the Go one.

| Swift window | Wails window |
| --- | --- |
| Runs `launcher.sh`, opens the address it prints, keeps the server on close | Same (`launcher_darwin.go`) |
| Starting and failure pages, Try Again | Same (the shell's start page), plus the server log's end |
| Open Logs on the failure page | Same |
| About, Check for Updates, Run Setup, Stop Background Server | Same menu items |
| Uninstall, with the dry-run plan and the keep-data choice | Same (`launcher.sh --uninstall --dry-run`, then the chosen run) |
| Hide, Hide Others, Show All, Quit; Edit menu; Minimize, Zoom, Close | Same |
| Reload, Actual Size, Zoom In, Zoom Out, Enter Full Screen | Same: the zoom is the web view's own page zoom (`WKWebView.pageZoom`, `desktop/wails/zoom.go`), in steps from 50% to 300%, kept in `run/window-zoom` in the data folder for the next launch. v1.190 and v1.191 zoomed with CSS zoom on the page's body, which in WebKit opened menus away from their buttons and made dragged edges run ahead of the pointer |
| Folder chooser, file open panel, alert and confirm dialogs | Same (the shell's bridge) |
| Downloads to ~/Downloads, revealed in Finder | Same |
| Reopen after an update that changed the window | Same: the bundle is opened again after this process ends |
| Title bar in the page's color, light or dark ink | No title bar of its own: the page runs to the window's top edge, and the title bar is a unified toolbar row 52px tall (`TitleBarHiddenInset`, set to the unified style in `macwindow_darwin.go`) with the window controls centered in it. The shell sets `html.shell-inset`, `--shell-top` (the row's height) and `--shell-controls` (how far in the controls reach) (`shell/shim.js`, `titlebar_darwin.go`). Each column's first row is that row (`web/src/styles.css`): the sidebar's holds the controls and, at its right end, the collapse button, with the brand row under it; the page's heading, the library rail's head and the status panel's head are the row's height. The collapsed sidebar is as wide as the controls and keeps their row empty. With a classification banner the window drops its toolbar row, so the controls sit at a plain title bar's height (28px), and the banner is that strip with the controls over its left end. The page marks the banner on its html element (`data-banner`), the shim calls `SetCompactTitle`, and the switch happens live when the banner is turned on or off in Settings; the layout is kept in `run/compact-title` in the data folder, so the next launch opens in it. A press on an empty part of the row drags the window and a double click zooms it; a button, field, link or anything with a pointer cursor does not. `deploy/mac/window_shots.sh` takes screenshots of the window on a Mac (the `hardened` job uploads them as `window-shots`) |
| Microphone permission for dictation and voice conversations | Same: granted to the Studio's page (127.0.0.1) after macOS asks, refused elsewhere (`macwindow_darwin.go`) |
| Window size and place remembered | Same, under the Swift window's autosave name, so they carry over from it |
| Popup windows for Studio pages | Same: a window of its own for the Studio's pages, the browser for other sites (`macwindow_darwin.go`) |
| Install offer when run from the disk image or a translocated download, asking before it replaces an installed copy | Same (`installoffer_darwin.go`, then `launcher.sh --install`); the launcher only prints how to install when the window runs it. While the installed copy's window is open, opening the image brings that window forward instead |
| Purge of the window's own web data on uninstall | Same: the frame is forgotten, and with the data the web data and preferences are cleared |

Code signing and notarization are as for the Swift window: `deploy/mac/sign_app.sh` signs every Mach-O file in the bundle (the Wails window with `app.plist`, `studio-server` with `server.plist`, `semantic-map`, the macOS `studio-remote` helper in `Resources/app/bin/remote/darwin-arm64`, the ONNX runtime library, GUFI's programs and libraries, tesseract and leptonica), then the bundle. The `mac-app` workflow's release path signs, notarizes and staples this build; on every other run its `hardened` job signs it with a throwaway identity and runs it, and `check_app.sh` then checks that every Mach-O file has the hardened runtime and the bundle's team and that `studio-server` carries its entitlement. A throwaway identity cannot show that the entitlement is enough, since macOS enforces the hardened runtime only under Apple's certificate chain; the release's own run of the signed app shows that. The releases from v1.180 on install a bundle that has `Resources/node/bin/node`, `Resources/app/server/dist/main.js` and `Resources/studio-run.sh` and the manifest's signature; the Go version carries stand-ins at the first two paths (docs/UPDATES.md, "The Go version").

## From a clone

This is the whole path from nothing installed to a working index, in the
order it is worth doing: run it first, add search once you know it works,
add a model last. Everything here is tested on every pull request by a
`macos-15` job in CI, which builds the server and web app and runs the
full suite.

### 1. Prerequisites

```
brew install node pnpm go
```

Node 26 or newer and Go 1.26 or newer. Nothing else is needed to start: `pnpm start` builds the Go server and runs it, as the app does (`pnpm start:node` runs the Node reference server).

### 2. Run it

```
git clone https://github.com/parallelworks/activate-studio
cd activate-studio
pnpm install
pnpm build
pnpm start                       # http://localhost:4080
```

With no `KB_ROOT` set, the corpus is `knowledge-base/` beside the code
and is created with a few starter folders on first start. Point it at
your own material instead with `KB_ROOT=/path/to/corpus pnpm start`.
`pnpm start` reads settings from the environment only and does not load a
`.env` file. To keep them across restarts, put `KEY='value'` lines in a
file such as `.env` (copy `.env.example`) and load it in the shell before
starting:

```
set -a; . ./.env; set +a
pnpm start
```

At this point the file tree, the viewers, document previews, grep
search, and the assistant all work. Indexed search and the query page
answer with a note that no index exists yet, which is step 3.

### 3. Add GUFI, for indexed search

The index comes from [GUFI](https://github.com/mar-file-system/GUFI),
LANL's Grand Unified File Index. Install it from GUFI itself if your
site or a package provides it; the Studio uses `GUFI_BIN` when set, and
otherwise finds `gufi_query` on `PATH` or under `/opt/gufi/bin`,
`/usr/local/bin` or `~/usr/local/bin`, which is where GUFI's macOS
package installs for all users or for one. That package's tools need
`<prefix>/lib` on `DYLD_LIBRARY_PATH`, which the Studio sets for the tools
it runs, and they load Homebrew's `libomp` and `pcre2`
(`brew install llvm pcre2`). To build GUFI from source here instead:

```
indexer/setup_gufi.sh            # Homebrew toolchain, GUFI, embedding model
KB_ROOT=/path/to/corpus indexer/reindex.sh
```

The script installs what GUFI's own macOS CI uses, which is the part
worth knowing about: Homebrew's LLVM rather than Apple's clang, since
libomp is not wired into the system toolchain, plus the GNU utilities
GUFI's scripts expect, placed ahead on `PATH` for the build only.

*The fast build:* GUFI's AI dependencies, `sqlite-vec` and
`sqlite-lembed` with llama.cpp inside it, are what semantic search needs
and are also the hard part of the build on a Mac. They are on by
default. To skip them:

```
GUFI_AI=0 indexer/setup_gufi.sh
```

That build is quick and keeps metadata, filename, and full-text search,
including text extracted from Office documents and PDFs. Only the
semantic blend is missing, and it can be added later by rebuilding.

What you get in each state:

| | Browse, view, grep, chat | Filename and full-text search, query page, statistics | Semantic search |
|---|---|---|---|
| No GUFI | yes | no | no |
| GUFI, `GUFI_AI=0` | yes | yes | no |
| GUFI with AI deps | yes | yes | yes |

*Document extraction:* Word, PowerPoint, Excel and PDF files extract to
Markdown through a bundled converter, so they need nothing extra.
`brew install tesseract` adds OCR for text in images and on scanned PDF
pages, `brew install poppler` reads the PDFs the converter cannot, and
`brew install --cask libreoffice` gives visual previews of Office files.

### 4. Point it at a model

The assistant talks to any OpenAI-compatible endpoint:

```
OPENAI_BASE_URL=http://localhost:11434/v1 OPENAI_API_KEY=ollama pnpm start
```

Ollama, llama.cpp's server, vLLM, and hosted APIs all work. The endpoint
must serve `/models` and streaming `/chat/completions`, and it must
support tool calling for the assistant to search the corpus and read
files. On the ACTIVATE platform the gateway is used automatically and
none of this is needed.

### Troubleshooting

*`gufi_query: command not found` after installing:* the Studio looks on
`PATH` and in `/opt/gufi/bin`, `/usr/local/bin` and `~/usr/local/bin`.
Set `GUFI_PREFIX` when building to choose somewhere else, and add its
`bin` to `PATH` or set `GUFI_BIN` to it.

*The GUFI build fails on OpenMP or `omp.h`:* Apple's clang is being used
instead of Homebrew's LLVM. `indexer/setup_gufi.sh` sets `CC` and `CXX`
for you; if you are building GUFI by hand, do the same.

*The GUFI build fails inside llama.cpp or sqlite-lembed:* that is the AI
dependency path. Build with `GUFI_AI=0` to get everything except
semantic search, and treat the vector build as a separate exercise.

*Searches return nothing after adding files:* the index updates when the
Studio writes a file itself, and the sync picks up material copied in from
outside within its interval (Settings, Indexing, Sync and search), or at once with sync now
at the bottom of the navigation. View log there shows what each index job
did, and which files could not be read.

*Apple silicon versus Intel:* both work. Homebrew installs to different
prefixes on each, which is why the scripts ask `brew --prefix` rather
than hardcoding paths.

## GUFI in the app

The app carries GUFI in `Contents/Resources/gufi` (`bin`, `lib`,
`licenses`), relinked so that the tools load their libraries from that
`lib` without `DYLD_LIBRARY_PATH`. `deploy/mac/build_app.sh` takes it
from one of two sources:

| Source | Set with | Oldest macOS |
|---|---|---|
| An archive from `deploy/mac/build_gufi.sh`; the app's releases use the published one | `GUFI_TARBALL=path/to/gufi-macos-<arch>.tar.gz` | its deployment target, 14 by default |
| GUFI's own macOS package, with Homebrew's `libomp` and `pcre2` bottles (when no archive is given; Apple silicon only) | `GUFI_PKG`, or the pinned download | 27 |

The app's `LSMinimumSystemVersion` is the newest macOS any bundled binary
declares, and GUFI is the one that sets it (the window is built for macOS 14).
GUFI's package is built without a deployment target, so its binaries need
the macOS release that built them. [`GUFI-MACOS.md`](GUFI-MACOS.md) covers
the published archive, how to build and check it, and how a new one is
published.

## OCR in the app

The app carries tesseract in `Contents/Resources/ocr`, built from source
by `deploy/mac/build_ocr.sh` for macOS 14 and later:

| Path | What it is |
|---|---|
| `bin/tesseract` | tesseract 5.5.3, without its training tools or legacy engine; it loads `lib/` through its run path, `@executable_path/../lib` |
| `lib/libleptonica.6.dylib` | leptonica 1.87.0, which reads PNG, JPEG, TIFF, WebP and GIF through libpng, libjpeg-turbo, libtiff, libwebp and giflib, built from their sources and linked into it; zlib is the system's |
| `share/tessdata` | `eng.traineddata` from tessdata_fast 4.1.0, and tesseract's configs |
| `licenses`, `README.txt`, `manifest.json` | the licenses, and what was built from which sources |

The run loop (`studio-run.sh`) puts `bin` first on the server's PATH and
sets `TESSDATA_PREFIX` to `share/tessdata`, unless `studio.env` sets
another. The indexer runs it on pictures (`.png`, `.jpg`, `.jpeg`, `.gif`,
`.webp`), and downmark on the pages of a scanned PDF, up to 30 pages per
document, whose images it decodes itself, so poppler is not needed. A PDF
downmark cannot convert is read with `pdftotext` where it is installed,
and otherwise with the Go server's own PDF reader. English is the
only language.

`deploy/mac/build_ocr.sh` downloads each source pinned by version and
SHA-256, builds it with Apple's compilers for `MACOSX_DEPLOYMENT_TARGET`
(14.0 by default), and stops when anything it links comes from Homebrew or
`/usr/local`, or targets a newer macOS. It checks that every file loads only
the tree's library and the system's, signs them ad hoc, and reads the text
in a sample of each image format (`deploy/mac/testdata`) before it packs
`ocr-macos-<arch>.tar.gz` (`arm64` or `x86_64`: the Mac it runs on, or
`MACOS_ARCH`, which on Apple silicon builds the Intel tree too) with its
`.sha256` and manifest. The macOS app workflow builds both apps on Apple
silicon, the Intel one with `MACOS_ARCH=x86_64`, hands the tree to
`build_app.sh` as `OCR_TARBALL`, and runs the Intel app on an Intel Mac in
its hardened and sign jobs. `check_app.sh --run` then reads each sample with the app's
tesseract, reads the scanned sample PDF through downmark, and has the
server's own index find the picture and the PDF by words only OCR could
read.
