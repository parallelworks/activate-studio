# Feature preview: GUFI common external database schema

The Studio keeps each library's text beside its GUFI index in external databases, small SQLite files next to each folder's `db.db` that a search attaches. This preview writes them in the common external database schema GUFI is adopting, so GUFI's own tools (`gufi_query`, `gufi_vt`) read them with `--external-copy ext`. It is off by default. Tracking issue: [#1048](https://github.com/parallelworks/activate-studio/issues/1048).

Do not turn it on for a shared deployment people depend on. The schema is not released, and a later Studio may rewrite these files.

## Turning it on and off

Settings, Feature previews, **GUFI common external database schema**, then Save settings. `EXTDB_PREVIEW=1` in the environment (in the macOS app, a line in `~/Library/Application Support/ACTIVATE Studio/studio.env`) turns it on the same way. Where people sign in, only an administrator sees the switch, the library list and Write now (`GET /api/extdb` and `POST /api/extdb/{id}/write` answer 403 to anyone else). Feature previews is in the Studio group of Settings and shows whether AI features are on or off.

On, nothing is converted at once. A library is written in GUFI's format after its next index update (a sync, a rebuild, an index job, or a bucket library's next listing), or now with **Write now** beside it in Feature previews. The writes come from what the index already holds: no file is read again. Each converted library is recorded in its `extdb.json`. Vectors are written with the text (see Vectors); nothing else needs setting, and `EXTDB_VECTORS=0` in the server's environment leaves them out.

Once converted, a library keeps its text and vectors in GUFI's format alone: the Studio's own `words`, `gchunks`, `gvec` and `gvecmodel` tables are dropped from its index (see Text in the shards alone).

**Libraries converted by an earlier Studio.** A folder library or the main library converted by v1.217 or v1.218 kept the Studio's `words`, `gchunks`, `gvec` and `gvecmodel` in its `db.db` files beside its shards, so search read its text twice. Its record (`extdb.json`) names GUFI's format and has no `extOnly`. About 30 seconds after the Studio starts, with the preview on or off, each such library whose index still has those tables is written again, as Write now writes it. The main library's write runs as one of its index jobs, in turn with them; another library's write holds its build lock. The shards are read back with `gufi_query` before anything is dropped. Where that read-back falls short, the library keeps both formats, Feature previews says why, and it is tried again at the next start. A library never converted is not touched. A library built on another system and converted by v1.218 dropped its tables when it was converted, and is left as it is.

Off, the Studio stops converting libraries. A library already converted stays in GUFI's format alone, is kept up to date after each index update as before, and stays searchable by words and by meaning; nothing is rewritten back and nothing is read again. A library never converted stays in the Studio's own format, written exactly as before the preview. This preview has no way to convert a library back.

With the switch off and no library converted, nothing about the external databases changes: every deployment takes this release with it off.

## What is written, and where

| | Studio's own format | GUFI format |
| --- | --- | --- |
| Shards beside each `db.db` | `studio_OR_<uid>_<gid>.db`, `studio_GR_…`, `studio_UR_…`, `studio_NA_…` | `ext_or.db`, `ext_gr.db`, `ext_ur.db`, else `ext_<uid>_<gid>.db` |
| Spread tree | `<spread>/studio/<fsid>/NN/NN/NN.db` | `<spread>/ext/<fsid>/NN/NN/NN.db` |
| Spread configuration | `fsid.db`, `extdbprefix.db`, `studio.sql` | `fsid.db`, `extdbprefix.db`, `ext.sql` |
| `extra_info` | empty | the file system id |
| Schema | the Studio's earlier one | the common schema, below |

Each library keeps its spread tree and records in a folder of its own, and its shards beside the `db.db` files of its GUFI index. Feature previews lists both paths for each library, with copy buttons. In the macOS app, `<data>` is `~/Library/Application Support/ACTIVATE Studio`:

