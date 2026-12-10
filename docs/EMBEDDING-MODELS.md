# Embedding models

Search by meaning embeds passages at index time and the query at search
time. By default both use the Studio's offline model, all-MiniLM-L6-v2
(384 dimensions, int8 ONNX, mean pooling); it needs no network and stays
the default. This page covers choosing another model per library from an
OpenAI-compatible embeddings endpoint, and the evaluation harness that
measures a model before a library adopts it.

## Per-library model choice

A library's index settings carry `embedModel` (`indexing.json`):

- `""` or `"minilm"` (the default): the offline MiniLM, unchanged.
- any other name: a model the deployment's embedding endpoint serves,
  e.g. `BAAI/bge-small-en-v1.5` or `text-embedding-3-small`.

```json
{"libraries": {"kb": {"depth": "meaning-documents", "embedModel": "BAAI/bge-small-en-v1.5"}}}
```

`PUT /api/index/settings` accepts `{"embedModel": "..."}`; `null` or
`"minilm"` clears it. The name is the `vector_model_name` the model's
vectors carry, so the query embedded by it matches them. It must be one of
the deployment's `STUDIO_EMBED_MODELS`: a search embeds its query with
those names alone, so a model not listed would be embedded at index time
and never matched. A save naming one is refused, and a build whose library
holds one (the deployment's list changed after the save) reports the
mismatch as a warning and writes the offline model's vectors alone.

The meaning pass embeds a folder's passages with the library's endpoint
model beside the offline one and writes them into the folder's own
`studio_vectors` table (see below). The folder keeps its text, `gchunks`
and MiniLM `gvec`: selecting an endpoint model adds its rank, it does not
convert the library. A built library takes the main folder's settings
(`builtLibrarySettings`), `embedModel` among them, with its own depth, as
it does for the other index settings.

A change of the setting runs the meaning pass over the whole folder on
the next sync, as a change of depth does: the model is part of what the
index was built with, so the sync applies it where no file changed. The
folder's table holds only the selected model's rows; a change from one
model to another replaces them, since the table is keyed by passage and
the passages are numbered afresh on every write. Clearing the setting
stops the endpoint pass, and the next one drops each folder's table: its
rows name passages the folder has since numbered afresh, so keeping them
would attach one model's vectors to another's text. A folder the model
cannot be embedded into (an endpoint error, or vectors of the wrong size)
loses its table the same way, and the pass exits non-zero, so the sync
that asked for the change does not record it and the next sync tries
again. A model the deployment stops serving (taken out of
`STUDIO_EMBED_MODELS`, or with no endpoint configured) is left out of the
depth record: the pass drops the tables it wrote, and when the model is
served again the record differs from the settings, so the sync re-embeds.

The endpoint is deployment-wide:

| Variable | Use |
|---|---|
| `STUDIO_EMBED_ENDPOINT` | the API root, e.g. `http://127.0.0.1:8000/v1`; `/embeddings` is appended |
| `STUDIO_EMBED_API_KEY` | the bearer token, if the endpoint needs one |
| `STUDIO_EMBED_MODELS` | comma-separated model names the search may embed queries with |

The same endpoint can be set up in the Studio itself, under Settings,
Indexing, Embedding model (`PUT /api/embed/endpoint`): the base URL, the
key and the models, with a Test button that embeds one short string. It is
stored in the Studio's data folder with the key sealed, and no answer, log
or page carries the key (only its last four characters). A saved endpoint
wins over the variables above for every embedding the Studio makes; a
model the saved endpoint does not serve is treated as unserved. Removing
it puts the variables back in force. A build on another system embeds with
the main folder's model and the same endpoint, written to the build's
folder there (mode 0600) over the session, never on a command line.

The list is deployment-wide: a search embeds its query with every listed
model, whatever `embedModel` the library holds, and a library with none of
a model's vectors simply matches nothing for that rank. Duplicates are
ignored. The query call is on the request path, so it uses a 20-second
timeout and no retries, and the models are embedded together.

## Whole chunks

A model reads a passage through its embedding window: the characters from
the passage's start it can take in. The offline MiniLM reads 256 tokens,
about 800 characters. A passage is still 1,000 characters, so the passages
step by the window less the overlap, 680 characters: each passage's window
runs into the next passage's with 120 characters shared between them, and
every character of the text is embedded. Stepping by the passage length
instead would leave the last 120 characters of each window unread by any
passage, an 80-character gap in every 880.

The pass cuts the passages it stores with that window, in the Go server and
in the remote build's `indexer/embed.py` alike, and each stored passage's
hash starts with the cut (`w800.680:`). A reader that joins a file's
passages back — the semantic map's word join — takes the step from there, so
a passage cut at another window, or a hash from before the cut version (the
old 880 step), is joined by its own cut.

An endpoint model is read through the window its server reports, when it
reports one: TEI's `/info` `max_input_length` and vLLM's `/v1/models`
`max_model_len` are tokens, converted at three characters a token, under
the offline model's own ratio, so a tokenizer that splits text more finely
is not overrun. With no limit reported, Settings, Indexing, Embedding
model's input limit applies (the `MaxChars` option, `STUDIO_EMBED_MAX_CHARS`
in the environment); with neither, the window a pass learned; with none of
those, 800 characters, the named default (`embed.DefaultEndpointChars`).

