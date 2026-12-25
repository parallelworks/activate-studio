# ACTIVATE Studio architecture

ACTIVATE Studio is a web interface over a knowledge base directory (the configured `KB_ROOT`): a chat assistant with tool calling grounded in the corpus, a library (file tree, document viewer, upload, reorganisation, labels), search (full text plus semantic), a structured query interface, and an OpenAI-compatible endpoint that serves the corpus as a model. It runs against any OpenAI-compatible model endpoint and integrates with the Parallel Works ACTIVATE platform for model access, workflow and cluster tools, per-user identity, and session serving. The retrieval layer is built on GUFI, the Grand Unified File Index from LANL (github.com/mar-file-system/GUFI). This document explains how each layer works and why it is shaped this way.

```mermaid
flowchart LR
    UI["Web UI<br/>chat / library / search / query"] --> STUDIO
    EXT["OpenAI-compatible and MCP clients<br/>(piko, SDKs)"] --> STUDIO
    STUDIO["Studio server<br/>assistant, endpoints, indexer"] --> KB
    STUDIO --> MODEL["Any OpenAI-compatible<br/>model endpoint"]
    KB[("Knowledge base<br/>files + labels + GUFI index")]
    PLATFORM["ACTIVATE platform (optional)<br/>identity / workflows / agents"] -.-> STUDIO
```

## 1. The index

GUFI represents a filesystem as a parallel tree of SQLite databases. `gufi_dir2index` walks the source tree and creates, for every source directory, a matching directory in the index containing one `db.db`. Each `db.db` holds the metadata of that directory's files: name, inode, size, mtime, mode, owner, xattrs. Views such as `vrpentries` and `vrsummary` present entries and per-directory rollup totals.

The index lives at `$INDEX_BASE/gufi/<basename of KB_ROOT>/`, where `INDEX_BASE` defaults to `index/` beside the code and is usually pointed at durable storage instead. That extra level is the one `gufi_dir2index` adds for the source directory, and both the full rebuild (`indexer/reindex.sh`) and the server's incremental passes write into it; flattening it leaves a rebuilt index the server never reads. Alongside the tree, `INDEX_BASE` holds the extract cache, rendered PDF pages, settings, the credential vault, saved queries, conversations, and the embedding model, so a deployment can rebuild its working directory without losing state. The build leaves out the folders named in `INDEX_BASE/skip-dirs.txt`, its `--skip-file`, which the folder scans and the text passes read too, and the documents and text passes read no file of a type in `skip-types.txt` (a library built here has its own pair; CUSTOMIZATION.md, "Folders left out of the index"); the folders of files still arriving (`.studio-upload-*` and `.studio-transfer-*`), whose names end in something random, are taken out of the tree just built, before anything reads it. Other dot folders and dot files are indexed, and the sync scans the same folders and files, so it follows changes to them.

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

Expensive extractions are cached in `$INDEX_BASE/extract/<relpath>.txt` (a name too long for a directory entry, 255 bytes, has its entry under the name cut to 234 bytes with a hash of the whole of it), each entry carrying a stamp naming the size, mtime, ctime and SHA-256 its source had when it was read: after downmark's provenance line where the entry has one, or on a first line of its own, and skipped by the readers as they skip the provenance line. An entry is current while its source keeps those stats, with no read. A new size is read again. The same size with a time moved (a label, a share, a `chmod`, a save with no change, or a copy that kept the old times: `cp -p`, `scp -p`, `touch -r`) is hashed, and only a different content is read again. An entry from before the stamp, or one carrying only a size and mtime, is current while it is newer than its source's last change and is otherwise read again and stamped, since nothing in it says what content it came from. Since entries are kept by path, a file's entry is used for it only while the file at that path is still the one the pass listed; one put in its place since waits for the next pass. Windows gives Python no ctime (`st_ctime` is the creation time there), so the ctime is recorded as 0 there. Only images cache an empty result, where a picture with no text is a real answer; a document that extracted to nothing is retried on the next pass, so it indexes once the reader for its format is installed. `GET /api/index/extractors` reports which readers this host has, and the Stats page names any format that can only be indexed by filename. A symbolic link to a file in the library is indexed with that file's text, as the viewer shows it; a link to a file outside the library, or one that loops, is indexed by name only, so a link to `~/.ssh/id_rsa` never makes the key searchable. Links to folders are not followed.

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
- Filename: the same fan-out with a `LIKE` on entry names. SQLite's `LIKE` folds ASCII letters alone and GUFI's SQLite has no ICU, so a query with other letters is matched in both Unicode forms (NFC and NFD, the form macOS often writes names in), lowered, against the name with the capitals of those letters replaced (`likeOver` in `internal/gufi/search.go`): a second `LIKE` where the two forms differ, and one `replace()` per distinct accented or non-Latin letter of the query; an ASCII query runs as before.
- Semantic: the query is embedded once per model the index holds: by the ONNX model in a Python worker the server keeps running (`indexer/embed_query.py`, started at the first search, stopped after ten idle minutes), or by sqlite-lembed for `minilm384` vectors. One `gufi_sqlite3` process then ATTACHes each directory db in turn and takes its top chunks by vector distance, joined to `gchunks` for the excerpt. A directory whose db has no `gvec` table is skipped by reading `sqlite_master` first, because one such directory used to abort the whole vector pass and silently reduce search to full text.

