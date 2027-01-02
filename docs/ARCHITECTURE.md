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

The index lives at `$INDEX_BASE/gufi/<basename of KB_ROOT>/`, where `INDEX_BASE` defaults to `index/` beside the code and is usually pointed at durable storage instead. That extra level is the one `gufi_dir2index` adds for the source directory, and both the full rebuild (`indexer/reindex.sh`) and the server's incremental passes write into it; flattening it leaves a rebuilt index the server never reads. Alongside the tree, `INDEX_BASE` holds the extract cache, rendered PDF pages, settings, the credential vault, saved queries, conversations, and the embedding model, so a deployment can rebuild its working directory without losing state. The build leaves out the folders named in `INDEX_BASE/skip-dirs.txt`, its `--skip-file`, which the folder scans and the text passes read too, and the documents and text passes read no file of a type in `skip-types.txt` (a library built here has its own pair; DEPLOY.md, "Folders left out of the index"); the folders of files still arriving (`.studio-upload-*` and `.studio-transfer-*`), whose names end in something random, are taken out of the tree just built, before anything reads it. Other dot folders and dot files are indexed, and the sync scans the same folders and files, so it follows changes to them.

That index is the primary library. The server can mount others read only, each a GUFI tree with an optional source root, addressed by a `library` parameter that defaults to the primary; `server-go/internal/libraries/registry.go` holds the registry and the probe, and `docs/LIBRARIES.md` describes the behavior.

Two properties of this design determine the rest of the system:

- Queries fan out per directory. `gufi_query` walks the index breadth-first with a thread pool and runs your SQL against every `db.db` independently, so a corpus-wide query is hundreds of small local queries.
- The index tree replicates the source tree's POSIX permissions. A query running as a user cannot descend into index directories that user could not read in the source. Need-to-know is inherited from the filesystem rather than reimplemented (section 10).

## 2. Enrichment: making file content searchable

GUFI indexes metadata; we add content. The index's text phase (`server-go/internal/index/words.go`, also run as `studio-server text` by `indexer/reindex.sh`) walks the index tree and, for every directory db, rebuilds an fts5 virtual table (`indexer/enrich.py` does the same in a clone with no Go server):

```
CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)
```

One row per file: `tinode` is the source file's inode as text, `fname` its name, `wordf` the extracted text (capped at 500 KB). The inode is text rather than an integer because parallel filesystems issue inode numbers above SQLite's signed 64-bit limit, which raised OverflowError and failed the whole pass; every consumer joins on `CAST(tinode AS TEXT)` anyway, since GUFI stores `entries.inode` as TEXT and an uncast comparison matches nothing.

A folder with no text gets `words` as an empty plain table with the same columns (`tinode, fname, wordf, words, rank`) instead, and no `gchunks`: statements that name `words`, `bm25()`, `snippet()` and `MATCH` prepare there and find nothing, but the fts5 shadow tables and fts5 commands exist only where there is text. Nothing inserts into such a table: a row there would make every `MATCH` fail. A sync makes it a full-text table again once the folder has text.

