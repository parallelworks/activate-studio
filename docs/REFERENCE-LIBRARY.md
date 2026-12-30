# Reference: libraries, search and the index

## Library

### Viewing and editing files

- **Indexed text** shows exactly what the index holds for a file; for an image that is the text read from it plus a description written by a model. For a library on another system it is the text its index holds. A file with none names what adds it, such as **Added or changed**. If search does not find text shown there, the library's card and the index log say why.
- **Find** highlights every match, stays in view while you scroll, and steps through matches with Enter, Shift+Enter, or its buttons. A file opened from a search result opens on its first match with the query already in the find bar; a PDF or office document opened that way opens on its indexed text, since page images cannot be searched.
- A name too long for the tree shows whole when the pointer rests on it or the arrow keys reach it. Drag the edge between the tree and the file to widen the tree, or double-click it to fit the widest name. Tab reaches the tree: the arrow keys move between rows and open and close folders, and Enter opens.
- Panes resize at their edges and collapse from their headers.
- **Edit** opens a text file up to 1 MB in an editor with line numbers and colors for the file's kind (Markdown, JSON, YAML, Python, shell, Go, JavaScript, TypeScript, HTML, CSS, SQL, TOML, INI). On a Mac, Cmd for Ctrl: **Ctrl+S** saves and keeps editing, **Ctrl+F** or **Find** opens find and replace (Enter goes to the next match), **Ctrl+Z** undoes and **Ctrl+Shift+Z** redoes. **Wrap** starts on for Markdown and plain text.
- **Excel workbooks** show values as the file formats them. Filter rows, wrap text, and copy a selection in the grid. **Print view** shows the workbook as LibreOffice prints it. `.xls` and `.ods` open on their print view, an `.xls` on a Studio people sign in to on its text.
- **Word and PowerPoint** pages show what is in the document itself: a picture, sheet or section it keeps in another file, or on a web page, is left blank. Charts and equations are drawn; fonts embedded in the file are not used. An RTF file, or a web page saved under an Office name, shows its text and not its pages. So does a `.doc`, `.xls` or `.ppt` file on a Studio people sign in to: save it as `.docx`, `.xlsx` or `.pptx` to see its pages.
- The open file and its folder follow changes made elsewhere. A file moved or deleted says so, as does one changed as you edit, keeping your text. A Rename that finds the item not there says so, and the tree is read again, so it goes.

**CSV and TSV** tables:

- A file of more than 10,000 rows, 256 columns or 300,000 values opens in the text editor instead, and says so.
- On a phone or tablet, tap a cell twice to change it. Alt+Enter puts a line break in a value.
- On a save, rows not changed are written back byte for byte. A changed value is quoted only where it holds the separator, a quote or a line break, and the file keeps its separator, line endings, byte order mark and final newline.
- If the file changed after it was shown, nothing is saved and it shows as it is now.

### Page previews and zoom

- A PDF's **Pages** and an Office file's pages are images from `GET /api/kb/pdf-info` and `GET /api/kb/pdf-page` (130 dpi; `dpi=` asks for 200, 300 or 400, the next at least as fine, each cached on its own, which the viewer does for pages zoomed in), which need poppler and, for Office files, LibreOffice; another library's are cached under its id.
- Without them, `GET /api/kb/office-preview?path=` reads a .pptx, .docx, .xlsx, .odp, .odt or .ods itself and answers `{ kind: "slides" | "document" | "sheets", ... }`: each slide's title and its paragraphs (with their level), tables and pictures; a document's headings, paragraphs, list items, tables and pictures; each sheet's first 200 rows and 30 columns. Pictures (PNG, JPEG, GIF, WebP, BMP) come from `GET /api/kb/office-media?path=&name=<member>`, only for media members of the package. The viewer names the tab **Slides**, **Document** or **Sheets**.
- A file with neither (a 97-2003 one, or a page image that fails to load and no outline) loses the tab and opens on its indexed text with one line saying a preview needs LibreOffice.
- Pages and images zoom from 25% to 400% of the pane's width, from the header's buttons, Ctrl or Cmd with the wheel, a pinch (wheel events with Ctrl in Chromium, gesture events in Safari and the macOS window), or +, - and 0 with the document focused; window zoom keys are left to the window. Pages are drawn again for a zoom once it holds still for a quarter second: pdf.js on a canvas of up to 16 million pixels, or the server's page image at the resolution the width needs on the screen, kept once loaded so zooming out asks for nothing.

### The right-click menu, uploads and downloads

- The right-click menu has Open, Download, Labels…, and Delete for a file, and New folder inside…, Upload files…, Upload a folder…, Download as zip, Labels…, and Delete folder (with its contents, after a confirmation) for a folder. Delete removes the material and its index entries together.
- In a read-only library, New folder, Upload files…, Upload a folder…, Rename, Cut, Paste and Delete are disabled with the reason on hover, as are the selection's Move to… and Delete…, the viewer's Delete, and **+ Add**; Labels… is not.
- **+ Add** sends a file over 16 MB in parts (`PART_FILE` in `web/src/upload.ts`, `UploadPart` in `kb/uploadparts.go`); it shows in the tree once all of it has arrived, and the page can be left meanwhile.
- Download as zip asks `GET /api/kb/download?path=…&folder=1&check=1` for the zip's name, file count and size first, then downloads `…&folder=1`; a folder over 50,000 files or 8 GB (500 files or 1 GB in a library on another system) is a 413. Without `folder=1` a folder is refused.
- A file downloads from the page (`web/src/libraryDownload.ts`, `saveChecked`): the page asks `GET /api/kb/download?path=…` itself, shows a refusal as a notice (a 413 with a **Copy with Transfers** action that opens the copy dialog for the file, where Transfers is on), saves an answer of up to 64 MB from what it fetched, and leaves a larger one to the browser by a link with a download attribute, after stopping its own read. The viewer's **Download** does the same.
- `guardApiLinks` (installed in `main.tsx`) runs any same-origin link to `/api/` that would take the app's own window there, the packages' included, as such a download, so an error never replaces the app with a JSON page; a link with a `target` other than `_self`, a modified click, and a link a handler or the desktop window has already taken are left alone.

Several items at once: with selection on, the selection bar's **Download** (or **Download N items as zip** on a right-click of one of them) sends one file as itself and anything else as one zip named for the folder they are in.

- The items go to `POST /api/kb/download-items {paths}` in the library the page names (or across libraries, as `<library id>/<path>`, in All). The Studio lists the zip as the viewer, under the folder zip's limits counted over all the items (a 413 that names Transfers past them), and answers `{id, name, files, bytes}`.
- The page then downloads `GET /api/kb/download-items/{id}`, which only the same person may fetch, for five minutes. One file picked alone is answered `{file: true}` and downloads as itself through `GET /api/kb/download`.
- Each item is read through the viewer's own account, so never one they could not open themselves. Two items with the same name both go in, the second as `name (2)`. A path a link takes out of the library, and a link picked itself, are refused.

### All libraries at once

With All libraries selected, a `DELETE /api/kb/file` goes to the file's own library (`library=<id>`, the path inside it); the server also takes the combined path with `library=all`. An action on files that names `all` where one library is needed answers 400 saying it works in one library at a time.

### Libraries in Settings

- A read-only library says so beside its name in the picker. Wherever a library's name shows, the shared library is marked **(shared)** and a bucket **(bucket)**. Each browser tab remembers the library it shows.
- Settings, "Libraries" lists each library with its index and source paths, connects an existing index, or builds one of a folder on this computer or on a remote system over ssh or pw ssh ([`LIBRARIES.md`](LIBRARIES.md)). **Add a library** there opens the same form as the Library's, and a new library shows there at once, with how far the build has got.
- `GET /api/user-libraries` adds `pwOffered` and `pwWhy` (why pw ssh cannot be used yet), and `GET /api/user-libraries/pw/systems` lists the systems pw ssh reaches as `{ usable, why, systems: [{ name, label, status, running, type }], error }`, running first.
- A library on another system is read and written over a login shell of the viewer's account there; sh, bash, zsh, csh and tcsh all work.
- On a Studio you sign in to, the rename dialog says who sees the new name. A name you give your own library is yours. An administrator's name for the shared library is everyone's.
- In a library list's export, **Leave out the user name**, on by default, lets each person connect with their own login; on import, **Connect as** takes the login where the file names none ([`LIBRARIES.md`](LIBRARIES.md#library-lists)).
- Removing a library built on this computer, or a bucket, deletes its index, which the Studio keeps in a folder of its own.

### Adding a library

