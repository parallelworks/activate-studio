# Extracting text from a list of files

`index-extract` reads the text of files with the readers the Studio's own indexing uses, and writes it in GUFI's common external database schema, keyed by each file's inode and mtime. It is a program of its own (`server-go/cmd/index-extract`), separate from the server, so it can run where the files are: on this computer, on a node next to the storage, or as the jobs of a scheduler array, each taking a shard of the list. Nothing in it is specific to one kind of storage. An index of a local folder, of an object store or of a parallel file system gives the same list, and the output loads into any index of the same files.

The apps carry it beside `studio-server` in `app/bin`. Each release also has it as static Linux programs for a cluster job to fetch: `index-extract-linux-x86_64.tar.gz` and `index-extract-linux-aarch64.tar.gz`, each with a `.sha256`. From a clone, `go build ./cmd/index-extract` in `server-go`.

## The list

One line per file: its inode, mtime (seconds) and size, then its path, separated by GUFI's delimiter (`\x1e`, ASCII record separator). The path comes last, so it may hold any character but a line end. The size may be left empty. This is what `gufi_query` prints for an index:

```sh
gufi_query -E "SELECT inode, mtime, size, rpath(sname, sroll)||'/'||name FROM vrpentries WHERE type = 'f';" /index/top > files.list
```

The listed paths begin with the index's path. `--strip /index/top` removes that, and `--root /data/top` names the folder the rest is found in. Any other walk that knows the four values can write the list, with another delimiter given by `--delim` (`\t`, `,` and so on).

The program reads each path of the list as the account that runs it, and a path that is a symbolic link, or goes through one, is read where it leads. The query above lists plain files only. For a tree other people can write in, run the program as an account that may read no more than the people who will read its output.

## Running it

```sh
index-extract files --prefix ext --extra-info scratch1 --list files.list --out text.db --strip /index/top --root /data/top
```

`scratch1` stands for the site's own id of the file system the files are on (see "The artifact"). Give the same one to every run on that file system.

Each file is read only when it is the version the list names: a file whose mtime or size differs is recorded as `changed` and not read, since its text would be keyed to the wrong version. A file of a kind nothing reads (`.bin`, say) is not opened at all. The summary is one JSON line on standard output: lines, bad lines, files by state, chunks, bytes read, seconds, the helper programs found (`helpers`) and what this run's files lost for want of one (`missing`). With `--progress`, `@progress {"phase":"files","done":N,"total":M,"bytes":B}` lines come first. Problems with single files go to standard error, one line each, and do not fail the run. The exit status is 0, 1 when the artifact could not be written or the run was stopped, and 2 for a bad command line.

### Reading from an object store

`--rclone REMOTE:PATH` reads each listed path from an rclone remote instead of a folder, for example `--rclone store:bucket/prefix`, with `--rclone-bin` naming the program and `--rclone-config` a configuration file other than rclone's own. Each object is one request (`rclone cat`), written to a temporary file beside the artifact, read, and removed. A store gives no modification time without a second request, so the listed mtime is used, and an object whose size is not the listed one is recorded as `changed`. `--max-size BYTES` leaves a file listed as larger than that unread, recorded as `skipped`, with no request for it. This is how the Studio reads a bucket library's text (docs/LIBRARIES.md, "Reading text from a bucket").

`--list -` reads standard input, so `gufi_query ... | index-extract files --out text.db ...` works. The extractor's own options are those of the Studio's pass: `--jobs`, `--no-ocr`, `--no-documents`, `--pdf-reader`, `--soffice`, `--extractors` (contributed extractors, as in Settings), and `--report FILE` to keep the summary. `--extract-cache DIR` keeps the converted text in a cache of the Studio's layout; by default a temporary one is used and removed.

## Shards and job arrays

`--shard K/N` reads only the files whose inode modulo N is K. N runs given the same list, with K from 0 to N-1, read every file exactly once, each into its own artifact. Nothing in it needs a scheduler: K and N are all a run is told, so the runs can be started any way that suits the site.

On one machine, a single run with `--jobs` reading that many files at once is often enough:

```sh
index-extract files --prefix ext --extra-info scratch1 --list files.list --out text.db \
  --strip /index/top --root /data/top --jobs 16
```

On one or more machines without a scheduler, a shell loop or `xargs -P` starts the N runs:

