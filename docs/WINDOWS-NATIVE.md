# The Studio on Windows, natively

This is the Windows app, published on the fixed `windows` release: download the setup exe, install it, let the app update itself, and uninstall it from Settings, Apps. The windows-app workflow installs and uses the app on Windows Server 2025 x64 (`windows-2025`, which shares Windows 11 24H2's code) and Windows 11 ARM64 (`windows-11-arm`), from the zip and from the setup exe. The server runs natively on Windows 11 (x64 and ARM64) and has been tested in a virtual machine (x64). These work there: indexing (names, documents, text, OCR and search by meaning), search by words and by meaning, background sync of new, changed, renamed, moved and deleted files, the file viewer and file operations, labels and the chat tools. The app has its own window (`desktop/wails`, the Mac app's window built for Windows), and `deploy/windows/build_app.sh` builds it into a folder and a zip with a per-user install script; `deploy/windows/build_installer.ps1` makes the setup exe. The window is built and its logic tested on Linux, and the windows-app workflow builds the app for x64 and ARM64, builds each architecture's setup exe, and installs and uses each on a Windows runner as a person would, an update from one version to the next included ([Testing it on Windows](#testing-it-on-windows)). Updates come through the app, on the Stable and Preview channels, as on macOS and Linux; the fixed `windows` release is where new installs come from. The programs are not code-signed: Windows shows its SmartScreen warning the first time a downloaded setup exe is run, and the app itself runs without one. Windows 10 22H2 is the other version the app is built for, and no Windows 10 machine or runner has run it yet; signing the programs is not done yet ([Code signing](#code-signing)). The Linux app can still run inside WSL2 instead ([`WINDOWS.md`](WINDOWS.md)).

## What it runs