- **More options** holds **Index folder**, where the index is written, **Use as My library**, and folders and file types to leave out.
- **Did you mean** offers a folder one or two letters off what you typed. A folder that is not there yet is made, where you have sudo there without a password, with sudo, owned by you and closed to other accounts ([`LIBRARIES.md`](LIBRARIES.md#folders-made-for-a-library)).
- On your own computer, the page also suggests folders to add, such as Documents, Desktop and Downloads.
- A connected index is searched by words and meaning where the index holds them.

### Bucket libraries

- A save checks that the file is as you opened it, and keeps the other version if someone changed it since.
- In Azure, every change goes through the pw CLI, which makes no empty folder. Add a file to a new folder instead.
- A bucket in Oracle Cloud cannot be read.
- Tick others under **Add as well** to add several.

More in [`LIBRARIES.md`](LIBRARIES.md#activate-buckets).

### The Details card

On the Library page the status panel's Details card describes the folder or file last clicked in the tree, or with nothing clicked the library itself: its size, files, latest change, kinds, labels and library ([`LIBRARIES.md`](LIBRARIES.md#the-details-card)).

- It reads `GET /api/kb/details?path=<path>&library=<id>`: one aggregate `gufi_query` over the folder for its size, files, folders, latest change, and largest types, one for the labels below it, and for a file its entry in its folder's index.
- A library on another system is counted as a whole only with `count=1` (the card's **Count size and types**); until then the card has its connection test's files and folders and `counted: false`. Where there is no such count, as for the shared library read as the person, it has `unknown: true` with files and folders at 0, which the card does not show.
- Counts are kept until the index changes (an index job ends here, or a remote library's index time changes), ten minutes at most here and an hour for a remote library; the whole answer is kept 20 seconds on the server and 30 in the page. With All libraries a path starts with its library's id, and nothing is asked until something is clicked.

### A piko chat started from the Library

New piko chat here asks `GET /api/chat/pwcode/start/library?library=<id>&path=<file or folder>`. It answers with the machine (`studio` for the one the Studio drives for the viewer, else the platform's machine ID), its name, the folder there, and the file when a file was asked for; or a problem whose `detail` is the reason. A library or path that does not exist, and one the viewer cannot open, get the same 404.

It looks at piko afresh when its last look is 5 seconds old (`placeFresh`, `pwcodeplace.go`), and the page asks again on each opening of the menu after 5 seconds. piko that cannot be reached, or does not start, is one plain reason there and in a failed send (`pwcodereach.go`; what ssh or the CLI said goes to the log).

The entry shows to a person with ACTIVATE (`platform` or `localCode` in `GET /api/config`), as Code does; without it, `GET /api/chat/tools?mine=1` (the list **/** opens; Settings reads it without `mine`) leaves out the piko tools, and `GET /api/notices` delegated work.

- The folder: the library is found among the viewer's own. On another system a script run over the library's own connection, as the viewer, follows the folder and refuses one that a link takes out of the library, that the account cannot list, or that it cannot write in. With sign-in, a library on the Studio's host must be one the viewer may change (the main library: its administrators), and the same script runs as the viewer on the Studio's cluster and must find the same inode.
- The machine: the Studio's own cluster is the piko the Studio drives for the viewer. Any other system is the viewer's machine in `/api/code/sessions` with the same owner and name; a machine of kind `local` is never matched by name. A library named by the cluster alone is matched when the folder on that machine has the same inode. For a library over ssh (a Studio with sign-in off), the host's running piko is asked for its machine ID (`pw code daemon proxy`, which starts nothing), and the machine is the one with that ID.
- The first message: `pwcodeLibrary` and `pwcodePath` go with `pwcodeMachine` and `pwcodeFolder`. The Studio finds the folder and machine again and refuses the message if they are not the ones sent. `engine: "pwcode"` goes with it for that chat alone.

### Links to items

Copy link makes an ID for a file or folder and copies `<address>/?item=<id>#item=<id>`. The ID is 128 random bits (22 characters of URL-safe base64) and holds nothing of the path. The address is `linkBase` from `GET /api/config`: `STUDIO_SELF_URL` where it is https and not loopback, else `OIDC_REDIRECT_URI` without `/api/auth/callback`, else empty, and the page uses the address it is open at. The ID is in the query, which a sign-in's `returnTo` keeps, and in the fragment, which a redirect that drops the query keeps. The page takes both off its address once the link is followed. `#open=` addresses are unchanged.

In the app on your own computer the item reads **Copy link (this computer only)**, since nobody else reaches that Studio. Someone you shared a folder with opens links into it once they have added the folder.

- `POST /api/links` with `{ path, library }` (or `library: "all"` and a path that starts with the library's id) answers `{ id }`. It looks at the item as the caller, and answers one 404 where it is not there or not open to them. An item has one ID, whoever asks. A folder shared with someone is kept as its owner's, so both get the same ID. A person can make 20,000.
- `GET /api/links/{id}` answers `{ id, library, path, type, replaced }`, with the library and path as the caller has them. It looks only in libraries the caller has: their own, a folder shared with them that they have added, the main library and the deployment's. It looks at the item as them, as browsing does, with their own key on another system.
- No such ID, no access, and a library they do not have are one 404 (`reason: "none"`), the same bytes for each. 410 (`deleted`) is answered only to someone who can list the folder the item was in, and names nothing. 502 (`unreachable`) says the library could not be read now. 401 (`signed-out`), with `signIn` where the Studio has its own sign-in, is the same for any ID. Administrators have no other path.
- What a link follows: a rename or move in the Library moves the IDs of the item and of everything under it, and a delete marks them deleted; a new item at the same path is a new one. A copy has no ID of its own until it is asked for. A change made outside the Studio is not followed: the item is said to be deleted, or if something else took its path, `replaced`. Files a transfer overwrites or removes count as outside. Removing a library removes its IDs.
- `replaced`: with the ID are the item's device, inode and, where the file system keeps it, the time it was made. A different inode or time of making, or a file where a folder was, opens with a line saying so; the device is recorded and not compared, since a network file system has another on each host.
- A save or upload in the Studio, and a change in place outside it, keep the item. An editor outside the Studio that saves by replacing the file shows the `replaced` line, and so does a whole library moved to other storage. Bucket libraries, and libraries read only from their index, have nothing to compare: their links open what the index lists.
- `INDEX_BASE/links.json` (0600) holds the IDs with their places. Every write goes to a temporary file that is synced and renamed over it, one writer at a time, and a link that could not be saved is not given. A file that does not parse is put aside as `links.json.unreadable-<time>`. It is with the rest of the Studio's data, so it stays through an update and a relaunch. It is the only place that maps an ID back to a path.
- `INDEX_BASE/link-log/<YYYY-MM>.jsonl` (folder 0700, file 0600) has a line for each link made or opened: `time`, `what` (`made` or `opened`), `id`, `user`, and `outcome` (`made`, `opened`, `replaced`, `deleted`, `404`, `signed-out`, `unreachable`, `error`). It has no path or file name, and neither has the line in the server's log. An administrator of the host who needs the item looks the ID up in `links.json`.

### Sharing a folder

- **Share…** is not offered for a folder on a host reached over ssh.
- A folder shared with every account sends no notice. The notice goes if you stop sharing.

## Transfers

The server side of transfers (locations, plans, movers, history and routes) is in [`TRANSFERS.md`](TRANSFERS.md).

- **Transfers** in the sidebar shows how many are under way, and a red dot for a failure in the last day that you have not seen.
- **Back to activity** returns to the list.
- A selection in several libraries makes one transfer for each, confirmed one at a time.
- On your own computer, a read-only side offers **Save a location for its files…** ([`TRANSFERS.md`](TRANSFERS.md#a-saved-location-for-a-librarys-files)), except for a folder on this computer.
- A folder library on this computer takes a transfer, and gives files up to a move, only where its card in Settings, Indexing, Libraries says Read and write; otherwise it is read only for transfers, with the reason, and can still be copied from ([`TRANSFERS.md`](TRANSFERS.md#when-a-library-is-writable)). **Copy to another library…**, dragging and **Paste** do not offer it as a destination.

## Search

- Words match whole words: TIN matches the word TIN, not "routine". "Quotes" match a phrase, OR separates alternatives, -word or NOT word leaves a word out, and word* matches words that start that way.
- Results by meaning are left out for quoted phrases, searches using these operators, and a search of one word that has three letters or fewer, is an acronym, or holds a digit (a code such as ABC-12), where a "similar" document would look like a wrong answer (`WantsSemantic` in `server-go/internal/gufi/search.go`). Such a search matches names and words only.
- A result opens on its first match, with the query in the viewer's find bar. Hover a result's label to see every way it was found.
- Hover a result to tick it; **Select all** and **Labels…** label the whole result set at once.
- **Load more matches** extends a search to 1,000 results.
- While a search runs after one that found nothing, the results say **Searching…** until it answers.
- Search by name works first, then text, then meaning in the background; the line above the results says when meaning is still being computed. Should a folder's meaning fail to save (a full disk, say), the folder is left out of search by meaning, with the error in that sync's log, until a file in it changes or the library is rebuilt.

### Search across libraries

- Across all libraries, search runs each library in parallel and merges the results. Settings, Indexing, Sync and search, "Search across libraries" switches it to `gufi_vt`, as Query uses. Name matches, and full-text matches where every search word is plain letters and digits, then run as one `gufi_vt` statement per kind, shown in the GUFI commands panel, while a word with punctuation, a library `gufi_vt` cannot reach, and results by meaning still run per library.
- Both ways return the same matches. `gufi_vt` answers its libraries one after another, so the parallel default is faster. The environment variable `STUDIO_SEARCH_ENGINE=gufi_vt` sets the default for a deployment.
- Libraries on the same remote host and account share one walk (the account and host are where ssh lands, from `ssh -G`, below): their index roots go to one `gufi_query` in one remote command, so a search across them is one round trip, and each row goes back to its library by the root it is under. A walk that does not answer in its 20 seconds names every library in it.
- Several local index paths in one `gufi_query` measured no faster than a run each at once (about 0.84 s either way for four libraries of 6,000 directories), so libraries on this computer keep a walk each with its own deadline; `STUDIO_STACK_LOCAL=1` stacks them too.
- Local `gufi_query` runs use one thread per core up to 16; a remote system's use its own processor count up to 16, or `STUDIO_REMOTE_THREADS` ([`LIBRARIES.md`](LIBRARIES.md)).

### Which libraries a request covers

The rules are in `server-go/internal/libraries/scope.go`; [`LIBRARIES.md`](LIBRARIES.md#one-library-or-all) describes the switcher.

- With no `library`, every route works in the main library alone, `GET /api/search` included: a library added later, a kept copy among them, is searched only when named or with `library=all`, which is what the Search page's All libraries sends.
- `GET /api/search` answers `searched`, the ids of the libraries it searched, so a caller sees its scope: a library stopped at the search time limit is in `slow` and `omitted` instead, and an empty query or a Studio without GUFI answers `searched: []`.
- `GET /api/search`, `POST /api/query` and `POST /api/query/sql` take `library` as one id, `all`, or several ids, as a list in a body, a repeated query parameter, or ids with commas (`library=a,b`). Ids are taken once each, in order; `all` among them means all; an id that names no library answers 404.
- One id alone is asked anyway; among several, a library with nothing to answer from is named in `omitted`, as with `all`. Query over several runs on `gufi_vt` exactly as over all.
- The Search and Query pages keep their own choice in localStorage (`ade-scope-search`, `ade-scope-query`: `"all"` or a list of ids), starting from the Library page's choice; a choice of every library is stored as `"all"`.

In the chat:

- The chat's Scope menu keeps its own choice the same way (`ade-scope-chat`), starting at all libraries. The chat request's `library` is `"all"`, one id, or a list of ids; the knowledge base alone is sent as `kb` where there are other libraries, and left out where it is the only one. A chat kept as one id under the earlier `ade-chat-library` keeps that library; nothing kept there becomes all libraries.
- The server (`server-go/internal/chat/libscope.go`) also takes ids with commas, drops ids the user has no library by, and treats none left, or every library named, as `all`. `search_kb` and `query_corpus` cover the chosen libraries by default.
- A choice of some libraries, not all, is a limit for every tool in the chat, enforced in front of each built-in tool (`withinScope`, `executeInGo`), so the Studio's loop, later turns and a piko chat's calls through `/api/mcp` are held to it alike. `"all"` or no `library` means the chosen ones.
- Of the libraries a call names (by id or name), those outside the choice are not searched and the result ends with one line, `Not searched: <ids> is outside this chat's scope. The person chose <ids> in the chat's Scope menu; only they can change it.`, which is the whole result when none is inside (summary `0 hits: outside this chat's scope`).
- `read_kb_file`, `read_original`, `list_kb_dir`, `show_in_viewer` and `apply_labels` answer that line for a library outside, the library also read from the front of a path. `list_libraries` lists only the chosen libraries, after a line saying the chat is scoped to them. Without GUFI, `search_kb` greps the main library only when the choice includes it.
- A chat with every library, or a request with no `library` (an API client, a person's own piko session), is not limited. Writes (`write_kb_file`, `edit_kb_file` and the other file changes, `save_chat_to_library`) go where the person or the model names.
- A read, a listing or a label change that names no library works in the one chosen, else in the knowledge base when it is chosen or all are; among several without it the tool answers that the model must name one. With several chosen, but not all, the system prompt lists their ids.

### The search time limit

- Each library's search runs until the search time limit: Settings, Indexing, Sync and search, `searchTimeLimitSec` (10 seconds to an hour offered, 0 for no limit; the server takes 0 to 86400), by default 20 seconds or `STUDIO_SEARCH_DEADLINE_MS` before one is saved. It applies to one library searched alone as well.
- A library still running at the limit is stopped, its `gufi_query` ended here or on its host, and left out: `GET /api/search` names it in `slow` and its `omitted` entry has `timeLimit: true`, which the Search page's line turns into a link to the setting. Each GUFI command a search runs has a timeout of at least the limit plus 10 seconds (a day with no limit).
- The Search page keeps its last results while another page is open. Opened again, its line of what was left out starts with when that search answered ("Last search, 6:20 AM:"), until the next search. The line under the box names, for meaning, the libraries in scope that have it, less those the search shown left out or did not search by meaning.
- Aborting `GET /api/search`, as the Search page's **Stop** does, or the chat's stop during `search_kb`, stops every library's query the same way.
- A remote session's loop reads its requests through a fifo and runs each command in the background, keeping its process id. When the session ends, its input closes, and the loop stops the command it is running and exits, so nothing runs on after Studio gives up on it: a command that passes its timeout, or one that has run a second or more when its search is stopped, ends its session for that reason. Where `mkfifo` fails the loop reads its input without one.

### A long search on Windows

- Windows starts `gufi_query` with a command line of at most 32,767 characters (CreateProcess), and a walk passes its statements as arguments. A GUFI built under Cygwin, as on Windows, also receives each argument whole only up to about 8 KB. Before this, a library here with an endpoint model of 1,536 dimensions was left out whole: "The filename or extension is too long."
- Each endpoint model's query vector is written once in a walk, in the table `qm`, which every statement that measures with it reads (`TestAnEndpointVectorIsWrittenOnce`); written out, a vector of 1,536 dimensions is 12,288 characters each time. A walk without an endpoint model is as before.
- A walk here over either limit reads its query vectors from a file made for it: `-I` attaches the file and copies its tables `qv` and `qm` instead of writing each vector (`fitLine` in `server-go/internal/search/commandline.go`, `gufi.VectorsFromFile`). The words and paths stay in the statements. With both kinds, five passages and a model of 3,072 dimensions, the walk is then about 20,300 characters and no argument is over 2,800.
- The file is in a folder of the data folder's own in the Studio's temporary place (`studio-walk-` and a hash of the data folder), which only the Studio's account can open. Each walk has a new file, removed when the walk ends; the server removes any a stop left when it starts. It is never kept in a library or written to a log.
- Where that file cannot be written, or the walk is still too long, the walk runs with names and words only, and the line above the results says that meaning was left out and why.
- Linux and macOS take megabytes of arguments, so a walk there is never changed for its length. A library over ssh sends its commands through its session, not a command line here. `TestASearchWithAnEndpointModelRunsWhole` runs on Windows in CI (`windows-app.yml`, job `search`).

### Refined search

`GET /api/search?name=&text=&match=any|all` in place of `q` (`RefineOf` in `server-go/internal/search/scope.go`, `OnePassStages` in `server-go/internal/gufi/search.go`).

- `name`: words match any part of a file's name or a folder below the library's root (case-insensitive LIKE, a word of three letters or fewer starting a word); a pattern with `*` or `?` matches the name, or the path below the root when it has a slash (`LIKE ... ESCAPE '\'`, with `%` and `_` escaped); OR separates groups, and -word or NOT word excludes.
- `text`: an fts5 MATCH expression as given, checked before the search runs (`server-go/internal/refine/validate.go`): quotes, brackets and an operator at either end by hand, then fts5's own parser on an in-memory table of the server's SQLite. A refusal answers 400 `The text search cannot be read (...)` with how to quote a word with punctuation.
- The phrase searched by meaning is the text with fts5's operators, quotes, brackets, prefix stars and column filters taken out; it is searched by meaning when `WantsSemantic` would search it.
- `match=any` (the default): name and folder matches from `name`, word matches from `text`, meaning from the phrase, each kind to its own limit (names and folders `min(max(10, limit/5), 50)` each, words `limit`, meaning 10), and the answer holds all of them, so names never crowd out the rest.
- `match=all` with both fields: no name rows; every statement that reads words (the Studio's `words`, `ext_bm25_by_file`, `ext_bm25`) or vectors (`ext_vectors_by_file`, `ext_vectors`, the Studio's `gvec`) carries the name filter, inside the same directory visit. The Studio's vectors are then searched by vec0 among the kept files' chunks alone (`cid IN`), so chunks of the other files take none of the nearest places.
- Meaning searched the earlier way, for an index from before the current model, is filtered by the same rules (`NamePathMatches`). With one field empty, `all` behaves as `any`.
- A refined search always runs in the walks, whatever "Search across libraries" says.
- The page puts the search in its address, `#view=search?q=` or `?name=&text=&match=all`, with `in=` naming the libraries when not all, and runs it on arrival, so a search can be bookmarked.
- `search_kb` takes `name`, `text` and `match` beside `query`, and `library` as ids with commas.

### Several passages of each file

`search_kb` takes `passages`, 1 to 5, default 1 (`maxPassages` in `server-go/internal/chat/searchtools.go`). Left out or 1, the search and the answer are as without it, statements included (`TestAWalkWithoutPassagesIsAsBefore`, `TestSearchKBPassagesAsThePerson`).

- Above 1, at most 10 files (`maxPassageFiles`): a larger `limit` is cut to 10, and the answer says how many were asked for. 10 files of 5 passages of about 200 to 320 characters is about 12,000 to 17,000 characters.
- It is the same one walk (`WalkLimits.Passages` in `server-go/internal/gufi/search.go`), and the files found and their order are as with 1. In each folder, every file found there so far, by any kind, sends rows of kind `w` that rank nothing (`server-go/internal/gufi/quotesql.go` gives their form):
  - its nearest `2 × passages` chunks by meaning, each whole (up to 1,200 characters) with its place in the file's stored text, with the count of its chunks measured: the Studio's passages (`gvec`), read by id and measured as vec0 measures the nearest (`vec_distance_l2`); an endpoint model's vectors in a Studio index (`studio_vectors`), each chunk at its nearest part; GUFI's tables (`ext_vectors`), where the folder's one search keeps up to 4096 rows (vec0's largest `k`) in the table `kn`, with vec0's own distance and each row's text read in that search, as a row of vec0 read again by rowid reads its block of vectors. The first rows that count rank as with 1, measured again; each file found takes its nearest rows of `kn`. The same guards hold as without passages (`nearestExternal`): a table declared cosine is put on the same scale, and a table vec0 cannot search is measured row by row (`standardVectors`). Where `kn` is full, no file counts as fully measured. A chunk's place is found in its file's `words` row, or in the text of its asset made again from its `ext_bm25` chunks (below);
  - where the search has words, the stretches of its stored text that hold any of them (`AnyWordsExpr`: the search's words, phrases and prefixes joined by `OR`, in the table `wo`), at most `passages + 1`: its stored text read in parts of 1,300 characters (cut from blocks of 26,000, and ranked by their numbers alone, so a long text costs about its length), and of the parts with a match, those that hold the most of the search's words (`StretchTerms`: its words but the very common ones the words search leaves out too and those it excludes (`-pump`, `NOT pump`), at most eight, in the table `wt`, so each statement that weighs parts holds the same short expression; the first among equals), each sent whole with 400 characters on each side, the matches marked by fts5's `highlight`. A match in a part then has its whole sentence in what is sent, or one longer than a quote. The Studio reads its `words` row; GUFI's tables give the text of its asset made again from its `ext_bm25` chunks, in order, with the gaps between them as spaces, the chunks and their marked text put together by a sort;
  - what the walk knows of its text: its length, how many parts hold the words and how many were sent, whether the index holds only its first part (the Studio keeps 500,000 characters of a file, `extract.MaxText`), and where its last chunk by meaning ends, so whether its meaning is whole. In GUFI's tables that end is known where `kn` holds every row of the folder's files.
- In a Studio index the stretches and facts are read twice: before the statements that fail in a folder with no chunks, so its files have them too, and after them, for where each file's chunks end and the stretches of a file found by meaning alone, which the first read did not reach. The Studio takes the most of each fact.
- A thread's trim keeps a file's `w` rows as long as a row of that file that ranks is kept, so a file the walk keeps keeps all its passages.
- Each endpoint model's query vector is written once in the walk, as in every walk ([A long search on Windows](#a-long-search-on-windows)).
- The last statement adds rows of kind `q` (`KindPassage`) for the first `2 × limit` files of the walk's fused order (`PassageFiles`, twice the hits, as the hits fuse again across walks): up to `2 × passages` chunks each, nearest first, its stretches and its facts. Such a file whose chunks were all measured and sent, for each model, no more than `2 × passages`, is marked `all`.
- `SearchHit.QuotePassages` (`Quotes` in `server-go/internal/gufi/quotes.go`) makes each hit's passages quotes of its text, with nothing put in: no brackets round the words matched and no "…". A chunk gives the whole sentence in it that holds the most of the words searched (`StretchTerms`; a heading, a short sentence alone on its line, only where it holds half of them), else its first whole sentence that is not a heading, grown with its neighbours to about 200 characters (at most 320, not past a blank line); a stretch gives the sentence round each match in its own part, likewise. A match in a stretch's margin is left to the stretch whose part holds it, where that was sent, and a quote that meets a stretch's cut end is not given. Quotes start and end on whole words.
- Each quote is weighed by how many of those words it holds. The nearest chunk comes first; then the quotes that hold at least half of them, the most first, chunks before stretches among equals, chunks nearest first and stretches in text order, those past where the file's chunks end first; then the rest in that order without the count. A stretch with one word of four does not push out a chunk near by meaning, and a search whose words are not in the file gives its chunks as before.
- Passages are told apart by their place in the text: one within another taken is left out; one that overlaps another loses the overlap and is kept, unless it was chosen round a match the overlap held. Two that read the same but for spaces and case are one, the first kept, and that does not count as a passage left out.
- A file is `all` (`SearchHit.PassagesAll`, no distinct passages near the search beyond those given) where its chunks were all sent, every part with the words was sent, the index holds its whole text, every match sent is within a passage given, and no distinct quote is left past those given. `PassagesTextPart` and `PassagesMeaningPart` say the index holds only the first part of its text, or the meaning of only its first part (the rest was searched by its words).
- A hit the walk sent no rows of gives its snippet as its one passage, without brackets or "…" and without a word its cut falls in (`QuoteOfSnippet`).
- A library not searched by meaning, or an index from before the current model, gives the places with the words searched, or one passage a file where the search has no words. The answer says which for a library not searched by meaning.
- The `gufi_vt` route is not taken when passages are asked for.
- The answer gives each file as `[library <id>: <name>] <path>`, then `full path on <host>: <path>` or `full path: <path>` where the Studio knows where the file is (`FilePlace` in `server-go/internal/search/fileplace.go`): a local library's folder, an ssh library's folder on its host, or the folder its originals are read through and that host. The main library, a library read as the person and a bucket give none. The passages follow, numbered, then "(the index holds only the first part of this file's text)" or, where meaning was searched, "(the index has the meaning of only the first part of this file; the rest was looked at for the words searched)" where so. A file with fewer than asked that is marked `all` has no more distinct ones near the search, and the answer says that once. Any other file with fewer than asked says "(the search did not bring more passages of this file; it may have more)".
- The call's row in the chat keeps each file's first passage as its snippet and the others as `passages` (`passagesHit`), each whole up to 400 characters (`HitPassageMax`), more than a passage the model is given, where a plain search's snippet is cut at 300; opened, the row folds them under the first. A file's one passage is its snippet too, so the row shows what the model was given; a file the walk sent no rows of keeps its snippet. A row of piko's tools, whose block has no snippets, is as before.
- The MCP endpoint and pw code's tools take `passages` too, as they run the same `search_kb`. `GET /api/search` does not take it.

### Hosts whose login runs only gufi_query

[`LIBRARIES.md`](LIBRARIES.md#hosts-whose-login-runs-only-gufi_query) has the whole of this; these are the routes and records (`server-go/internal/remote/pool.go`).

- When the session loop is refused there (no bash, a restricted shell, a forced command), the site is marked direct and each command is its own ssh call over the shared connection, the program name bare and each other argument a POSIX shell word. Only `gufi_query` and `gufi_sqlite3` are sent, and anything else answers 409 `<host> runs only gufi_query for this login (no shell), so this cannot run there.`
- The mark is kept per host and key in `INDEX_BASE/remote-direct.json` (key hashes, never keys), so the refused session happens once.
- `POST /api/user-libraries/space/test` on such a host answers the connection test of the folder as an index, with `queryOnly: true`, `space/count` answers `count: null` and `GET /api/user-libraries/folders` lists an index tree's folders with `gufi_query` (409 with what to type elsewhere).
- The connection tests (`POST /api/user-libraries/ssh/test`, `.../pw/test`) answer `shell: false` there, the library is saved with `shell: false` and `gufiBin` `''` when `gufi_query` runs from the login's PATH, and a build check answers its ssh step with "This host runs only gufi_query: connect existing indexes read only; building an index there is not available."
- On macOS the run loop passes on a `KRB5CCNAME` the login shell sets, for ssh with Kerberos.

### What a connection test counts in an index on another system

- A connected index whose top levels have a `words` table is saved with `fullText`, so search reads its words, and one with a `gvec` table in any directory with `vectors: true` (the tests answer `vectors`), so search sends the query's vector there; one saved before the test looked has no `vectors` and is searched by meaning as unknown.
- The tests also count, over the whole index, the directories whose external databases hold `ext_bm25` (or `ext_bm25_by_file`) and `ext_vectors`, and those with `words` and `gvec`, and the library keeps the counts as `extFound` (`text`, `legacy`, `vectors`, `words`, `gvec`); text there gives `fullText`, and vectors there are searched by meaning.
- A walk of the whole index that runs past 60 seconds (`countFor`, `extFor` in `server-go/internal/userlibs/probe.go`) gives way to one at `--max-level 2` of at most 10 seconds. Its counts are kept with `partial: true`, and the index step carries `warn` and `short: "Still counting"`.
- `countLater` (`bgcount.go`) then counts the whole index in the background, for 12 hours at most, after the add and after each Refresh, and again when `GET /api/user-libraries` lists a library still `partial` (after a restart, or an hour after a count that failed). The answer replaces `directories`, `files`, `fullText`, `vectors`, `extFound` and the index format.
- Until then the library is `ExtCounting`: `Lacks` is false for words and vectors, its walks are guarded (`WalkLimits.Guard`) and send the earlier schema's statements, the Query page reads it as mixed unless its top levels showed `words` and no shards, and it is searched by walks rather than `gufi_vt`. `GET /api/user-libraries` lists it with `counting: true`.

### SSH options and where an ssh library lands

- SSH options per library over ssh (`ParseSSHOptions` in `server-go/internal/remote/sshopts.go`; the allowed options are in [`LIBRARIES.md`](LIBRARIES.md#ssh-options)): `sshOptions` on `POST /api/user-libraries/ssh/test`, `POST /api/user-libraries/ssh` and the ssh build routes, typed as one line, answered 400 `ssh options: ...` with the reason when refused.
- They are kept with the library as argv, carried in its site (`ssh://dest[:port]#<base64url of the argv>`) and checked again on every use, and go first on every ssh it makes. `PUT /api/user-libraries/:id/ssh-options` with `{sshOptions}` changes them on a connected index after a connection test with them passes. List entries carry `sshOptions` (as typed) and `jump`. The test's ssh step names the jump host, from the options or from `ssh -G`.
- Where an ssh library lands (`ReachedHost` in `server-go/internal/remote/pool.go`): `ssh -G` with the library's options and port, which reads `~/.ssh/config` and connects nowhere, gives the user, host name, port, jump hosts and proxy command, kept ten minutes per site.
- Libraries whose answers match and whose SSH options are the same (`OptionsTag`, a hash of the options with each `-o` keyword in lower case) are one host for search walks and `gufi_vt` locations, so a library typed as `user@host` and one typed as a Host alias for the same account are walked once, and two with different options are walked and queried apart, each with its own options.
- The list and `GET /api/user-libraries` entries carry `reached` (`user@host`); it is null until ssh has answered once. `GET /api/user-libraries` waits for that answer (cached, so once per site every ten minutes) and gives each entry `machine`: `reached`, else its `site`, the same name the library list gives as its `site`. `machine` stays the key a library's machine is grouped and found by. Over plain ssh an entry also carries `shown`, the host as it was added with its port (`dest[:port]`, from the library's ssh site), and the library list's `access.system` has the same form: Settings, the Library tree, Status, a library's Details, the places in Transfers and what the assistant is told of a library name the host by it, with `reached` in the title of its icon.
- The status panel's Connections card, Settings and Transfers group libraries by `machine`, so libraries typed as `host`, `user@host` and a Host alias for one account at one host are on one machine, and each library is counted once although it is in both lists.
- The shared connection's `ControlPath` ends in ssh's own `%C` (a hash of the same host, port, user and jump), followed by `-` and the 8-character `OptionsTag` when the library has options, so such libraries share one socket too, and a library with options never rides on a connection opened without them; where the socket folder is too long for that name, the name is 12 hex characters of the site instead.
- Shared ssh connections stay open `STUDIO_SSH_PERSIST` seconds after their last session (default 600, at most 86400; 0 closes with the last session).
- `POST /api/user-libraries/warm`, which the Library, Search and Query call as they open (at most every two minutes, and again when the tab comes back), opens each of the viewer's ssh hosts' connections with `ssh -N -f` when none is open (`ssh -O check`), at most once a minute per host, and the session kept open with the viewer's own platform key to each cluster their libraries are on over `pw ssh` (for a space or a shared folder, the check of which account that session reaches, too), and answers `{hosts}` without waiting. It is the page's own (`X-Studio-Auto`), so it opens nothing to a system that refused the sign-in or did not answer.

### A system that refuses the sign-in

Each try to open a session where none is open is a login there, and some systems lock an account or block an address after a few refused ones (`server-go/internal/remote/unreached.go`). The pool keeps, per system (per system and key over `pw ssh`), what the last try was told where ssh exited 255 or said the sign-in was refused or the host not reached, and when it ended.

- A request is a person's act unless it carries `X-Studio-Auto: 1`, which the page sends on what it reads by itself: the live socket's reads (the counts in the status line, `GET /api/kb/stats`), `POST /api/user-libraries/warm`, the transfers probe and the transfer locations the Library reads, and the Library overview's lists as it opens or its library changes. Its Refresh is the person's.
- After a refused sign-in, nothing the Studio does by itself opens a session there: a session, a call run once (`RunOnce`) and a warm-up are each told what the refusal said, at once. A person's act begun after the refusal tries once; the calls it makes at once share that try. A system that did not answer (no login was tried) is treated the same for a minute, after which the Studio may try it again by itself.
- Until a system has answered, one login there is under way at a time, so a Studio starting, or a page asking for several things, makes one try, not one per thing. Once it has answered, sessions open side by side as before.
- A session that answers, or a call that goes through, ends it.

`POST /api/user-libraries/:id/check` is a card's **Check**: the person's act, which asks the library's system whether its folders and indexes are there and changes nothing. A connected index is tested again, as `refresh` does. It answers `{id, gone}`, or 502 with the card's line. One that goes through clears `lastSearch` of the person's libraries on the same system and key where the system was the cause (`SignInRefused`, not reachable).

### When a library is left out

No library drops out silently (`server-go/internal/libraries/omissions.go`). `GET /api/search` and `POST /api/query` carry `omitted` when any library in scope was left out, or searched only in part: one entry per library, `{ id, label, reason, partial, timeLimit? }`, `partial` false when it added nothing and `timeLimit` true when it was stopped at the search time limit. The reasons:

- `being built; searchable once its first pass is done`; `its build failed: ...`;
- `not indexed yet`, for the main folder before its first build (an empty index folder does not count as an index; the main folder is indexed once its index has a `db.db` at the root); `index not found`, for a library built before whose index is gone; for a library on another computer, `its index is not there on <host> (deleted or moved), so none of it was searched`, where `gufi_query` there said `Could not stat directory` for its root and exited 0, and, partial, `a folder of its index is not there on <host>, such as <folder>; the rest was searched` for a folder of it (`MissingReason`);
- `words not searched yet: its text is being read`, or `words not searched: its index has no text yet` (a library built at a depth that reads text whose index has no `words` table yet);
- for a search by meaning, `not searched by meaning yet: its text is being read` or `not searched by meaning yet: meaning is still being computed` while a library at a Meaning depth is built (meaning runs last), and `not searched by meaning: its index has no vectors yet` after;
- `did not answer within 20 s` (the limit in force); `not reachable over ssh: ...`; `search failed: ...`;
- on macOS `macOS has not allowed ACTIVATE Studio to read <folder>; allow it in System Settings, Privacy & Security, Files and Folders (or Full Disk Access)` (elsewhere `permission denied reading <folder>`), with `; results are from its last pass` when its index still answers;
- `a folder could not be read (...)` or `N folders could not be read (...)` for folders inside it;
- for a library on another computer (over ssh or pw ssh), what was refused there, never this computer's permissions: `<host> refused the sign-in over ssh: press Check on <label>'s card in Settings, Indexing, Libraries, or run <ssh command> in a terminal to see why`, with the host and the command as the library was added (a name of `~/.ssh/config`, its port), where ssh answers `Permission denied (publickey,...)`, `Too many authentication failures` or `No more authentication methods` (no key loaded, an agent gone, a ticket run out); `the account on <host> may not open <path>` or `... may not read its index` where `gufi_query` there failed on a folder it may not open; and, partial, `the account on <host> may not open a folder of its index, such as <folder>; the rest was searched` (or `N folders`) where the walk answered without folders `gufi_query` named as denied on its error output, which it does with exit 0 (`RemoteDeniedReason`; the one-walk search, not the gufi_vt setting's), or `... may not open its index`, not partial, where that is the index's own folder.

Query names a library with no extracted text when the query reads the `words` table (`its index has no extracted text, so text conditions match nothing there`). A library with nothing to answer from is not asked: across libraries it is in `omitted` and in Query's `failed`; asked alone, Query answers 409 `<label> cannot be queried: <reason>`.

`GET /api/kb/tree` of a library on another computer answers 404 `its index is not there on <host> (deleted or moved)` or `<folder> is not in its index on <host>`, 403 `the account on <host> may not open its index` (or `<folder> in its index`), and 502 with the card's words where its system refused the sign-in or did not answer. The Library tree shows that line, after **Not listed:**, in place of the folder's rows.

What the last search of a library on another computer came to is kept while the Studio runs (`server-go/internal/libraries/lastsearch.go`), for its card. `GET /api/user-libraries` has it as `lastSearch: { at, reason, partial }`, and `GET /api/search` answers `lastSearch` by id for those in scope, `null` for one that went through, which the card follows with no request of its own. The Search page's, the Search box's and the chat's searches set it; Query does not. A refusal or a time limit makes the card **Last search failed** in place of **Ready**; with a folder left out (`partial`) it stays Ready. A search that goes through, a Check that passes or a finished build clears it. A search stopped, or begun before the last one noted, changes nothing, and a library its own state leaves out was not asked.

The Search and Query pages show one line above the results, each name opening its row in Settings, Indexing, Libraries, and `search_kb` ends its answer with the same list. An index connected as it is, without text, is searched by name and metadata and not named.

### One walk per library

A search runs one walk of a library's index for every kind of match it can find there (`Engine.WalkSearch` in `server-go/internal/search/walk.go`), the one-pass pattern GUFI's authors recommend: one aggregate `gufi_query` (`-a 1`) whose per-directory step (`-E`) adds, while that directory's database is open, the name matches, the files below a folder whose path matches, the Studio's word matches (its fts5 `words` table) and its nearest passages by meaning (its vec0 `gvec`, with the query's embedding passed in `-I` as a blob literal, one copy per thread), each into one per-thread table that the merge (`-J`) gathers and the final step (`-G`) ranks.

- A folder's word matches are gathered first into a table with an index on the file's keys (made once per thread, `gufi.WordsInit`, as gufi_query turns SQLite's automatic indexes off), and its entries, which have no index on `inode`, are read once, each looked up among them; a folder without a match reads no entries, and snippets are made only for the rows kept. Text in external databases, the gufi_vt search (`FtsSQL`) and `SearchWordsAndNames` (that search's per-library walk, and the OpenAI-compatible endpoint's) read words the same way.
- The statements run in that order, names and paths first, so a directory without a `words` or vector table answers what it can: the step that needs the missing table fails there and only the steps after it are skipped. No empty tables are written to make every directory alike (an empty fts5 table adds about 20 KB to a directory's 48 KB database, and empty vector tables 40 KB more, as measured).
- `--no-print-sql-on-err` keeps each such failure to one short line, and only the last 16 KB of `gufi_query`'s error output is kept (`StderrTail` in `server-go/internal/gufi/exec.go`). gufi_query compiles every statement again in every directory, so they are kept few: one trim that keeps each kind's best, one insert per kind of table read, and, before each insert of word matches, the short statements that gather the folder's matches.
- On a synthetic index of 24,000 directories and 100,000 files, with words in a quarter of the directories and vectors in a tenth, a search took about 1.0 s in one walk. Without vectors in the index the walk takes about 0.85 s; names and words alone about 0.7 s, and the folder-path matches add about 0.15 s. Timings on a shared host, median of five.
- Meaning comes from the same walk for directories embedded with the ONNX model (`gvecmodel` `minilm-l6-mean-int8`, with or without a `-t<N>` truncation). A library whose walk returns no passages by meaning while its index has vectors (embedded with the earlier GGUF model, say) is searched by meaning the earlier way, through `gufi_sqlite3`.
- On a rolled-up index, the walk does not visit the directories rolled into their parents, so their own tables (the Studio's words and vectors, external databases) are not read there; names and paths are. The Studio does not roll up the indexes it builds.

### How results are ranked

- Results are fused with reciprocal rank fusion (`FuseRows` in `server-go/internal/gufi/parse.go`): each kind is ranked on its own (words by `bm25`, vectors by distance, names by how closely they match, folder-path matches by how near the matching folder is), each file once per kind, and a file's score is the sum over the kinds that found it of 1 / (60 + its rank in that kind).
- The final step of each walk computes the same order for its own rows; across libraries and walks the Studio fuses them again the same way. Ties go to the more exact kind (words, then name, then folder path, then meaning), then the path, so the order is the same on every run.
- A hit is labelled by its most exact kind (`mode`: `fts`, `name`, `path` or `vector`) and lists all of them (`kinds`); `score` is its fused score. `bm25` is computed within each directory's table, so word scores from two directories compare roughly; vec0 distances for unit vectors compare exactly.
- Folder-path matches compare the path below the library's root, never the index's own folders, with the same rules as names (a term of three letters or fewer must start a word, here also after a slash). A file whose name matches is a name match only.
- A result by meaning shows the opening words of its passage. `embed.py` cuts passages at fixed offsets (1,000 characters, overlapping by 120), so a passage after a file's first nearly always starts inside a word; its snippet starts at the passage's first space instead, and a snippet cut at its 200 characters ends on a whole word, followed by `…`.

### External databases

External databases in the shared text and vector schema are read in the same walk with `--external-copy`. In each directory, each file other than `db.db` whose name matches `STUDIO_EXTERNAL_DB_PATTERN` (default `\.db$`; empty turns it off) is attached.

- Its best text (`ext_bm25_by_file`, an fts5 table, by `bm25`) and, where `vector_model_name` names a model whose query vector the Studio has (all-MiniLM-L6-v2, which the ONNX model quantizes), its nearest chunks (`ext_vectors_by_file`, by cosine distance, put on the scale of vec0's distance for unit vectors) join the same table. Rows are matched to the directory's entries by `binode` and `bmtime`, so a file changed since its text was extracted is not matched.
- Files in GUFI's common external schema, as GUFI's examples publish it (`ext_assets`, the fts5 table `ext_bm25` and the vec0 table `ext_vectors`, with their views), are read the same way: text from `ext_bm25` by `bm25`, and, for a model whose query vector the Studio has, the nearest chunks of `ext_vectors`, each matched to the directory's entries by `inode` and `mtime`.
- vec0 finds those chunks (`MATCH`, with the query padded with zeros to the 4096 floats stored), among the rows of that model, at its dimensions, of a file as it is now that any name filter keeps; only the chunks it finds are then matched to their files, since matching every chunk scans the directory's entries once for each. An `ext_vectors` of another size, or that is an ordinary table, is read by a second statement that works out each distance, and that reads nothing from a standard table.
- Each of these statements is an `--external-copy` of its own, so a file holding the earlier schema, or text without vectors, fails only the statements whose tables it lacks.
- A connected index on this computer with `ext_bm25` or `ext_bm25_by_file` in an external database beside one of the `db.db` files its probe samples has full text, as one with the Studio's `words` table does. So an index carrying those databases is searched by text, and by meaning for that model, with no Studio enrichment, and a library's "words not searched" note is withdrawn when its external databases answered.
- A GUFI that does not know `--external-copy` or `--no-print-sql-on-err` (from before 2026) is asked again without them.

Where text or vectors are in external databases alone ([`EXTDB-PREVIEW.md`](EXTDB-PREVIEW.md), Indexes the Studio only reads, has the details):

- This is `Library.ExtText`, `ExtVectorsOnly`: a library the Studio converted, here or on another system, an index here whose probe and whole-tree count found `ext_bm25` or `ext_vectors` and no folder with `words` or `gvec`, recorded as `extTextOnly` and `extVectorsOnly` in `library-caps.json`, or an index on another system whose connection test counted the same, kept as `extFound`.
- Such an index gets no statement for `words`, or for `gvec`, `gchunks` and `gvecmodel`: not in its walk, nor in the earlier search by meaning, the Query page's text condition (which reads `ext_bm25` into a table per condition) or a file's indexed text. Its meaning map and nearest files read `ext_vectors` with `gufi_query` (`--external-copy`), here as on another system. Where the external databases were found in GUFI's common schema alone (no `ext_bm25_by_file`), the earlier schema's statements are left out too.
- A tree with external text or vectors that is not known to keep them there alone (`WalkLimits.Guard`) sends each statement for the Studio's tables as `--internal-copy <test> <statement>` (GUFI 0.8.1), the test being that the folder's `db.db` has the tables, so a folder without them is passed over; a GUFI without `--internal-copy` is asked again with them in `-E`.
- The Query page's text condition on such a tree reads `ext_bm25` in every folder and `words` through `--internal-copy` where a folder has it; a GUFI without `--internal-copy` is asked again with the shards' text alone.

### GUFI commands

`server-go/internal/gufitrace/gufitrace.go` records each GUFI command a request runs. `GET /api/search` and `POST /api/query` answer them as `gufi`, and a query that fails answers its `error` with the `gufi` it ran. Each record has `engine` (`gufi_query`, `gufi_vt`, `gufi_sqlite3`), `command` as a shell takes it, `site` and `shell` (how to reach it: `pw ssh <cluster>`, or `ssh` with the library's options) for a library on another system, `at`, `ms`, and `exit`, or `failed` (the signal, or why it did not run). The **GUFI commands** panel shows each command's time, exit status and **Error output**.

- Error output: `stderr` holds what the command wrote, as it came, less the expected lines, at most its last 8 KB. A statement that reads the text or vector tables (`words`, `gvec`, `gchunks`, `gvecmodel`, `gvec_rowids`, `ext_bm25_by_file`, `ext_vectors_by_file`, `ext_bm25`, `ext_vectors`) fails in each directory without them, in one line with `--no-print-sql-on-err`; those "no such table" lines are counted in `expected`, with one kept as `expectedExample`, and left out of **Error output**.
- So are the lines of vec0's search of an `ext_vectors` it cannot search (`no such column: x.k`, or a dimension mismatch for `embedding`), which the walk's next statement reads. `stderrCut` is set when only the end was kept: a walk keeps the last 16 KB of stderr (`StderrTail`, `server-go/internal/gufi/exec.go:46`), and a remote command the last 4,000 bytes (`stderrTail` in `server-go/internal/remote/pool.go`). `stderr` is absent when it was not kept, such as for a command whose ssh session failed.
- In the chat, a tool's result event carries the commands it ran as `gufi`, and the stored call keeps them with the viewer whose request ran them. `GET /api/chat/conversations/<id>` returns them to that viewer only; anyone else who opens the conversation sees the call without them. With sign-in off there is one viewer. The model's tool result never includes them. `search_kb`, `query_corpus` and `list_kb_dir` show them under their row, which keeps those calls out of the "Ran N tools" line.
- Checks around a command (whether `gufi_vt` is available, a `gufi_vt` location's check, the probes of a library's tables, the labels beside results) and the `gufi_sqlite3` scripts of search by meaning the earlier way are logged but not shown.

The command log: Settings, Indexing, Storage and logs, "Log GUFI commands" (`gufiLog` in `PUT /api/settings`; `STUDIO_GUFI_LOG=1` turns it on by default) appends one JSON object per command to `gufi-commands.log` beside the index log (`STUDIO_DATA_DIR/logs`, else `INDEX_BASE/logs`), one previous file kept past 10 MB.

- Each line has `time`, `source` (`search`, `query`, `tool` for the assistant's tools from chat, agents, MCP and the OpenAI-compatible endpoint, `stats`, `library`, `labels`, `map`, `history`, `libraries`, `other`), `engine`, `site`, `ms`, `exit` (null without one), `failed`, `command` (its first 16 KB), `stderr` (its last 2 KB, null when not kept), `stderrCut`, `expected` and `expectedExample`.
- `GET /api/settings` names it as `gufiLogFile` (`path`, `bytes`). The indexing programs write to the index log, which this does not repeat. Commands and their error output name paths in the libraries; they stay in this file and in the views of the person who ran them, and are never sent elsewhere.

## What an open page reads

A page makes no request while nothing happens. Each part of the page that shows something which changes follows its path with how often it is worth reading (`web/src/live.ts`: `watch`, `useWatch`, `readNow`), and one WebSocket, `GET /api/live` (`server-go/internal/live`), carries the readings of all of them.

- The page sends `{"want": {"<path>": [<every, ms>, <until the first, ms>]}}` when what it shows changes; the Studio reads each path at its pace, through the sign-in gate and the route as the same GET would be, and sends `{"path", "status", "body"}` when the answer changed and `{"same": [<path>, ...]}` when it did not, so every reading still reaches the page. `{"read": "<path>", "n": 1}` reads one now. Only the paths listed in `live.go` are read this way.
- The Library's viewer follows the open file's size and time, `GET /api/kb/stat?path=` (`ns` is the time to the nanosecond where it is known), and the tree the listing of the folder that holds it, every 10 seconds. A write to a library that the Studio makes (`mainlib.Touch`: each change the main library records, a write to a person's own library, a transfer that lands in one) reads those two at once on every socket, at most once a second each, so a file rewritten by the assistant or by someone else shows without a click. Where such a read again (this one, or `PokeFor`, which reads a person's chat names again after a piko chat's last turn moved) came after the page last read the path itself but before a socket followed it, the path is read as soon as a socket follows it: a page that loads reads its paths itself first and follows them on its socket a moment later, due a whole period after its own read.
- The socket opens from the Studio's own pages only, says first how long it has (`{"until": <ms>}`: 10 minutes, or what is left of the session proxy's token, 5 minutes on ACTIVATE) and that it is there every 4 seconds. It ends when the sign-in gate refuses a read or finds another person, when an answer gives the person a cookie (a sign-in or a key; the page opens another with it), and when its time is over.
- The page opens the next one 20 seconds before and moves to it once it is open, so nothing is missed. What a socket silent for 5 seconds should have said by then is read by request; one silent for 10 seconds is gone, and the page opens another.
- The listings of piko sessions have feeds of their own in the package's form, `GET /api/pwcode-feed/sessions` and `GET /api/code-page/feed`, which the page gives up after the same silence.

Until the first socket is open the page reads the same paths itself at the same pace. Between a socket that was lost and the next, those due together go in one request (below), and those read once a minute wait up to 3 seconds for it. Where none opens (a proxy that refuses WebSockets), those read more often than once a minute go in one request, `GET /api/live/read?p=<path>&p=<path>`, and the page tries a socket again every 5 minutes.

A hidden tab reads nothing and closes its socket after 10 seconds; when it shows, everything it follows is read at once. A page that is not shown is not read for. In the code, a timer that asks the server for something is `shownTimeout` or `shownInterval`, which wait while the tab is hidden.

## Query

- **Presets** fill the builder and run it: biggest files, oldest files, changed in the last 7 days, largest directories, and totals by extension and by owner. Each is the overall top N across directories and libraries: every directory keeps its own top N (`-E`), and `-G` orders the merged rows; across libraries the outer `ORDER BY` or the Studio's merge does the same. A query saved as one of the former canned queries (`canned` in its payload) opens as the builder form that runs it; `POST /api/query` still takes `canned`, which the chat tool uses.
- **Builder**: condition rows, matched all (`AND`) or any (`OR`, `builder.match: "any"`), plus grouping (none, extension, directory, owner), sorting, a limit, and a folder to search under. **Reset** clears the form and the results; **Show SQL** shows what the form compiles to. Each field takes its own conditions, and the server refuses others with a 400 naming them:
  - name, path, extension, owner: contains, does not contain, equals (name also greater and less than). Path is relative to the library: equality compares the whole path, contains looks only below the index's own folder. Owner is GUFI's `uidtouser(uid)` on the host that runs the query.
  - size: equals, greater than, less than, in bytes or with a unit (`10 MB`, `1.5G`, `500k`; powers of 1024).
  - modified: on, after, before (`eq`, `gt`, `lt`) a day (`2026-01-01`), a minute or second (`2026-01-01 09:30`), or a time ago (`7 days`, `12 hours`, `2 weeks`), in UTC as results show times. On is within that day or minute, after is at or after its end, before is before its start. The server works out the seconds: GUFI's own `strftime(format, seconds)` takes the place of SQLite's, so SQL cannot parse a date.
  - text: matches the words, a subquery on the `words` table, so it can stand beside other conditions joined by OR. A directory with no `words` table answers nothing for a text condition, and under any, nothing for its other conditions either.
  - label: equals or contains, directory labels included.
  - Directories take name, owner, size (`totsize`) and modified conditions.
- **SQL**: any read-only SELECT over the index tables. Columns are named as SQLite names them: `SELECT name AS file, size AS bytes` heads the columns **file** and **bytes**, and a column named `bytes` shows sizes in units. With `*` columns are named col1, col2 and so on.
- **Saved queries** rerun in one click; a new deployment comes with a few examples. The code button beside one shows the SQL of each `gufi_query` stage it compiles to (`-I` and `-K` create a table for each thread and one for the result, `-E` runs in every directory, `-J` adds each thread's rows to the result, `-G` orders and limits it; raw SQL is `-E` alone) and the command that runs it, each with a copy button. It reads `POST /api/query/sql`, which takes the body `POST /api/query` takes and answers `stages` (`flag`, `sql`) and `commands`, one per library in scope as a run would record them, without running anything.
- Rows with a **path** or **directory** column can be ticked to label or **Transfer…**, as search results can. A row totalled over libraries can be labeled but not transferred.

### A query across libraries

- Across libraries, a query runs as one `gufi_vt` statement: a virtual table per library, a library on another machine as a `remote_cmd` location, unioned with the overall order and limit outside. `POST /api/query` answers `engine: "gufi_vt"`.
- Libraries on one host, reached the same way and asked the same plan, share one location with an `index=` per root, so the host runs one `gufi_query` (and one check) for all of them, and each row goes back to the library its path is under; raw SQL is not stacked, and `STUDIO_STACK_REMOTE=0` stacks nothing.
- The Studio merges the libraries' rows itself instead (`engine: "merge"`, the same rows, with `mergeReason` saying why) when this GUFI's `gufi_sqlite3` has no `gufi_vt` with remote locations, when the query's SQL holds a double quote outside a string (a quoted identifier, a comment), when a library's path cannot be given to `gufi_vt`, or when the `gufi_vt` statement fails.
- `gufi_vt` takes each SQL stage as a double-quoted value read verbatim, so a double quote inside a string, such as the phrase quotes of a text condition's FTS5 `MATCH '"a" AND "b"'`, is written for it as `'||char(34)||'`, which gives the same string; text conditions therefore run through `gufi_vt` too.
- Paths with spaces can: `gufi_vt` starts `gufi_query` and the remote command with `execvp`, never a shell, and strips only a value's outer quotes, so the Studio single-quotes each path, or double-quotes one holding a single quote, as the macOS app's paths need (`ACTIVATE Studio.app`, `Application Support`). A path holding both kinds of quote, or a line break, cannot be given.
- A remote library's index reaches the wrapper unquoted at the end of the command line `gufi_vt` builds, so it may hold single spaces but no word of it may start with a quote.

### Full exports

**Export** (`POST /api/query/export`) writes every row a query matches to a file, with gufi_query's own output options, where `POST /api/query` stops at 2,000 rows. The page's arrow beside **Export** offers **Full query, kept on the server** (`destination` `server`) and **Full query, downloaded** (`download`), which keeps nothing on the server and can be slow.

- The body is the one `POST /api/query` takes, for one library, on this computer or another computer, or `saved`, a saved query's id, with the body's other fields over its payload.
- Plus `name`, a file name of up to 128 letters, digits, `.`, `-` and `_`, starting with a letter or digit, not ending in `.<number>` (default `query-<time>.tsv` or `.db`); `format`; `overwrite` (without it, a file of that name answers 409); and `destination`: `server`, the default, or `download`.
- `format` `tsv`, the default, is the file the page's Export saves, with every row: a header row naming the columns, then tab-separated lines, each path as the page shows it, and each run of tabs and line breaks in a cell written as one space. It is made from gufi_query's `-o` text, on the host the query ran on.
- `sqlite` is `-O`: a database whose `results` table holds the rows, the aggregation table being a temporary one kept out of the file.
- The builder's limit and a canned query's `n` give way to SQLite's `LIMIT -1`, so the export has every row, in the query's order. A `path` or `directory` column holds the library's paths, as `POST /api/query` returns them.
- SQL of your own has no aggregation, so its `tsv` is written a file a thread (`<name>.0`, `<name>.1` and on) and joined into one file in thread order, a line break in a cell ends its row, and it has no SQLite form.
- A run stops after 30 minutes.

Where it is written:

- With `destination` `server`, files go to `STUDIO_EXPORT_DIR`, which can be a mount of this account's own, else to `exports` in `STUDIO_DATA_DIR` or `INDEX_BASE`.
- A library on another computer exports where it lives: its `gufi_query` runs there through the same remote path a query uses, writing `-o` text or `-O` SQLite into an `exports` folder beside that host's index root (on the filesystem the index is on, which can be a mount), and the same folder checks run there over `sh`; the answer's `path` and `files` are that host's and `remote` is true, and nothing is kept on this computer.
- With `destination` `download`, the export is written on the library's host (or here for a library here) and sent whole in the response, with `Content-Disposition`, `X-Export-Rows` and `X-Export-Bytes`; the server keeps nothing. A download from another computer is written here as its host sends it, so it is not held whole in the Studio's memory.
- A host that runs only `gufi_query` sends a text download as the rows it prints, and cannot keep a server export or send SQLite, since it has no shell.

The export folder's checks:

- The export folder must be this account's own, and so must every folder above it, including those above the filesystem mount point. The mount point's own entry is not checked, since a mounted folder cannot be renamed, but the folders above it are: renaming one of them moves the mount path. This assumes only root can mount or unmount there, so a FUSE mount, or another way for an account to create one on the path, would need the mount point checked. Another account's folder is refused, naming it.
- A folder this account owns but other accounts can write is allowed, and the answer's `folderWarning` names it: another account could rename the staging folder, or the export folder itself, after the check, and gufi_query opens the paths it is given by name as the Studio's account. A sticky folder such as `/tmp` is allowed without a warning, since another account cannot rename this account's entries there.
- A symlinked export folder is accepted when every link met on the way, its target, and the folders above both the path as written and the target pass the same checks; a `..` after a link is applied to the path the link resolved to, as the system resolves it.
- The checks read permission bits only, not ACLs: a macOS ACL that grants write or delete while the mode stays 0755 is not seen. They are Unix-only; on Windows the Studio runs as one account and nothing is checked, so a Windows GUFI would need them written for ACLs.
- The no-overwrite check for a name is not atomic with the links that take the name: an export of the name started in between is refused by the link (a 409) rather than replaced. Since gufi_query opens the paths it is given by name, one who could swap a folder on its way would have the Studio's account write there.

Staging and replacing:

- gufi_query writes in a staging folder of the export's own, in `.studio-staging` there, and the files take their names once whole: an export being replaced is set aside until its replacement is whole (and comes back if a file fails to take its name), and a link put in the folder is never written through.
- Without `overwrite` each file takes its name by a hard link, which a file of that name refuses, so nothing is replaced; on a volume without hard links, export with `overwrite`. An export replaces both forms of its name: the file itself, and the files a thread (`<name>.0`, `<name>.1` and on).
- Staging folders a stopped server left are removed after a day, except one holding an old export's files that could not be put back (in its `.replaced`), or whose `.replaced` cannot be listed, which waits for a person, as the answer that left it says.
- gufi_query does not check its writes to text files, so an export a full volume cut short answers 507 and is not kept when the Studio can tell: no space left after it, or a text file whose last line lacks its newline. A quota that refuses a text file's writes while the volume has room can leave it short with no sign; SQLite's errors come back as `warning`, so take `sqlite` where that matters.

The answer:

- `library`, `format`, `path`, `files`, `table`, `columns`, `omitted` (a library whose rows are incomplete, as `POST /api/query` names it), `rows` (the table's count, or a text export's lines after the header), `bytes`, `elapsedMs`, `remote` (the export was written on the library's own host), `download` (each file at `GET /api/query/exports/<name>`) and `gufi`.
- `warning`: gufi_query's last diagnostic line, when it wrote any (a folder whose database it could not read, for one; it skips a folder with no database without a word).
- `folderWarning`: when the export folder, or one above it, is writable by other accounts, naming it. The export went ahead, and one of them could rename the staging folder or the export folder away during it.

Who may export: where people sign in, a full export is its administrators' and each library owner's; an export's file at `GET /api/query/exports/<name>` is its administrators' (an owner runs an export and reads the path it wrote). The setting `queryExporters` `everyone` (Settings, Indexing, Libraries, "Let everyone export full query results") lets everyone who signs in run one and fetch a file, and a Studio of one allows its one person.

## Labels

A file's own labels show green in the viewer, and labels it inherits from a folder show gray. With several items selected, **On some of these items** lists labels only some carry: click one to add it to the rest, or its X to remove it.

- The knowledge base keeps labels on its files, as the `user.studio.tags` xattr (or the label overlay where the filesystem refuses xattrs), and in the index built from them.
- Every other library's labels are kept by the Studio in `INDEX_BASE/libraries/<id>/labels.json`, keyed by the path in the library, so a read-only folder or an index on another machine can be labeled without changing it. An entry is that path's own label and is inherited by everything below it.
- They are not written into the index in GUFI's external database form (the way the knowledge base's extracted text is, as a `words` table in each directory's db): a read-only or remote index cannot be written, and an external database is found through the index's own directories. So search, the tree, Details and the vocabulary merge them in by path, and a Query label filter on that library compiles them into its SQL: files as `path IN (...)` and labeled folders as path prefixes.
- `GET /api/kb/tags?path=&library=` answers `{ own, inherited, stored }`, where `stored` is `files` or `studio`; `POST /api/kb/tags` (`{ paths, add, remove }`) applies in each path's library, so with `library=all` one request may span libraries, and answers `{ updated, stored }`. `GET /api/tags` counts both kinds.
- Labels of a library on this computer whose files are gone are dropped at most every ten minutes, never when every labeled path is missing at once (an unmounted folder), with a backup kept beside the file. A remote library's are not pruned. Removing a library removes its labels.

## Stats and History

- **Index runs** shows how long each phase of a build took.
- **Corpus topology**: a library with files but no folders has nothing to draw, and the card says so. Its data is `GET /api/kb/topology` ([The semantic map and the treemap](#the-semantic-map-and-the-treemap)).
- The two maps each show one library, picked beside the map or in its full screen. The semantic map of a library on a remote computer is fetched, with a sample of up to 3,000 files, and **Refresh** fetches it again.
- History's **Who changed what** gives the account, what they did and the path.

## Adding material

Drag files or folders onto the tree in the **Library**, or use **+ Add**, which also takes a web address to save a page or PDF. A web page added by address is reduced to its text, with its address recorded; a PDF is saved as it is. **Add** has a **New folder** field: type a path, nested if you like, to create a folder and add into it. A dropped folder keeps its structure, and a missing destination folder is created. A folder of a library that is read only takes no drop, of files from the computer or of rows dragged in the tree: while a drag is over it, its row says why in Paste's words ("<library> is read only"), and a drop there that does nothing says it in a notice over the page, so no row moves.

On a Studio you sign in to, you can add, edit, rename, move, label and delete files in the main library, unless its administrators limit you to adding or to reading. What you write there is written by the Studio's own account, and everyone who uses the Studio can read and change it, so keep private files in My library. Where you may only add, a name already taken is refused, never replaced.

New material in the main library is searchable in about a second. Files copied in outside Studio are picked up within minutes by the background sync, or at once with **Sync now**, at the bottom of the navigation, for those who may change the main library.

### Folders read differently

- A folder on a network share (SMB, NFS, AFP or WebDAV, or an sshfs or rclone mount) is indexed like any other folder: names first, then text and meaning. Each document is copied to this computer in one read from start to end, then read and the copy removed, since a reader that jumps around in a file waits on the network at every jump. A large share takes a while; the card shows how far it has got ([`LIBRARIES.md`](LIBRARIES.md#network-shares)).
- A cloud storage folder (OneDrive, Google Drive, Dropbox or Box on a Mac, in `~/Library/CloudStorage`) is offered among the suggested folders. Every file is indexed by name; text is read from the files already on the computer, and the card counts those kept online only. Its card always has **Download and read them**, which downloads and reads them at every pass, and **Stop downloading**. A file you open later is read at the next **Rebuild** ([`LIBRARIES.md`](LIBRARIES.md#cloud-storage-folders)).
- Documents that could not be read are counted on the card. Click the line to see each one and why, such as password protected, no permission to open it, or could not be downloaded from the provider. The index log names them all; on a Studio with sign-in, its administrators read it. Documents read whose text did not reach the index get one line on the card; the index log says why, and **Rebuild** reads them again ([`LIBRARIES.md`](LIBRARIES.md#files-that-could-not-be-read)).

## Indexing

Studio is built on GUFI, the Grand Unified File Index: a tree of small databases, one per folder, holding each file's details, its text, and search vectors. A change re-indexes only the folder it touched.

Every change to the main folder's index is a job, and jobs run one at a time: a whole-folder build, one folder after an upload or an edit, and the background sync. Each job has four phases, each with its own count:

| Phase | Program | Counts | Searchable after it |
|---|---|---|---|
| `names` | `gufi_dir2index -n <threads>` | folders | by name, on a first build |
| `documents` | `studio-server extract --jobs <threads>` (downmark; `STUDIO_EXTRACT_BIN` names another) | PDFs and Office documents | |
| `text` | the server itself (`WriteWords`, `server-go/internal/index/words.go`) | files to read (images, other formats), then folders whose full-text table is written | by text |
| `meaning` | `studio-server embed --jobs <threads>` (`STUDIO_EMBED_BIN` names another) | passages to embed, then folders whose vector table is written | by meaning |

Each phase runs its work side by side: a process per document or image, a few embedding processes sharing the thread count (at most eight, with several ONNX Runtime threads each), and the per-folder databases written with `synchronous=OFF`, since the index can always be rebuilt from the files. A first build swaps the names in as soon as they are read, so search by name works while the rest follows; a build over an existing index works on a copy (`INDEX_DIR/gufi.staging-<id>`) and swaps it in at the end, so search answers from the old index meanwhile. One folder is built aside the same way and swapped in when done.

The index line at the bottom of the navigation, Settings and Stats show a build's progress; click the line for **Stop** and **View log**. A build cut off is taken up at the next start.

The background sync finds what changed by reading the time of every folder and file (`ScanLatestUntil` in `server-go/internal/index/support.go`, called from `server-go/internal/index/sweep.go`). It lists folders and reads their files' times side by side, up to 64 at once, since on a cluster or network file system each read waits on a server, and the server keeps answering while it walks a large folder.

### Caches and the embedding model

Text is cached in `INDEX_DIR/extract` by file and date, and embeddings in `INDEX_DIR/embed-cache.db` by the hash of the model and the text embedded, so a rebuild reads and embeds only what changed. A whole-folder build drops embeddings nothing uses any more. A program that writes nothing for 30 minutes is stopped and the job fails.

- Embeddings come from all-MiniLM-L6-v2 through ONNX Runtime (int8, mean pooling; model id `minilm-l6-mean-int8`), which the server's embedder loads at run time (`server-go/internal/embed`), when `INDEX_BASE/models/minilm-l6` holds `model.onnx` and `tokenizer.json` and the ONNX Runtime library is found; otherwise from the GGUF model through sqlite-lembed (`minilm384`).
- `studio-server embed` takes `indexer/embed.py`'s arguments: `--backend onnx|lembed` forces one, and `--max-tokens 128` cuts each passage at 128 tokens rather than 256, for about 40 percent of the CPU and slightly lower ranking (its vectors are marked `minilm-l6-mean-int8-t128`).
- Each folder's `db.db` names its model in a one-row `gvecmodel` table; a folder without one holds `minilm384` vectors. An index embedded with the older model keeps answering by meaning until it is embedded again: a full build does that, and so does the first pass over any of its folders, which widens to the whole index so the index never mixes models.
- Searches embed the query with the index's own model; for the ONNX one, a child process (`studio-server embed-query`, JSON lines on stdin and stdout, as `indexer/embed_query.py` speaks them) is started at the first such search, kept for ten idle minutes, and ends with the server (`server-go/internal/embed/queries.go`).
- `indexer/fetch_embed.py` installs the packages and the model, as pinned with their SHA-256 in `indexer/embed_deps.json` (Linux x86_64 and aarch64, macOS arm64; Python 3.11 to 3.13): `--deps DIR` for the packages, into `indexer/.deps` for a clone (`--no-readers` leaves out xlrd and olefile), and `--model DIR`; `--download --platform P --cache DIR` only downloads the wheels for P and the model into DIR, for another system. `indexer/setup_gufi.sh` runs it.
- A build on a remote system runs no Python: it embeds with the same model, sent there with ONNX Runtime's library and installed once in `~/.activate-studio/embed/<version>`, beside the Studio's helper (`studio-remote`, in `~/.activate-studio/go/<version>`), which runs the text pass and the embedder (`server-go/internal/userlibs/embed.go`, [`LIBRARIES.md`](LIBRARIES.md#indexes-built-on-a-remote-computer)).

### Text and file permissions

- The `words` table of a folder's `db.db`, and the passages and vectors made from it, are readable by everyone who can enter that folder in the index, which has the source folder's owner, group and mode when the index is built as root.
- With `STUDIO_TEXT_ACCESS=file`, the default when the Studio runs as root, a file's text is written only when everyone who can enter its folder can read the file, judged by owner, group and mode (access control lists are not read); any other file is indexed by name only, and the text phase logs how many. Under the same setting the extract cache folder is made `0700` and the embedding cache `0600`, since they hold the text of every file read.
- Whatever the setting, each extract cache entry is `0600` and every folder of the cache is made `0700`, so neither the text nor the name of a private file is open to more than the account that built the index. What an earlier version left open is closed as it is met: the cache folder itself at the start of every pass, and an entry and its folder when a pass checks or writes that entry.
- `STUDIO_TEXT_ACCESS=folder`, the default for a Studio running as its own user, writes every readable file's text. A rebuild under either setting rewrites each folder's table, so text written before goes when the setting is turned on. See [`ACCESS-CONTROL.md`](ACCESS-CONTROL.md).

### Folders used before

The index records which folder it is of (`INDEX_DIR/indexed-root`). When the main folder changes, at the next start the old folder's index and caches are put aside in `INDEX_DIR/folders/<hash>`, the three most recent kept, and a folder with an index put aside gets it back: its next build updates that index instead of building one from nothing, and the sync picks up what changed since. `GET /api/setup/status` reports `primary.earlierIndex` while one is kept for the folder in use and not yet back.

### Index routes

- `GET /api/index/status`: the one status every view reads. `running` (a job runs or waits), `job` (the running job), `queued`, `last` (the last job to finish this server start), `lastBuild` (the last whole-folder build or delete of this folder, kept across restarts in `INDEX_BASE/index-runs.json`), `runs` (the last ten jobs), `indexed`, `incomplete` (the last build was stopped or failed), `threads`, `folder`, `indexDir`, `log` (`path`, `bytes`, `reveal`), and the sync's `lastSweepAt`, `lastSweepMs`, `lastChanges`, `lastError`, `sweepIntervalSec`.
  - `changes` counts how many times the main folder's index has changed since the server started, by a job, a re-index after a transfer or an upload, or a sync; a page that sees it grow reads the index again.
  - A job shows as ended, here and at `GET /api/index/job/{id}`, only once its lines are in the log and its run in `index-runs.json`, so the status that says it ended has it in `lastBuild` and `runs`. The record is written whole, through a file beside it renamed over it; where it cannot be written, the last one stays, and the job ends all the same, with why in the log.
- A job: `id`, `kind` (`build`, `folder`, `sweep`, `delete`, `move`), `dir`, `label`, `state` (`queued`, `running`, `done`, `error`, `cancelled`), `startedAt`, `runningAt`, `finishedAt`, `ms`, `error`, `threads`, `phases` (each `id`, `label`, `state` of `pending`, `running`, `done`, `skipped` or `failed`, `done`, `total`, `unit`, `step`, `ms`, `note`), `searchableAt`, `warnings` (the first files that could not be read) and `warningCount`, and `progress`, the summary pages written before phases read (`phase` is `directories` while a phase runs, `current` names it, with its `done` and `total`; then `done`, `error` or `cancelled`; `failed` lists folders a sync could not index).
- `POST /api/index/build`: build or update the whole folder; a second request while one runs gets it. `POST /api/reindex` does the same.
- `POST /api/index/job {path}`: one folder, returned at once (an upload's pass); `POST /api/index/dir {path}` waits for it. A person who may only add to the main library (`mainLibraryEditors`) may start this job, which indexes what their upload added. The other index routes are for those who may write it, and building, rebuilding or deleting the main library's index (`POST /api/index/build`, `POST /api/reindex`, `DELETE /api/index`), `PUT /api/index/settings` and its snapshots are its administrators' on a Studio with sign-in.
- `GET /api/index/job/<id>`, `POST /api/index/job/<id>/cancel`: follow or stop one job. A queued job is dropped; the running one has its programs stopped (their whole process group) and ends `cancelled`.
- `POST /api/index/cancel`: stop the running job and every queued one.
- `DELETE /api/index?confirm=1`: delete the index and its caches (`gufi`, `extract`, `embed-cache.db`, `semantic-map`, previews, the sync's record); the folder's files are never touched. Without `confirm=1` it is a 400. Single-user installs only.
- `GET /api/index/links`, `PUT /api/index/links {folders}`, for administrators: the symbolic links of the main library that lead outside it and are not opened, as `{held, folders, count, refused: [{path, target, own?}]}` (the first 200 of `count`; `own` marks the Studio's own files), and the folders links may lead to, kept in `INDEX_BASE/library-links.json`. `held` is false on a Studio with sign-in off, where links are followed. A change updates the index of the folders that hold such links, in a job of its own, and so does the first start of a version that has this.
- `GET /api/index/log?lines=N` (default 400, at most 5000), `?full=1` for all of it: the index log as plain text. On a Studio with sign-in only its administrators read it (403 for anyone else), and `GET /api/index/status` gives its place (`log`) to them alone. It is `STUDIO_DATA_DIR/logs/indexing.log` in the macOS app, `INDEX_BASE/logs/indexing.log` elsewhere, one previous file kept past 10 MB. `POST /api/index/log/reveal` shows it in the Finder on a Mac.
- `GET /api/index/extractors` (`?fresh=1` looks again): `extractors` (each `name`, `available`, `covers`, `note`, `optional`), `formats` (each `formats`, `readers`, `ok`, `note`) and `missing`, the formats nothing here reads. A reader is optional when another covers its formats, such as pdftotext where downmark's native binary reads PDFs.
- `POST /api/index/location {path}`: keep the index and its caches somewhere else (not inside the folder being indexed, nor containing it). Single-user installs with a launcher: the files move there (across disks too), `STUDIO_INDEX_DIR` is saved to the launcher's settings, and the Studio restarts. An empty path goes back to the default, `INDEX_BASE`. 409 while the main library's index follows its folders' permissions, or whether it does is not known.

`GET /api/index/settings`, `PUT /api/index/settings`: the main folder's settings, kept per library in `INDEX_BASE/indexing.json` and followed by libraries built of a folder on this computer, each of which keeps its own embedding cache under `INDEX_BASE/libraries/<id>`:

- `threads` (1 to 256, or `null` for one per core), `depth` (below; the main folder defaults to `meaning-documents`), `pdfReader` (`auto`, `pdftotext`, `pypdf`), `imageDescriptions` (from the `ocr` depth up), `legacyOffice`.
- `meaningSpeed` (`standard`, the first 256 tokens of each passage, or `faster`, the first 128, which embed.py gets as `--max-tokens 128`; set for the main folder and followed by libraries built here; a change embeds each index again, once, since the two are different models to it).
- The answer's `documents`, `ocr` and `meaning` follow the depth. What an earlier version saved or sends instead of a depth (a `meaning` level, the on/off `embeddings` before it, and the main folder's `documents` and `ocr` switches, which every library followed) is read and accepted as the nearest stop. The answer adds `cpus`, `threads` in use, `readers`, `ai` (`enabled`, `visionModel`) and `location`.

### A settings file that cannot be read

A file of what is indexed that is there but cannot be read (its mode or owner, or it holds something other than what the Studio writes there; an empty one is read as empty) is never taken as missing, which would read the defaults and so possibly more than was chosen. These are `INDEX_BASE/indexing.json`, `skip-dirs.txt` and `skip-types.txt` (the main folder's, which libraries built here follow, and a library's own), the depth record, `INDEX_DIR/indexed-root` and `INDEX_BASE/embed-endpoint.json`.

- While one cannot be read nothing is indexed: a build or a folder's update answers 409 naming the file and why; the background sync and `POST /api/index/sweep` do nothing, and the index status's `lastError` says why (the footer's **Sync failed**); a library built here is not built (409) or synced, and its log says why once; the index log says so once.
- Nothing writes over it: `PUT /api/index/settings`, `PUT /api/index/skip`, `PUT /api/libraries/{id}/skip` and `PUT /api/embed/endpoint` answer 409 naming the file, a library's list is not written from a list for all that cannot be read, the depth record and `indexed-root` are not written, and the start's look at the main folder moves nothing and logs why.
- `GET /api/index/settings` (any of them), `GET /api/index/skip` (the main folder's lists) and `GET /api/libraries/{id}/skip` (its lists and the main folder's) answer `unread`, the sentence the page shows. **Building**, and **Notices** for administrators, say which file and why, and **Change…** is not offered.
- Removing the endpoint still removes its file. Once the file can be read, the next sync goes on.

### The index with its folders' permissions

With **Who can open it** set to **Only people the folder permissions allow** (on the shared library's card), the index is built so that each of its folders opens to the same accounts and groups as the library's own, and each sync keeps it so: people who read the index with GUFI from their own accounts see what they may open. It needs Linux. [ACCESS-CONTROL.md](ACCESS-CONTROL.md#the-main-librarys-index-with-its-folders-permissions) explains how a start decides. Both routes are for administrators only.

`GET /api/index/access`: whether the main library's index takes its folders' permissions: `{on, state, inUse, unknown, closed, unread, other, restarts, why, place, tree, reached, at, by, moved, failed, byHand, rereading, report, lost, required, movedFrom, placeMissing, rebuild, awaited, changing}`.

- `changing` is `on` or `off` while a change of the setting is being built: what was chosen, saved once it is built. `on` is the choice saved; `inUse` is `state` `on`. `restarts`: the Studio restarts itself.
- `state` is what the index in use is, decided once at the start (`config.ResolveIndex`): `off`, `on`, or `notKnown` where the choice, its second record, the tree's mark, the record of what the syncs saw (`INDEX_BASE/sync-seal.json` against the mark's `gen`), its place or the main folder cannot be read or do not agree, with `unknown` saying why, `closed` the trees closed to other accounts for it, and `unread` that the choice itself cannot be read.
- `lost`: the choice is gone and its second record (`<config>/activate-studio/index-access/<hash>.json`, one for each main folder and `INDEX_BASE` together) is this `INDEX_BASE`'s. `required`: the launch set `STUDIO_FOLDER_PERMISSIONS=required`. `movedFrom`: the main folder the choice was made for, where the library looks moved. `placeMissing`: the place or the tree is not there (a disk not mounted yet).
- `rebuild`: the index is being built again whole because the record of what the syncs saw is not the tree's, on from the next start. `awaited`: a tree turned off whose place is not there, removed at the start that finds it.
- `canTurnOn`: while `notKnown`, it can be turned on all the same, where the choice was lost or the launch requires it and it was never chosen, and only where there is no `index-access.json`. One that is there but cannot be read (or can be read only since the start) is never written over, `unread` is then true, and turning it on answers 409 with the file's name and why.
- `recordWhy`: where there is a choice, why its second record could not be read, or written again, at start, for the administrator to put right (the choice still decides; with no choice this is only in the index log).
- `elsewhere`: a sentence for each record of this library made for another `INDEX_BASE`, which decides nothing here, ending with the offer to turn it on again where there is no choice here. `diskGone`: instead of its sentence, a warning for each that differs from this Studio only by `INDEX_BASE`'s disk, where there is no choice here (off, and open to everyone who signs in).
- `looking`: a sentence while a start with no notes of the tree's databases looks in every one for what GUFI's rollup writes, until which only administrators open the library. `other` is `{root, tree}` where the choice was made for another main folder, which leaves it off for this one.
- `why` is the reason it cannot be turned on here, and `rereading` how many folders are closed until they are read again because the record of groups (`INDEX_BASE/index-access-groups.json`) was lost.
- `report` is what the last pass over the index found: `folders`, `open`, `closed`, `unlisted` of those that the Studio's account cannot open, `narrowed`, `examples`, and `restricted`, the folders not everyone may open, with `shut`, the five of them nearest the top, by depth and then by path, and who may open each.

`POST /api/index/access {on, place, confirm, confirmMount}`, without `confirm`, changes nothing and answers `check`:

- the tree's path, who can get to it, and how many index folders are open to accounts their own folder is closed to (`report.open`);
- `mount`, a sentence where `INDEX_BASE` is on a mount other than `/`'s and the launch does not require the setting: turning it on then answers 409 with it unless `confirmMount: true` comes with `confirm` (the page shows the sentence above its button, and sends `confirmMount` with the one press);
- `goes`, a sentence where the place's disk goes with the container or the machine (overlay, tmpfs), which warns and refuses nothing;
- `size`, the bytes of the index in use, and `gufiCopy`, counted in `size`, the bytes of the copy of GUFI every account runs, made beside the tree where the Studio's own cannot be run by every account; a copy that cannot be made fails the build with its reason;
- `readCheck`, why the administrator asking cannot read the library as themselves where the server's `Providers.SharedReadCheck` says so (with GUFI from the Studio's own folder where every account may run it, else without GUFI, since the copy for everyone is made with the index); turning it on, or building it again for the library moved, is then refused with 409 and that sentence, so it closes no one out who turns it on;
- `gufiWhy`, a sentence naming the GUFI program, the folder on the way to it or the loader it names that an account other than the Studio's and root could change, since the Studio runs that loader; turning it on, or building it again for the library moved, is then refused with 409 and that sentence;
- `fileSystem` (the place's file system and where it is mounted, from `/proc/self/mountinfo`) and `recordWhy` (why the second record cannot be written, or empty).

With `confirm`, it builds the index again with the library's permissions (`on: true`) or GUFI's modes (`on: false`), in another place than the one in use, and answers `{job, moves, restarts}`.

- `job` is null where nothing needs building (turned off before the next start); while `notKnown`, turning it off builds the plain index. `place` is the folder to keep the index tree in, needed to turn it on (400 without one); off, the tree goes back with the rest of the index. The new tree is in use from the next start, and the server restarts itself where it can.
- Turning it on writes the second record first and is refused (409) with why where it cannot be written; while `notKnown` it is refused too, except where `canTurnOn` (a tree that the lost choice's record names in that place is built beside, at a free name). The choice is kept in `INDEX_BASE/index-access.json` (0600).
- 400 for a place in or around the library or the Studio's data, one another account could change, or one whose parent folder is not there; 403 for a page of another site; 409 while indexing runs, off Linux, on a Studio without sign-in, while it is `notKnown` or the choice is for another main folder (for `on`), or where the library's text is in GUFI's common format.

The check of the administrator who turned it on:

- The choice keeps the account of who turned it on (`byId`), whose reading is checked again with the index's top at the start that puts the new tree in use; `GET /api/index/access` then answers `inUseCheck` where that failed, and `gufi` where people's own accounts have no GUFI to run on the index, while it is on. Neither closes anything.
- Where that administrator's own ACTIVATE key is not in the server's memory at that start (a pasted key comes back from their browser with their next request), the read waits for it and runs once it is set, and `inUseWaits` names them meanwhile, with `inUseWaitsYou` where they are the one asking; their own `GET /api/index/access` brings it back, and `inUseReading` names them while the read runs.
- A read with no answer in two minutes ends, and `inUseCheck` says so. `{readAgain: true}` reads it again now as the administrator asking and answers the page's state: 409 where the library does not follow its folders' permissions, 401 with no one signed in.

Other bodies:

- `{keepOff: true}`, where `diskGone` has a warning, saves a choice of off, which ends it and touches nothing the record names, and answers the page's state; 409 where there is no such warning.
- `{removeOther: true}` removes what a choice for another main folder left (its trees, closed first, the choice and its second record) and answers the page's state.
- `{recheck: true}` answers `{recheck: {state, why, restarts}}`, what a start would find now, and restarts the Studio where it would no longer be `notKnown` and it can.

`{moved: true, confirm}`, where `movedFrom` is set:

- Without `confirm` it changes nothing and answers `{from, check}`, `check` as for `on` at the place the setting has (a copy made without its folders' permissions would be opened as it is now), made against the tree the choice names.
- The check adds `closedBefore` and `closedNow` (the folders that keep some accounts out, in that tree and in the library now), `narrowBefore` and `narrowNow` (the files narrower than their folder, the same two; each count stops at 2,000, and `opens` says "at least" past it), `unreadBefore` (the databases of that tree that cannot be read, where any), and `opens`, a sentence with the counts where the tree had some and the library now has none.
- Where `opens` is set, `confirm` alone answers 409 with it and builds nothing, and `confirmOpens: true` with `confirm` is the second yes. With it, it builds the index again with the permissions at a free name in the place chosen, as `on`, and answers `{job, moves, restarts}`; the old tree is removed once the new one is in use.

### Readers

The readers are in the server's extraction pass (`server-go/internal/index/extractors.go` reports them):

- Office documents and PDFs convert through downmark, which comes with the server (its native binary per platform reads PDFs and, with tesseract, scanned pages). A PDF it cannot read goes to pdftotext where poppler is installed. pypdf is not used: a PDF neither downmark nor pdftotext reads is left to OCR, and otherwise indexes by name, and the readers report lists pypdf as unavailable.
- OpenDocument (`.odt`, `.ods`, `.odp`, `.odg`), `.xls` and `.ppt` are read by readers that are part of the server: OpenDocument's paragraphs, headings, lists, tables, sheets under their names, slides with their speaker notes, and a text document's headers and footers, comments left out; `.xls` sheets, numbers to 15 significant digits, dates as dates; `.ppt` the text and speaker notes of its slides, masters left out. Apple Mail messages and `.eml` files are read for their headers, body and attachment names.
- `indexer/reindex.sh` without the Go server runs `enrich.py`, which uses xlrd and olefile, and pypdf with typing_extensions: pure-Python wheels pinned in `indexer/embed_deps.json` (`readers`), which `fetch_embed.py --deps` installs (`--readers-only` for the readers alone, `--download-readers` to fetch their wheels only); `enrich.py` also looks in `indexer/.deps`.
- A file those cannot read, and a `.doc` downmark cannot read, goes through LibreOffice where it is installed and the setting allows (`SOFFICE_BIN`, `soffice` on the PATH, or `/Applications/LibreOffice.app`), and the same LibreOffice renders Office previews. Each conversion has a folder and a LibreOffice profile of its own, which go with it (`internal/office`).

What LibreOffice is given:

- An OpenDocument or Office Open XML file is given to it as a copy that holds the document's own parts and pictures: addresses outside the file are taken out, except a hyperlink's, with embedded files and fonts, macros, fields that include a file, and formulas that read another workbook or the web, whose cells keep the value they last had.
- Windows metafiles (EMF, WMF) are written anew from the records that draw, so a picture that has only the newer EMF+ records is blank. Reading a document for its copy has limits: 20 seconds, 1 GB unpacked, 1,000 attributes an element. The profile turns off links to other files, macros and the network.
- `.doc`, `.xls` and `.ppt` files are given to it as they are, with active content turned off too, where nobody signs in and its registry has those settings (`BlockUntrustedRefererLinks`, `DisableActiveContent`). On a Studio people sign in to they are not converted: their text is what the readers above find, and they have no pages. With `STUDIO_OFFICE_PAGES=off` LibreOffice is given no document on such a Studio.
- RTF and flat XML files are not converted, and a web page under an Office name is read as a web page.

The readers report and images:

- `GET /api/index/extractors` (`?fresh=1` looks again) and `/api/index/settings` carry the readers report: `extractors`, `formats`, `missing`, and `install` (`platform`, `brew`, `apt`, and `items`, each with `name`, `adds`, and the `command` that installs it on this machine, or a `link` where there is none: Homebrew's page on a Mac without it). The Studio shows these commands and runs none of them.
- Images are read by tesseract where installed and described by the vision model when AI features are on and one is set (Settings, General, AI features), both from the `ocr` depth up.
- The macOS app carries its own tesseract with the English model (`Contents/Resources/ocr`, built by `deploy/mac/build_ocr.sh`), which its run loop puts first on the server's PATH with `TESSDATA_PREFIX` naming its data; the readers report shows it as bundled, and poppler's entry then offers only the PDFs downmark cannot read.
- A format Studio does not read can be given a reader of your own, listed in `extractors.json`; CUSTOMIZATION.md has the details.

### Library routes

- `POST /api/libraries/cited {paths: [{path, also?}], machine?, cwd?, libraries?}`: which of the paths a chat's replies name are files of the person's libraries, as `files`, each path's `{path, lib?}` (no `lib` for the main folder). `also` is where the chat's own steps saw that name, `machine` and `cwd` a piko session's. Looked up as the person, a library on another system once for all its paths; hidden and excluded names and links that lead out of a library are left out.
- `GET /api/libraries/folders?path=&filter=` and `GET /api/user-libraries/folders?cluster=|destination=&sshOptions=&path=&filter=`: the folders in a folder, on this computer (sign-in off) or on a remote one as the viewer, for the Add a library form's menu.
- `POST /api/libraries/build/count {sourceRoot}` and `POST /api/user-libraries/space/count` (the fields of `space/test`) answer `{count: {files, bytes, kinds, partial}}`, or null where it could not be counted, after at most five seconds. `POST /api/libraries/check {indexRoot, sourceRoot?}` checks an index before it is connected. `GET /api/user-libraries/ssh/hosts`: the host names of `~/.ssh/config`, without patterns (sign-in off).
- `PUT /api/libraries/:id/read-through {destination, port?, sshOptions?, root?}` and `POST /api/libraries/:id/read-through/test`: the host a library's originals are also read through (`read_original` and the viewer's `GET /api/kb/file` and `/api/kb/download` try the library's own location, then this host, over ssh as the Studio's account). The `PUT` saves it only when its connection test passes; an empty `destination` clears it.
- The read-through destination is held to `[user@]host` with letters, digits, dots, dashes and underscores and no leading `-`, `root` is an absolute path with no `..`, and `sshOptions` follow the libraries over ssh. Offered only on a Studio with sign-in off; the main folder and a library built of a folder here take none. `GET /api/libraries` and `GET /api/user-libraries` list it as `readThrough`.

Library lists ([`LIBRARIES.md`](LIBRARIES.md#library-lists)): `POST /api/libraries/export {ids?, primary?, keepUser?}` and `POST /api/libraries/import/check {text}` (or `{file}`, the file's JSON), files of libraries one Studio exports and another imports.

- The export answers `{file, name, skipped}`: the file, the name to save it as (`<label>.studio-libraries.json`, the library's label for one, else the Studio's name), and the libraries left out with why (one built by the platform's workflow).
- Without `ids` it writes every library but the main folder; `primary: true` adds the main folder as a `folder` entry; `keepUser: true` keeps `user@host` and login options, which are left out by default. An empty `ids` without `primary` is a 400.
- The check answers `{version, exportedAt, studioVersion, localUser, entries}`, each entry `{index, state, why?, where, entry, user?, host?}`: `state` is `new`, `present` (`why` names the library it already is, or an earlier entry of the file), `invalid` (the entry cannot be read, with why: an unknown kind, a missing or bad field, a format version newer than 1) or `unavailable` (not one the viewer may add here, with why).
- `entry` is the entry normalized, with only its kind's fields. `user` and `host` split an ssh entry's destination, and `localUser` is the login the Studio runs as. A body that is not a library list is a 400. Neither route adds anything: the page adds each entry through these routes and `/api/user-libraries`, as Add a library does.

### How deep a library is searched

A library's **index depth** is how far its index goes, each stop adding to the one before and taking longer: **Names**; **Text** (the words inside files); **Text + OCR** (text in images and scanned pages); **Meaning on documents** (search by meaning over the first few passages of documents and images); **Meaning on all files**, about three times the indexing time; and **Meaning on whole files**, every passage of every file rather than the first twelve. If you have many long files, use **Meaning on all files** unless you need to search beyond the first twelve passages. Change it in **Settings**, **Indexing**, **Libraries**, in each card.

- The stops, as the routes name them: `names` (gufi_dir2index only; the documents, text and meaning phases are skipped, and a remote build is sent no text pass), `text` (the text pass with `--no-ocr`, and no image descriptions; `TextArgs` in `server-go/internal/libraries/indexsettings.go`), `ocr` (tesseract on images and scanned PDF pages where installed, and image descriptions), `meaning-documents`, `meaning-full` and `meaning-whole`.
- The meaning stops reach the embedder as options: `meaning-documents` is `--documents-only --max-chunks 4` (the first four passages of PDF, Office, text, Markdown and image files), `meaning-full` is the default (up to twelve passages of every file with text, markup excepted), `meaning-whole` is `--max-chunks 1000` (every passage of every file with text: more than a file's 500,000 indexed characters make), and the stops before them skip the phase.
- A library newly built, here or on another system, starts at `meaning-documents` (`NewLibraryDepth` and `NewRemoteLibraryDepth`, `server-go/internal/index/settings.go:53`), as does the main folder. A built library with no depth saved reads as `ocr`.
- `PUT /api/libraries/:id/depth {depth}`: a library's index depth, for the main folder and libraries the Studio builds (here or on a remote system), kept with its index settings. The main folder and a library built here apply it at their next sync, which the change asks for two seconds later (after a running job, and coalescing several changes). A library built on a remote system applies it at its next Rebuild, since a remote build always runs whole: its card offers **Rebuild now** or **Later**, and it keeps answering from its current index until then.
- `GET /api/user-libraries` carries `builtDepth`, the depth of the last build that finished with what that depth makes (null for a library last built by an earlier version), and `buildingDepth`, the depth of the build running now. Where a rebuild says **Ready; some files were not read**, its card names the reason and **Rebuild** reads only those.
- `PUT /api/libraries/:id/meaning {level}` is what an earlier client sends: `off` takes the depth to `ocr` at most, `documents`, `full` and `whole` to the meaning stops. An index the Studio only reads answers 409 to both: it stays as it was built.
- `GET /api/libraries`, `GET /api/user-libraries` and the client configuration carry each library's `depth` and `meaning`, null for such an index. Search looks in a library by meaning only when its meaning is not `off` (or, for a read-only index, when it has vectors), and in the main folder's words unless its depth is `names`.

A change of depth touches no file, so the sync's look for changed folders would not see it:

- The depth an index was last built or synced at is recorded (`INDEX_BASE/index-depth.json` for the main folder, kept and put aside with its sync state when the folder changes; `INDEX_BASE/libraries/<id>/depth-state.json` for a library built here): `depth`, `ocr` (the depth reads images and tesseract was found, so OCR becoming available counts too) and `meaningSpeed`. A build writes it.
- Each sync (`POST /api/index/sweep`, which Sync now calls, and the background one) compares it with the settings. A higher depth runs only what it adds, over the whole index in place with the caches, as a `sweep` job labelled `Applying the new index depth: ...` whose names phase is `skipped` (`unchanged`): from `names`, the documents and text phases; OCR newly on, the same, which reads images and converts again the PDFs downmark converted without OCR, marked `(no OCR)` after the version on their cache entry's first line; search by meaning newly on, wider, at another speed, or after new text, the meaning phase, and the semantic map soon after.
- The record is written only when that succeeded, so a failed or stopped run is tried again at the next sync. A lower depth runs nothing and is recorded: search stops at it, and text or vectors read before stay until their folder is indexed again. An index with no record, one from before it was kept, counts as built at its settings now.
- `PUT /api/index/settings` with `depth` (or what an earlier client sends for it) or `meaningSpeed` asks for the main folder's sync the same way, and `meaningSpeed` for each library built here too; with the sync interval at 0 (paused) nothing is asked for.

### The semantic map and the treemap

The server makes the semantic map itself (`server-go/internal/semanticmap`, a port of `indexer/semantic_map.py` that writes the same files). It reads each folder's passage vectors from sqlite-vec's own tables (`gvec_rowids`, `gvec_vector_chunks00`, the validity bits in `gchunks`) without the extension, averages them per file, fits a PCA on at most 20,000 files and projects every file to three components for the map and sixteen for k-means (4 to 14 clusters, largest first).

How clusters are named and linked:

- A cluster is named for its distinctive terms: from each file's passages (`gchunks.ctext`, about 20,000 characters a file, with the words split by a passage's cut taken off: where consecutive passages overlap, the characters around the cut say whether it split a word, which is then whole in the neighbor, and otherwise a word at the cut goes) the 30 commonest words of 3 to 24 letters, without stop words or digit runs.
- For each cluster, each word's share of its files with text times the word's inverse document frequency over every file of the map, kept where it is in at least 5% of those files (and two, in a cluster of four or more). The name is the best two words, or three where they fit in 26 characters; a word another cluster's name uses goes behind unused ones, and a name already taken takes the next word, so no two read alike.
- A cluster with fewer than two such words is named for its folders (the folder most of its files are in, then the second, with its parent where both have the same name, as `pw/docs + gs/docs`; clusters that would share a name go a level deeper).
- Each cluster is linked to the two clusters whose mean vectors (in the full 384 dimensions) have the highest cosine, each pair listed once.

Where maps are kept, and when they are made:

- Each library on this computer with vectors has a map of its own, made from its index: the main folder's in `INDEX_DIR/semantic-map`, another library's in `INDEX_BASE/libraries/<id>/semantic-map`, removed with the library.
- An index connected as it is is mapped where it has the Studio's own vector tables (`gvec`), or vectors in GUFI's common schema (`ext_vectors`) in its external databases, whose files' mean vectors `gufi_query` fetches as for a library on another system (`localExtSource`, `server-go/internal/maps/maps.go`). Vectors in `ext_vectors_by_file` alone are not read, and such an index, like one with none, has no map.
- The map writes `overview.json` (`version` 3; every cluster's `label`, `folder`, `terms`, `count` and centroid `x`, `y`, `z`; `links` as `a`, `b`, `sim`, nearest first; a sample of at most 3,000 files spread across the clusters, at least 25 from each) and `cluster-<c>.json` (all of a cluster's files, in a random order), into a scratch folder swapped in whole.
- It runs in the background, five seconds after a build's meaning phase embedded anything or pruned the cache (for a library built here, after its build or a new depth with meaning) and at most every ten minutes after a sync's, and once when a map is asked for and there is none; reading never makes one.

A library on another system is mapped here from its vectors fetched there (`server-go/internal/maps/remote.go`), with two aggregate `gufi_query` walks over the library's own connection, so a host whose login runs only `gufi_query` answers them.

- The first counts, per model, the files with vectors and their passages (the Studio's `gchunks` joined to sqlite-vec's `gvec_rowids`, and `ext_vectors_by_file` for all-MiniLM-L6-v2 through `--external-copy`, matched to the directory's entries by inode and mtime), and a digest of the passages' ids and hashes; a few rows come back.
- The second fetches the files of the model most files use: per file its path, the mean of its passage vectors (added up in SQL with sqlite-vec's `vec_add`, a recursive fold in passage order), that mean's length, the mean normalized and quantized to int8 (`vec_quantize_int8(..., 'unit')`) as 768 hex characters, and, for about 10,000 of them, the first 1,000 characters of their first passage, for naming the clusters.
- Past `STUDIO_REMOTE_MAP_FILES` files (default 50,000) a sample is taken: the files whose inode hashes lowest (`((inode % 2147483647) * 1103515245 + 12345) % 2^31`), selected in the walk by a threshold a little above the cap's share and cut to the cap here, so the same files come back every time; the map's status line gives both counts ("3,000 of 20,000 files shown (a sample of 5,000 fetched from <host>, made with <model>, <when>)").
- The rows go to `vectors.jsonl` in the owner's folder (`INDEX_BASE/users/<owner hash>/maps/<id>`, removed with the library), and the map is made from them (each int8 value at the middle of its step, the mean's length restored) as it is from an index, with `of` in the overview.
- Measured over ssh to localhost, 20,000 files with 50,000 passages: the count about 60 ms, the fetch 0.8 s for 27 MB of rows (34 MB in the session's base64, 24 MB on the wire with ssh's compression, which the Studio's ssh connections ask for), the map 1.9 s.
- The record of the last check (`state.json`: the counts per model, the model mapped, the bytes and time of the fetch) decides the next: a check is the count alone, and the files are fetched again only when the counts or the digest changed. It runs when the map is looked at and an hour has passed since the last, after a build of the library there finished or a connection test found its index rebuilt, and on **Refresh** (`POST /api/libraries/:id/semantic-map/refresh`), which fetches whatever the count says.
- A file's nearest files are searched for there: its fetched vector is the query, one `gufi_query` walk asks each directory's vec0 table (or `ext_vectors_by_file`, by cosine distance on vec0's scale) for its nearest passages of the same model, each thread keeps its best, and the answers are kept until the map is made again.
- A GUFI there without sqlite-vec, or a connection that fails, leaves the map it had with the error, or with none a `failed` state to try again; a library there with no vectors is `remote-none`.

Routes:

- `GET /api/kb/semantic-map`: the overview, with `available`, `building`, `files`, `shown`, `clusters`, `points` (`p`, `x`, `y`, `z`, `c`), `model`, `builtAt`; without a map, `reason` (`off`: the main folder's depth stops before search by meaning; `none`; `failed`, with `error`).
- `GET /api/kb/semantic-map/cluster/<c>?offset=&limit=`: a page of a cluster's files (2,000 by default, at most 5,000).
- `GET /api/kb/semantic-map/neighbors?file=<path>&k=5`: the `k` files (1 to 20) of the main folder nearest `file` by meaning: the mean of the file's own passage vectors (unit length) is the query, and every directory whose vectors come from the same model (`gvecmodel`) answers with its nearest passages through sqlite-vec, as a search by meaning does.
  - It returns `neighbors` (`p`, `sim`, the cosine, nearest first, and the file's `x`, `y`, `z`, `c` on the map where it has a place; a map of more than 300,000 files gives none). An empty list with `reason: "none"` where the file has no vectors, `"off"` where the depth stops before search by meaning; 400 for a path outside the main folder. Answers are kept until the map is made again.
  - Maps made before links and word names (version 2) have neither, and the page draws them without links.
- `GET /api/libraries/<id>/semantic-map`, `.../cluster/<c>` and `.../neighbors`: the same for any library (`kb` is the main folder), with `library` (`id`, `label`, `kind`: `main`, `built`, `connected` or `remote`; `depth`, null for an index the Studio does not build; `vectors`). `reason` adds `connected` (an index used as it is, with no vectors the Studio reads) and `remote` (a library on another system); `off` there is a built library whose depth stops before search by meaning, which `PUT /api/libraries/<id>/depth` changes. 404 for a library there is not.
- `GET /api/semantic-maps`: each library's map at a glance (`id`, `label`, `available`, `files`, `reason`, `building`), for the page's picker, which starts on the one with the most files.
- `GET /api/kb/topology` and `GET /api/libraries/<id>/topology?dir=&refresh=1`: a library's folders with their `files` and `bytes`, for the treemap, from one aggregate `gufi_query` run where the index is (on another system over ssh, as `gufi_query` alone, so a host that runs nothing else answers it).
  - Each directory's totals go to its ancestor six levels below `dir` (`levels`), so a folder at that depth holds everything under it and is asked for again, with `dir`, as the page opens it; past 20,000 rows the answer is cut a level shallower.
  - Paths are from the library's top; `root` is `dir`, `ms` the query's time. Kept two minutes for a library here and ten for one elsewhere; `refresh=1` asks again. `available: false` where there is no index.

### What a library's index holds

- What each library's index holds (`index`, `fullText`, `vectors`) is found by probing a sample of its databases (twelve, breadth first), and what the sample does not find is counted over the whole tree in the background: one aggregate `gufi_query` counts the directories whose database has the `words` and `gvec` tables (about 50 ms for 1,300 directories), and, with `--external-copy`, those whose external databases hold `ext_bm25` (or `ext_bm25_by_file`) and `ext_vectors`, after every build or sync and at most once an hour otherwise.
- The result is kept in `INDEX_BASE/library-caps.json` with `probedAt` and, once counted, `exactAt`, so a restart reads it before any probe.
- Search treats a library on this computer as without words or vectors only when that count found none since the tree last changed; until then it looks there (a missing table fails that step in each directory, at no other cost), so a library whose vectors are in a few folders never loses its meaning results to the sample. The same rule decides the notes on what a search or query left out, and what the assistant's list of libraries says each is searched for.
- A build or sync marks it stale and probes again at once; until the probe answers, and when a probe can open none of the databases it samples, the last known capabilities stand (marked `stale`, with the probe's `error`), never reset to none, and the probe runs again within 30 seconds.
- At start each library's state goes to the index log in one line: whether it has an index, words and vectors, its depth, its build and when it was built, whether what is known of it is stale, and anything that leaves it out of search.

### Stops, and folders that cannot be read

- A stop (SIGTERM, which a shutdown of the computer sends) ends the programs of every index job and library build. A library build cut off keeps its state, `building` or `updating`, and the next start takes it up: a change of depth (`pending: "depth"`) with a sync of the index it has, and a build or rebuild by building again, which reuses every file the extraction cache already holds (text, PDFs, Office files, OCR and image descriptions, by modification time) and the embedding cache.
- Folders the Studio may not read (EPERM, which macOS answers until it allows the app in Files and Folders or Full Disk Access, or EACCES): the scan of a folder, `gufi_dir2index` and the text pass name them, and they are recorded in `INDEX_BASE/denied.json` for the main folder and `INDEX_BASE/libraries/<id>/denied.json` for a library built here, and named in search and Query. On macOS that is a folder in Desktop, Documents or Downloads, in iCloud Drive, or on a removable or network volume, until macOS allows it in **System Settings**, **Privacy & Security**, **Files and Folders** (or Full Disk Access).
- `gufi_dir2index` exits 1 when it cannot open a folder after writing the rest of the tree; when every error it printed is a permission error, the build stands. A sync keeps such a folder as it was last indexed, not taken for removed, and indexes it again once it can be read. What went below it meanwhile, or the folder itself, leaves the index at that sync. Their files are not counted as indexed.

A source folder its owner may not write (mode 0555, say, on a read-only share or snapshot), as a user other than root (`server-go/internal/index/modes.go`):

- `gufi_dir2index` sets each index folder to its source folder's mode as it finishes it, before the folders inside it make theirs, so on its own it leaves out everything inside a 0555 folder (a `mkdir <index folder>/db.db failure` line for each, and an exit status of 0) and the build fails moving the tree into place.
- So the folder scan before a build or sync (`ScanLatestUntil` in `server-go/internal/index/support.go`, or the names count for the main folder) lists the folders that lack owner read, write or search, with the folders inside each that this process can open; those index folders are made before `gufi_dir2index` runs, which takes a folder that exists, and after it the locked folders' index folders get `u+rwx`, parents first, keeping their group and other bits. GUFI's record of the source keeps the source's modes.
- Index trees are removed with `rmTree`, which opens folders when a removal is refused, and a sync opens an index an earlier version built and indexes the folders inside a locked folder that it left out. A `mkdir ... failure` line that remains names the folder as left out, by its source path, in the record above.
- A build on a remote system runs `gufi_dir2index` again after making those index folders when its log has such lines, and opens the index folders with `find ... -exec chmod u+rwx` before moving the tree.

### GUFI versions

Every place the Studio fetches GUFI is pinned to the 0.8.1 release (commit `f2292ea5`), a fix release over 0.8.0 with the same index format: `indexer/setup_gufi.sh` (`GUFI_REF` overrides it), `deploy/app.def`, `deploy/linux/build_gufi.sh` (the Linux app, which the ACTIVATE workflows deploy), `deploy/gufi-index.yaml` (its default source, for an index built on a remote system) and `deploy/mac/build_gufi.sh` (the macOS app). The lean Linux build applies `deploy/common/gufi-no-lembed.patch`, ported to 0.8.1, whose install makes `libvec0` and `liblembed0` relative links.

GUFI 0.8.0 renamed `rollupscore` to `canrollup` and `isrolledup` (June 2026) and added a `dev` column to `entries`, `summary` and `pentries_rollup` (October 2026), and a GUFI maintainer said older indexes do not work with it.

Measured on Linux with 0.8.0 tools over indexes written by the GUFI the Studio used before, by 0.7.0, and by 0.8.0, in every library shape the Studio builds (names, text, OCR and meaning, the main folder and added libraries, a read-only source, labels, `ext_*.db` tables, rolled up and not), every query the Studio runs gives the rows it gave before: search by name, words and meaning, the one-pass walk, Query (the builder, canned queries and SQL), statistics, `gufi_vt` across libraries, the semantic map, labels and history. So an index needs no migration and no rebuild, and the update does not touch one. The two differences are these.

- Raw SQL that names `dev` fails on an index written before 0.8.0 (`no such column: dev`, which `gufi_query` prints with exit status 0), and the Query page says so in plain words and names the fix: rebuild the library, which writes `dev`. Nothing the Studio runs uses it.
- An index written before the rename (GUFI 0.7.0 and earlier, which no Studio build made) reads as it did, with a warning per folder on stderr, except for a folder GUFI rolled up: 0.8.0 cannot see that it is rolled up and lists its entries more than once (969 rows for 324 distinct files in the one tree measured), so counts and sizes over it are too high. Such a library is probed for it (`rollupscore` above 0 in any folder, one aggregate `gufi_query`), and a search or query that covers it says it is searched in part, with the reason, in the omissions line and, as `formatNote`, in Settings, Indexing, Libraries, where its library says to rebuild it.

The probe that finds what a library holds also reads its top summary table's columns (`server-go/internal/libraries/format.go`: `current` has `dev`, `earlier` has `isrolledup` without it, `older` has `rollupscore`), keeps the answer in `INDEX_BASE/library-caps.json`, and for a library on another system takes it from the connection test (`gufi_query` run there, so the host's own GUFI answers). A library Studio-built or connected is read by the GUFI of the machine that runs the query, and one tree can hold directories of both kinds: a sync indexes a changed folder again with the GUFI in use, and each directory's database carries its own tables and views.

Not done, noted for later: 0.8.0's `gufi_query --global-db` would let the search walk hold the query embeddings once per run in one database instead of in the `-I` stage of every thread, and gufi_vt's new `gufi_query=` argument names the program for a `gufi_vt` location whose host does not have `gufi_query` on its PATH.

### Checking and swapping a build

A build checks what it wrote before it swaps it in: one aggregate `gufi_query` must read the new tree's folders, or the build fails and the index in place stays. The swap moves the old tree aside and the new one in; a stop between the two renames would leave no tree, so the next start puts the old one back (`recoverSwap`, `server-go/internal/index/modes.go:146`) before a build resumes. A build that fails because the disk is full or the index folder is not writable says so in plain words, and the index in place is untouched.

### One Studio per index folder

The Studio that starts first on an index folder writes `INDEX_BASE/.studio-instance` (its process number and port) and runs the background sync and every index job (`server-go/internal/app/instancelock.go`). A second Studio started on the same folder (the app opened twice, a second port) still searches and queries, does no index work, logs which process holds the folder, and answers a build, rebuild, delete or upload with a 409 that names it.

The lock is released as the process exits; one left by a process that died, or whose number another program now has (it must be a `studio-server`, or a `node` running `main.js`), is taken over, and a Studio still stopping is waited for, up to 20 seconds, so a restart does not lock itself out.

### Indexing from the command line

`indexer/reindex.sh` runs the same phases from the command line, before the server starts: `INDEX_THREADS` sets the threads, `SKIP_EMBED=1` skips embeddings. Its text and meaning passes are the Go server's (`studio-server text` and `studio-server embed`) wherever the Go server is: `STUDIO_SERVER_BIN`, `bin/studio-server` in a Studio payload, or built from `server-go/` when Go is installed. Only without one does it run the Python steps (`enrich.py`, `embed.py`).

### Building settings and logs

- **Settings**, **Indexing**, **Building** has the threads, how documents are read, and **What this computer can read**, with the command that installs each reader this computer lacks.
- Its **Memory limit** is the most memory the Studio and everything it starts may hold, as a share (`50%`) or an amount (`6G`), or `off`. It applies at once, and an empty field goes back to the deployment's. Under it the field shows what the Studio holds now and what was last stopped to stay within it; on Linux, indexing slows or pauses first, then other work stops. Only an administrator can change it, and a deployment can lock it.
- **Storage and logs** says where the index is and has **Log GUFI commands**. Where the Studio's own data is under home on a cloud cluster, which can lose it, it gives the steps to move it to shared storage.
- A library built on this computer has **View log** on its card: its own lines of the index log, from its recent builds and syncs. **Copy the log** copies them. **Copy for support…** shows one block to read before you copy it into an email: Studio's version and this computer's system, what the library is and how it is built, what it leaves out, how its last build went, and its log lines. It has no keys, tokens or passwords.

### What is left out

**Settings**, **Indexing**, **Building**, **What is left out** has two lists for every index Studio builds on this computer. Each is a plain text file, one name a line: `skip-dirs.txt` and `skip-types.txt` beside Studio's settings, and a library's own in its folder; CUSTOMIZATION.md has the details.

- A folder with a listed name is not indexed at all. By default that is `.git`, `node_modules`, `.venv`, `venv`, `__pycache__`, `dist`, `build`, `.cache`, `.pytest_cache`, `screenshots`, `.ipynb_checkpoints`, `.claude` and `.github`, and the folders file servers keep snapshots in: `.snapshot`, `~snapshot`, `.zfs`, `.snapshots` and `#snapshot`, each a copy of the files around it.
- A file of a listed type, such as `.iso` or `.vmdk`, keeps its name in the index, but its text and meaning are not read, so it costs no reading time.
- A library's card shows what it leaves out under **Left out**: **Change…** gives it lists of its own, and **Use the lists for all libraries** goes back. The Add a library forms that build here take more to leave out.
- A change applies at the next sync: folders newly left out are taken out of the index, and text is read or dropped for a file type. A folder no longer left out comes back at the next sync, dot folders too. The lists do not apply to an index connected as it is, or one built on another system.
- Where one of these files, or another file that says what is indexed, cannot be read, nothing is indexed until it can ([A settings file that cannot be read](#a-settings-file-that-cannot-be-read)).

## Settings, Indexing

Indexing, under Studio after General, is a page of four tabs with addresses of their own: `#view=settings:libraries` (Libraries; `#view=settings:libraries?add=1` opens it with the Add a library form showing), `sync-search` (Sync and search: search across libraries, the background sync interval, the history snapshot interval), `building` (Building: threads, the main folder's depth, the readers, the speed of search by meaning, the formats this computer reads) and `storage` (Storage and logs: where the index is kept, the GUFI command log). The rail and `#view=settings:indexing` open Libraries. Sync and search and the GUFI command log save through Save settings (`PUT /api/settings`); the rest saves as it changes.