```sh
for K in $(seq 0 7); do
  index-extract files --prefix ext --extra-info scratch1 --list files.list --out "text-$K.db" \
    --shard "$K/8" --strip /index/top --root /data/top --jobs 4 &
done
wait

seq 0 7 | xargs -P 8 -I {} index-extract files --prefix ext --extra-info scratch1 --list files.list \
  --out text-{}.db --shard {}/8 --strip /index/top --root /data/top --jobs 4
```

With Slurm, as a job array:

```sh
#SBATCH --array=0-31
index-extract files --prefix ext --extra-info scratch1 --list files.list --out "text-$SLURM_ARRAY_TASK_ID.db" \
  --shard "$SLURM_ARRAY_TASK_ID/32" --strip /index/top --root /data/top --jobs "$SLURM_CPUS_PER_TASK"
```

Other schedulers give each job of an array its index the same way, so only the variable changes: PBS Professional and OpenPBS set `PBS_ARRAY_INDEX` (`qsub -J 0-31`), LSF sets `LSB_JOBINDEX`, which starts at 1, so K is `$((LSB_JOBINDEX - 1))` (`bsub -J "extract[1-32]"`), and Flux sets `FLUX_JOB_CC` (`flux submit --cc=0-31`).

Only the artifacts need to come back, which hold text and no copies of the files.

## Starting again

A run goes on from what its artifact holds. Every file the artifact has a row for is passed by, so a job that ran out of time, or ran twice, reads only what it had not. `--retry` reads again the files held without text (skipped, empty, missing, changed or failed), for example after tesseract is installed. A stopped run records nothing for a file it was reading.

## Two formats

`--prefix` chooses what `files`, `spread` and `shards` write. `ext`, the default, is GUFI's common external database schema, described below: what GUFI's own tools query, the only format that carries vectors, and the one the Studio writes for a library once it is converted (docs/EXTDB-PREVIEW.md). The examples here pass `--prefix ext` all the same, since the `index-extract` of releases before v1.220 wrote `studio` by default. `studio` is the Studio's older format, kept for libraries the Studio has not converted: its earlier schema, with no `file_metadata` and no vectors, an empty `extra_info` unless `--extra-info` sets one, a spread tree under `studio/` and shards named `studio_XX_<uid>_<gid>.db` (XX is `OR` when others may read the file, `GR` when the folder's group may, `UR` when the folder's owner may, and `NA` otherwise). The Studio passes `--prefix studio` itself where it still writes that format. Any other `--prefix` is refused. Give the same prefix to every command on one artifact and spread tree.

Use one version of `index-extract` for every command on one artifact and spread tree. `files` writes the inode as text (below); the `spread` of v1.235 and earlier reads it only as an integer, so given an artifact a later `files` wrote it skips every record, writes nothing, and exits 0. A later `spread` reads both, and refuses an artifact with a record whose inode it cannot read: it says how many, loads nothing from it, and exits 1.

## The artifact

With `--prefix ext`, an SQLite file with GUFI's common external database schema as GUFI main's queries read it, table for table and view for view (`index-extract schema` prints it): `ext_assets`, one row per file with text, the file's own asset (`component_type` `file`, its `asset_id` the file's `outer_file_uuid`), its route the reader that read it (`text`, `downmark`, `native`, `image` or `external`), its `file_metadata` what was read (bytes, characters, chunks, reader and extension, JSON, with no name or path) and its `indexing_provenance` a JSON note of the extractor and its settings; the fts5 table `ext_bm25`, the text in chunks of at most 2,000 characters that do not overlap, cut at blank lines where there are some, each joined to its asset by `asset_id` and `outer_file_uuid`; and the views `ext_bm25_v`, `ext_assets_by_file_v` (one row per file, its assets nested in `assets_json`), `ext_assets_by_file_sv` and `ext_assets_by_file_flat_sv`. An artifact written before has its old views replaced when it is next opened.

Every record carries `inode`, `mtime` and `extra_info`. The inode is TEXT, the file's inode as an unsigned decimal number, as GUFI keeps it in `entries`, so inodes above 2^63-1 are kept exactly; a list's inode may also be given as a negative number (an index that keeps inodes as signed 64-bit integers), which is read as the same unsigned number. With `--prefix ext`, `extra_info` is the id of the file system the inode belongs to (fsid), the same for every file of one file system at a site. `outer_file_uuid` is derived from those three, so the same version of a file gets the same id in every run, and a run passes by only the files its artifact holds under the same id.