`blendHits()` merges the three modes without letting one starve the others: full-text hits lead, a share of the result budget is reserved for semantic hits, filename matches fill gaps, and duplicates collapse by path. Every result set is annotated with labels (section 5), and a label filter can be applied to any of them.

## 5. Labels

Labels are stored on the files themselves. The primary store is the `user.studio.tags` xattr, so a label survives a move or rename because it belongs to the inode, and GUFI indexes it with the rest of the metadata. Filesystems that refuse xattrs (several network filesystems do) fall back to an overlay keyed by `fsid.inode` with the birth time recorded for validation, which is the convention GUFI's own tooling uses; `reapplyTagOverlay` rejoins the overlay to the rebuilt index on inode after every incremental pass and refreshes the path it stores. An apply also writes the label into the index in place, against the inode the index holds for the path: a folder copied or restored since it was indexed keeps its names and mtimes, so the incremental pass does not revisit it, but its files have new inodes, and a row keyed by the new one would join to nothing.

A label on a directory applies to everything beneath it, so a corpus can be organised by folder and filtered by label without labelling each file. `GET /api/tags` returns the vocabulary with counts, which the chat scope selector, the query builder, and search filters all read.

`server/src/labeling.ts` proposes labels for material that has none. It reads the opening text of each unlabelled file, reuses the existing vocabulary wherever it fits, and proposes new labels only where nothing existing describes the material. Nothing is applied: proposals return for review in the Library, or to the assistant through the `suggest_labels` tool, which is told to apply them with `apply_labels` once the user agrees. It reads with whichever model is answering the conversation, so it needs no configuration of its own.

## 6. Assistant: retrieval as tools

The chat backend (`server/src/chat/`) is a server-side tool-calling loop against an OpenAI-compatible model endpoint, selected by `OPENAI_BASE_URL`/`PW_GATEWAY_URL` and defaulting to the ACTIVATE gateway. The browser never holds a credential.

The system prompt is composed at startup: an instruction to ground answers in the KB and cite paths, corpus statistics, the account's workflow list, and, when the knowledge base carries its own `CLAUDE.md` conventions file, that file in full, so its rules on tone, terminology, and claims not to make bind chat output. Today's date is injected per request so deadline questions distinguish past from upcoming.