Extraction is by suffix. Markdown, text, code, and config files are read directly. The rest is read by the documents phase, which the index job runs as a child process, `studio-server extract` (`server-go/cmd/studio-server/sub_extract.go` over `server-go/internal/extract`), before the text phase, which reads the cache entries it writes. DOCX, PPTX, XLSX, legacy DOC and PDF convert to Markdown through [downmark](https://github.com/giraffesyo/downmark), a pure-Go document converter built into the server binary, so they need nothing from the host. OpenDocument, PowerPoint 97-2003 and Excel 97-2003 files have readers of their own in the binary, and a DOCX, PPTX or XLSX that downmark rejects falls back to a plain reader of its zipped XML.

Headings, tables, slide boundaries, speaker notes, chart data and equations survive, and the viewer renders the result. Every entry downmark writes opens with a provenance line naming the converter (`<!-- extracted by downmark 0.10.0 -->`). That is what lets a later pass reconvert an entry an older downmark produced (per file, so an upgrade reaches a deployment that only ever indexes subtrees, which is every deployment), and what lets the server tell the viewer whether extracted text is Markdown, rather than inferring it from the suffix and rendering pdftotext's column-aligned output as though it had tables.

The line is metadata: `GET /api/kb/file` reports it as `format: 'markdown'` and serves the text without it, the text phase leaves it out of the `words` table that the embedder cuts its passages from, and search snippets drop it. An index written before that is cleaned in place at its next sync, once (`CleanIndexedText` in `server-go/internal/index/support.go`): each `words` row that starts with the line loses it, nothing is extracted again, and a `.studio-text-clean` file in the index root records that it is done. Vectors embedded from a passage that held the line are kept; a library whose index was built on another system is cleaned at its next Rebuild, and its snippets drop the line meanwhile.

In a PDF, downmark extracts text pages directly, and reads scanned pages, including a scanned body under a typed header, through tesseract (up to 30 pages, bounded in time), marking the pages OCR filled in. A PDF downmark does not convert is read with `pdftotext -layout` where it is installed, then with the PDF reader downmark is built on. A PDF whose text is still thin for its page count is a scan, so its pages are rendered with `pdftoppm` (or a built-in renderer where poppler is not installed) and read with tesseract (`server-go/internal/extract/pdf.go` and `ocr.go`). A `pdftotext` or `pdftoppm` that runs out of time keeps the pages it finished: those pages are read, and after `pdftotext` the PDF reader goes on from the next page. Extracted text is written to `$INDEX_BASE/extract/<relpath>.txt` and reused for instant previews. A document with more scanned pages than a build reads says which were not read on its entry's first line, which the index, the card, the viewer and `read_kb_file` carry (`server-go/internal/extract/pagesread`, [`LIBRARIES.md`](LIBRARIES.md#long-scanned-documents-read-in-part)).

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

Three retrieval modes run against the index, in `server-go/internal/search` over the GUFI wrappers in `server-go/internal/gufi`:

- Full text: `gufi_query -E` runs a per-directory SQL statement joining `vrpentries` to `words` with an fts5 `MATCH`. The query expression drops stopwords, quotes each remaining term, and joins with AND. `snippet()` produces the highlighted excerpt, with newlines flattened because the transport is delimiter-parsed lines.
- Filename: the same fan-out with a `LIKE` on entry names. SQLite's `LIKE` folds ASCII letters alone and GUFI's SQLite has no ICU, so a query with other letters is matched in both Unicode forms (NFC and NFD, the form macOS often writes names in), lowered, against the name with the capitals of those letters replaced (`likeOver` in `internal/gufi/search.go`): a second `LIKE` where the two forms differ, and one `replace()` per distinct accented or non-Latin letter of the query; an ASCII query runs as before.
- Semantic: the query is embedded once per model the index holds: by the ONNX model in a child process the server keeps running (`studio-server embed-query`, `server-go/internal/embed/queries.go`, started at the first search, stopped after ten idle minutes), or by sqlite-lembed for `minilm384` vectors. One `gufi_sqlite3` process then ATTACHes each directory db in turn and takes its top chunks by vector distance, joined to `gchunks` for the excerpt. A directory whose db has no `gvec` table is skipped by reading `sqlite_master` first, because one such directory used to abort the whole vector pass and silently reduce search to full text.

`BlendHits` (`server-go/internal/search/scopevt.go`) merges the three modes without letting one starve the others: full-text hits lead, a share of the result budget is reserved for semantic hits, filename matches fill gaps, and duplicates collapse by path. Every result set is annotated with labels (section 5), and a label filter can be applied to any of them.

## 5. Labels

Labels are stored on the files themselves. The primary store is the `user.studio.tags` xattr, so a label survives a move or rename because it belongs to the inode, and GUFI indexes it with the rest of the metadata. Filesystems that refuse xattrs (several network filesystems do) fall back to an overlay keyed by `fsid.inode` with the birth time recorded for validation, which is the convention GUFI's own tooling uses; `ReapplyOverlay` (`server-go/internal/kb/tags.go`) rejoins the overlay to the rebuilt index on inode after every incremental pass and refreshes the path it stores. A program that saves by putting a new file at the path leaves the label with the old inode; the sync carries it over (`server-go/internal/index/saves.go`, [`REFERENCE-LIBRARY.md`](REFERENCE-LIBRARY.md#labels)).

An apply also writes the label into the index in place, against the inode the index holds for the path: a folder copied or restored since it was indexed keeps its names and mtimes, so the incremental pass does not revisit it, but its files have new inodes, and a row keyed by the new one would join to nothing.

A label on a directory applies to everything beneath it, so a corpus can be organised by folder and filtered by label without labelling each file. `GET /api/tags` returns the vocabulary with counts, which the chat scope selector, the query builder, and search filters all read.

`suggestLabels` in `server-go/internal/chat/kbtools.go` proposes labels for material that has none. It reads the opening text of each unlabelled file, reuses the existing vocabulary wherever it fits, and proposes new labels only where nothing existing describes the material. Nothing is applied: proposals return for review in the Library, or to the assistant through the `suggest_labels` tool, which is told to apply them with `apply_labels` once the user agrees. It reads with whichever model is answering the conversation, so it needs no configuration of its own.

## 6. Assistant: retrieval as tools

The chat backend (`server-go/internal/chat`, with the model client in `server-go/internal/llm`) is a server-side tool-calling loop against an OpenAI-compatible model endpoint, selected by `OPENAI_BASE_URL`/`PW_GATEWAY_URL` and defaulting to the ACTIVATE gateway. The browser never holds a credential.

The system prompt is composed at startup: an instruction to ground answers in the KB and cite paths, corpus statistics, the account's workflow list, and, when the knowledge base carries its own `CLAUDE.md` conventions file, that file in full, so its rules on tone, terminology, and claims not to make bind chat output. Today's date is injected per request so deadline questions distinguish past from upcoming.

The model chooses among the knowledge tools (`search_kb`, `read_kb_file`, `read_original`, `list_kb_dir`, `list_libraries`, `query_corpus`, `get_labels`, `suggest_labels`, `apply_labels`), the platform tools (`list_workflows`, `list_github_workflows`, `get_workflow`, `compose_workflow`, `run_workflow`, `workflow_runs`, `workflow_run_detail`, `list_sessions`, `pw_help`, `list_clusters`, `cluster_command`), the piko agent tools (`agent_sites`, `agent_sessions`, `start_agent`, `agent_status`, `agent_steer`, `agent_goal`, `agent_approve`, `agent_stop`, and `start_agent_daemon`, which waits for the user's approval), and the display and extension tools (`show_in_viewer`, `use_skill`, `studio_docs`). Any of them can be disabled per deployment, and file-based extensions can add more (section 9).

The loop runs up to `maxToolRounds` gateway turns, 50 unless the setting or `STUDIO_MAX_TOOL_ROUNDS` says otherwise (`server-go/internal/settings/effective.go`); the `/v1` agent stops at 24. Tool calls within one turn execute concurrently, six at a time (`write_kb_file` calls run one at a time, in order, beside them; `server-go/internal/chat/loop.go`), because a research question routinely issues six searches whose latency used to add up in series. Identical repeated calls are served from a per-request cache with a do-not-repeat note; on budget exhaustion a final no-tools turn forces an answer from what was gathered. Tool activity streams to the browser over SSE, with keepalives so a long turn is not cut by an idle proxy.

Top-k chunks are not stuffed into every prompt. The model searches, reads whole files when snippets are not enough, follows cross-references, and cites the paths it used.

## 7. Identity and credentials

Identity comes from one of two places, both checked by the Go server's front (`server-go/internal/auth/front.go`). With `AUTH_JWKS_URL` set, the platform's session proxy supplies a JWT per request, verified against the proxy's keys (`jwks.go`, `jwt.go`). With `OIDC_ISSUER` and `OIDC_CLIENT_ID` set, the server is an OpenID Connect relying party of any provider with a discovery document, ACTIVATE's included (`oidc.go`, `sessions.go`).

The OIDC sign-in uses the authorization code flow with PKCE, state and nonce, the ID token checked against the provider's keys, issuer and the client ID as audience, and a server-side session whose ID is the only thing the browser holds (an HttpOnly, SameSite=Lax cookie). A request with a valid proxy JWT is that JWT's user; otherwise the session cookie decides. Either way the request carries the same verified user (`User` in `identity.go`), so nothing downstream knows which one answered.

The provider's tokens identify the person and do nothing else. They are never sent to the platform API or a model gateway, and on ACTIVATE they could not act there: application tokens are signed with a key set no platform authentication path accepts. Acting as the person stays on their own platform key in the vault. With `offline_access` the refresh token is rotated each time the access token expires, which also makes the provider decide again whether the person may still sign in; concurrent requests share one refresh, since a refresh token is single use. Without it a sign-in lasts `OIDC_SESSION_MAX_AGE_SEC`. Sessions are kept across restarts in `INDEX_BASE/oidc-sessions.enc`, encrypted with AES-256-GCM under `INDEX_BASE/.oidc-session-key` (written 0600).

The username is a name from the provider, not a host account. `AUTH_ACCOUNT_CLAIM`, `AUTH_UID_CLAIM` and `AUTH_GID_CLAIM` name the claims that carry a host account, uid and gid where a provider releases them; the values are recorded on that user (`server-go/internal/auth/identity.go`) and nothing acts on them yet (MULTI-USER.md, Identity mapping).

That identity drives three things: conversations are stamped with an owner and the chat rail defaults to showing your own, a chat saved to a library records who wrote it, and model credentials are per user.

Personal credentials are kept by `server-go/internal/modelkeys`. With sign-in off, the one person's key is in a vault beside the index (`INDEX_BASE/user-credentials.json`, written 0600). With sign-in on, a person's key is held in server memory for 12 hours, and its lasting copy is a browser cookie sealed with AES-256-GCM under the server's secret (`INDEX_BASE/.credentials-secret`, written 0600; `server-go/internal/keycookie`), which the browser cannot open. Keys are never logged or sent to the browser in the clear: status APIs expose the last four characters and timestamps only. The interface states the trust model: a key pasted here is available to the server and its operator.

Four postures are supported. A single-user deployment runs on the deployment credential, which is that person's own (Stop using the pw CLI sets it aside). `DISABLE_PERSONAL_KEYS` refuses personal keys entirely. The default lets each user add their own; with sign-in on, the deployment credential is never lent to a person, and is used only for the Studio's own housekeeping (its sign-in renewal, registering the grounded model at `/v1`, its icon where that is at the platform's own address, image descriptions while indexing, reading its workflow collection). Models may fall back to an OpenAI-compatible endpoint the administrator set or the sidecar. `REQUIRE_PERSONAL_KEY` refuses those for chat, model listing and label suggestions, and has a person's own bucket library describe its images with its owner's key, while leaving browsing, search, and ingestion open to everyone.

Key sharing (one user's key promoted for everyone) is removed: each person uses their own ACTIVATE sign-in or key.

## 8. The /v1 surface

`server-go/internal/chat/rag.go` serves an OpenAI-compatible endpoint at `/v1`, so any OpenAI-speaking client can use the corpus as a model. Two models are offered. `studio-agent[/<model>]` runs the full assistant pipeline on the server and returns a finished, cited answer: slower, several model calls per question, and unaffected by a calling harness that would otherwise take over the retrieval. `studio-rag[/<model>]` injects retrieved context blocks into a single call: fast, and suited to plain chat interfaces. Either can be hidden from model listings while remaining callable by name. Where people sign in, `studio-agent` (and `studio-voice`) is refused and not listed, since `/v1` does not know which person is calling and the agent runs the Studio's tools.

Callers authenticate with their own key; `X-RAG-Top-K`, `X-RAG-Tags` and `X-RAG-Off` tune retrieval per request. With `X-RAG-Tags` only files of the main library that carry one of the labels, their own or a folder's, are searched, however low they rank. `server-go/internal/ragendpoint/ragendpoint.go` registers the surface in the platform's model catalog through `pw endpoints run --openai`, around a forwarder that is the server binary's own subcommand (`studio-server rag-forward`), and the settings page shows the last fifty calls with their model, credential source, duration, and retrieval terms.

## 9. Ingestion, reorganisation, and the sweep

`POST /api/kb/upload?dir=<rel>` accepts multipart files; `POST /api/kb/upload-url` fetches a URL (PDF saved raw; HTML reduced to text with provenance; other text saved as-is). Files land in the chosen directory, which is created on demand; excluded and dot-directories are refused and filenames are sanitized.

A file over 16 MB goes up in parts: `POST /api/kb/upload-parts?dir=<rel>` with `{path, size}` checks the free space and answers an id and the part size, `PUT /api/kb/upload-parts/<id>/<n>` takes one part as its body, `POST .../finish` puts the file in place and `DELETE` drops it. The parts are written at their offset into one file in a folder `.studio-upload-*` beside the destination, mode 700, which only the person who started the upload can write to; the file is renamed into place when every part is in and its size matches. A library on a cluster takes each part with `dd` over the person's own session. An upload with no part for 30 minutes is removed, as are the ones a stopped Studio left. A request that carries whole files keeps its limit of 200 MB a file.

Indexing ran inside the upload request until recently, holding it open for the whole pass. With `index=0` the request returns as soon as the files are on disk, and the browser asks for one indexing pass afterwards through `POST /api/index/job`, polling it as its own phase. Uploads send several requests at a time with byte-level progress and can be cancelled; files already sent remain, and the panel reports how many.

Material can be reorganised in place: `POST /api/kb/move`, `/api/kb/copy` and `/api/kb/rename` move, duplicate and rename files and directories, refusing a move into a directory's own subtree and reporting refusals per path rather than failing the batch. Derived artefacts (extracted text, rendered PDF pages, parsed 3D models) are keyed by path, so a move or rename carries them; a copy leaves them to be rebuilt. Both ends are re-indexed before the response, and labels follow because they belong to the inode. A bulk move runs as a watchable job (`server-go/internal/kb/jobs.go`) rather than one long request.

Incremental indexing (`server-go/internal/index`, `indexer.go`) runs `gufi_dir2index` on the touched subtree into a staging directory, then the document, text and embedding phases on that copy, from the caches where nothing changed, and swaps it into the live index when done. Every index change, from a whole-folder build to one folder after an upload and the sweep, is a job in one queue, run one at a time, with phases that report their own counts; see [REFERENCE-LIBRARY.md](REFERENCE-LIBRARY.md#indexing).

Files also arrive by scp, generators, and git. A background sweep (default every 300 seconds) walks the corpus and computes, per directory, the newest mtime and the newest ctime among the directory and its direct files; a directory where either grew is re-indexed, and disappeared ones removed. The ctime catches a file written over in place with its old mtime kept (`cp -p` or `scp -p` onto an existing name, `touch -r`), since a write always moves it; a change of permissions or extended attributes moves it too, and re-indexes that directory. A directory whose inode differs from the one recorded at its path is re-indexed too: a folder put back from an earlier copy (`mv beta beta-old; mv beta-copy beta`) brings directories whose times are older than those recorded for the ones they replace. The ctimes and inodes are kept beside the state file (`sweep-state-ctime.json` and `sweep-state-ino.json`, and `sync-state-ctime.json` and `sync-state-ino.json` for a library built here); a state from before them is compared by mtime until its first sweep records them, so an upgrade does not re-index everything. On first startup with no state file the sweep primes rather than rebuilding an index that already exists. A write into a folder's database stopped in the middle (a label's, when the Studio or its host stops) leaves SQLite's journal, or a WAL database's log, beside it, kept by the path; played over a new database put in its place, it would bring back pages of the old one. So before the sweep puts a folder's new database in place, SQLite finishes the stopped write on the old one, opened for writing with its write lock taken, which waits for a write still going on. Where it cannot, the journal, log and shared memory file are removed once the new database is in place, never before, and the folder is read again at the next sweep. A folder that does not change keeps its journal until the next write into its database, which finishes it, and until then can be read only by GUFI's readers, which see the file as the stopped write left it.

When the corpus directory is missing or empty, the app seeds it with a small starting layout and a README naming the deployment. It only ever runs on an empty corpus.

## 10. Need-to-know

The GUFI security model is that the index is just a filesystem: directory permissions in the index replicate the source, queries run as a user, and a user's queries never enter directories they cannot read. Extracted content is protected the same way, because the fts5 and vector tables live inside the per-directory dbs.

With the shared library's folder permissions off, the default, the server runs as one account and reads the shared library as that account, for everyone. Platform identity, from the session proxy or an OIDC sign-in, separates people for credentials, conversation ownership, and attribution, but everyone who may open the shared library reads all of it. Point it at a corpus its whole audience may read.

With **Only people the folder permissions allow** on (a Preview, on a Studio people sign in to), each folder of the main library's index takes the owner, group and POSIX access control list of the folder it is of, and each sync brings them in step (`server-go/internal/index/access.go`, `server-go/internal/posixaccess/mirror_linux.go`). A file's text goes into its folder's database only where everyone who can open the folder can read the file (`server-go/internal/index/words.go`).

The Studio then reads the shared library as each person who signs in: a search runs `gufi_query` as their own account on the system that holds the library (`server-go/internal/search/person.go`, `Target.AsPerson` in `server-go/internal/libraries/users.go`), so the kernel decides what each person sees. What does not read the library as the person yet refuses while the setting is on (`server-go/internal/foldergate`).

[`ACCESS-CONTROL.md`](ACCESS-CONTROL.md), "The main library's index with its folders' permissions", says what each part does with it on, and covers the other deployments that give user and group access.

## 11. Deployment

Three paths, all driven by `deploy/workflow.yaml` as a platform workflow:

- **github**: downloads a release's Linux app (`activate-studio-linux-x86_64.tar.gz`: the Go server, the interface, GUFI, tesseract and the embedding model) and runs it. Nothing is built on the resource; a relaunch on the same release keeps the app in place.
- **bundle**: the same file, staged in a bucket, for hosts without GitHub access.
- **container**: runs the Apptainer image built from a release's Linux app with `deploy/app-go.def`, staged in a bucket. The image pins the Go server, GUFI, the embedding model, and the document extractors, so it does not depend on what the host provides, such as an old default python, a stale corepack shim, or an assembler that rejects the CPU's newest instructions. The recipe runs under `set -e` and checks that the server starts and that every bundled library resolves before the image is sealed.

The corpus and the index live on shared storage; everything derived (the app, and for the container its image) belongs on local disk, which measured about 55 times faster for small-file writes on the deployment that prompted the split. Presentation is deployment configuration: app name, brand icons for light and dark, starter prompts, starter directories, and a classification banner with its own text and colour, drawn only when the app is open on its own so it is not duplicated inside the platform frame.

`docs/DEPLOY.md`, "Tools, skills, and agent files", covers file-based extensions: `tools/*.json` add chat tools, `skills/*.md` are instruction sets loaded on demand, and `agents/default.md` is appended to the system prompt as standing instructions.

## 12. Runbook

- Full rebuild: Settings, Indexing, Libraries, Update index, or `POST /api/index/build` (the server's job, with phases, stop and a log; see [REFERENCE-LIBRARY.md](REFERENCE-LIBRARY.md#indexing)); before the server starts, `indexer/reindex.sh` runs the same phases with the Go server's passes, or the Python steps where there is no Go server (`INDEX_THREADS` for the threads, `SKIP_EMBED=1` to skip vectors).
- Extraction is covered end to end by `pnpm test`, which runs the real pipeline over `testdata/corpus` and asserts on the text that reaches the fts5 tables; see `testdata/README.md`.
- GUFI toolchain: `indexer/setup_gufi.sh` builds from source and fetches the embedding models and the ONNX packages (`indexer/fetch_embed.py`).
- Serve as a platform session: `deploy/run_endpoint.sh` wraps `pw endpoints run`.
- Web rebuilds do not need a server restart (static assets are served per request). Server code changes need a restart of the endpoint process, which owns the session: killing the node process alone deletes the session.
- Health: `GET /healthz`, `GET /api/index/status` (the running job and its phases, recent jobs with their times, sweep timing, last error), `GET /api/index/log` (the index log), `GET /api/index/extractors` (what this host can read).
- Known failure modes: lembed segfaults on token-dense chunks are handled by the 800/400 caps; a directory that still fails is logged and remains covered by full-text search. Endpoint tunnels can report offline while the local process lives; restart the endpoint process.

## 13. File map

The shipped builds run the Go server alone: the desktop app's supervisor (`desktop/wails/payload.go`), the Apptainer image (`deploy/app-go.def`), the Windows app (`deploy/windows/run.ps1`) and the Linux and macOS apps, whose payloads carry no Node (`deploy/linux/build_app.sh`, `deploy/mac/build_app.sh`), all start `studio-server` with `STUDIO_NODE=off`. The Node server in `server/` is still in the tree, but no release runs it.

```
server-go/                 the Studio's server (Go)
  cmd/
    studio-server/         the server; its subcommands run helper passes as child processes:
                           extract, text, embed, embed-query, semantic-map, rag-forward, routes
    studio-remote/         sent to another system to build a library's index there
    studio-write/          sent to another system to write in a library there
    index-extract/         stand-alone text extraction into GUFI's external database schema
    semantic-map/          the semantic map of an index, also `studio-server semantic-map`
    pw-stand/              a stand-in for the pw CLI, for tests only
  internal/
    app, server, config    the process, the HTTP front and static web app, settings from the environment
    auth, people           proxy JWT and OIDC sign-in, sessions; who has signed in
    kb, mainlib            files of a library: paths, listings, previews, uploads, moves, labels; who may change the main library
    index                  index jobs and their phases, the sync, the folder-permission index
    extract, embed         the documents phase (downmark, OCR); embeddings and query vectors
    gufi, search           gufi_query and gufi_sqlite3 wrappers; full text, filename and semantic search
    libraries, userlibs    the library registry and probe; libraries on other systems over ssh or pw ssh
    remote                 commands on other hosts, the session pool
    posixaccess, foldergate  index permissions from the source's; closing what does not yet read as the person
    chat, llm              the assistant's tool loop, tools and /v1; the model gateway client
    conversations          chat history, ownership, saved transcripts
    modelkeys, keycookie   personal model credentials and their sealed cookies
    ragendpoint            platform registration of /v1
    platform, workflows    the pw CLI and platform API; the Workflows tab
    settings, extensions   runtime-editable settings; file-based tools, skills, agent instructions
    terminal               the terminal's PTY over a WebSocket (see Terminal below)
    transfers, updates     the Transfers page; updates from GitHub releases
    bridge                 calls between the Go server and a Node server behind it, unused with STUDIO_NODE=off
web/src/
  App.tsx          left nav shell, view switching, hash navigation
  lastLocation.ts  per-tab restore of the open view
  views/           Assistant (ChatView), Library, Search, Query, Workflows, Agents, Transfers, Settings, Help and others
  components/      Explorer, Viewer, ClassificationBanner, DagViewer, TagMenu and the settings sections
  terminal/        the terminal panel, its view and its socket
  code/, pwcode/   the Code page and pw code chats
  upload.ts        batched upload with progress and cancellation
  accents.ts       theme tokens derived from the platform's palette
  adapter.ts       ChatAdapter over the server SSE endpoint
desktop/
  wails/           the window shell for Linux and Windows around the server, and the Windows supervisor
  linux/           Linux packages, desktop entry, install and uninstall
deploy/
  workflow.yaml    platform workflow: github release, bundle, or container deployment
  app-go.def       Apptainer image recipe for the Go server (app.def: the Node version's)
  linux/, mac/, windows/  app builds, checks and run scripts for each system
  common/          shared build helpers (downloads, pins, OCR build)
  run_endpoint.sh  serve the Node server from a clone as a platform session
indexer/
  setup_gufi.sh    toolchain build for a clone
  reindex.sh       full rebuild before the server starts (studio-server text and embed; the Python steps without a Go server)
  fetch_embed.py   fetches the embedding models and ONNX packages; the app builds run it
  embed_deps.json  the pinned ONNX packages, carried in the apps
  enrich.py, embed.py  the text and embedding passes in Python, for reindex.sh without a Go server
server/            the Node server, kept in the tree; no release runs it
testdata/
  corpus/          synthetic documents covering every extracted format
  extraction.test.mjs  end-to-end pipeline test (pnpm test)
  expectations.json    what each file's indexed text must contain
  make-corpus.py   regenerates the fixtures deterministically
```

## Terminal

The terminal panel's targets, who each runs as, and its toolbar are in [REFERENCE-WORK.md](REFERENCE-WORK.md#terminal). This section is its view and its wire.

The view is xterm.js with the fit, unicode11, web-links, clipboard and WebGL addons (xterm's own renderer where the browser has no WebGL) and kitty keyboard handling (`web/src/terminal/Terminal.tsx`, `kittyKeyboard.ts`). It knows nothing of a transport: the host passes it a connection object with `write`, `resize`, `onData` and `onExit` (`web/src/terminal/connection.ts`). That interface is the one proposed for the shared `@parallelworks/ui` package. The package does not export it yet, so the Studio keeps its own copy; when it does, `connection.ts` becomes a re-export and `Terminal.tsx` is deleted.

The Studio's transport is a WebSocket at `/api/terminal/socket` (`web/src/terminal/socket.ts`, `server-go/internal/terminal/terminal.go`). Its query names the target: `kind=local`, `kind=ssh` with `destination`, `port` and `sshOptions`, `kind=pw` with `site`, `kind=library` with `library`, or `kind=piko` with a chat's `session` (none: piko's list of chats). For piko the page sends the ID only: the server builds pw's command through `pwcode.Service.Terminal` (`server-go/internal/terminal/piko.go`), under every rule of a shell on this computer. A chat on a cluster the Studio drives over `pw ssh` is opened there by `pwcode.Service.TerminalThere`: `pw ssh -t` as the person running `pw code -r ID`, its pw and flags from the one function the bridge starts the daemon with (`remoteCode`), under the rules of a `kind=pw` target. Binary frames carry one byte of type and the payload:

| Byte | Direction | Meaning |
| --- | --- | --- |
| `0x01` | page → server | resize, `{"cols":N,"rows":N}` |
| `0x02` | page → server | the bytes typed |
| `0x03` | server → page | the PTY's output |
| `0x04` | server → page | exit, `{"code":N}`; at the Studio's stop `{"code":null,"studio":"restart"}` or `"stop"`, so the pane says the Studio restarted, and the first shell on the page the tab reloads to says it is a new one (a mark in the tab's sessionStorage, written as the page goes). **Reopen now** opens a new window without it, so it writes a mark in localStorage while a shell is open, and the first shell in that window says it |
| `0x05` | server → page | an error sentence, for a shell that could not start after the socket opened |
| `0x06` | page → server | a notice no key made: mode 2031's light or dark report. A shell on this computer gets it only while a program it started is the PTY's foreground process group, so a program killed with the mode on leaves nothing typed at the prompt |

A page cannot read the answer to a WebSocket handshake, so before opening the socket it asks `GET /api/terminal/ready` with the same query, which makes the socket's checks and answers why a target is refused. For `kind=piko` it starts no daemon, and its refusal carries `standing`, true where no change in the chat would make it open (the terminal off, sign-in on, Windows), where the page offers no button. For every target but one, a refusal, or a shell that cannot start, is an HTTP answer before the socket opens. The exception is the person's workspace (`kind=pw&site=workspace`): starting it can take minutes, so the socket opens first, the shell says what it waits for, and a shell that then cannot start is reported with `0x05`. `POST /api/terminal/workspace/start` asks for the workspace to start as the page loads, where people sign in, and `GET /api/terminal/libraries` lists the libraries a shell can open in.

The server owns the PTY (a pseudo console, ConPTY, on Windows; `server-go/internal/terminal`), so a different host may replace the transport without changing the view.

The server keeps a list of the open terminals, everyone's, from when a shell starts until its socket ends (`server-go/internal/terminal/live.go`). One is in use while a program is the foreground process group of a login shell on this computer; any other is in use whenever it is open, since it cannot say: a shell on Windows, over ssh or `pw ssh`, and piko. The server sends a WebSocket ping every 30 seconds, which a browser answers by itself, and a terminal whose page sent nothing for 75 seconds, as a laptop asleep, is not in use until it answers again. An automatic update waits while one is in use (`app.AddBusyAs`), and `GET /api/updates/terminals`, for those who may update only, gives the number open and in use, and nothing else. While Settings, Updates is open on an update that installs by itself, the page reads `GET /api/updates` every 30 seconds rather than every 2 minutes, with the same timer, so what it waits for comes and goes as programs start and end.