A server that reports nothing, or lies, is still learned from: a passage
the endpoint refuses as too long (a 400, 413 or 422 whose message says so)
is cut smaller and asked again, down to the limit the message names or
three quarters of the window, and the size that worked is kept for the rest
of the run and in `embed-window.json` beside the settings, so the next sync
starts there. A cut smaller than the run started at re-cuts the library, so
no folder keeps vectors of the wider window. The meaning pass embeds a
folder's gchunk as passages of that window, and `extdb.Embedder` cuts a
2,000-character BM25 chunk the same way, so a chunk longer than the window
is several vectors and every character has one.

The window is the model's, not the passage's: a chunk stays 2,000
characters for word search, and bumping it to 3,000 changes nothing else,
because the embedding pass cuts the passages from the text it holds, with
no file read. Switching to a model with a different window re-cuts the
passages: a passage's cache key names its cut's shape (`w800.680`), and
the provenance each asset carries names it too, so a sync cuts a file again
when the window changed instead of keeping its old passages.

`meaning-whole` cuts up to 1,000 passages, which at the 680-character step
reaches 680,320 characters, past the 500,000-character cap the index keeps
of a file.

## Query vectors, per-model K and rank fusion

The walk embeds the query once per endpoint model in the deployment's
list, beside the offline model. Each model's vectors are a rank of their
own:

- `gufi.QueryVector.K` is that model's vector limit per directory. Zero
  keeps the walk's shared limit and fuses that group as one kind (the
  MiniLM truncation patterns, which share one vector).
- Distances from different models are never compared. The one-pass walk
  gives each model its own kind (`v1`, `v2`, ...), rows keep that kind out
  of the walk, and `gufi.FuseRows` sums each kind's ranks (reciprocal rank
  fusion, `RRFK` 60) into the hit's score, so a hit two models rank is
  above one a single model ranks first. Their kinds are reported as
  `vector`, once.
- `embed.DefaultK(name)` is the starting K: 5 for bge-small, which is the
  one measured model that keeps 98% of its recall at 5, and 10 for the
  others and for unrecognized names. On this 15-document set 10 is the
  largest K measured, a floor rather than a measured plateau; the harness
  reports the model's real value (`recommendedK`) as a set grows.

## Evaluation

`server-go/cmd/emb-eval` measures a model on a retrieval set: real
documents, natural questions, and the documents that answer each. For
each model it embeds the documents' passages and the queries, ranks
documents by their best passage, and reports recall@K, MRR, nDCG, cost
(tokens, characters, time, dollars when a price is given) and a K default:
the smallest K whose recall reaches 95% of the model's recall at the
largest K, never below 3.

The set in `server-go/testdata/embed-eval` is built from the project's own
documentation (trimmed to the first ~12,000 characters, the passages an
index embeds) with 20 questions and their answers. It has 15 documents, so
report K values below 15; recall at or above the document count is 100%
by enumeration and tells nothing.

```
cd server-go
go run ./cmd/emb-eval \
  -corpus testdata/embed-eval -docs testdata/embed-eval/docs \
  -model 'name=minilm;kind=onnx;dir=/path/to/minilm-l6' \
  -model 'name=bge-small;kind=openai;base=http://127.0.0.1:8000/v1;model=BAAI/bge-small-en-v1.5;price=0.02' \
  -md results.md -out results.json
```

A model spec is semicolon-separated `key=value`:

- `kind=onnx` `dir=/folder/with/model.onnx`
- `kind=openai` `base=URL` `model=NAME` [`keyenv=VAR`] [`price=USD-per-million-tokens`] [`dims=N`] [`batch=N`]

`-chunk` and `-overlap` set the passage and its overlap; `-step` sets how
far passages advance, and `-cap` how many characters from each passage's
start the model reads. The defaults (1,000, 120, so a 880 step, and the
whole passage) are the harness's earlier behaviour; measure the index's
own window with `-step 680 -cap 800`, and its per-depth passage limits with
`-maxchunks 4` (documents), `12` (full) and `1000` (whole).

The harness knows nothing of a particular backend beyond `Vectorizer`;
adding another is a small adapter.

### Measured

`bench/run.sh` starts an OpenAI-compatible endpoint over fastembed and
runs the harness over this set with five models; its output is
`bench/results.md` and `bench/results.json`:

