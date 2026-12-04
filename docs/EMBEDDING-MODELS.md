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
vectors carry, so a query embedded by that model matches them and a
library that changes model keeps the old vectors until its next meaning
pass, when they are re-embedded.

The endpoint is deployment-wide:

| Variable | Use |
|---|---|
| `STUDIO_EMBED_ENDPOINT` | the API root, e.g. `http://127.0.0.1:8000/v1`; `/embeddings` is appended |
| `STUDIO_EMBED_API_KEY` | the bearer token, if the endpoint needs one |
| `STUDIO_EMBED_MODELS` | comma-separated model names the search may embed queries with |

## Whole chunks

The offline MiniLM cuts each passage to its 256-token context, so only
about the first 800 characters of a 1,000-character passage are embedded.
An endpoint model is asked for the whole chunk, as read, with no
truncation (`extdb.Embedder` with `Endpoint` set, `MaxChars` 0). Set
`MaxChars` only for a model whose context is shorter than a passage.

## Query vectors, per-model K and rank fusion

The walk embeds the query once per model a library holds. Each model's
vectors are a rank of their own:

- `gufi.QueryVector.K` is that model's vector limit per directory. Zero
  keeps the walk's shared limit and fuses that group as one kind (the
  MiniLM truncation patterns, which share one vector).
- Distributions from different models are never compared. The one-pass
  walk gives each model its own kind (`v1`, `v2`, ...), ranks inside the
  kind, and fuses the kinds with reciprocal rank fusion (`RRFK` 60). The
  final rows report every vector kind as `v`.
- `embed.DefaultK(name)` is the starting K: 5 for bge-small, which is the
  one measured model that keeps 98% of its recall at 5, and 10 for the
  others and for unrecognized names. The evaluation harness measures a
  model's real value (`recommendedK`); use that when adopting a model.

## Evaluation

`server-go/cmd/emb-eval` measures a model on a retrieval set: real
documents, natural questions, and the documents that answer each. For
each model it embeds the documents' passages and the queries, ranks
documents by their best passage, and reports recall@K, MRR, nDCG, cost
(tokens, characters, time, dollars for a priced endpoint) and a K default:
the smallest K whose recall reaches 95% of the model's best recall, never
below 3.

The set in `server-go/testdata/embed-eval` is built from the project's own
documentation (trimmed to the first ~12,000 characters, the passages an
index embeds) with 20 questions and their answers.

```
cd server-go
go run ./cmd/emb-eval \
  -corpus testdata/embed-eval \
  -model 'name=minilm;kind=onnx;dir=/path/to/minilm-l6' \
  -model 'name=bge-small;kind=openai;base=http://127.0.0.1:8000/v1;model=BAAI/bge-small-en-v1.5;price=0.02' \
  -md results.md -out results.json
```

A model spec is semicolon-separated `key=value`:

- `kind=onnx` `dir=/folder/with/model.onnx`
- `kind=openai` `base=URL` `model=NAME` [`keyenv=VAR`] [`price=USD-per-million-tokens`] [`dims=N`] [`batch=N`]

The harness knows nothing of a particular backend beyond `Vectorizer`;
adding another is a small adapter.

### Measured

`bench/run.sh` starts an OpenAI-compatible endpoint over fastembed and
runs the harness over this set with five models; its output is
`bench/results.md` and `bench/results.json`:

| model | dims | recall@1 | recall@3 | recall@5 | recall@10 | recall@20 | MRR | nDCG@10 | K default |
|---|---|---|---|---|---|---|---|---|---|
| all-MiniLM-L6-v2 | 384 | 62.5% | 87.5% | 87.5% | 97.5% | 100% | 0.847 | 0.850 | 10 |
| bge-small-en-v1.5 | 384 | 65.0% | 85.0% | 97.5% | 100% | 100% | 0.860 | 0.875 | 5 |
| bge-base-en-v1.5 | 768 | 67.5% | 87.5% | 90.0% | 97.5% | 100% | 0.881 | 0.876 | 10 |
| gte-base | 768 | 67.5% | 77.5% | 92.5% | 100% | 100% | 0.868 | 0.870 | 10 |
| nomic-embed-text-v1.5 | 768 | 65.0% | 87.5% | 90.0% | 97.5% | 100% | 0.842 | 0.850 | 10 |

The larger models buy a few points of recall@1 over MiniLM at 3x to 11x
the CPU time (7.5 s to 1m34s for 178k characters); none is a clear win on
15 documents, so the numbers are a starting point, not a verdict.

## What is wired and what is not

In this branch:

- `embed.OpenAI`: the OpenAI-compatible client (batched, retries 429 and
  5xx, normalizes, reports usage).
- `extdb.Embedder` with `Endpoint`: writes whole-chunk vectors at the
  model's own dimensions into an artifact's `studio_vectors`, with the
  model's name and provenance. `VecShards` turns those into the `ext_*`
  vector shards the walk reads.
- `index.Settings.EmbedModel` and the TypeScript settings: the per-library
  choice, validated and persisted.
- `search.QueryVectors` embeds the query with every configured endpoint
  model; the walk fuses the models by rank with per-model K.

Not yet wired: the live index pass (`studio-server embed`) still writes
the offline MiniLM's `gvec` table only. An endpoint model's vectors reach
the index through the ext artifact and shard path, but the main-folder
meaning pass does not call the endpoint embedder yet. Until it does, a
library set to an endpoint model keeps its MiniLM vectors; the query side
and the K/RRF contract above are ready for the pass.