- `ACTIVATE Studio.exe`, the window: `desktop/wails` cross-compiled with `GOOS=windows CGO_ENABLED=0` (Wails v2 on Windows needs no C compiler), as a GUI program (`-H=windowsgui`), with its icon, version and manifest made by go-winres. It shows the Studio in WebView2; the same program run as `ACTIVATE Studio.exe --background` keeps the server running (below).
- `studio-server.exe` and `semantic-map.exe`, cross-compiled with `GOOS=windows GOARCH=amd64` (x64) or `arm64` (ARM64), `CGO_ENABLED=0 go build`.
- GUFI 0.8.1, the lean build (sqlite-vec, without sqlite-lembed), built under Cygwin by [`deploy/windows/build_gufi.sh`](../deploy/windows/build_gufi.sh). It ships with every DLL its tools load, the Cygwin runtime among them, so no Cygwin needs to be installed. `getfattr` and `setfattr` come with it; they store labels as NTFS extended attributes. Cygwin has no ARM64 port and GUFI is a POSIX program, so the ARM64 app carries this x64 GUFI, which Windows 11 on ARM runs emulated; its `gufi\README.txt` says so.
- tesseract for OCR: MSYS2's `tesseract-ocr` package, from the CLANG64 environment on x64 and CLANGARM64 on ARM64, native on each, with its DLLs and English from tessdata_fast ([`deploy/windows/build_ocr.sh`](../deploy/windows/build_ocr.sh)). The Mac and Linux apps build tesseract from source instead.
- ONNX Runtime 1.31.0: `onnxruntime.dll` and `onnxruntime_providers_shared.dll`, from the `Microsoft.ML.OnnxRuntime` NuGet package (`runtimes/win-x64/native` or `runtimes/win-arm64/native`), since that release has no Windows zip. They are placed beside `studio-server.exe`. They need the Visual C++ runtime. Without it, search by meaning reports "The specified module could not be found". The app carries Microsoft's runtime DLLs itself (`vcdlls\`, from the Visual Studio redistributable by [`deploy/windows/build_vc.ps1`](../deploy/windows/build_vc.ps1)), so a computer without the redistributable can still load them; the build also puts them beside the window and beside `studio-server.exe`, where Windows looks first, so the zip an update installs keeps them, and the install scripts copy them to both places as well. On ARM64 that is `msvcp140.dll`, `msvcp140_1.dll` and `vcruntime140.dll`: its programs import the exception-handling runtime from `vcruntime140.dll`, and Visual Studio 2026's arm64 folder holds an x64 `vcruntime140_1.dll`, which the build drops (`Get-Machine` in `build_vc.ps1`); x64 carries all four. The window still looks for the runtime's DLLs at each launch and, when one is missing, offers Microsoft's installer; a No is remembered (`run\vcruntime-declined`) and not asked again.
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
| `vcdlls\` | the Visual C++ runtime DLLs from `build_vc.ps1`, also copied beside the window and the server, as the install scripts do |
| `models\minilm-l6` | the embedding model |
| `install.ps1`, `uninstall.ps1` | the per-user install |

The window finds this folder as its own (the one `ACTIVATE Studio.exe` is in, when it holds `app\bin\studio-server.exe`), or as `STUDIO_TREE`. The tree has no run script, since Windows has no bash: the window does what `studio-run.sh` does on Linux and macOS (`desktop/wails/supervisor.go`'s `serverEnv`; `desktop/wails/payload.go` is the fallback when the tree has no Go server to start). Before each start of the server it reads `studio.env`, and it gives the server the same environment: `KB_ROOT` (by default `ACTIVATE Studio` in the Documents folder, which on Windows may be in OneDrive), `INDEX_BASE`, the tree's GUFI (`GUFI_BIN`, `STUDIO_GUFI_PREFIX`), the tree's tesseract with `TESSDATA_PREFIX`, the STEP preview's modules, the semantic map, and `STUDIO_NODE=off` (or Node behind the server when the tree has a real one). The ONNX runtime's DLLs sit beside `studio-server.exe`. The server reads the embedding model from `INDEX_BASE\models\minilm-l6`; the window links it there (a directory junction on Windows, since a link needs Developer Mode or an administrator). As the run script does, it keeps one previous server log (`logs\studio.log.1`, past 10 MB).

## The window

Run `ACTIVATE Studio.exe` (or the Start menu entry `install.ps1` makes). The data folder is `%LOCALAPPDATA%\ACTIVATE Studio` (`studio.env`, `index`, `logs`, `run`, and `webview`, WebView2's own data). It is the same window as on Linux and macOS, with these Windows parts:

| | Mac app | Windows app |
| --- | --- | --- |
| The server | a LaunchAgent or a run loop of its own, kept running when the window closes | the background server, `ACTIVATE Studio.exe --background`, kept running when the window closes. It starts when the user signs in (a `Run` value under `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, which Task Manager's Startup apps and Settings list and can turn off; the installers write it, and so does an installed copy's window each time it opens, so an update from inside the app adds it too), or when a window opens and none runs. It runs the server in a Job Object, so the server ends with it even if it is killed, stops it by closing the pipe that is the server's stdin (the server drains and stops, given up to 30 s while its stage shows it stopping, 5 s otherwise, then the job is ended), and starts it again after exit 75 at once, and after any other exit or crash after 2 s, doubling to a minute, as the Mac's run loop does; exit 76, an update, ends it instead, so the update's helper can replace the app. A window attaches to it over a Unix-domain socket and shows its starting, failure and restart pages as before. File, Stop Background Server stops it, quits the window and removes the `Run` value until the app is opened again, as the Mac's disables its LaunchAgent; installing, updating and uninstalling stop it first, and an update starts it again with no window if none was open, as does one that fails |
| Starting and failure pages, Try Again, Open Logs | yes | yes (Open Logs opens Explorer) |
| Restart after a setting changes (exit 75), following a new port | yes | yes |
| Menus | app menu, Edit, View, Window | a menu bar: File (Run Setup…, Stop Background Server, Exit Alt+F4), View (Reload Ctrl+R, Actual Size Ctrl+0, Zoom In Ctrl+=, Zoom Out Ctrl+-, Full Screen F11), Help (Check for Updates…, About ACTIVATE Studio). Not here: Uninstall (Settings, Apps does it), Hide and Show All, and an Edit menu (the web view takes Ctrl+C, Ctrl+V and the rest) |
| Zoom | `WKWebView.pageZoom`, 50% to 300% in steps, kept in `run\window-zoom` | the WebView2 controller's zoom factor, the same steps, kept in the same file. The window opens at it (Wails' `ZoomFactor` option). Wails v2 has no call to change it afterwards, so the shell reaches the web view Wails made (`desktop/wails/zoom_windows.go`, which names the Wails v2.17.1 fields it relies on). Ctrl+=, Ctrl+- and Ctrl+0 are the page's (`shell/shim.js`), as on Linux, since Wails' Windows menus cannot hold = or - as a shortcut; the menu items show the keys |
| Check for Updates | checks and installs | checks and installs, on the Stable or Preview channel, the newest release carrying the Windows app: the release is downloaded, its signed manifest verified, the app unpacked and checked beside its folder; a helper outside it waits for the window, the background server and the server to end, moves the old folder aside, moves the new one in and opens it |
| Folder chooser | the Mac's | Windows' own, with the focus guard (`focusguard_windows.go`) |
| Downloads | Downloads, shown in the Finder | the Downloads known folder, shown selected in Explorer |
| One window per data folder | yes | yes: a second launch brings the first forward (a lock and a Unix-domain socket, which Windows 10 1803 and later have); a lock left by a window that just ended is waited out. Without the socket (Windows Server 2016) the lock still keeps one window, and a second launch says the first did not answer |
| A startup failure | in the launcher's output | in a message box, since the window has no console |
| Title bar | in the page's color | in the page's color on Windows 11 (DWM's caption color, `titlebar_windows.go`), the caption text light or dark to suit it and dimmed when the window is not active. Windows 10 has no caption color, so there the caption is dark on a dark page and Windows' own on a light one; with a high contrast theme it is Windows' own. The menu bar under it takes a dark caption's colors too (`menubar_windows.go`), and Windows' own on a light page or with a high contrast theme |
| Window size and place remembered | yes | yes: the size, place and maximized state the window closed with, in `run\window-place`, restored on the next launch where it still fits the screen (`window_windows.go`); a window closed in full screen keeps the place it had before |
| Microphone for dictation | asked once, the Studio's page only | allowed, as Windows' own privacy settings allow it, with reading the clipboard, several downloads at once and media that plays by itself; everything else is refused: the camera, location, notifications, sensors, files and folders on disk, the computer's fonts, MIDI devices and the screens' layout (Wails grants every permission to every page, so the shell sets its own) |
| Pop-up windows for Studio pages | a window of their own | a window of the app's own (`popup_windows.go`): 1100x760, a step down and right of the window, with the window's zoom, title bar color, reload and close keys (F5, Ctrl+R, Ctrl+W) and permission limits; `window.opener` works and `window.close()` closes it. Pages outside the Studio open in the browser. Only the Studio's own pages (the window's listener, `http://127.0.0.1:<its port>`) reach the shell's bridge from a pop-up: a session popped out may show a page from anywhere, which gets no bridge, and what any page posts reaches the app as text only. Pop-ups close with the window |
| System proxy | read from System Settings | read from Internet Options (the user's, or the machine's where policy says so) and passed to the server as `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY` with its exceptions, unless `studio.env` sets a proxy. "Don't use the proxy server for local addresses" (`<local>`, names without a dot), which `NO_PROXY` cannot say, reaches the server as `STUDIO_NO_PROXY_LOCAL=1`; programs the server starts see only `NO_PROXY`. A proxy that asks for a Windows sign-in (NTLM or Kerberos) cannot be used, as on a Mac. An automatic configuration (PAC) file is not followed and is named in `logs\studio.log`, as on a Mac |
| Updates, reopen after an update, rollback | yes | an update on Windows always quits the app and opens the new copy, since its folder holds the program that is running. The copy it replaced is kept for a minute and its version recorded (`updates\previous.json`), so Roll back can install it the same way |
| Terminal, This computer | the login shell on a PTY | PowerShell (PowerShell 7 where it is installed, else Windows PowerShell; `SHELL` naming a program wins) on a pseudo console (ConPTY, Windows 10 1809 and later) |
| Index log, Show in Finder | the Finder | Show in Explorer: the logs folder, the log selected |
| File previews of Office documents | LibreOffice in Applications | LibreOffice where its installer puts it (Program Files, or the user's own programs) or on the PATH; Settings, Indexing offers `winget` to install it |

Starting the server has a budget rather than a deadline to beat. On a virtual machine under TCG (the one this is tested in), a launch that answered `/api/version` in 21 s passed; launches that had bound the port at 73 s and 95 s were killed by the old 90 s deadline before they answered, where a desktop takes about a second. Each launch now gets five minutes, and if it does not answer it is started once more the same way, in its own Job Object, with a line for each attempt in `logs\studio.log`. A single health request waits 10 s instead of 2, so a first answer that a slow machine delays is not abandoned. The server stays on loopback: the window sets `HOST=127.0.0.1` for it after `studio.env` is applied and deliberately does not take `HOST` from the file, as on Linux and macOS, so no setting opens it to the network.

### Stopping, and the end of a session

The shell stops the server by closing its end of a pipe that is the server's stdin; the server was started with `STUDIO_STOP_ON_STDIN=1` and stops as it does on SIGTERM elsewhere, writing its stage, and the shell waits for it as on Linux (5 s, or 30 s while the stage shows the stop under way), then ends the Job Object. The pipe is made with handles no process can inherit, so neither WebView2's processes nor a terminal or anything else started with inheritance on holds a copy of the write end, which would keep the pipe open; Go's exec gives the server alone its copy of the read end. If the background server, or a window running its own server, is killed (Task Manager), its end of the pipe closes and the job's last handle closes with it: the job ends the server at once, as before, so a kill does not wait for the drain. An update does not depend on the server outliving its shell: the server exits by itself (exit 76), and the helper that replaces the app runs outside the job.

A sign-out, restart or shut down reaches the background server and the window through a top-level window each that is never shown (a message-only window gets no session messages), on a thread and message loop of its own. At `WM_QUERYENDSESSION` it answers yes and sets the reason Windows shows while it waits (`ShutdownBlockReasonCreate`): what the server's stop waits for, and first, in the window, that the file editor holds text not saved, which does not lengthen the wait. Only `WM_ENDSESSION` with `TRUE` starts the stop; with `FALSE` (another program cancelled the sign-out) the reason is removed and the server keeps running. The handler returns once the server has stopped or 35 s have passed, since Windows may end the process once it returns. The background server starts the stop: it owns the pipe and the job, and it asks Windows to end it before the window (`SetProcessShutdownParameters` 0x300, the window keeping the default 0x280). The window waits for the background server's connection to end and starts no background server again meanwhile. A person can still press Cancel on Windows' screen after the background server stopped its server: a window not asked yet then shows that the background server was stopped, with Try Again, and a window that was asked and still runs 10 s after its handler returned follows a background server again, starting it where it is gone. The server asks to be ended last (0x100), after its owner has stopped it. Where the window runs the server itself, the window stops it.

## Installing it

Download `ACTIVATE-Studio-Setup.exe` from the fixed `windows` release (`https://github.com/parallelworks/activate-studio/releases/download/windows/ACTIVATE-Studio-Setup.exe`), or `ACTIVATE-Studio-Setup-arm64.exe` on ARM64, and run it; a setup exe you build ([Building the installer](#building-the-installer)) installs the same way. From the zip, unpack it and then in PowerShell:

```
powershell -ExecutionPolicy Bypass -File "ACTIVATE Studio\install.ps1"
```

This copies the folder to `%LOCALAPPDATA%\Programs\ACTIVATE Studio` without administrator rights, clears the downloaded files' mark of the web, adds a Start menu shortcut and an entry in Settings, Apps, Installed apps, warns when neither a WebView2 runtime nor Microsoft Edge is available (the window renders in the runtime, or, when there is no runtime, in a runtime folder the app builds from Edge's own files, since WebView2 refuses Edge's folder in place), warns when the Visual C++ runtime is missing, and opens the app. `-Dest` installs elsewhere and `-NoLaunch` does not open it; installing to another `-Dest` moves the shortcut and the Settings entry to that copy and leaves the first folder in place, even while its window runs, since only a program running from the folder being installed to holds its files. Uninstalling from Settings, or `uninstall.ps1 [-Purge]`, removes the app, its shortcut and its entry; `-Purge` also removes `%LOCALAPPDATA%\ACTIVATE Studio`. The documents folder is never removed. The program is not code-signed, so SmartScreen may warn the first time.

The server alone still runs without the window from a folder laid out by hand, with [`deploy/windows/run.ps1`](../deploy/windows/run.ps1).

## What Windows changes

These hold for every change to the server:

- **Paths GUFI sees use forward slashes.** GUFI built under Cygwin splits paths on `/` only. Given `C:\kb`, `gufi_dir2index` named the tree it wrote `C:\kb` instead of `kb`. A path passed to a GUFI tool goes through `filepath.ToSlash`.
- **Paths the API returns use forward slashes.** `filepath.Rel` and `filepath.Join` give backslashes on Windows. A relative path that reaches a client, a cache key or a comparison with a GUFI row goes through `filepath.ToSlash`.
- **Tools are `.exe` files.** Check for a tool with `config.HasTool`, not by looking for a file with the bare name. The window looks for its server the same way (`programFile`).
- **A file's inode is its NTFS file index.** `os.Stat` does not read it on Windows, but GUFI records it (Cygwin reports it as the inode), and the words rows must match it. `kb.FileIndex` reads it.
- **An argument to a GUFI tool is cut at about 8 KB.** A Windows program passes each argument to a program built under Cygwin only up to about 8,190 characters. A Cygwin parent has no such limit, and a Mac allows far more. A query vector is 3,072 hex digits, so the one-pass walk writes each vector once, however many model patterns share it.
- **The payload's `cygwin1.dll` is its own.** Run the payload's tools from PowerShell or the server, not from a Cygwin shell, where a second `cygwin1.dll` makes them fail to start (exit 127).

## Code signing

Signing the programs: the setup exe and the app are unsigned, so SmartScreen warns when a
downloaded setup exe is run, and an administrator's software policy sees an unknown publisher. A
code-signing certificate (Azure Trusted Signing, or a certificate of the organization's) and a step
in windows-app that signs the setup exe and the app's programs would fix that; nothing in the build
or the updater depends on it.

## What has not been run, and why

- Windows 10 22H2: GitHub's Windows runners are Server 2019, 2022 and 2025, and `windows-11-arm`
  is Windows 11; there is no Windows 10 runner and no Windows 10 machine here. The app is built
  for it, and CI's Windows 11 results are what stand in for it.
- a display at 150%: Windows applies the scale at logon, and a runner's session is at 100% and
  cannot be signed out and back in mid-job. The window's fit to the working area is
  `fitscreen_windows.go`; no test exercises it (the self test leaves the window at a fixed size).
- SmartScreen on a downloaded setup exe: it needs a signed build and a session with SmartScreen,
  which runners do not have; it comes with the certificate.
- a real OneDrive sync client: CI moves the Documents known folder, which is what the app reads;
  the sync client itself is not on the runners.
- ARM64 by hand: CI installs and runs the ARM64 app and setup exe on `windows-11-arm`.
- a sign-out by a person: a runner cannot sign its own session out. CI sends the session's
  messages to the hidden window itself (`sessionend_windows_test.go`); Windows' screen that names
  the apps keeping it from signing out, the order it ends programs in, and how long it waits
  before it offers to sign out anyway are as Microsoft documents them, not measured here.

## Known differences from the Mac app

These are where the Windows app differs:

- GUFI is the x64 build on ARM64 too: Cygwin has no ARM64 port and GUFI is a POSIX program (34
  source files include POSIX headers, and its CMake asks for extended attributes). A native port
  is a change to GUFI, not to the app.
- tesseract is MSYS2's package of it, with its DLLs, rather than a build from the pinned sources
  as on macOS and Linux; its licenses ship in `ocr\licenses`, and the Cygwin runtime's LGPL 3 and
  attr's LGPL 2.1 texts in `gufi\licenses`.
- The chat's text search without GUFI (`GrepFallback`) runs `grep`, which Windows does not have.

## Building and testing

### Building it

GUFI is built on Windows in Cygwin, with the packages listed in `deploy/windows/cygwin_packages`; tesseract in MSYS2, in the CLANG64 environment for x64 or CLANGARM64 for ARM64, with the packages listed in `build_ocr.sh`; the Visual C++ runtime DLLs are copied out of Visual Studio's redistributable folder:

```
deploy/windows/build_gufi.sh                    # in Cygwin: deploy/windows/out/gufi
deploy/windows/build_ocr.sh                     # in MSYS2: deploy/windows/out/ocr
powershell -File deploy/windows/build_vc.ps1    # deploy/windows/out/vc
```

For ARM64, `build_vc.ps1 -Arch arm64` takes the ARM64 runtime. GUFI stays the x64 build, which Windows 11 on ARM runs emulated, since Cygwin has no ARM64 port.

The app is built on Linux or macOS (Go, Python 3, curl, git and pnpm), from those folders:

```
GUFI_DIR=path/to/out/gufi OCR_DIR=path/to/out/ocr VC_DIR=path/to/out/vc deploy/windows/build_app.sh
ARCH=arm64 GUFI_ZIP=path/to/gufi-windows-x64.zip OCR_ZIP=path/to/ocr-windows-arm64.zip \
  VC_ZIP=path/to/vc-windows-arm64.zip deploy/windows/build_app.sh
```

(`GUFI_ZIP`, `OCR_ZIP` and `VC_ZIP` take zips holding `gufi/`, `ocr/` and `vc/` instead; without OCR the app has none, and without the Visual C++ runtime it needs Microsoft's redistributable.) It writes `deploy/windows/out/ACTIVATE Studio` and `activate-studio-windows-x64.zip` (`arm64` with `ARCH=arm64`) with its `.sha256`, and checks the folder with `deploy/windows/check_app.sh`: the files the window and the server look for, the Visual C++ runtime DLLs, and, with `pe_check.go`, that every program and DLL is for the architecture asked for (the GUFI under an ARM64 app is x64), that every DLL a program or DLL imports is in its folder, from Windows, or the Visual C++ runtime, and that only the window is a GUI program.

### Building the installer

[`deploy/windows/build_installer.ps1`](../deploy/windows/build_installer.ps1) compiles [`deploy/windows/installer.iss`](../deploy/windows/installer.iss) with Inno Setup 7 (7.1.1 in CI) into `ACTIVATE-Studio-Setup.exe` and its `.sha256`:

```
powershell -ExecutionPolicy Bypass -File deploy/windows/build_installer.ps1 -Payload deploy/windows/out
```

`-Out` names the folder the exe goes in (default: a `setup` folder beside the payload), `-VcDlls` a folder of the Visual C++ runtime DLLs to ship with it, and `-ISCC` ISCC.exe when it is not in Inno Setup 7's usual folder. The exe's architecture comes from the payload's `manifest.json` (`windows-x64` or `windows-arm64`), so an ARM64 payload makes an ARM64 setup exe; the release job names the ARM64 one `ACTIVATE-Studio-Setup-arm64.exe`. The exe installs for the current user with no administrator rights, to the same `%LOCALAPPDATA%\Programs\ACTIVATE Studio` as `install.ps1`, with the same Start menu shortcut and a Settings, Apps entry whose uninstaller removes the app and leaves the documents and data. `/VERYSILENT` installs it without questions. It is not code-signed, so Windows shows SmartScreen's warning when it is run from a download.

### Testing it on Windows

The windows-app workflow (`.github/workflows/windows-app.yml`) runs on pull requests that change `deploy/windows`, `deploy/common` (the build scripts it shares), `desktop/wails` or `server-go`, as mac-app does for the Mac app. On `windows-2025` runners (Windows Server 2025, which shares Windows 11 24H2's code) it takes GUFI from its release (below) or builds it in Cygwin, builds tesseract in MSYS2's CLANG64 and runs the window's Go tests and the server's Windows parts (the terminal's pseudo console, Explorer, where LibreOffice is, and, as ci.yml's macOS job does, pw code's daemon sockets and the chat's relays against stand-in daemons); on `windows-11-arm` (Windows 11 on ARM) it builds tesseract in MSYS2's CLANGARM64 and copies the Visual C++ runtime DLLs out of each runner's Visual Studio; on Linux it builds the app with `build_app.sh` for x64 and ARM64; then a Windows runner of each architecture installs Inno Setup 7 (7.1.1, its SHA-256 checked), builds that architecture's setup exe with `build_installer.ps1`, and installs and uses the zip and then the exe with [`deploy/windows/test_install.ps1`](../deploy/windows/test_install.ps1), in Windows PowerShell 5.1. That script is the counterpart of the Linux packages' `desktop/linux/test_install.sh` and the Mac's `check_app.sh --launch`, with the same `ok`, `FAIL` and `note` lines:

- the zip, marked as downloaded, unpacked into a folder with a space, and `install.ps1` run as above: the install's folder, shortcut, Settings entry and version, the mark of the web cleared, nothing outside the user;
- the launch `install.ps1` makes runs the window's self test (`desktop/wails/selftest.go`, which the Linux test drives too): the Studio draws in WebView2, the folder chooser's bridge answers, an index build and a search, a relaunch, a port changed in Settings and followed;
- opened from the Start menu and held open: the server a child of the background server the window started, in its Job Object, listening on 127.0.0.1 only; through the page, search by meaning, OCR, a library added and searched, a Query across both; the menu bar's items, View's zoom (the page lays out at 125%) and the zoom kept for the next launch; a second launch bringing the minimized window back; `install.ps1` and `uninstall.ps1` refusing while it runs, and while a program started by hand from the folder runs (a copy of `ping.exe` stands in); the background server left running after the install's launch, stopped by installing again, and started at sign-in by the `Run` value; closing the window and killing it each leaving the server running and answering `/api/version`, the next window attaching to that same server, killing the background server ending the server, and File, Stop Background Server asking, then stopping both and freeing the port;
- what the Mac app does too: the caption in the light and dark page's colors (read from the screen), a command typed into Terminal, This computer from the page and its output back, the index log shown in Explorer, notifications and location refused and the microphone not, a session popped out with `window.open` opening in a window of the app's own at 1100x760 and the window's zoom (screenshot `popup.png`), closed by `window.close()`, the size and place the window closed with and a maximized window kept across launches, and the system proxy set in Internet Options reaching the server (its log line, its exceptions, the PAC file named, an update check arriving at the proxy);
- the Visual C++ check: the runtime DLLs the app carries are in its folder and beside the server, and the `msvcp140.dll` the server loads is the one from the install folder (not one Windows happens to have), so search by meaning works with them; the window's offer, declined and remembered, when told to look for a DLL no Windows has (`STUDIO_SHELL_TEST_VCRUNTIME`, read only in the self test);
- the update check, against a stand-in release server on 127.0.0.1 ([`deploy/windows/update_e2e.go`](../deploy/windows/update_e2e.go), with throwaway keys): the next version's archive is the release zip (or, installed from the setup exe, the installed folder), stamped and signed; Check for Updates finds it, Install downloads and verifies it, the window and its server quit, the helper moves the old folder aside and opens the new version, which answers `/api/version` with the new version and searches by meaning with the runtime DLLs it carries; the copy it replaced is removed once the new version has run a minute, with its version recorded for Roll back, and the server's log names both versions;
- the background server started as at sign-in, from the `Run` value's command, with no window; then uninstall as Settings runs it, with that server running: the server stopped, the app, shortcut, entry and `Run` value gone, the index, settings, logs and documents kept.

The script runs as one user; the other-user case is set up with a second local user, whose copy a
program of theirs holds a file in open, and the uninstall must leave both alone
([Checked by CI](#checked-by-ci)).

The workflow runs the same script again with `-Setup`, against the setup exe, on a runner of its own beside the zip's: it captures the installer's wizard as `installer-wizard.png`, installs silently per-user with `/VERYSILENT`, and runs the same checks (the installed folder, shortcut, Settings entry and version, the launch and the window, the page, the zoom, the update, closing and killing it, and the uninstaller keeping the data). Both architectures run it on their own runner. Each of those four runs is split again with `-Part`: `update` installs, runs the window's self test, checks for updates and uninstalls; `use` does every other step; side by side on two runners they end sooner than one runner doing both. The screenshots of the window are in the run's `windows-window-shots-x64` and `windows-window-shots-arm64` artifacts, the installer's wizard in `windows-installer-shots-x64` and `-arm64`, and the logs and the window's reports in `windows-install-log-x64` and `-arm64` (from the zip) and `windows-install-log-x64-setup` and `-arm64-setup` (from the setup exe); the `update` part's carry `-update` after those names. The script runs the same way by hand on a Windows 10 or 11 PC, from the zip or the setup exe, as the user who would install the app (the update check needs Go on the machine, since it builds and signs the stand-in release):

```
powershell -ExecutionPolicy Bypass -File test_install.ps1 -Zip activate-studio-windows-x64.zip
powershell -ExecutionPolicy Bypass -File test_install.ps1 -Setup ACTIVATE-Studio-Setup.exe
```

By hand it runs every step unless given `-Part use` or `-Part update`.

GUFI is taken from the `gufi-KEY-windows` release that `GUFI_WINDOWS_RELEASE` in the workflow names, its zip checked against `GUFI_WINDOWS_SHA256`, when KEY is `deploy/common/native_key.sh gufi-windows` for the commit being built: a hash of `build_gufi.sh`, `cygdlls.sh`, `cygwin_packages`, `deploy/common/lib.sh`, the GUFI pins and `gufi-no-lembed.patch`. After a change to any of those it is built in Cygwin (about 12 minutes), or on a pull request taken from an earlier run's build of the same key, until a new release is made; a release never takes it from a cache: push the tag `gufi-KEY-windows` from a commit with the change, and the `native-archives` workflow builds GUFI and attaches the zip to that tag's release (a prerelease that is never latest); then put the tag and the SHA-256 it reports in `windows-app.yml`.

Asked to for a published release (the workflow's `release` input) and only when every build and install test passed, the release job signs the two archives' update manifests with the key the apps carry ([`deploy/windows/sign_release.sh`](../deploy/windows/sign_release.sh), Ed25519) and attaches the zips, manifests, signatures and setup exes to that release. The `channel` input signs them for `stable` or `preview`: a preview release reaches installs that chose Preview, and leaves the fixed `windows` release alone. On the stable channel the same files go in the fixed `windows` release, so `https://github.com/parallelworks/activate-studio/releases/download/windows/ACTIVATE-Studio-Setup.exe` always holds the newest stable app. That release is a GitHub prerelease that is never latest, and its tag is not a version, so the app's update check skips it as a release and reads the versioned ones published beside it.

It refuses to run where the app is installed for that user or is running, or where the data folder it would use exists (`-DataDir` names a new one), and removes what it made when it ends (`-Keep` leaves it). [`deploy/windows/lint.ps1`](../deploy/windows/lint.ps1) parses the PowerShell scripts, checks that they are ASCII (Windows PowerShell reads a script without a byte order mark in the computer's code page) and runs PSScriptAnalyzer.

### Checked by CI

The windows-app workflow's install jobs, on `windows-2025` (Windows Server 2025) and `windows-11-arm`
(Windows 11 ARM64), run [`deploy/windows/test_install.ps1`](../deploy/windows/test_install.ps1)
from the zip and again from the setup exe. Besides the install, the window and its page, the
update and the uninstall listed above, they cover:

- the Help page's guide as the app ships it: the Windows app is downloaded and installed from the
  Windows release, and the page shows it (`help` screenshot);
- the Documents folder moved into OneDrive (the known folder pointed at
  `%USERPROFILE%\OneDrive\Documents`, as OneDrive's backup leaves it): a launch with no documents
  folder chosen offers its library there;
- another user's copy, with a program of that user holding a file in the copy open: uninstalling
  here leaves their folder and their program alone. A runner has no second interactive session, so
  their program is a PowerShell that holds the file, not the app's window;
- the runtime folders under `%LOCALAPPDATA%\ACTIVATE Studio\webview-runtime`: the window keeps
  the one in use and removes the ones it built for older Edge versions
  (`webview_runtime_windows_test.go`, in the shell job).