The model chooses among the knowledge tools (`search_kb`, `read_kb_file`, `read_original`, `list_kb_dir`, `list_libraries`, `query_corpus`, `get_labels`, `suggest_labels`, `apply_labels`), the platform tools (`list_workflows`, `list_github_workflows`, `get_workflow`, `compose_workflow`, `run_workflow`, `workflow_runs`, `workflow_run_detail`, `list_sessions`, `pw_help`, `list_clusters`, `cluster_command`), the piko agent tools (`agent_sites`, `agent_sessions`, `start_agent`, `agent_status`, `agent_steer`, `agent_goal`, `agent_approve`, `agent_stop`, and `start_agent_daemon`, which waits for the user's approval), and the display and extension tools (`show_in_viewer`, `use_skill`, `studio_docs`). Any of them can be disabled per deployment, and file-based extensions can add more (section 9).

The loop runs up to `MAX_TOOL_ITERATIONS` (24) gateway turns. Tool calls within one turn execute concurrently, six at a time, because a research question routinely issues six searches whose latency used to add up in series. Identical repeated calls are served from a per-request cache with a do-not-repeat note; on budget exhaustion a final no-tools turn forces an answer from what was gathered. Tool activity streams to the browser over SSE, with keepalives so a long turn is not cut by an idle proxy.

Top-k chunks are not stuffed into every prompt. The model searches, reads whole files when snippets are not enough, follows cross-references, and cites the paths it used.

## 7. Identity and credentials

Identity comes from one of two places. With `AUTH_JWKS_URL` set, the platform's session proxy supplies a verified JWT per request (`server/src/auth.ts`). With `OIDC_ISSUER` and `OIDC_CLIENT_ID` set, the Go server in front of Node is an OpenID Connect relying party of any provider with a discovery document, ACTIVATE's included (`server-go/internal/auth`): the authorization code flow with PKCE, state and nonce, the ID token checked against the provider's keys, issuer and the client ID as audience, and a server-side session whose ID is the only thing the browser holds (an HttpOnly, SameSite=Lax cookie). A request with a valid proxy JWT is that JWT's user; otherwise the session cookie decides. Where the Go server starts Node, it verifies both and passes the user to Node in a short-lived token signed with a key only it holds (docs/GO-PORT.md, Stage 1); Node's `req.user` (`server/src/identity.ts`) is the same either way, so nothing downstream knows which one answered.

The provider's tokens identify the person and do nothing else. They are never sent to the platform API or a model gateway, and on ACTIVATE they could not act there: application tokens are signed with a key set no platform authentication path accepts. Acting as the person stays on their own platform key in the vault. With `offline_access` the refresh token is rotated each time the access token expires, which also makes the provider decide again whether the person may still sign in; concurrent requests share one refresh, since a refresh token is single use. Without it a sign-in lasts `OIDC_SESSION_MAX_AGE_SEC`. Sessions are kept across restarts in `INDEX_BASE/oidc-sessions.enc`, encrypted with AES-256-GCM under `INDEX_BASE/.oidc-session-key` (written 0600).

The username is a name from the provider, not a host account. `AUTH_ACCOUNT_CLAIM`, `AUTH_UID_CLAIM` and `AUTH_GID_CLAIM` name the claims that carry a host account, uid and gid where a provider releases them; the values are recorded on `req.user` and nothing acts on them yet (MULTI-USER.md, Identity mapping).

That identity drives three things: conversations are stamped with an owner and the chat rail defaults to showing your own, a chat saved to a library records who wrote it, and model credentials are per user.

Personal credentials live in a vault beside the index (`server/src/credentials.ts`), encrypted with AES-256-GCM under a key file written 0600, and never leave the server: status APIs expose the last four characters and timestamps only. A key can be stored or held in memory for a session. The interface states the trust model: a key pasted here is available to the server and its operator.

Four postures are supported. A single-user deployment runs on the deployment credential, which is that person's own (Stop using the pw CLI sets it aside). `DISABLE_PERSONAL_KEYS` refuses personal keys entirely. The default lets each user add their own; with sign-in on, the deployment credential is never lent to a person, and is used only for the Studio's own housekeeping (its sign-in renewal, registering the grounded model at `/v1`, its icon, image descriptions while indexing, reading its workflow collection). Models may fall back to an OpenAI-compatible endpoint the administrator set or the sidecar. `REQUIRE_PERSONAL_KEY` refuses those for chat, model listing and label suggestions, and has a person's own bucket library describe its images with its owner's key, while leaving browsing, search, and ingestion open to everyone.

Key sharing (one user's key promoted for everyone) is removed: each person uses their own ACTIVATE sign-in or key.

## 8. The /v1 surface

`server/src/ragProxy.ts` serves an OpenAI-compatible endpoint at `/v1`, so any OpenAI-speaking client can use the corpus as a model. Two models are offered. `studio-agent[/<model>]` runs the full assistant pipeline on the server and returns a finished, cited answer: slower, several model calls per question, and unaffected by a calling harness that would otherwise take over the retrieval. `studio-rag[/<model>]` injects retrieved context blocks into a single call: fast, and suited to plain chat interfaces. Either can be hidden from model listings while remaining callable by name. Where people sign in, `studio-agent` (and `studio-voice`) is refused and not listed, since `/v1` does not know which person is calling and the agent runs the Studio's tools. Callers authenticate with their own key; `X-RAG-Top-K`, `X-RAG-Tags` and `X-RAG-Off` tune retrieval per request. `server/src/ragEndpoint.ts` registers the surface in the platform's model catalog through `pw endpoints run --openai`, and the settings page shows the last fifty calls with their model, credential source, duration, and retrieval terms.

## 9. Ingestion, reorganisation, and the sweep

`POST /api/kb/upload?dir=<rel>` accepts multipart files; `POST /api/kb/upload-url` fetches a URL (PDF saved raw; HTML reduced to text with provenance; other text saved as-is). Files land in the chosen directory, which is created on demand; excluded and dot-directories are refused and filenames are sanitized.

A file over 16 MB goes up in parts: `POST /api/kb/upload-parts?dir=<rel>` with `{path, size}` checks the free space and answers an id and the part size, `PUT /api/kb/upload-parts/<id>/<n>` takes one part as its body, `POST .../finish` puts the file in place and `DELETE` drops it. The parts are written at their offset into one file in a folder `.studio-upload-*` beside the destination, mode 700, which only the person who started the upload can write to; the file is renamed into place when every part is in and its size matches. A library on a cluster takes each part with `dd` over the person's own session. An upload with no part for 30 minutes is removed, as are the ones a stopped Studio left. A request that carries whole files keeps its limit of 200 MB a file.

Indexing ran inside the upload request until recently, holding it open for the whole pass. With `index=0` the request returns as soon as the files are on disk, and the browser asks for one indexing pass afterwards through `POST /api/index/job`, polling it as its own phase. Uploads send several requests at a time with byte-level progress and can be cancelled; files already sent remain, and the panel reports how many.

Material can be reorganised in place: `POST /api/kb/move`, `/api/kb/copy` and `/api/kb/rename` move, duplicate and rename files and directories, refusing a move into a directory's own subtree and reporting refusals per path rather than failing the batch. Derived artefacts (extracted text, rendered PDF pages, parsed 3D models) are keyed by path, so a move or rename carries them; a copy leaves them to be rebuilt. Both ends are re-indexed before the response, and labels follow because they belong to the inode. A bulk move runs as a watchable job (`server/src/jobs.ts`) rather than one long request.

Incremental indexing (`server/src/indexing.ts`) runs `gufi_dir2index` on the touched subtree into a staging directory, then the document, text and embedding phases on that copy, from the caches where nothing changed, and swaps it into the live index when done. Every index change, from a whole-folder build to one folder after an upload and the sweep, is a job in one queue, run one at a time, with phases that report their own counts; see [REFERENCE.md](REFERENCE.md#indexing).

Files also arrive by scp, generators, and git. A background sweep (default every 300 seconds) walks the corpus and computes, per directory, the newest mtime and the newest ctime among the directory and its direct files; a directory where either grew is re-indexed, and disappeared ones removed. The ctime catches a file written over in place with its old mtime kept (`cp -p` or `scp -p` onto an existing name, `touch -r`), since a write always moves it; a change of permissions or extended attributes moves it too, and re-indexes that directory. A directory whose inode differs from the one recorded at its path is re-indexed too: a folder put back from an earlier copy (`mv beta beta-old; mv beta-copy beta`) brings directories whose times are older than those recorded for the ones they replace. The ctimes and inodes are kept beside the state file (`sweep-state-ctime.json` and `sweep-state-ino.json`, and `sync-state-ctime.json` and `sync-state-ino.json` for a library built here); a state from before them is compared by mtime until its first sweep records them, so an upgrade does not re-index everything. On first startup with no state file the sweep primes rather than rebuilding an index that already exists. A write into a folder's database stopped in the middle (a label's, when the Studio or its host stops) leaves SQLite's journal, or a WAL database's log, beside it, kept by the path; played over a new database put in its place, it would bring back pages of the old one. So before the sweep puts a folder's new database in place, SQLite finishes the stopped write on the old one, opened for writing with its write lock taken, which waits for a write still going on. Where it cannot, the journal, log and shared memory file are removed once the new database is in place, never before, and the folder is read again at the next sweep. A folder that does not change keeps its journal until the next write into its database, which finishes it, and until then can be read only by GUFI's readers, which see the file as the stopped write left it.

The sweep also checks the index itself, not only the files. Every folder database the Studio writes carries a stamp (`studio_stamp`: the source folder's device and inode, a digest of the index settings, a build number, and the names of the external database files written from it), and `sweep-state-ids.tsv` (`sync-state-ids.tsv` for a library built here) records the inode, size, modified time, mode and owner of each index folder, its `db.db` and those files. Each sweep stats them; a folder whose database is missing, or whose files differ from the record, has its database opened read-only and judged. One whose stamp names this folder and these settings and is still as new as its folder, as after `cp -a` from a backup, is kept and its permissions put back; one replaced by another tool (`gufi_incremental_update`, `gufi_dir2index`), built at other settings, or older than its folder is indexed again. With the record lost, every database is judged once and the record rebuilt. A database GUFI reports as damaged during a search ("database disk image is malformed", "file is not a database") is checked with `quick_check` at the next sweep, which starts within seconds, and indexed again if it fails; **Check index** (`POST /api/index/check-index`, `POST /api/libraries/{id}/check-index`) runs `quick_check` on every database. The main library keeps a build state (`build-state.json`) as added libraries do: **Delete index** sets it to deleted, so no sweep builds the index again, and an index lost while ready is built again in full. A folder renamed is recognised by the device and inode in its old database's stamp, when exactly one gone folder and one new one match: its index and extract cache move with it (through a staging folder, noted in `move-intent.json` so a stop is undone at the next start), only its own database is rebuilt, and nothing below it is read again unless it changed, text is filtered per file, or it has external database files. The log and footer say why each folder was indexed again.

When the corpus directory is missing or empty, the app seeds it with a small starting layout and a README naming the deployment. It only ever runs on an empty corpus.

## 10. Need-to-know

The GUFI security model is that the index is just a filesystem: directory permissions in the index replicate the source, queries run as a user, and a user's queries never enter directories they cannot read. Extracted content is protected the same way, because the fts5 and vector tables live inside the per-directory dbs.

The server itself runs as one user, and every query runs as that user. Platform identity, from the session proxy or an OIDC sign-in, separates people for credentials, conversation ownership, and attribution, but it does not yet run queries under the caller's uid. A deployment where the corpus contains material some readers must not see needs that work first: queries executed under the caller's uid (GUFI's tools support this) and extracted content moved into GUFI's permission-permutation external databases, which encode file-level read permissions as database file modes. Until then, point the app at a corpus its whole audience may read. [`ACCESS-CONTROL.md`](ACCESS-CONTROL.md) covers the deployments that give user and group access today.

## 11. Deployment

Three paths, all driven by `deploy/workflow.yaml` as a platform workflow:

- **github**: downloads a release's Linux app (`activate-studio-linux-x86_64.tar.gz`: the Go server, the interface, GUFI, tesseract and the embedding model) and runs it. Nothing is built on the resource; a relaunch on the same release keeps the app in place.
- **bundle**: the same file, staged in a bucket, for hosts without GitHub access.
- **container**: runs the Apptainer image built from a release's Linux app with `deploy/app-go.def`, staged in a bucket. The image pins the Go server, GUFI, the embedding model, and the document extractors, so it does not depend on what the host provides, such as an old default python, a stale corepack shim, or an assembler that rejects the CPU's newest instructions. The recipe runs under `set -e` and checks that the server starts and that every bundled library resolves before the image is sealed.

The corpus and the index live on shared storage; everything derived (the app, and for the container its image) belongs on local disk, which measured about 55 times faster for small-file writes on the deployment that prompted the split. Presentation is deployment configuration: app name, brand icons for light and dark, starter prompts, starter directories, and a classification banner with its own text and colour, drawn only when the app is open on its own so it is not duplicated inside the platform frame.

`docs/CUSTOMIZATION.md` covers file-based extensions: `tools/*.json` add chat tools, `skills/*.md` are instruction sets loaded on demand, and `agents/default.md` is appended to the system prompt as standing instructions.

## 12. Runbook

- Full rebuild: Settings, Indexing, Libraries, Update index, or `POST /api/index/build` (the server's job, with phases, stop and a log; see [REFERENCE.md](REFERENCE.md#indexing)); before the server starts, `indexer/reindex.sh` runs the same phases with the Go server's passes, or the Python steps where there is no Go server (`INDEX_THREADS` for the threads, `SKIP_EMBED=1` to skip vectors).
- Extraction is covered end to end by `pnpm test`, which runs the real pipeline over `testdata/corpus` and asserts on the text that reaches the fts5 tables; see `testdata/README.md`.
- GUFI toolchain: `indexer/setup_gufi.sh` builds from source and fetches the embedding models and the ONNX packages (`indexer/fetch_embed.py`).
- Serve as a platform session: `deploy/run_endpoint.sh` wraps `pw endpoints run`.
- Web rebuilds do not need a server restart (static assets are served per request). Server code changes need a restart of the endpoint process, which owns the session: killing the node process alone deletes the session.
- Health: `GET /healthz`, `GET /api/index/status` (the running job and its phases, recent jobs with their times, sweep timing, last error), `GET /api/index/log` (the index log), `GET /api/index/extractors` (what this host can read).
- Known failure modes: lembed segfaults on token-dense chunks are handled by the 800/400 caps; a directory that still fails is logged and remains covered by full-text search. Endpoint tunnels can report offline while the local process lives; restart the endpoint process.

## 13. File map

```
server/src/
  main.ts          Fastify bootstrap, static serving, seeding, sweep timer
  config.ts        paths, exclusions, limits, tool-iteration budget
  kb.ts            safe path resolution, tree listing, file preview, cache paths
  gufi.ts          gufi_query/gufi_sqlite3 wrappers, three query paths, blending
  indexing.ts      index jobs (build, folder, sweep, delete) and their phases, status, folder reconcile
  indexRoutes.ts   /api/index/* routes; indexLog.ts the index log; indexSettings.ts threads and readers
  extractors.ts    which readers this host has, per file type
  jobs.ts          background jobs with progress (moves, indexing passes)
  move.ts          move, copy, rename plus their bookkeeping
  uploads.ts       multipart and URL ingestion
  tags.ts          label read/write, inheritance, vocabulary, overlay reapply
  tagsOverlay.ts   inode-keyed label store for filesystems without xattrs
  labeling.ts      label proposals for unlabelled material
  credentials.ts   per-user credential vault
  auth.ts          platform JWT verification
  conversations.ts chat history, ownership, saved transcripts
  attachments.ts   chat attachments
  preview.ts       office-to-PDF conversion, PDF page rendering
  model.ts         3D model parsing and cache
  query.ts         structured query builder backend
  ragProxy.ts      OpenAI-compatible /v1 surface
  ragEndpoint.ts   platform registration of that surface
  settings.ts      runtime-editable deployment settings
  extensions.ts    file-based tools, skills, agent instructions
  seed.ts          first-run corpus layout
  workflowCompose.ts  compose workflows into one that runs them as subworkflows
  routes.ts        KB/search/workflow/index/label REST routes
  chat/gateway.ts  OpenAI-compatible streaming client, credential resolution
  chat/tools.ts    tool schemas and executors
  chat/context.ts  system-prompt composition
  chat/routes.ts   SSE tool loop, concurrent tool execution, key management
web/src/
  App.tsx          left nav shell, view switching, hash navigation
  lastLocation.ts  per-tab restore of the open view
  views/           Assistant (ChatView), Library, Search, Query, Stats, Settings, Help
  components/      Explorer, Viewer, ClassificationBanner, DagViewer, TagMenu
  upload.ts        batched upload with progress and cancellation
  accents.ts       theme tokens derived from the platform's palette
  adapter.ts       ChatAdapter over the server SSE endpoint
indexer/
  setup_gufi.sh    toolchain build
  reindex.sh       full rebuild (studio-server text and embed; the Python steps without a Go server)
  enrich.py        text extraction into fts5 words tables (--subdir for incremental)
  embed.py         chunking and vec0 embeddings (--subdir for incremental)
deploy/
  workflow.yaml    platform workflow: github release, bundle, or container deployment
  app-go.def       Apptainer image recipe (app.def: the Node version's)
  run_endpoint.sh  serve as a platform session
testdata/
  corpus/          synthetic documents covering every extracted format
  extraction.test.mjs  end-to-end pipeline test (pnpm test)
  expectations.json    what each file's indexed text must contain
  make-corpus.py   regenerates the fixtures deterministically
```
