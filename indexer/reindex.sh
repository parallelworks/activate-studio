#!/usr/bin/env bash
# Rebuild the GUFI index of the knowledge base, then its text and its
# embeddings: the same phases the server's index jobs run (indexing.ts),
# for a deployment that builds its index before the server starts. The
# tree is built fresh; text and embeddings come from the caches beside it
# wherever the files have not changed, so a rebuild costs what changed.
#
# The text and embedding passes are the Go server's (`studio-server text`
# and `studio-server embed`, the code its own index jobs run) wherever it
# is: STUDIO_SERVER_BIN, bin/studio-server in a Studio payload, or built
# from server-go/ when Go is installed. Only without it do they fall back
# to the Python steps (enrich.py, embed.py).
#
#   INDEX_THREADS      workers per phase (default: one per processor core)
#   SKIP_EMBED=1       no embeddings
#   STUDIO_SERVER_BIN  the Go server to run the passes with
set -euo pipefail

KB_ROOT="${KB_ROOT:?KB_ROOT must be set (see .env)}"
PROJECT_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
INDEX_BASE="${INDEX_BASE:-$PROJECT_ROOT/index}"
# Where the index and its caches are kept (config.ts INDEX_DIR).
INDEX_DIR="${STUDIO_INDEX_DIR:-$INDEX_BASE}"
GUFI_BIN="${GUFI_BIN:-/opt/gufi/bin}"
export GUFI_BIN
GUFI_DEST="$INDEX_DIR/gufi"
STAGING="$INDEX_DIR/gufi.new"

mkdir -p "$INDEX_BASE" "$INDEX_DIR"
rm -rf "$STAGING"
mkdir -p "$STAGING"

# gufi_dir2index creates $STAGING/<basename of KB_ROOT>.
# -x records extended attributes; thread count sized to the host.
# The folder names left out, one a line: written only when missing, so edits
# stay. skipfile.Default's list; quoted where a shell reads a name otherwise.
SKIP_FILE="$INDEX_BASE/skip-dirs.txt"
[ -e "$SKIP_FILE" ] || printf '%s\n' .git node_modules .venv venv __pycache__ dist build .cache .pytest_cache screenshots .ipynb_checkpoints .claude .github \
  .snapshot '~snapshot' .zfs .snapshots '#snapshot' \
  .Trash .Trashes .Spotlight-V100 .fseventsd .npm .cargo .local .config \
  .svn .hg .ssh .gnupg .aws .kube .docker .azure .terraform.d \
  .rustup .nvm .pyenv .conda .gradle .m2 .gem .pnpm-store .yarn .bun .vagrant.d .minikube .ollama \
  .next .nuxt .turbo .output .vercel .parcel-cache .tox .mypy_cache .ruff_cache .terraform .worktrees \
  .idea .vscode .playwright-mcp .devstack .tanstack .vinxi .activate-studio > "$SKIP_FILE"
# nproc is GNU; macOS answers through sysctl.
THREADS="${INDEX_THREADS:-$(nproc 2>/dev/null || sysctl -n hw.ncpu 2>/dev/null || echo 4)}"
t0=$(date +%s)
"$GUFI_BIN/gufi_dir2index" -x -n "$THREADS" --skip-file "$SKIP_FILE" "$KB_ROOT" "$STAGING"
# What the Studio is still writing in the library is left out.
find "$STAGING" -mindepth 2 -type d \( -name '.studio-upload-*' -o -name '.studio-transfer-*' \) -prune -exec rm -rf {} + || true

# The Go server: given, in the payload beside indexer/, or built here.
SERVER_BIN="${STUDIO_SERVER_BIN:-}"
if [ -z "$SERVER_BIN" ] && [ -x "$PROJECT_ROOT/bin/studio-server" ]; then
  SERVER_BIN="$PROJECT_ROOT/bin/studio-server"
fi
if [ -z "$SERVER_BIN" ] && [ -f "$PROJECT_ROOT/server-go/go.mod" ] && command -v go >/dev/null 2>&1; then
  BUILT="$(mktemp -d "${TMPDIR:-/tmp}/studio-reindex.XXXXXX")"
  trap 'rm -rf "$BUILT"' EXIT
  echo "building the Go server's index passes from server-go/"
  if (cd "$PROJECT_ROOT/server-go" && CGO_ENABLED=0 go build -trimpath -o "$BUILT/studio-server" ./cmd/studio-server); then
    SERVER_BIN="$BUILT/studio-server"
  else
    echo "WARNING: server-go did not build; using the Python steps"
  fi
fi

