# ACTIVATE Studio architecture

ACTIVATE Studio is a web interface over a knowledge base directory (the configured `KB_ROOT`): a chat assistant with tool calling grounded in the corpus, a library (file tree, document viewer, upload, reorganisation, labels), search (full text plus semantic), a structured query interface, and an OpenAI-compatible endpoint that serves the corpus as a model. It runs against any OpenAI-compatible model endpoint and integrates with the Parallel Works ACTIVATE platform for model access, workflow and cluster tools, per-user identity, and session serving. The retrieval layer is built on GUFI, the Grand Unified File Index from LANL (github.com/mar-file-system/GUFI). This document explains how each layer works and why it is shaped this way.

```mermaid
flowchart LR
    UI["Web UI<br/>chat / library / search / query"] --> STUDIO
    EXT["OpenAI-compatible and MCP clients<br/>(pw code, SDKs)"] --> STUDIO
    STUDIO["Studio server<br/>assistant, endpoints, indexer"] --> KB
    STUDIO --> MODEL["Any OpenAI-compatible<br/>model endpoint"]
    KB[("Knowledge base<br/>files + labels + GUFI index")]
    PLATFORM["ACTIVATE platform (optional)<br/>identity / workflows / agents"] -.-> STUDIO
```

## 1. The index

GUFI represents a filesystem as a parallel tree of SQLite databases. `gufi_dir2index` walks the source tree and creates, for every source directory, a matching directory in the index containing one `db.db`. Each `db.db` holds the metadata of that directory's files: name, inode, size, mtime, mode, owner, xattrs. Views such as `vrpentries` and `vrsummary` present entries and per-directory rollup totals.

The index lives at `$INDEX_BASE/gufi/<basename of KB_ROOT>/`, where `INDEX_BASE` defaults to `index/` beside the code and is usually pointed at durable storage instead. That extra level is the one `gufi_dir2index` adds for the source directory, and both the full rebuild (`indexer/reindex.sh`) and the server's incremental passes write into it; flattening it leaves a rebuilt index the server never reads. Alongside the tree, `INDEX_BASE` holds the extract cache, rendered PDF pages, settings, the credential vault, saved queries, conversations, and the embedding model, so a deployment can rebuild its working directory without losing state. The build leaves out the folders named in `INDEX_BASE/skip-dirs.txt`, its `--skip-file`, which the folder scans and the text passes read too (a library built here has its own; CUSTOMIZATION.md, "Folders left out of the index"); the folders of files still arriving (`.studio-upload-*` and `.studio-transfer-*`), whose names end in something random, are taken out of the tree just built, before anything reads it.

That index is the primary library. The server can mount others read only, each a GUFI tree with an optional source root, addressed by a `library` parameter that defaults to the primary; `server/src/libraries.ts` holds the registry and the probe, and `docs/LIBRARIES.md` describes the behavior.

Two properties of this design determine the rest of the system:

- Queries fan out per directory. `gufi_query` walks the index breadth-first with a thread pool and runs your SQL against every `db.db` independently, so a corpus-wide query is hundreds of small local queries.
- The index tree replicates the source tree's POSIX permissions. A query running as a user cannot descend into index directories that user could not read in the source. Need-to-know is inherited from the filesystem rather than reimplemented (section 10).

## 2. Enrichment: making file content searchable

GUFI indexes metadata; we add content. `indexer/enrich.py` walks the index tree and, for every directory db, rebuilds an fts5 virtual table:

```
CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)
```

One row per file: `tinode` is the source file's inode as text, `fname` its name, `wordf` the extracted text (capped at 500 KB). The inode is text rather than an integer because parallel filesystems issue inode numbers above SQLite's signed 64-bit limit, which raised OverflowError and failed the whole pass; every consumer joins on `CAST(tinode AS TEXT)` anyway, since GUFI stores `entries.inode` as TEXT and an uncast comparison matches nothing.

A folder with no text gets `words` as an empty plain table with the same columns (`tinode, fname, wordf, words, rank`) instead, and no `gchunks`: statements that name `words`, `bm25()`, `snippet()` and `MATCH` prepare there and find nothing, but the fts5 shadow tables and fts5 commands exist only where there is text. Nothing inserts into such a table: a row there would make every `MATCH` fail. A sync makes it a full-text table again once the folder has text.