| model | dims | recall@1 | recall@3 | recall@5 | recall@10 | MRR | nDCG | K default |
|---|---|---|---|---|---|---|---|---|
| all-MiniLM-L6-v2 | 384 | 62.5% | 87.5% | 87.5% | 97.5% | 0.847 | 0.850 | 10 |
| bge-small-en-v1.5 | 384 | 65.0% | 85.0% | 97.5% | 100% | 0.860 | 0.875 | 5 |
| bge-base-en-v1.5 | 768 | 67.5% | 87.5% | 90.0% | 97.5% | 0.881 | 0.876 | 10 |
| gte-base | 768 | 67.5% | 77.5% | 92.5% | 100% | 0.868 | 0.870 | 10 |
| nomic-embed-text-v1.5 | 768 | 65.0% | 87.5% | 90.0% | 97.5% | 0.842 | 0.850 | 10 |

How to read them:

- The larger models buy a few points of recall@1 over MiniLM at 3x to 16x
  the CPU time (8.5 s to over 2 minutes for 178k characters); none is a
  clear win on 15 documents, so this is a starting point, not a verdict.
- The bench endpoint reports usage as one token per four characters and
  `run.sh` gives no price, so token and dollar figures are placeholders:
  cost is measured only against a real metered endpoint (`price=`).
- The MiniLM row is fastembed's float model over whole ~1,000-character
  passages, not the int8 ONNX model cut to 800 characters that ships, so
  compare model families on this set, not against the product's own recall.
- Queries go over as written: the harness has no per-model query prefix,
  so bge and nomic, which ask for one, are measured below their best.

## Where the vectors live

Each folder's index (`db.db`) keeps its text (`words`), its passages
(`gchunks`) and the offline model's vectors (`gvec`, 384 dimensions) as
before. When a library selects an endpoint model, the meaning pass also
writes `studio_vectors` in the same `db.db`:

```sql
CREATE TABLE studio_vectors (
  cid INTEGER NOT NULL, model TEXT NOT NULL, dims INTEGER NOT NULL, v BLOB NOT NULL,
  PRIMARY KEY (cid, model))
```

One row per passage of the selected model, `cid` naming the `gchunks` row,
`dims` the model's native dimensions. The pass embeds the whole passage
(no 800-character cut) and reuses the embedding cache, keyed by the model
and the whole text. It replaces the folder's rows whole: the passages are
numbered afresh on every write of a folder, so a row left from another
model could name text it was not computed from.

The walk reads `studio_vectors` per configured model: one statement per
model, matched by exact name and dimensions, its distance fused by rank
with the others. A folder without the table (an index from before this
pass, or a library on the offline model alone) is passed over by a guarded
walk; on a GUFI before `--internal-copy` the missing table is reported for
that folder, and the per-model inserts come last so the folder's other
rows are unaffected, as with `gvec`. There is no migration and no
conversion: an absent table is simply no rows, and the text never leaves
`db.db`. Converting a library to GUFI's external schema drops the table
with the other Studio vector tables; its next index writes it again.

## What is wired

In this branch:

- `embed.OpenAI`: the OpenAI-compatible client (batched, retries 429 and
  5xx, normalizes, reports usage).
- The live index pass (`studio-server embed`): `--embed-model` names the
  library's endpoint model, and the pass embeds each folder's passages
  with it into `studio_vectors`, beside the offline `gvec`. The endpoint
  comes from `STUDIO_EMBED_ENDPOINT` (or `--embed-endpoint`), the token
  from `STUDIO_EMBED_API_KEY`, and the model list from
  `STUDIO_EMBED_MODELS` (or `--embed-models`).
- `index.Settings.EmbedModel` and the TypeScript settings: the per-library
  choice, validated against `STUDIO_EMBED_MODELS` and persisted. The depth
  record keeps the model the index was built with (`DepthRecord`,
  `depthState.ts`), so a change of it runs the meaning pass over the whole
  folder at the next sync.
- `search.QueryVectors` embeds the query with every configured endpoint
  model; the walk keeps each model's rank and `gufi.FuseRows` fuses them.
- `extdb.Embedder` with `Endpoint`: writes whole-chunk vectors at the
  model's own dimensions into an artifact's `studio_vectors`, with the
  model's name and provenance. `VecShards` turns those into the `ext_*`
  vector shards a converted library's walk reads. This is the external
  database preview's path, independent of the per-folder table above: a
  converted library's vectors are made with its endpoint model here, and
  the conversion's record keeps the model and the endpoint, so choosing
  another model or removing the endpoint drops the old vectors from the
  artifact and the spread tree and rewrites every shard. `studio-remote
  extdb --embed-model` and a build on another system pass the same
  endpoint through, so a library converted there holds its model's
  vectors too.

An endpoint-only deployment (no offline MiniLM model installed) still
skips the meaning pass, as it did before: the pass writes `gvec` and
chunks its text with the offline model, and the endpoint model rides
beside it.
