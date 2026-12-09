#!/usr/bin/env bash
# Measure the embedding-window variants with the #1097 harness and run the
# live embed pass old vs new. Run from the repo root on a build node.
# No deletes: every run gets a fresh temp path.
set -uo pipefail
E=/tmp/emb
mkdir -p "$E/models/minilm-l6" "$E/lib" "$E/cache" "$E/out"
echo "=== fetch model + ORT lib ==="
python3 indexer/fetch_embed.py --model "$E/models/minilm-l6" \
  --ort-library "$E/lib/libonnxruntime.so.1.31.0" --platform linux-x86_64-cp311 --cache "$E/cache" || exit 1
export STUDIO_ORT_LIB="$E/lib/libonnxruntime.so.1.31.0"
cd server-go || exit 1
go build -o "$E/emb-eval" ./cmd/emb-eval || exit 1
go build -o "$E/studio-server" ./cmd/studio-server || exit 1

W=testdata/embed-eval/bench/window
mkdir -p "$W"
echo "=== harness: step x maxchunks ==="
for cfg in old:880 A:680 B:800; do
  name=${cfg%%:*}; step=${cfg##*:}
  for mc in 4 12 1000; do
    echo "--- $name step=$step maxchunks=$mc ---"
    "$E/emb-eval" -corpus testdata/embed-eval -docs testdata/embed-eval/docs \
      -chunk 1000 -cap 800 -step "$step" -maxchunks "$mc" -k 1,3,5,10 \
      -model "name=minilm;kind=onnx;dir=$E/models/minilm-l6" \
      -md "$W/$name-$mc.md" -out "$W/$name-$mc.json" 2>&1 | tail -2
  done
done

echo "=== live pass fixture ==="
L=/tmp/live-$RANDOM
mkdir -p "$L/idx"
python3 - "$L/idx/db.db" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute('CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)')
t = ('the quiet text about otters and rivers and stones. ' * 200)
t = t[:800] + ('MARKERXYZ' + 'Q' * 71) + t[880:]
db.execute('INSERT INTO words VALUES (?,?,?)', ('1', 'doc.txt', t))
db.commit()
print('fixture chars', len(t), 'marker at', t.index('MARKERXYZ'))
PY

report () {
  python3 - "$L/idx/db.db" "$W/live-$1.txt" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
rows = db.execute('SELECT seq, length(ctext), substr(ctext,1,800) FROM gchunks ORDER BY cid').fetchall()
hits = [seq for seq, ln, head in rows if 'MARKERXYZ' in head]
out = ['passages %d' % len(rows),
       'windows whose embedded head holds the marker: %s' % (hits or 'NONE'),
       'seq lengths: %s' % [ln for seq, ln, head in rows]]
text = '\n'.join(out) + '\n'
open(sys.argv[2], 'w').write(text)
print('TAG', sys.argv[1])
print(text, end='')
PY
}

echo "=== live pass, NEW code ==="
mkdir -p "$L/scratch-new"
STUDIO_TMP="$L/scratch-new" "$E/studio-server" embed --index "$L/idx" --backend onnx \
  --onnx "$E/models/minilm-l6" --gufi-sqlite3 /bin/true --cache "$L/cache-new.db" \
  --max-chunks 12 --no-recurse --jobs 1 > "$L/new.out" 2>&1
echo "pass exit $?"; tail -2 "$L/new.out"
report new

echo "=== live pass, OLD code ==="
ROOT=$(git rev-parse --show-toplevel)
WT=/tmp/oldtree-$RANDOM
git -C "$ROOT" worktree add -q --detach "$WT" e5b536f7 || exit 1
(cd "$WT/server-go" && go build -o "$E/studio-server-old" ./cmd/studio-server) || exit 1
python3 - "$L/idx/db.db" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute('DROP TABLE IF EXISTS gchunks')
db.commit()
PY
mkdir -p "$L/scratch-old"
STUDIO_TMP="$L/scratch-old" "$E/studio-server-old" embed --index "$L/idx" --backend onnx \
  --onnx "$E/models/minilm-l6" --gufi-sqlite3 /bin/true --cache "$L/cache-old.db" \
  --max-chunks 12 --no-recurse --jobs 1 > "$L/old.out" 2>&1
echo "pass exit $?"; tail -2 "$L/old.out"
report old

echo "=== done ==="
ls -la "$W"