Extraction is by suffix. Markdown, text, code, and config files are read directly. DOCX, PPTX, XLSX and legacy DOC convert to Markdown through [downmark](https://github.com/giraffesyo/downmark), a pure-Go document converter that ships on npm as a native binary per platform (`@giraffesyo/downmark` plus `@giraffesyo/downmark-<os>-<arch>`) with a WebAssembly fallback, so Office extraction needs nothing from the host: `server/src/preextract.ts` runs as a child process before each `enrich.py` pass (and from `reindex.sh`) and writes the cache entries `enrich.py` then reuses. Headings, tables, slide boundaries, speaker notes, chart data and equations survive, and the viewer renders the result. Should downmark fail on a document, `enrich.py` falls back to a standard-library reader, since the three formats are zipped XML; no Python document libraries are involved. Every entry downmark writes opens with a provenance line naming the converter (`<!-- extracted by downmark 0.10.0 -->`). That is what lets a later pass reconvert an entry an older downmark produced (per file, so an upgrade reaches a deployment that only ever indexes subtrees, which is every deployment), and what lets the server tell the viewer whether extracted text is Markdown, rather than inferring it from the suffix and rendering pdftotext's column-aligned output as though it had tables. The line is metadata: `GET /api/kb/file` reports it as `format: 'markdown'` and serves the text without it, `enrich.py` leaves it out of the `words` table and `embed.py` out of the passages it embeds, and search snippets drop it. An index written before that is cleaned in place at its next sync, once (`server/src/textCleanup.ts`): each `words` row that starts with the line loses it, nothing is extracted again, and a `.studio-text-clean` file in the index root records that it is done. Vectors embedded from a passage that held the line are kept; a library whose index was built on another system is cleaned at its next Rebuild, and its snippets drop the line meanwhile. PDFs take the same route where the native binary is installed: text pages extract directly, and scanned pages, including a scanned body under a typed header (downmark's `thin` OCR policy), are read through tesseract (up to 30 pages, bounded in time), with downmark marking the pages OCR filled in. `enrich.py` keeps `pdftotext -layout` (pypdf as a fallback) for hosts running the wasm, and applies the thin-text rule to every PDF, cached or not: a PDF whose text is thin for its page count is a scan, so its pages are rendered with `pdftoppm` and read with tesseract. Extracted text is written to `$INDEX_BASE/extract/<relpath>.txt` and reused for instant previews.

Expensive extractions are cached by source mtime. Only images cache an empty result, where a picture with no text is a real answer; a document that extracted to nothing is retried on the next pass, so it indexes once the reader for its format is installed. `GET /api/index/extractors` reports which readers this host has, and the Stats page names any format that can only be indexed by filename.

Images are indexed the same way, because indexing an image means producing text for it: OCR via tesseract, plus a two-to-four-sentence description from a vision model when one is configured. Both flow into the same fts5 tables and vector chunks as any document.

## 3. Vectors: the semantic layer

The same per-directory dbs carry the embedding store; there is no external vector database. `indexer/embed.py` runs two phases:

Phase A (plain sqlite3): chunk each file's `wordf` into a `gchunks` table (cid, tinode, fname, seq, ctext). Chunks are 1,000 characters with 120 overlap, at most 12 per file. Chunks that are less than 60 percent letters and spaces are dropped, and markup-heavy formats (svg, xml, html, css, json, csv) are excluded from embedding entirely; they remain in full-text search.

Phase B: the chunks the embedding cache lacks are embedded, and each db's vector table is written from the cache:

```
CREATE VIRTUAL TABLE gvec USING vec0(cid INTEGER PRIMARY KEY, fp384 float[384]);
CREATE TABLE gvecmodel (model TEXT);   -- the model the vectors come from
```

The model is all-MiniLM-L6-v2 (384 dimensions), through one of two backends. The default is ONNX Runtime with the model quantized to int8 (23 MB) and mean pooling over the tokens, the pooling the model was trained with (`indexer/embed_onnx.py`, model id `minilm-l6-mean-int8`). It needs onnxruntime, tokenizers and numpy, which the macOS app and the container carry and `indexer/fetch_embed.py` installs for a clone. Where they are missing, as on a remote host, the older backend runs: sqlite-lembed inside gufi_sqlite3 with a Q8 GGUF of the same model (25 MB, model id `minilm384`), which takes the first token's state rather than the mean and costs more than twice the CPU per chunk. sqlite-lembed does not truncate input, and token-dense text can exceed the model's context and segfault the process; 800 characters is safe for prose and nearly all code, and a 400-character retry covers the remainder. Each db's `gvecmodel` names its model (a db without one holds `minilm384` vectors), and a pass over one folder of an index on the other model embeds the whole index, so an index never mixes the two.

## 4. Query paths

Three retrieval modes run against the index, all in `server/src/gufi.ts`:

- Full text: `gufi_query -E` runs a per-directory SQL statement joining `vrpentries` to `words` with an fts5 `MATCH`. The query expression drops stopwords, quotes each remaining term, and joins with AND. `snippet()` produces the highlighted excerpt, with newlines flattened because the transport is delimiter-parsed lines.
- Filename: the same fan-out with a `LIKE` on entry names.
- Semantic: the query is embedded once per model the index holds: by the ONNX model in a Python worker the server keeps running (`indexer/embed_query.py`, started at the first search, stopped after ten idle minutes), or by sqlite-lembed for `minilm384` vectors. One `gufi_sqlite3` process then ATTACHes each directory db in turn and takes its top chunks by vector distance, joined to `gchunks` for the excerpt. A directory whose db has no `gvec` table is skipped by reading `sqlite_master` first, because one such directory used to abort the whole vector pass and silently reduce search to full text.

`blendHits()` merges the three modes without letting one starve the others: full-text hits lead, a share of the result budget is reserved for semantic hits, filename matches fill gaps, and duplicates collapse by path. Every result set is annotated with labels (section 5), and a label filter can be applied to any of them.

## 5. Labels