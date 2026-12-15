# The Studio on Windows, natively

*Status:* in development, with no release. The server runs natively on Windows 11 (x64) and has been tested in a virtual machine. These work there: indexing (names, documents, text, OCR and search by meaning), search by words and by meaning, background sync of new, changed, renamed, moved and deleted files, the file viewer and file operations, labels and the chat tools. The app has its own window now (`desktop/wails`, the Mac app's window built for Windows), and `deploy/windows/build_app.sh` builds it into a folder and a zip with a per-user install script. The window is built and its logic tested on Linux, and the windows-app workflow installs it on a Windows runner and uses it there as a person would; a green run of that workflow is still to come ([Testing it on Windows](#testing-it-on-windows)). What a release still needs is listed under [Still to do](#still-to-do-for-a-release); the point of this work is that Windows no longer goes through WSL.

## What it runs

- `ACTIVATE Studio.exe`, the window: `desktop/wails` cross-compiled with `GOOS=windows CGO_ENABLED=0` (Wails v2 on Windows needs no C compiler), as a GUI program (`-H=windowsgui`), with its icon, version and manifest made by go-winres. It shows the Studio in WebView2, and starts and stops the server itself.
- `studio-server.exe` and `semantic-map.exe`, cross-compiled with `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build`.
- GUFI 0.8.1, the lean build (sqlite-vec, without sqlite-lembed), built under Cygwin by [`deploy/windows/build_gufi.sh`](../deploy/windows/build_gufi.sh). It ships with every DLL its tools load, the Cygwin runtime among them, so no Cygwin needs to be installed. `getfattr` and `setfattr` come with it; they store labels as NTFS extended attributes.
- tesseract for OCR: Cygwin's `tesseract-ocr` package, with its DLLs and English from tessdata_fast ([`deploy/windows/build_ocr.sh`](../deploy/windows/build_ocr.sh)). The Mac and Linux apps build tesseract from source instead.
- ONNX Runtime 1.31.0: `onnxruntime.dll` and `onnxruntime_providers_shared.dll`, from the `Microsoft.ML.OnnxRuntime` NuGet package (`runtimes/win-x64/native`), since that release has no Windows zip. They are placed beside `studio-server.exe`. They need the Visual C++ runtime (`vc_redist.x64.exe`). Without it, search by meaning reports "The specified module could not be found". The window looks for the runtime's DLLs at each launch and, when one is missing, offers Microsoft's installer; a No is remembered (`run\vcruntime-declined`) and not asked again.
- The embedding model, the built web app and the STEP preview's modules, as in the other apps.

Like the Mac app, the Windows build carries no poppler. The PDF viewer reads PDFs in the browser, and the page-image routes report poppler missing.

## The app's folder

`deploy/windows/build_app.sh` writes `ACTIVATE Studio\`, which runs from wherever it is put:

| | |
|---|---|
| `ACTIVATE Studio.exe` | the window |
| `manifest.json` | `"server": "go"`, the version and what went in |
| `app\bin\` | `studio-server.exe`, `semantic-map.exe`, the ONNX Runtime DLLs, `remote\` (the helper sent to other systems) |
| `app\web\dist`, `app\occt`, `app\docs`, ... | as in the other apps' `app/` |
| `gufi\`, `ocr\` | from `build_gufi.sh` and `build_ocr.sh` |
| `models\minilm-l6` | the embedding model |
| `install.ps1`, `uninstall.ps1` | the per-user install |

The window finds this folder as its own (the one `ACTIVATE Studio.exe` is in, when it holds `app\bin\studio-server.exe`), or as `STUDIO_TREE`. The tree has no run script, since Windows has no bash: the window does what `studio-run.sh` does on Linux and macOS (`desktop/wails/payload.go`). Before each start of the server it reads `studio.env`, and it gives the server the same environment: `KB_ROOT` (by default `ACTIVATE Studio` in the Documents folder, which on Windows may be in OneDrive), `INDEX_BASE`, the tree's GUFI, its tesseract first on `PATH` with `TESSDATA_PREFIX`, the ONNX runtime, the STEP preview's modules and the semantic map named, and `STUDIO_NODE=off`. Windows' environment names match whatever their case, so the inherited `Path` becomes the one `PATH`, the name the server reads when it puts GUFI's `bin` first on the PATH of GUFI's programs (a `Path` left beside it would win, and `gufi\extras\sh.exe`, which `gufi_vt` runs, would not find the Cygwin DLLs in `gufi\bin`). The server reads the embedding model from `INDEX_BASE\models\minilm-l6`. Linux and macOS link it there; on Windows a link needs Developer Mode or an administrator, so the window copies it there (23 MB), and copies it again when the app's model changes. A copy it made carries `.from-app`; a folder without that mark is left alone. As the run script does, it keeps one previous server log (`logs\studio.log.1`, past 10 MB).

## The window

Run `ACTIVATE Studio.exe` (or the Start menu entry `install.ps1` makes). The data folder is `%LOCALAPPDATA%\ACTIVATE Studio` (`studio.env`, `index`, `logs`, `run`, and `webview`, WebView2's own data). It is the same window as on Linux and macOS, with these Windows parts:

| | Mac app | Windows app |
| --- | --- | --- |
| The server | a LaunchAgent or a run loop of its own, kept running when the window closes | a child of the window, in a Job Object: it ends with the window, and with the window's process if that is killed. It is ended at once, since a Windows program without a console has no TERM to receive |
| Starting and failure pages, Try Again, Open Logs | yes | yes (Open Logs opens Explorer) |
| Restart after a setting changes (exit 75), following a new port | yes | yes |
| Menus | app menu, Edit, View, Window | a menu bar: File (Run Setup…, Exit Alt+F4), View (Reload Ctrl+R, Actual Size Ctrl+0, Zoom In Ctrl+=, Zoom Out Ctrl+-, Full Screen F11), Help (Check for Updates…, About ACTIVATE Studio). Not here: Stop Background Server (closing the window stops the server), Uninstall (Settings, Apps does it), Hide and Show All, and an Edit menu (the web view takes Ctrl+C, Ctrl+V and the rest) |
| Zoom | `WKWebView.pageZoom`, 50% to 300% in steps, kept in `run\window-zoom` | the WebView2 controller's zoom factor, the same steps, kept in the same file. The window opens at it (Wails' `ZoomFactor` option). Wails v2 has no call to change it afterwards, so the shell reaches the web view Wails made (`desktop/wails/zoom_windows.go`, which names the Wails v2.17.1 fields it relies on). Ctrl+=, Ctrl+- and Ctrl+0 are the page's (`shell/shim.js`), as on Linux, since Wails' Windows menus cannot hold = or - as a shortcut; the menu items show the keys |
| Check for Updates | checks and installs | checks and reports the newest release, but cannot install it: the server has no Windows updater, and it takes the Windows app for a clone of the repository, so Settings, Updates offers a clone's `git pull` command |
| Folder chooser | the Mac's | Windows' own, with the focus guard (`focusguard_windows.go`) |
| Downloads | Downloads, shown in the Finder | the Downloads known folder, shown selected in Explorer |
| One window per data folder | yes | yes: a second launch brings the first forward (a lock and a Unix-domain socket, which Windows 10 1803 and later have); a lock left by a window that just ended is waited out. Without the socket (Windows Server 2016) the lock still keeps one window, and a second launch says the first did not answer |
| A startup failure | in the launcher's output | in a message box, since the window has no console |
| Title bar | in the page's color | in the page's color on Windows 11 (DWM's caption color, `titlebar_windows.go`), the caption text light or dark to suit it and dimmed when the window is not active. Windows 10 has no caption color, so there the caption is dark on a dark page and Windows' own on a light one; with a high contrast theme it is Windows' own. The menu bar keeps Windows' colors |
| Window size and place remembered | yes | yes: the size, place and maximized state the window closed with, in `run\window-place`, restored on the next launch where it still fits the screen (`window_windows.go`); a window closed in full screen keeps the place it had before |
| Microphone for dictation | asked once, the Studio's page only | allowed, as Windows' own privacy settings allow it; the camera, location, notifications and sensors are refused (Wails grants every permission to every page, so the shell sets its own) |
| Pop-up windows for Studio pages | a window of their own | WebView2's own pop-up window |
| System proxy | read from System Settings | read from Internet Options (the user's, or the machine's where policy says so) and passed to the server as `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` with its exceptions, unless `studio.env` sets a proxy. An automatic configuration (PAC) file is not followed and is named in `logs\studio.log`, as on a Mac |
| Updates, reopen after an update, rollback | yes | not yet (no Windows updater) |
| Terminal, This computer | the login shell on a PTY | PowerShell (PowerShell 7 where it is installed, else Windows PowerShell; `SHELL` naming a program wins) on a pseudo console (ConPTY, Windows 10 1809 and later) |
| Index log, Show in Finder | the Finder | Show in Explorer: the logs folder, the log selected |
| File previews of Office documents | LibreOffice in Applications | LibreOffice where its installer puts it (Program Files, or the user's own programs) or on the PATH; Settings, Indexing offers `winget` to install it |

Starting the server has a budget rather than a deadline to beat. On a virtual machine under TCG (the one this is tested in), a launch that answered `/api/version` in 21 s passed; launches that had bound the port at 73 s and 95 s were killed by the old 90 s deadline before they answered, where a desktop takes about a second. Each launch now gets five minutes, and if it does not answer it is started once more the same way, in its own Job Object, with a line for each attempt in `logs\studio.log`. A single health request waits 10 s instead of 2, so a first answer that a slow machine delays is not abandoned. The server stays on loopback: the window sets `HOST=127.0.0.1` for it after `studio.env` is applied and deliberately does not take `HOST` from the file, as on Linux and macOS, so no setting opens it to the network.

## Building it

GUFI and tesseract are built on Windows, in Cygwin, with the packages listed in `build_gufi.sh` plus `tesseract-ocr`:

```
deploy/windows/build_gufi.sh    # deploy/windows/out/gufi
deploy/windows/build_ocr.sh     # deploy/windows/out/ocr
```

The app is built on Linux or macOS (Go, Python 3, curl, git and pnpm), from those two folders:

```
GUFI_DIR=path/to/out/gufi OCR_DIR=path/to/out/ocr deploy/windows/build_app.sh
```

(`GUFI_ZIP` and `OCR_ZIP` take zips holding `gufi/` and `ocr/` instead; without OCR the app has none.) It writes `deploy/windows/out/ACTIVATE Studio` and `activate-studio-windows-x64.zip` with its `.sha256`, and checks the folder with `deploy/windows/check_app.sh`: the files the window and the server look for, and, with `pe_check.go`, that every DLL a program or DLL in it imports is in its folder, from Windows, or the Visual C++ runtime, and that only the window is a GUI program.

## Installing it

Unpack the zip, then in PowerShell:

```
powershell -ExecutionPolicy Bypass -File "ACTIVATE Studio\install.ps1"
```

This copies the folder to `%LOCALAPPDATA%\Programs\ACTIVATE Studio` without administrator rights, clears the downloaded files' mark of the web, adds a Start menu shortcut and an entry in Settings, Apps, Installed apps, warns when WebView2 or the Visual C++ runtime is missing, and opens the app. `-Dest` installs elsewhere and `-NoLaunch` does not open it; installing to another `-Dest` moves the shortcut and the Settings entry to that copy and leaves the first folder in place, even while its window runs, since only a program running from the folder being installed to holds its files. Uninstalling from Settings, or `uninstall.ps1 [-Purge]`, removes the app, its shortcut and its entry; `-Purge` also removes `%LOCALAPPDATA%\ACTIVATE Studio`. The documents folder is never removed. The program is not code-signed, so SmartScreen may warn the first time.

The server alone still runs without the window from a folder laid out by hand, with [`deploy/windows/run.ps1`](../deploy/windows/run.ps1).

## Testing it on Windows

The windows-app workflow (`.github/workflows/windows-app.yml`) runs on pull requests that change `deploy/windows`, `deploy/common` (the build scripts it shares), `desktop/wails` or `server-go`, as mac-app does for the Mac app. On `windows-2025` runners (Windows Server 2025, which shares Windows 11 24H2's code) it builds GUFI and tesseract in Cygwin and runs the window's Go tests; on Linux it builds the app with `build_app.sh`; then a Windows runner installs and uses the zip with [`deploy/windows/test_install.ps1`](../deploy/windows/test_install.ps1), in Windows PowerShell 5.1. That script is the counterpart of the Linux packages' `desktop/linux/test_install.sh` and the Mac's `check_app.sh --launch`, with the same `ok`, `FAIL` and `note` lines:

- the zip, marked as downloaded, unpacked into a folder with a space, and `install.ps1` run as above: the install's folder, shortcut, Settings entry and version, the mark of the web cleared, nothing outside the user;
- the launch `install.ps1` makes runs the window's self test (`desktop/wails/selftest.go`, which the Linux test drives too): the Studio draws in WebView2, the folder chooser's bridge answers, an index build and a search, a relaunch, a port changed in Settings and followed;
- opened from the Start menu and held open: the server a child of the window, in its Job Object, listening on 127.0.0.1 only; through the page, search by meaning, OCR, a library added and searched, a Query across both; the menu bar's items, View's zoom (the page lays out at 125%) and the zoom kept for the next launch; a second launch bringing the minimized window back; `install.ps1` and `uninstall.ps1` refusing while it runs, and while a program started by hand from the folder runs (a copy of `ping.exe` stands in); closing the window and killing it each ending the server and freeing its port;
- what the Mac app does too: the caption in the light and dark page's colors (read from the screen), a command typed into Terminal, This computer from the page and its output back, the index log shown in Explorer, notifications and location refused and the microphone not, the size and place the window closed with and a maximized window kept across launches, and the system proxy set in Internet Options reaching the server (its log line, its exceptions, the PAC file named, an update check arriving at the proxy);
- the Visual C++ check: what it finds on the runner (which has the runtime), and its offer, declined and remembered, when told to look for a DLL no Windows has (`STUDIO_SHELL_TEST_VCRUNTIME`, read only in the self test);
- uninstall as Settings runs it: the app, shortcut and entry gone, the index, settings, logs and documents kept.

The script runs as one user and cannot start a process as another, so one case is checked by hand rather than there: with another user's `ACTIVATE Studio.exe` running (their copy, whose path this user cannot read), `install.ps1` and `uninstall.ps1` must pass over it as not this copy's process and carry on, not stop with "Access is denied". It is on the list under [Still to do](#still-to-do-for-a-release).

The screenshots of the window are in the run's `windows-window-shots` artifact, and the log and the window's reports in `windows-install-log`. The script runs the same way by hand on a Windows 10 or 11 PC, from the zip, as the user who would install the app:

```
powershell -ExecutionPolicy Bypass -File test_install.ps1 -Zip activate-studio-windows-x64.zip
```

It refuses to run where the app is installed for that user or is running, or where the data folder it would use exists (`-DataDir` names a new one), and removes what it made when it ends (`-Keep` leaves it). [`deploy/windows/lint.ps1`](../deploy/windows/lint.ps1) parses the PowerShell scripts, checks that they are ASCII (Windows PowerShell reads a script without a byte order mark in the computer's code page) and runs PSScriptAnalyzer.

## What Windows changes

These hold for every change to the server:

- **Paths GUFI sees use forward slashes.** GUFI built under Cygwin splits paths on `/` only. Given `C:\kb`, `gufi_dir2index` named the tree it wrote `C:\kb` instead of `kb`. A path passed to a GUFI tool goes through `filepath.ToSlash`.
- **Paths the API returns use forward slashes.** `filepath.Rel` and `filepath.Join` give backslashes on Windows. A relative path that reaches a client, a cache key or a comparison with a GUFI row goes through `filepath.ToSlash`.
- **Tools are `.exe` files.** Check for a tool with `config.HasTool`, not by looking for a file with the bare name. The window looks for its server the same way (`programFile`).
- **A file's inode is its NTFS file index.** `os.Stat` does not read it on Windows, but GUFI records it (Cygwin reports it as the inode), and the words rows must match it. `kb.FileIndex` reads it.
- **An argument to a GUFI tool is cut at about 8 KB.** A Windows program passes each argument to a program built under Cygwin only up to about 8,190 characters. A Cygwin parent has no such limit, and a Mac allows far more. A query vector is 3,072 hex digits, so the one-pass walk writes each vector once, however many model patterns share it.
- **The payload's `cygwin1.dll` is its own.** Run the payload's tools from PowerShell or the server, not from a Cygwin shell, where a second `cygwin1.dll` makes them fail to start (exit 127).

## Still to do for a release

- A green windows-app run, and `test_install.ps1` by hand on a Windows 10 and a Windows 11 PC (a laptop's scaled display, a Documents folder in OneDrive, SmartScreen on the first launch of a downloaded copy).
- The multi-user case by hand, which the test cannot stage: with another user's `ACTIVATE Studio.exe` running, `install.ps1` and `uninstall.ps1` must pass over it as not this copy's process and carry on, not stop with "Access is denied".
- An installer program (MSI or similar) and the updater, with a release job in windows-app that signs the programs and publishes the zip. Until the updater, the server's update status should name the Windows app as such rather than as a clone (`internal/updates`, `refusal`).
- Tesseract built from the pinned sources as on the other platforms, and the Cygwin DLLs' license texts in full.
- The chat's text search without GUFI (`GrepFallback`) runs `grep`, which Windows does not have.