| Library | GUFI index | Spread tree, artifact, record |
| --- | --- | --- |
| The main library (default `~/Documents/ACTIVATE Studio`) | `<data>/index/gufi/ACTIVATE Studio` (the folder's name) | `<data>/index/extdb/spread/ext`, `<data>/index/extdb/records-inode-text.db`, `<data>/index/extdb/extdb.json` |
| A folder built here | the index it was built into (the library's Details card) | `<data>/index/libraries/<id>/spread/ext`, `…/records-inode-text.db`, `…/extdb.json` |
| A bucket library | `<data>/index/libraries/<id>/index/files` | `<data>/index/libraries/<id>/spread/ext`, `…/records-inode-text.db`, `…/extdb.json` |

On another install, `<data>/index` is `INDEX_BASE`. A library the Studio built on another system is written there (see Libraries built on another system). An index the Studio only reads (connected) is not written; it is read in whichever format it holds (see Indexes the Studio only reads).

### Text in the shards alone

A folder library on this computer, and the main library, keep their text and vectors in one place once converted, as a library built on another system does. With the preview on, after Write now, after the next index update of a library not yet converted, and after a new library's first build (and at start, with the preview on or off, for one an earlier Studio converted; see Turning it on and off):

1. The text and vectors the index holds are exported to the library's artifact, loaded into its spread tree and written into the shards beside each `db.db`, as above.
2. `gufi_query --external-copy` on this computer reads the shards back: the files in `ext_assets`, the passages in `ext_bm25` and, where vectors were written, the vectors in `ext_vectors`. Unless it reads as many files as were written, with passages (and vectors) among them, nothing is dropped: the library keeps its text in both places and Feature previews shows why (`its text stays in the Studio's tables too: …`).
3. A folder keeps its tables when its text did not all reach its shards: a folder step 1 could not read (one unreadable for a moment while it was exported; the index log counts them, `1 folder keeps its text in the index's own tables: the write could not read it`, and the next write moves its text), a file replaced while it was indexed, or a folder whose shards hold fewer files than it has text for (see Inodes as text). From each other `db.db` read in step 1, the Studio drops `words`, and, where its vectors went into the shards, `gchunks`, `gvec` and `gvecmodel`. A `db.db` that a sync replaced since step 1 is passed over: its text goes at the next write. With `EXTDB_VECTORS=0`, or with no `gufi_sqlite3` (which `ext_vectors` and `gvec` need), the text moves and the vectors stay in `gvec`, still searched by meaning.
4. The record (`extdb.json`) gains `"extOnly": true` and the number of `db.db` files dropped from, and Feature previews adds "and no copy in its index's own tables" to the library's counts. Its meaning map is made again, from `ext_vectors`.
5. The documents the library read (its extract cache) whose text is now in neither format are named in the index log, with why, and counted on its card, as a text pass counts them (LIBRARIES.md, Documents read but not in the index). The Studio does the same at start for each folder library in GUFI's format.

### Inodes as text

A record in GUFI's common schema joins its file by inode, kept as text: `ext_assets`, `ext_vectors` and the Studio's own `studio_extract_files` declare `inode TEXT`, and every inode is written as its unsigned decimal number, as GUFI keeps `entries.inode`. GUFI's queries join a record to its file with `vrpentries.inode == ext.inode`. A Samba share mounted on macOS gives inodes above 2^63-1: smbfs shows the server's file ids, and Samba (4.12 and later, on a file system with birth times) sets their top bit. Their records are written into the shards with the rest, and a library on such a share keeps no text in its index's own tables. A spread tree db is named from the same decimal text, as GUFI's `gufi_spread_shard_path.sh` names it.

Earlier Studios declared the inode INTEGER and joined with `CAST(inode AS INT64)`, which makes every number above 2^63-1 that number. Those databases are still read: the Studio's joins compare both sides as unsigned decimal text, whatever type each holds (`CASE WHEN typeof(inode) = 'integer' THEN printf('%u', inode) ELSE CAST(inode AS TEXT) END`), so an integer-inode shard, an index whose entries keep the inode as an integer (an older GUFI), and a large inode all join. The plain `CAST(x.inode AS TEXT) = e.inode` misses a large inode stored as an integer. Nothing is rewritten in the background. The Studio moves a database it owns (the library's artifact and its spread tree dbs) to text inodes the next time it writes to it, row for row, read back before the old table goes; a record whose inode an INTEGER column made a floating-point number names no file, so it is dropped and its file read again. Shards are written fresh at each write, so they have text inodes from the first write. A database a site administrator wrote is read and never rewritten.

**Going back to an earlier version.** v1.235 and earlier read an artifact's inodes only as integers: given one with text inodes, they skip every record without a word, and a file they read would never reach the shards. So the artifact is named for what it holds, `records-inode-text.db`; before, it was `ext-text.db`, and `text.db` for a bucket library. An earlier version finds no artifact of its own, starts one with INTEGER inodes, and keeps the library right on its own; its search reads the text-inode shards and spread tree as they are. Coming forward again, both artifacts are there, and each may hold records the other lacks. The next write, at start when both are there, folds the earlier one into this one, in one transaction: for each file the index lists now, the more recently recorded of the two versions is kept, and a record that matches no listed file goes. Since that decides what goes, the index is read whole or not at all: a folder that cannot be entered, a `db.db` that cannot be read, an entry whose inode cannot be read, or an index with no `db.db` at its top (gone, or not mounted) stops the fold with a sentence in the library's status, both artifacts stay as they are, and the next write tries again. What it took is read back and loaded into the spread tree, and the earlier artifact is removed once the shards are written; a stop before that leaves it, and the next write does it again. At an update, an earlier artifact alone becomes the artifact at the library's next write, its inodes moved to text as above, with nothing read again. One thing does not carry over: back there, the library's artifact holds only the folders indexed since going back, so a change of its embedding model there gives vectors to those folders alone, and the other files lose search by meaning until a **Rebuild**. Rebuild the library there before changing its model. A library converted on another system is written there by `studio-remote`, which in v1.235 and earlier writes every shard without vectors where neither its artifact nor any folder's own tables hold one, as after a conversion by this version: so this version leaves the earlier artifact's name holding one vector row that matches no file (below), and going back keeps search by meaning there too.

The export leaves a file's text in its folder's `words`, `gchunks` and `gvec` only when the words row's inode is no longer its entry's (the file was replaced while it was indexed), until the next update; the index log names it and the record counts it in `kept`. Search reads such a tree as one that mixes both formats. A library written by a Studio before this, which kept the text of large-inode files in its index's own tables, is written again when the Studio next starts, once, with those files in its shards.

Before this, the export skipped those files without a word, and the write dropped the tables of every folder: the library showed "0 files in 0 shards" and had no text at all. A library left so by an earlier Studio is named at start, its documents counted on its card; **Rebuild** puts their text back from what was read.

**Later index updates.** A sync, a rebuild, an index job or a depth change writes the Studio's tables of the folders it indexes, as always; the write that follows it (10 seconds after the update ends) exports those folders, refills their shards, and drops their tables again. Only folders whose `db.db` has the Studio's tables again, or that have no shard yet, have their shards written; every other folder's shards are left as they are and counted as before. Until that write ends, the tree mixes both formats and is read both ways (see A tree that mixes both formats). This holds with the preview off too: a library converted stays converted.

**The main library.** Its write runs as one of its index jobs, Writing GUFI's format in the index activity, in turn with its syncs and index jobs, so no job writes a folder while its tables are dropped. A folder library built here holds its build lock while it is written.

**A bucket library** keeps its text in its own shards and text store, not in `db.db` tables, so it has nothing to drop.

**Readers and writers on this computer.**

| Part of the Studio | Reads or writes | In a library converted here |
| --- | --- | --- |
| Index build, sync, index job, depth change | writes `words`, `gchunks`, `gvec`, `gvecmodel` in the folders it indexes | unchanged; the next write moves them into the shards |
| GUFI format write (Write now, after an update) | reads the Studio's tables, writes the artifact, spread tree and shards, drops the tables | refills only the folders with tables again or no shard |
| Search by words, refined search | `words` and `ext_bm25` | `ext_bm25` alone, once the probe has counted the tree |
| Search by meaning | `gvec` and `ext_vectors` | `ext_vectors` alone, once counted |
| Passage previews, a file's indexed text, the assistant's reads | `words`, then `ext_bm25` | `ext_bm25` |
| Query page text condition | `words` or `ext_bm25` | `ext_bm25`; on a mixed tree both (see below) |
| Meaning map and nearest files | `gvec` | `ext_vectors`, read by `gufi_query` here into the map's vectors file |
| Details card counts | entries in `db.db` | unchanged |
| Settings, Indexing, Libraries (what an index holds) | the probe | counts `ext_bm25` as text and `ext_vectors` as meaning |
| Meaning pass | its embed cache (its own file, by model and passage), writes `gvec` | unchanged: a passage embedded before is not embedded again |

**Shard classes and modes.** Each file's text goes into one shard of its folder, chosen against the folder's owner and group in GUFI's order: `ext_ur.db` when the folder's owner owns the file and may read it, else `ext_gr.db` when the folder's group is the file's and may read it, else `ext_or.db` when others may read it, else `ext_<uid>_<gid>.db` for the file's owner and group. So a folder's owner's own files are in `ext_ur.db` whatever else may read them. The modes are 0644, 0640, 0600, and for `ext_<uid>_<gid>.db` the file's own; unlike GUFI's `spread_to_external` (0060, 0006), the owner keeps read and write, so a Studio that is not root can read what it writes.

**File system id.** For a folder library, `extra_info` is `STUDIO_FSID` when set; else, for a file system that many computers mount (NFS, Lustre, GPFS, BeeGFS, CephFS, SMB and the like), what is mounted (`nas.example.org:/export/home`), the same on every node of a cluster; else the host's name and the mount point of the library's folder (`laptop:/System/Volumes/Data` on a Mac, from `statfs`; `/proc/self/mountinfo` on Linux). `index-extract files` uses the same id when it is given no `--extra-info` (docs/EXTRACTION.md, "The artifact"). For a bucket library it is the bucket's endpoint and path as one name (`s3.us-east-1.amazonaws.com_research-data_projects`). It is recorded at a library's first conversion and kept, so a later change of host name does not re-key it. The spread tree's folder for it is the same id in lower case with `/` and `:` replaced by `_`.

## Libraries built on another system

A library the Studio builds on a cluster or host, over `pw ssh` or `ssh` (My library, and a folder indexed there), is written there, by the Studio's helper (`studio-remote extdb`, in `~/.activate-studio/go/<version>`), as the person who owns it, with their own key and session. Nothing needs root, and it runs under any login shell (bash, sh, zsh, csh, tcsh). A build there makes a new index, all of whose shards it writes. **Write now** on a library converted there writes again only the shards of the folders that hold the Studio's tables (an index pass wrote them) or have no shard, or whose shards are not what a write would give from their `db.db` as it is now (one cut short or edited so that its files lack their text or vectors, a shard or a file's record gone from it, a file gone or changed since, one whose mode, owner or group puts it in another shard, or a shard without vectors where its files have some), so with little to write it takes seconds; every folder's are written when the embedding model changes, with an endpoint model, when an earlier version's records are folded in, and when `gufi_query` cannot read the tree back. A write of a library on this computer does not check so: it writes the folders an index pass wrote and those with no shard, and keeps every other folder's shards as they are, so a shard changed outside an index pass (edited or cut short by hand) stays so until its folder is indexed again or the library is rebuilt.

**What is written, and where.** Its GUFI index is where its build puts it, `.activate-studio/indexes/<name>-<hash>/<folder>` in the person's folder in `/shared`, or in their home where there is none, unless given. In GUFI's format:

| | Where, on that system |
| --- | --- |
| Shards | `ext_or.db`, `ext_gr.db`, `ext_ur.db`, else `ext_<uid>_<gid>.db`, beside each `db.db` of the index, classed and moded as above |
| Spread tree | `<index folder>/.extdb/spread/ext/<fsid>/NN/NN/NN.db`, with `fsid.db`, `extdbprefix.db` and `ext.sql` |
| Artifact | `<index folder>/.extdb/records-inode-text.db` |
| For an earlier version | `<index folder>/.extdb/ext-text.db`, where the shards have vectors: one vector row and no file, so that v1.235 and earlier, which write the shards with vectors only where their artifact or the index's own tables hold some, keep search by meaning when they write the library; this version takes nothing from it |
| Record | `<index folder>/.extdb/extdb.json`: the format, the file system id, when, and the counts |
| Build manifest | `<index folder>/.studio-index.json` gains `"extdb"`: what was written, or why not |

The file system id is read from that system as above: what is mounted for a file system many computers mount, else the system's host name and the mount point of the library's folder there (`STUDIO_FSID` in the login's environment overrides it), recorded at the first conversion and kept. Feature previews lists the GUFI index and spread tree of each, with copy buttons, as paths on that system.

**Not both.** As on this computer (see Text in the shards alone), a library on another system keeps its text in one place. Once the shards are written and read back, its build drops the Studio's `words` table from each `db.db`, and, when vectors were written, its `gchunks`, `gvec` and `gvecmodel` tables. With `EXTDB_VECTORS=0`, text moves to the shards and the vectors stay in `gvec`, still searched by meaning.

**New builds.** With the preview on, a build there runs `gufi_dir2index` and the text pass, and the meaning pass where asked, into the Studio's tables as always, then moves them into the shards before the new index replaces the old one. A library written once in GUFI's format is written so by every later build, also with the preview off.

**A library built before.** Feature previews lists the viewer's own libraries on other systems beside this computer's. **Write now** converts one in place there, from the tables its index holds: no file is read again, and its folder is not walked again. It runs as a job of the library, shown as Writing GUFI's format; while it runs the library is updating and searchable. Another person's library is written at its next build while the preview is on. Feature previews is an administrator's (see Turning it on and off), so a person who is not one has their libraries converted by their next build.

**Where it cannot be done.** The conversion first writes the shards and reads them back with that system's `gufi_query --external-copy`. Where its GUFI is older than 0.8 (no `--external-copy`) or was built without fts5, or where the Studio has no helper for the system, the build keeps the Studio's format, removes any shard it wrote, and says why in one line: the library's Details card (`Kept in the Studio's format, not GUFI's: …`) and Feature previews show it. Search, and the rest of the Studio, then go on as before. Where only `gufi_sqlite3` is missing there, the text moves and the vectors stay in `gvec`, still searched by meaning, and Feature previews says so; where `gufi_sqlite3` is there but cannot write `ext_vectors` (no sqlite-vec), nothing is converted, as above.

**Readers.** Each part of the Studio that reads a remote library's index reads a converted one: search by words and by meaning (a hit found both ways is one result), a refined or text-filtered search and the query builder's text condition (from `ext_bm25`), passage previews and a file's indexed text (from `ext_bm25`), the meaning map (its counting, file means and nearest files, from `ext_vectors`), the Details card counts, depth changes and the built depth (from the build's manifest, counted before conversion), and refresh after a change (a build, which writes the format again).

## Indexes the Studio only reads

An index connected as it is, on this computer or on another system over `ssh` or `pw ssh`, may have been written in GUFI's common external database format by GUFI's own tools: its text and vectors in the shards beside its `db.db` files, and no `words`, `gchunks`, `gvec` or `gvecmodel` in any of them. The Studio never writes such an index. It finds what the index holds and reads that, with the preview on or off.

**How it is found.**

- *On this computer*, the library's probe opens up to 12 of its folders' `db.db` files and the first external database beside each (a file a search attaches, `STUDIO_EXTERNAL_DB_PATTERN`). Text in `ext_bm25` (or the Studio's earlier `ext_bm25_by_file`) counts as full text, as `words` does, and `ext_vectors` as vectors. Where the sample shows text or vectors only in external databases, the whole tree is counted once in the background, one `gufi_query` walk that counts the folders with `words` and with `gvec`. With no folder that has `words`, its text is the shards' alone (`extTextOnly` in `library-caps.json`); with none that has `gvec`, so are its vectors (`extVectorsOnly`). That count also finds the folders whose external databases hold text and vectors, so text kept below the folders sampled is found too. Until the count is in, the tree is read as a mixed one (below) and is never taken to have no text. The count is taken again an hour later, or sooner once the Studio changes the index.
- *On another system*, the connection test, and **Refresh**, which repeats it, counts the whole index in one more `gufi_query` walk: the folders whose external databases hold `ext_bm25` (or `ext_bm25_by_file`) and `ext_vectors`, and the folders with `words` and with `gvec`. The counts are kept with the library (`extFound` in its definition), and the test's index step says its text is in GUFI's external databases. A GUFI there without `--external-copy` (before 0.8) finds none, and the index is read as before.
- *A large index on another system.* The test gives each walk of the whole index a minute. Where one runs longer, it reads the index folder and the two levels below it instead, in one walk of at most 10 seconds, for the same four counts. These are kept with the library, marked `partial`. The index step says what they show and that the count goes on, as a warning (**Still counting**). The library is searched at once: text and vectors found in external databases are read. Until the whole index is counted, the library is read as a mixed tree (below), so it is never taken to have no text or vectors, whatever its top levels showed. The whole index is then counted in the background, with no minute's limit (12 hours at most), and the counts replace the sample: its folders and files, `extFound`, and whether it has text. **Refresh** does the same. A count stopped by a restart starts again the next time the library list is read; one that failed is tried again an hour later, or at the next Refresh. Meanwhile Settings, Libraries shows "counting the whole index", and its Holds says it is being counted.
- A library the Studio converted on another system is known from its record (see Libraries built on another system).

**What a search sends there.** For an index whose text is in the shards alone, a search by words, a refined search, the Query page's text condition and a file's indexed text (passage previews, the file view and the assistant's reads) read `ext_bm25`, and nothing is sent to `words`. With its vectors there alone, a search by meaning reads `ext_vectors`; nothing is sent to `gvec`, `gchunks` or `gvecmodel`, and the earlier way of searching by meaning is not tried. External databases found in GUFI's common schema alone are not asked for the Studio's earlier one (`ext_bm25_by_file`, `ext_vectors_by_file`). A search without meaning, or of a library whose meaning search is off, sends no vector statement at all. The "Search across libraries" setting's `gufi_vt` reads only the Studio's tables, so a search over any library with text or vectors in external databases runs as walks.

**A tree that mixes both formats.** Some folders may have the Studio's tables while others have text or vectors only in external databases. Such a tree is read both ways: the shards in every folder, as always, and the Studio's tables where a folder has them. GUFI 0.8.1 has `--internal-copy`, which runs a statement in a folder only after a test returns a row there. With it, each statement for `words`, and each for `gvec`, is an `--internal-copy` after a test that the folder's `db.db` has those tables (`SELECT 1 FROM tree.sqlite_master WHERE name = 'words';`), so a folder without them is passed over, not failed. A GUFI without `--internal-copy` is asked again with those statements in `-E`, where each folder without the tables fails that statement alone; the Studio counts those lines as expected and does not show them. The Query page's text condition on a mixed tree reads both: the files whose passages match in a folder's shards, and, through an `--internal-copy` after the same test, those whose `words` match where a folder has them. A GUFI without `--internal-copy` is asked again without it, and finds the shards' text alone.

**Shown.** Settings, Indexing, Libraries counts vectors in `ext_vectors` as search by meaning: such an index holds "Names, metadata, text and meaning", "Text and meaning as built".

## The schema

The tables and views are those of GUFI's reference external databases:

- `ext_assets`: one row per file (`component_type` `file`, `asset_id` equal to `outer_file_uuid`), keyed by `inode`, `mtime` and `extra_info`. `file_metadata` holds the Studio's extraction facts (`bytes`, `chars`, `chunks`, `reader`, `extension`), and `indexing_provenance` names the reader and the chunking.
- `ext_bm25`: fts5, the file's text in chunks of about 2,000 characters, one row per chunk.
- `ext_vectors`: vec0, `FLOAT32[4096] distance_metric=L2` as GUFI's schema declares it (cosine before this version), unit length, the native 384 dimensions first and zeros after. On unit vectors L2 and cosine rank alike, and search works each distance out again from the vectors, so shards declared either way are searched together and an earlier shard is not written again for this; each file's `indexing_provenance` says (`semantic.distance_metric`) what its shard's `ext_vectors` was declared with. Written unless `EXTDB_VECTORS=0` (see Vectors). Its `chunk_size` is sized to the shard's vectors (8 to 1024 rows, a multiple of 8), as `gvec` is, so a shard with a few files does not reserve vec0's default thousand rows (about 16 MB a shard).
- Views `ext_bm25_v`, `ext_vectors_v` (with vectors), `ext_assets_by_file_v` (`assets_json`), `ext_assets_by_file_sv` (`file_metadata_jsons` and the other per-file arrays), `ext_assets_by_file_flat_sv`.

The spread configuration is the older `prefix` and `prefixtables` tables in `extdbprefix.db`, with `ext.sql` holding the schema, since GUFI's `extdb` configuration table format is not settled.

## Pointing GUFI's tools at it

The macOS app carries GUFI 0.8.1 (with sqlite-vec, without sqlite-lembed) in `/Applications/ACTIVATE Studio.app/Contents/Resources/gufi/bin`. Its `gufi_query` reads the shards. The words in the files, ranked, with the path of each:

```sh
GUFI="/Applications/ACTIVATE Studio.app/Contents/Resources/gufi/bin"
INDEX="$HOME/Library/Application Support/ACTIVATE Studio/index/gufi/ACTIVATE Studio"
"$GUFI/gufi_query" -n 4 -d '|' \
  -I "CREATE TABLE hits (path TEXT, rank REAL);" \
  --external-copy ext "INSERT INTO hits SELECT rpath(e.sname, e.sroll)||'/'||e.name, b.rank FROM extdb.ext_bm25_v b JOIN vrpentries e ON b.inode == e.inode AND CAST(b.mtime AS INT64) = e.mtime WHERE b.content MATCH 'budget';" \
  -E "SELECT path, rank FROM hits; DELETE FROM hits;" \
  "$INDEX"
```

`--external-copy` takes a pattern, so `ext` also matches other files with "ext" in their name in an index folder, such as the Studio's `.studio-text-clean` at the top, and GUFI warns that it cannot attach it. `--external-copy '^ext_'` matches the shards alone. A query that reads `ext_vectors_v` warns for each shard without vectors, which has no such view.

GUFI's two example queries (`baseormetaortextorvector.py` and `baseandtextorbaseandvec.py`, in `examples/ccnext.tar` of GUFI's repository) run on GUFI main's `gufi_vt` against an index the Studio wrote, with four edits:

1. The path of `gufi_vt` in `conn.load_extension`.
2. No `import sqlite_vec` (unused).
3. The model list in `global_db_insert`: one row for the Studio's model, `'sentence-transformers/all-MiniLM-L6-v2','sentence_transformer',384`, in place of the two in the script, with a txt2vec helper that returns that model's vector.
4. `ext_assets_by_file_sv` in place of `ext_assets_by_file_v`: the scripts read `file_metadata_jsons`, which the current reference schema has in the `_sv` view.

Run as `python3 baseormetaortextorvector.py budget "" "" "how much money will we spend" "$INDEX"` and `python3 baseandtextorbaseandvec.py budget reports text "how much money will we spend" "$INDEX"`, against a test library written with vectors, both finished and returned the HEADER, STATS, INPUTEMBED, BM25, VECTORS, ENTRIES and META rows and the per-file RRF ranking. Those scripts run shell commands from SQL (see Risks).

## Vectors

Whenever a library is written in GUFI's format, its shards get `ext_vectors` too. A folder library's vectors are the ones its index already holds for search by meaning (`gvec`, each with its passage in `chunk_content`): they are copied, and nothing is embedded again. A bucket library's chunks are embedded by the Studio when the library is written, the first 800 characters of each, so Write now on a large bucket library (or its next listing) takes longer than writing its text alone; later writes embed only the chunks that are new. Both use the Studio's embedder, ONNX all-MiniLM-L6-v2 with mean pooling, named `sentence-transformers/all-MiniLM-L6-v2` with mechanism `semantic`. A folder library whose index has no vectors (no embedder where it was built) gets text alone.

A library converted by an earlier Studio, which wrote vectors only with `EXTDB_VECTORS=1`, gets them at its next write or Write now: a folder library's files are written again with their vectors, and a bucket library's chunks without one are embedded. Nothing is read from the files or the bucket. `EXTDB_VECTORS=0` in the server's environment writes text alone: a library's next write leaves the vectors out of its shards.

The Studio's ONNX model is quantized to int8: against vectors computed from the model's weights with mean pooling, its vectors agree at a cosine of 0.985 to 0.995. Vectors made with sentence-transformers, as GUFI's example embedding server makes them, are pooled the same way (mean over at most 256 tokens, unit length). Vectors made with sqlite-lembed and the GGUF file as distributed are not: the file declares no `bert.pooling_type`, so lembed returns the first token's state, at a cosine of 0.3 to 0.65 to the mean-pooled vector of the same text. `index-extract vectors` therefore loads a copy of such a file that declares mean pooling (`--pooling`). The Studio embeds search queries with its ONNX model, so `ext_vectors` named all-MiniLM-L6-v2 that another tool made with lembed and the unchanged GGUF rank poorly in its search by meaning. `go test ./internal/extdb -run TestEmbedArtifactMatchesTheStudiosEmbedder` repeats the check, with `STUDIO_GUFI_BIN` (a `gufi_sqlite3` with sqlite-lembed), `STUDIO_TEST_GGUF`, `EMBED_MODEL_DIR` and `STUDIO_ORT_LIB`.

## Studio's own search

Search reads both formats, by words and by meaning, before, during and after a switch in either direction. Words come from the Studio's `words` tables and from `ext_bm25` in any external database a walk attaches; meaning comes from the Studio's `gvec` and from `ext_vectors`, and a hit found in both is shown once. A bucket library in GUFI's format is searched by meaning only where its shards have vectors. An index whose text or vectors are in external databases alone is read from them alone, and a tree that mixes the formats reads the Studio's tables only in the folders that have them (see Indexes the Studio only reads).

## Risks

- GUFI has not released this schema, and the `extdb` configuration table format is not settled, so the Studio writes the older `prefix` and `prefixtables` tables. A later Studio may rewrite the shards again.
- Turning it on changes existing indexes: a converted bucket library's `studio_*` shards are removed, its spread tree's `studio` folder is renamed `ext`, and its records get new keys from the file system id. Folder libraries gain `ext_*.db` files beside each `db.db`. Turning it off does not undo this.
- Vectors are MiniLM only, from the Studio's int8 model, and `vector_model_name` naming is not agreed across tools (see Vectors).
- Write now on a large bucket library takes longer than its text alone: each chunk is embedded once, at the library's first write with vectors. `EXTDB_VECTORS=0` leaves vectors out.
- Shard modes keep the owner's read and write (0600, 0640, 0644), unlike GUFI's 0060 and 0006.
- There is no derived asset row and no document metadata chunk; `file_metadata` holds the Studio's extraction facts.
- `extra_info` is one id per file system, recorded at a library's first conversion, not a value per file.
- GUFI's example queries put the search phrase into a shell command (`blobop`, and the `strop`, `intop` and `lineop` functions run commands too). The Studio never uses these functions; run those queries on trusted input only.
- A library converted, here or on another system, loses the Studio's own tables. A Studio older than this one, or a person's own tool, that reads `words` or `gvec` in its `db.db` files finds them gone; the Studio from this release on reads the shards. Turning the preview off does not bring them back; a library removed and built again with the preview off does. A library on this computer converted by a Studio before v1.219 (text in both places) loses its tables when the Studio next starts, with the preview on or off.
- At its first start, the Studio writes each library an earlier Studio converted again: its text and vectors are exported and its shards filled and read back, which takes as long as Write now, and the main library's index jobs wait their turn meanwhile. Where `gufi_query` here cannot read the shards back, this is tried again at each start.
- The conversion needs as much free space as the text and vectors it moves, beside the index, until the Studio's tables are dropped.
- The Studio's tables are dropped from a `db.db` by writing it again beside itself without them, synced, and renaming that over it, a few at a time (at most 4, and at most half the processors), so a `db.db` becomes a new file (a new inode) with the same mode, owner, group and extended attributes, ACLs among them. A stop at any point leaves each `db.db` as it was or whole, and the next write removes what it left. It holds the old file's SQLite write lock from before the copy until after the rename, and checks just before the rename that the old file is still the one copied (inode, size, time, SQLite's change counter). A writer already waiting for that lock at the rename (an index pass of that folder run at the same moment by another tool) writes into the old file, and that write is lost; the Studio runs its own index jobs and this write in turn. A `db.db` that is a link, has more than one hard link, has a `-journal` or `-wal` beside it, whose lock is taken, or whose owner, group or extended attributes cannot be given to the copy is done in place, as before, more slowly. The rename is taken to be atomic, a network file system's too. It needs room for the copies of 50 `db.db` for each batch side by side; where the disk is full, a `db.db` is done in place.
- After an index update of a converted library, the folders it indexed hold the Studio's tables again until the next write drops them (10 seconds after the update, longer while a job runs). In that time the tree is read as a mixed one; with a GUFI older than 0.8.1 the Query page's text condition misses the files of those folders.
- An index the Studio only reads is found to be in GUFI's format from a sample of 12 folders, then a count of the whole tree in the background; until the count is in, it is read as a mixed tree. An index on another system is counted at its connection test and at each Refresh: if other tools later add `words` to a folder of an index found to keep its text in the shards alone, those words are not searched until its next Refresh.
- A large index on another system, whose count takes over a minute, is read as a mixed tree until its count in the background is in, which can take hours. With a GUFI older than 0.8.1 there, each walk fails the Studio's statements in every folder without its tables (counted as expected, not shown), and the Query page's text condition reads the shards alone. The count runs as the library's owner, with their key, over the library's own connection.
- On a mixed tree with a GUFI older than 0.8.1, the Query page's text condition reads the shards alone, so files whose text is only in `words` do not match it there.
- It is a preview: do not turn it on for a shared deployment people depend on.
