# Running on a Mac

There are two ways to run the Studio on a Mac: the app, which carries
everything it needs, and a clone of this repository. The app is the short
path; the clone is for working on the Studio itself.

## The app (Apple silicon)

*Install:* in Terminal,

```
curl -fsSL https://github.com/parallelworks/activate-studio/releases/download/macos/install.sh | bash
```

This puts `ACTIVATE Studio.app` in `~/Applications`, without
administrator rights, and opens it. The alternative is the disk image,
`activate-studio-macos-arm64.dmg` on the
[macOS release](https://github.com/parallelworks/activate-studio/releases/tag/macos)
page, which always holds the newest app. Open it and double-click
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
menu, lists everything it removes and keeps, with "Also remove indexes,
settings and logs" ticked by default, and removes it once confirmed; then
the app quits. The same from Terminal:

```
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --stop
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --uninstall [--purge]
"$HOME/Applications/ACTIVATE Studio.app/Contents/MacOS/ACTIVATE Studio" --uninstall --dry-run [--purge]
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
window asks for the status. The footer's version line says update
available, and its Build panel and Settings, General, Updates show the
newest release, with the changes in every version newer than the one
running (the panel's What's new), and Update now. The page reads the status
every two minutes and when its window is shown, so a version the server
found appears within seconds of opening the window. Check for Updates in
the app menu, Check now in the footer's Build panel and check for updates
beside the footer's version all check at once. It takes the newest release that carries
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
the server restarts on the new version while the window reloads; the
reloaded page lists, once, what the new version changed. The window is
part of the old copy until the app opens again, so if the update changed
it (the title bar, the Dock icon), the app reopens: on its own after an
update the person started with **Update now** or **Roll back**, and from
**Reopen now** in the footer or in Settings after one installed
automatically. The updater also has LaunchServices look at the new copy
(`lsregister -f`), so Finder and the Dock show its icon.
Settings can also turn the checks off, choose the Stable or Preview channel, install a chosen version, older ones included, or install
updates automatically, which happens once an update is verified
and the Studio has had no chat answer or indexing running for ten
minutes. An app in a folder its user cannot write to, such as
`/Applications` for a standard account, reports updates without
installing them. A clone of the repository is told the newest version and
the command that updates it; a Studio that signs users in, or that the
platform deploys, does not check.