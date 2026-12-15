# Run the Studio's server natively on Windows, from a folder that holds
# app\ (studio-server.exe, onnxruntime.dll), gufi\ and ocr\ (build_gufi.sh,
# build_ocr.sh), web\ (the built web app) and index\models\minilm-l6.
# Usage: run.ps1 -Root C:\studio -Library C:\kb [-Port 4180]
# onnxruntime.dll needs the Visual C++ runtime (vc_redist.x64.exe).
param([string]$Root = $PSScriptRoot, [Parameter(Mandatory)][string]$Library, [int]$Port = 4180)
$env:PORT = "$Port"; $env:HOST = '127.0.0.1'
$env:KB_ROOT = $Library; $env:INDEX_BASE = "$Root\index"; $env:GUFI_BIN = "$Root\gufi\bin"
$env:STUDIO_WEB_DIST = "$Root\web"; $env:STUDIO_NODE = 'off'; $env:STUDIO_LOG_FORMAT = 'text'
$env:PATH = "$Root\ocr\bin;" + $env:PATH; $env:TESSDATA_PREFIX = "$Root\ocr\share\tessdata"
& "$Root\app\studio-server.exe" *> "$Root\server.log"