MODEL="$INDEX_BASE/models/minilm384.gguf"
INDEX_TOP="$STAGING/$(basename "$KB_ROOT")"
if [ -n "$SERVER_BIN" ]; then
  echo "index passes: $SERVER_BIN"
  # Text: the extract cache (documents to Markdown, scans through
  # tesseract) and the words table of every folder.
  "$SERVER_BIN" text --kb-root "$KB_ROOT" --index "$INDEX_TOP" --extract-cache "$INDEX_DIR/extract" --jobs "$THREADS" --skip-file "$SKIP_FILE"
  # Meaning (SKIP_EMBED=1 skips it): ONNX where its library and model are,
  # else the GGUF model through GUFI's sqlite-lembed.
  if [ -z "${SKIP_EMBED:-}" ] && { [ -f "$INDEX_BASE/models/minilm-l6/model.onnx" ] || [ -f "$MODEL" ]; }; then
    "$SERVER_BIN" embed --index "$INDEX_TOP" --model "$MODEL" \
      --jobs "$THREADS" --cache "$INDEX_DIR/embed-cache.db" --prune
  fi
else
  # Enrichment: extract text into fts5 tables inside the staged index and
  # refresh the on-disk extract cache used for previews.
  # Indexer scripts need Python 3.10+; some clusters default python3 to 3.9.
  PYTHON_BIN="${PYTHON_BIN:-}"
  if [ -z "$PYTHON_BIN" ]; then
    for cand in python3.13 python3.12 python3.11 python3.10 python3; do
      if command -v "$cand" >/dev/null 2>&1 && "$cand" -c 'import sys; sys.exit(0 if sys.version_info >= (3, 10) else 1)' 2>/dev/null; then
        PYTHON_BIN="$cand"; break
      fi
    done
  fi
  PYTHON_BIN="${PYTHON_BIN:-python3}"
  echo "python: $PYTHON_BIN ($($PYTHON_BIN --version 2>&1))"

  # Office documents convert to Markdown through downmark, bundled with the
  # server, before enrichment; enrich.py reuses those cache entries and keeps
  # its own readers for anything that pass skipped. Needs the built server.
  PREEXTRACT="$PROJECT_ROOT/server/dist/preextract.js"
  NODE_BIN="${NODE_BIN:-node}"
  if [ -f "$PREEXTRACT" ] && command -v "$NODE_BIN" >/dev/null 2>&1; then
    "$NODE_BIN" "$PREEXTRACT" --kb-root "$KB_ROOT" --extract-cache "$INDEX_DIR/extract" --jobs "$THREADS" \
      --skip-file "$SKIP_FILE" \
      || echo "WARNING: office pre-extraction failed; enrich.py uses its own readers"
  else
    echo "WARNING: no node or server/dist/preextract.js at $PREEXTRACT."
    echo "WARNING: Word, PowerPoint and Excel files will be indexed by the"
    echo "WARNING: standard-library fallback reader, which loses tables and"
    echo "WARNING: headings, and PDFs by pdftotext alone. Build the server."
  fi

  "$PYTHON_BIN" "$PROJECT_ROOT/indexer/enrich.py" --kb-root "$KB_ROOT" \
    --index "$INDEX_TOP" --extract-cache "$INDEX_DIR/extract" --jobs "$THREADS" \
    --skip-file "$SKIP_FILE"

  # Vector embeddings (skippable: SKIP_EMBED=1). Model fetched by setup_gufi.sh.
  if [ -z "${SKIP_EMBED:-}" ] && [ -f "$MODEL" ]; then
    "$PYTHON_BIN" "$PROJECT_ROOT/indexer/embed.py" --index "$INDEX_TOP" --model "$MODEL" \
      --jobs "$THREADS" --cache "$INDEX_DIR/embed-cache.db" --prune
  fi
fi

# Atomic-ish swap so the server never sees a half-built tree.
#
# The tree keeps the level gufi_dir2index adds for the source basename: the
# server reads $INDEX_BASE/gufi/<basename of KB_ROOT> and its incremental
# passes write into that same directory, so flattening it here leaves a
# rebuilt index the server never looks at.
if [ -d "$GUFI_DEST" ]; then
  rm -rf "$INDEX_DIR/gufi.old"
  mv "$GUFI_DEST" "$INDEX_DIR/gufi.old"
fi
mv "$STAGING" "$GUFI_DEST"
rm -rf "$INDEX_DIR/gufi.old"
# The folder this index is of, which the server checks at start.
printf '%s\n' "$KB_ROOT" >"$INDEX_DIR/indexed-root"

echo "index rebuilt at $GUFI_DEST/$(basename "$KB_ROOT") in $(( $(date +%s) - t0 )) s on $THREADS threads"
