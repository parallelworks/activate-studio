# The Studio on Windows, natively

*Status:* in development, with no release. The server runs natively on Windows 11 (x64) and has been tested in a virtual machine. These work there: indexing (names, documents, text, OCR and search by meaning), search by words and by meaning, background sync of new, changed, renamed, moved and deleted files, the file viewer and file operations, labels and the chat tools. What a release still needs is listed under [Still to do](#still-to-do); the point of this work is that Windows no longer goes through WSL.

## What it runs

- `studio-server.exe`, cross-compiled with `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/studio-server`.
- GUFI 0.8.1, the lean build (sqlite-vec, without sqlite-lembed), built under Cygwin by [`deploy/windows/build_gufi.sh`](../deploy/windows/build_gufi.sh). It ships with every DLL its tools load, the Cygwin runtime among them, so no Cygwin needs to be installed. `getfattr` and `setfattr` come with it; they store labels as NTFS extended attributes.
- tesseract for OCR: Cygwin's `tesseract-ocr` package, with its DLLs and English from tessdata_fast ([`deploy/windows/build_ocr.sh`](../deploy/windows/build_ocr.sh)). The Mac and Linux apps build tesseract from source instead.
- ONNX Runtime 1.31.0: `onnxruntime.dll` and `onnxruntime_providers_shared.dll`, from the `Microsoft.ML.OnnxRuntime` NuGet package (`runtimes/win-x64/native`), since that release has no Windows zip. They are placed beside `studio-server.exe`. They need the Visual C++ runtime (`vc_redist.x64.exe`). Without it, search by meaning reports "The specified module could not be found".
- The embedding model in `index\models\minilm-l6`, and the built web app.

[`deploy/windows/run.ps1`](../deploy/windows/run.ps1) starts the server from a folder holding all of these. Like the Mac app, the Windows build carries no poppler. The PDF viewer reads PDFs in the browser, and the page-image routes report poppler missing.

## What Windows changes

These hold for every change to the server:

- **Paths GUFI sees use forward slashes.** GUFI built under Cygwin splits paths on `/` only. Given `C:\kb`, `gufi_dir2index` named the tree it wrote `C:\kb` instead of `kb`. A path passed to a GUFI tool goes through `filepath.ToSlash`.
- **Paths the API returns use forward slashes.** `filepath.Rel` and `filepath.Join` give backslashes on Windows. A relative path that reaches a client, a cache key or a comparison with a GUFI row goes through `filepath.ToSlash`.
- **Tools are `.exe` files.** Check for a tool with `config.HasTool`, not by looking for a file with the bare name.
- **A file's inode is its NTFS file index.** `os.Stat` does not read it on Windows, but GUFI records it (Cygwin reports it as the inode), and the words rows must match it. `kb.FileIndex` reads it.
- **An argument to a GUFI tool is cut at about 8 KB.** A Windows program passes each argument to a program built under Cygwin only up to about 8,190 characters. A Cygwin parent has no such limit, and a Mac allows far more. A query vector is 3,072 hex digits, so the one-pass walk writes each vector once, however many model patterns share it.
- **The payload's `cygwin1.dll` is its own.** Run the payload's tools from PowerShell or the server, not from a Cygwin shell, where a second `cygwin1.dll` makes them fail to start (exit 127).

## Building it

In Cygwin, with the packages listed in `build_gufi.sh` plus `tesseract-ocr`:

```
deploy/windows/build_gufi.sh    # deploy/windows/out/gufi
deploy/windows/build_ocr.sh     # deploy/windows/out/ocr
```

Then lay out a folder such as `C:\studio`, with `app\` (the server and the ONNX Runtime DLLs), `gufi\`, `ocr\`, `web\` and `index\models\minilm-l6`, and start the server:

```
powershell -ExecutionPolicy Bypass -File run.ps1 -Root C:\studio -Library C:\Users\me\Documents
```

The server listens on `http://127.0.0.1:4180/`.

## Still to do for a release

- The desktop window, and the installer and updater that ship it. `desktop/wails` already has its Windows files.
- A release build of all of the above, and tesseract built from the pinned sources as on the other platforms.
- The chat's text search without GUFI (`GrepFallback`) runs `grep`, which Windows does not have.
