#!/usr/bin/env bash
# Check the Windows app's folder that build_app.sh made: the files the window
# and the server look for, no links (a zip and Windows do not keep them), and
# what each program and DLL loads (pe_check.go). It runs on the build host;
# nothing here runs the app, which needs Windows.
#
# Usage: deploy/windows/check_app.sh APP
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP="${1:?usage: check_app.sh APP}"
fail=0
bad() { echo "check_app: $*" >&2; fail=1; }

for f in "ACTIVATE Studio.exe" manifest.json install.ps1 uninstall.ps1 LICENSE NOTICE \
  app/bin/studio-server.exe app/bin/semantic-map.exe app/bin/onnxruntime.dll app/bin/onnxruntime_providers_shared.dll \
  app/bin/remote/linux-amd64/studio-remote app/web/dist/index.html app/occt/occt-import-js.wasm app/occt/occt-import-js.noeh.wasm \
  app/build-info.json app/indexer/embed_deps.json app/deploy/gufi-index.yaml \
  models/minilm-l6/model.onnx models/minilm-l6/tokenizer.json webview2.cab \
  gufi/bin/gufi_query.exe gufi/bin/gufi_dir2index.exe gufi/bin/gufi_sqlite3.exe gufi/bin/cygwin1.dll \
  gufi/bin/getfattr.exe gufi/bin/setfattr.exe gufi/licenses/GUFI-LICENSE.txt \
  licenses/onnxruntime-LICENSE.txt licenses/occt-LICENSE.txt; do
  [ -f "$APP/$f" ] || bad "missing $f"
done
# The window finds its tree by this file, and runs the Go server it names.
python3 -I - "$APP/manifest.json" <<'PY' || fail=1
import json, sys
m = json.load(open(sys.argv[1]))
if m.get('server') != 'go' or m.get('platform') != 'windows-x64':
    sys.exit(f"check_app: manifest.json says server {m.get('server')!r}, platform {m.get('platform')!r}")
PY
if [ -n "$(find "$APP" -type l)" ]; then
  bad "links in the tree: $(find "$APP" -type l | head -n 5 | tr '\n' ' ')"
fi
# The shell is a GUI program, with no console window; everything else that
# the server and GUFI start is a console program. gufi\extras\sh.exe loads
# the Cygwin DLLs of gufi\bin, which is first on the PATH of what GUFI runs.
(cd "$HERE" && go run pe_check.go -gui "ACTIVATE Studio.exe" -search gufi/extras=gufi/bin "$APP") || fail=1
[ "$fail" = 0 ] && echo "check_app: ok"
exit "$fail"