A site should give `--extra-info`, or set `STUDIO_FSID`, to its own id for each file system (`scratch1`, `projects`), so every run, on every node and by every account, keys the files the same way. Without either, `files` makes one up from where the files are: for a file system that many computers mount (NFS, Lustre, GPFS, BeeGFS, CephFS, SMB and the like) what is mounted, which is the same on every node of a cluster (`nas.example.org:/export/home`, `10.0.0.1@o2ib:/scratch`, `gpfs:fs1`, or `beegfs:/mnt/beegfs` where the source names nothing); for a disk of this computer its name and the mount point (`host:/mnt/data`); and for `--rclone` the remote and path. That guess changes if the file system is mounted from another address or the run moves to another computer, which is why a site's own id is better. `--socket` has no file system to name, so it needs `--extra-info`.

There are no paths in it. A file renamed keeps its text; a file changed gets read again. Beside the schema's tables, `studio_extract_files` has one row per file looked at: its key, size, state (`text`, `empty`, `skipped`, `changed`, `missing` or `failed`), reader, chunk and character counts, and the error.

## Vectors

```sh
index-extract vectors --artifact text.db --model minilm384.gguf --gufi-sqlite3 /opt/gufi/bin/gufi_sqlite3
```

`vectors` gives each chunk of an `ext` artifact that has none a vector, with a GGUF model through `gufi_sqlite3` (GUFI's SQLite, which carries sqlite-vec and sqlite-lembed): the first `--max-chars` characters of the chunk (800 by default), made unit length, at the model's own dimensions (`--dims`, 384), named `--model-name` (`sentence-transformers/all-MiniLM-L6-v2` by default, as a query's model list names it). `--pooling` is how the token states become the vector: `mean` by default, as all-MiniLM-L6-v2 is trained, or `cls`. sqlite-lembed pools as the GGUF file declares, and a file that declares nothing, such as the distributed all-MiniLM-L6-v2 GGUF, gives the first token's state; such a file is loaded from a temporary copy that declares the pooling asked for, and a file that declares another pooling is refused. The pooling is recorded in each asset's `indexing_provenance`. They are kept in the artifact's `studio_vectors` until the shards are written, since a vec0 table needs sqlite-vec. A chunk with a vector is passed by, so it can run again after every `files`.

## Loading it into an index

Two more commands follow GUFI's plan for system-level external databases.

```sh
index-extract spread --prefix ext --spread /data/spread --fsid scratch1 text-*.db
index-extract shards --prefix ext --spread /data/spread --fsid scratch1 --index /index/top --gufi-sqlite3 /opt/gufi/bin/gufi_sqlite3
```

`spread` puts the records of one or more artifacts, with their vectors, into a spread tree, the pristine copy that outlives any index: `<spread>/<prefix>/<fsid>/89/67/45.db` holds the records of inode 123456789, two digits a level, the layout GUFI's `gufi_spread_shard_path.sh` gives. Each file's records replace those of the same inode, mtime and extra_info under that db's write lock, and other versions of the file are kept. A db the tree does not hold yet is written beside its place as `<name>.db.<load>.tmp`, with no journal, and put in place once every new one is on the disk; a db another `spread` made meanwhile is written into instead, so loads of several artifacts into one tree may run at once. The top folder keeps, for each artifact loaded into it, `.load-<prefix>-<fsid>-<hash>`: the time from which the tree may lack the artifact's records, and the load running, if one is. Records are timed to the second, so a load that follows records put in its own second waits for the next one before it reads them, and the time it keeps starts there. Each load puts the records written since that time as well as those it was asked for, and a load stopped partway leaves the time where it was, so a write stopped anywhere (in its export, its load or its shards) is finished by the next one; with no such file (a tree an earlier Studio wrote, or a new one) a load puts every record once. The Studio, whose trees each hold one library's records, writes the `<prefix>/<fsid>` folder again then, beside itself as `<fsid>.new-<load>`: each db the artifact has records for is copied and the records put into the copy with no journal, each db it has none for is linked in as it is, so the folder holds what loading into it in place would give, and nothing the artifact lacks is lost. Once all of it is on the disk, the two folders are exchanged in one step (on Linux; elsewhere by two renames, the old one named `<fsid>.set-aside-<load>` between them), the time is recorded, and the old folder is removed. Until the exchange every version, an earlier one too, finds the old folder whole, and a stop leaves only the new one, which the next load removes; a stop between the two renames is mended by the next load, which puts the old folder back. Where the disk has not the folder's size and a tenth more free, or writing it again fails (out of room, over a quota, or any other error), the same load puts the records into the dbs the folder holds instead, and the Studio's log says so. `index-extract spread` puts the records into the dbs the tree holds, which keep what else they hold. The next load also removes the files a stopped one left beside the dbs. A load with nothing to put writes nothing, so the Studio loads on every write. The top folder gets GUFI's two configuration databases, `fsid.db` and `extdbprefix.db`, and the prefix's SQL as `<prefix>.sql`. `--fsid` names the file system or store, one folder of the tree, so several can share a spread tree.

`shards` writes each folder's permission shards in the index from the spread tree. With `studio`, they are the `studio_XX_<uid>_<gid>.db` above. With `ext`, they hold the records of `--extra-info` (by default `--fsid`), named and classed as GUFI's `spread_to_external` names them, judged against the folder's owner: `ext_ur.db` when the folder's owner owns the file and may read it, `ext_gr.db` when the folder's group is the file's and may read it, `ext_or.db` when others may read it, and `ext_<uid>_<gid>.db`, of the file's own owner and group, for anything else. A shard is readable by those its name says (0600, 0640, 0644, or the narrowest mode of its files with the owner's read and write), so attaching it is the permission check; unlike GUFI's, its owner can always read it, so a Studio that is not root reads the shards it writes. Run as root, it is given to the files' owner. With `--gufi-sqlite3`, a shard whose files have vectors gets `ext_vectors`, a vec0 table of `FLOAT32[4096]` declared `distance_metric=L2` (as GUFI's schema declares it; cosine before), each vector unit length in its first native dimensions and zeros after, and its view `ext_vectors_v`; its chunk size is sized to the shard's vectors, so a shard with a few files does not reserve vec0's default thousand rows (about 16 MB); without it, or where that fails, shards hold text alone. A folder's shards are written whole each time, so the records of a file that changed or went are dropped, a shard no file needs any more is removed, and an `ext` run removes the `studio_XX_<uid>_<gid>.db` shards wherever it finds them. After the index is rebuilt, for example by a new listing of a bucket, `shards` alone puts the text back: nothing is read again.

GUFI main's queries attach the `ext` shards with `--external-copy ext` (any file beside `db.db` whose name holds `ext`), and the Studio's search attaches both kinds with `STUDIO_EXTERNAL_DB_PATTERN` (default `\.db$`), so the shards are searched by text, and by meaning where they have vectors, with nothing more to set up.

## What it needs at run time

Text files, Office documents (`.docx`, `.pptx`, `.xlsx`, `.doc`), PDFs with a text layer, OpenDocument, `.xls`, `.ppt` and mail are read by the program itself, with nothing installed. The rest is optional, and a missing helper never fails a run; the summary's `missing` names what was lost.

| Helper | Used for | Without it |
|---|---|---|
| `tesseract` | OCR of images and of scanned PDF pages | images get text only from a vision model, where one is set; scanned pages give none |
| `pdftoppm` (poppler) | rendering a thin PDF's pages for OCR | the built-in renderer |
| `pdftotext`, `pdfinfo` (poppler) | a PDF the converter cannot open; the page count | the built-in reader and page count |
| `soffice` (LibreOffice, `--soffice`) | an OpenDocument file the built-in reader gets nothing from, given as a copy without what it names outside itself ([REFERENCE-LIBRARY.md](REFERENCE-LIBRARY.md#indexing), readers); `.doc`, `.xls` and `.ppt` files are read by the built-in readers alone | those files stay without text |
| a vision model (`ADE_VISION_MODEL` and a gateway key) | describing images | images are read by OCR alone |

`STUDIO_OFFICE_ALONE` and `STUDIO_OFFICE_PAGES` ([MULTI-USER.md](MULTI-USER.md), Office files) are read from the environment the extractor runs in. The Studio passes both to the passes it starts. A pass run by hand (`index-extract`, `studio-server extract`) counts as one for a Studio people sign in to unless `STUDIO_OFFICE_ALONE=1` is set there, and follows `STUDIO_OFFICE_PAGES=off` only where it is set there.

`vectors` needs `gufi_sqlite3` from a GUFI build with sqlite-vec and sqlite-lembed, and a MiniLM GGUF file (see Vectors). `shards` needs the same `gufi_sqlite3` to write `ext_vectors`; without it the shards hold text alone.
