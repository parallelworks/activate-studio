# Makes the GUFI server's home for the query-only bed (README.md): a source
# folder, its GUFI index, and GUFI external databases (ext_assets, ext_bm25,
# ext_vectors in ext_ur.db) in some folders only, with vectors from the
# Studio's own model.
#
# Usage: setup.py BED GUFI_BIN STUDIO_SERVER MODEL_DIR
import base64, json, os, shutil, subprocess, sys
E = sys.argv[1]; GUFI = sys.argv[2]; STUDIO = sys.argv[3]; ONNX = sys.argv[4]
home = os.path.join(E, 'host'); shutil.rmtree(home, ignore_errors=True)
files = {
  'heron.txt': 'The heron colony nests along the river bank every spring.',
  'reports/kestrel.txt': 'Kestrel survey of the upland moor, with counts of hovering birds.',
  'reports/budget/observatory.txt': 'Budget request for the river observatory: telescopes, a roof and staff.',
  'reports/budget/archive/osprey.md': 'Osprey sightings at the reservoir dam, logged by volunteers.',
  'misc/notes.txt': 'Notes on nothing in particular, kept for the record.',
}
src = os.path.join(home, 'papers')
for n, t in files.items():
  p = os.path.join(src, n); os.makedirs(os.path.dirname(p), exist_ok=True); open(p, 'w').write(t)
idx = os.path.join(home, 'gufi-index'); os.makedirs(idx)
subprocess.run([os.path.join(GUFI, 'gufi_dir2index'), '-x', src, idx], check=True, capture_output=True)
tree = os.path.join(idx, 'papers')
os.makedirs(os.path.join(home, 'plain', 'sub'))
texts = list(files.values())
p = subprocess.run([STUDIO, 'embed-query', '--onnx', ONNX], input=json.dumps({'id': 1, 'texts': texts}) + '\n', capture_output=True, text=True, check=True)
vecs = json.loads(p.stdout.strip().splitlines()[-1])['vectors']
vec = {n: base64.b64decode(v).hex() for n, v in zip(files, vecs)}
q = lambda s: "'" + s.replace("'", "''") + "'"
# Ext dbs in reports, reports/budget and reports/budget/archive; none at the top or in misc.
for d in ['reports', 'reports/budget', 'reports/budget/archive']:
  here = [n for n in files if os.path.dirname(n) == d]
  text = ' '.join(f"WHEN {q(os.path.basename(n))} THEN {q(files[n])}" for n in here)
  v = ' '.join(f"WHEN {q(os.path.basename(n))} THEN X'{vec[n]}'" for n in here)
  db = os.path.join(tree, d, 'db.db')
  sql = ("CREATE TABLE ext_assets (asset_id TEXT, inode TEXT, mtime INT64, extra_info TEXT, component_type TEXT, outer_file_uuid TEXT);"
    "CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, chunk_sequence UNINDEXED, content);"
    "CREATE TABLE ext_vectors (inode TEXT, mtime INT64, vector_model_name TEXT, vector_native_dimensions INT, chunk_content TEXT, embedding BLOB);"
    f"ATTACH {q(db)} AS t;"
    "INSERT INTO ext_assets SELECT name, CAST(inode AS TEXT), mtime, 'fs', 'file', name FROM t.entries WHERE type = 'f';"
    f"INSERT INTO ext_bm25 SELECT CAST(inode AS TEXT), mtime, 'fs', name, name, 0, CASE name {text} END FROM t.entries WHERE type = 'f';"
    f"INSERT INTO ext_vectors SELECT CAST(inode AS TEXT), mtime, 'sentence-transformers/all-MiniLM-L6-v2', 384, CASE name {text} END, CASE name {v} END FROM t.entries WHERE type = 'f';")
  r = subprocess.run([os.path.join(GUFI, 'gufi_sqlite3'), os.path.join(tree, d, 'ext_ur.db'), sql], capture_output=True, text=True)
  if r.returncode or 'Error' in r.stdout + r.stderr: sys.exit(f'{d}: {r.stdout} {r.stderr}')
print(tree)
