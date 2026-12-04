#!/usr/bin/env bash
# Measures real embedding models on the retrieval set: starts an
# OpenAI-compatible endpoint (bench/server.py, fastembed on CPU), warms each
# model, and runs cmd/emb-eval against it. Writes bench/results.md and a JSON
# beside it, and prints the table.
#
# Runs anywhere with Go and Python 3; on a build node:
#   node-run --deadline 30m --keep 'server-go/testdata/embed-eval/bench/results.*' \
#     -- bash server-go/testdata/embed-eval/bench/run.sh
set -e
cd "$(dirname "$0")/../../.." # server-go
PY=${PY:-python3}
VENV=${VENV:-/tmp/embvenv}
PORT=${PORT:-8011}
MODELS=(
  sentence-transformers/all-MiniLM-L6-v2
  BAAI/bge-small-en-v1.5
  BAAI/bge-base-en-v1.5
  thenlper/gte-base
  nomic-ai/nomic-embed-text-v1.5
)

$PY -m venv "$VENV"
"$VENV/bin/pip" install -q --upgrade pip
"$VENV/bin/pip" install -q 'fastembed>=0.3.6'
"$VENV/bin/python" testdata/embed-eval/bench/server.py "$PORT" &
SRV=$!
trap 'kill $SRV 2>/dev/null || true' EXIT
for _ in $(seq 1 120); do
  curl -sf -o /dev/null "http://127.0.0.1:$PORT/" && break
  sleep 1
done

# Warm each model (download and load) before it is timed.
spec=()
for m in "${MODELS[@]}"; do
  curl -s -X POST "http://127.0.0.1:$PORT/v1/embeddings" -H 'Content-Type: application/json' \
    -d "{\"model\":\"$m\",\"input\":[\"warm up\"]}" > /dev/null
  spec+=(-model "name=${m##*/};kind=openai;base=http://127.0.0.1:$PORT/v1;model=$m")
done

mkdir -p testdata/embed-eval/bench
go run ./cmd/emb-eval -corpus testdata/embed-eval -docs testdata/embed-eval/docs -timeout 20m \
  "${spec[@]}" \
  -md testdata/embed-eval/bench/results.md \
  -out testdata/embed-eval/bench/results.json
cat testdata/embed-eval/bench/results.md
