# ACTIVATE Studio

[![ci](https://github.com/parallelworks/activate-studio/actions/workflows/ci.yml/badge.svg)](https://github.com/parallelworks/activate-studio/actions/workflows/ci.yml)

A web workspace over a folder of documents. It indexes the folder, including the text inside PDFs, office files, and images, and puts a chat assistant over it that answers from those files and links its sources, alongside search, browsing, and structured queries. It runs as a macOS app, a Linux app, or a server, with any OpenAI-compatible model or Anthropic's Messages API. On the Parallel Works ACTIVATE platform it can also run workflows and agents on connected HPC and cloud systems.

## Quick start

**On a Mac (Apple silicon, macOS 14 or later):** `curl -fsSL https://github.com/parallelworks/activate-studio/releases/download/macos/install.sh | bash` installs the ACTIVATE Studio app in `~/Applications`, which runs the Studio on your own folder with nothing else to install and no administrator rights, including on a managed Mac that does not allow LaunchAgents. The disk image on the [macOS release](https://github.com/parallelworks/activate-studio/releases/tag/macos) page does the same: double-click the app in it and choose Install. To remove it, choose **Uninstall ACTIVATE Studio…** in the app menu: it lists what it removes (the app, and by default its indexes, settings and logs) and never your documents. See [`docs/MACOS.md`](docs/MACOS.md).

**On Linux (x86_64, glibc 2.28 or newer, so RHEL 8 and 9 and their rebuilds, Ubuntu 20.04 and later, Debian 11 and later):** a per-user install with no administrator rights (`activate-studio/install.sh` from the unpacked archive) or an administrator's `.deb` (Ubuntu, Debian) or `.rpm` (RHEL, Rocky, Alma) puts the same Studio in its own window, where WebKitGTK is installed, and in your browser where it is not. See [`docs/LINUX-APP.md`](docs/LINUX-APP.md).

The macOS and Linux apps are built as the Go version: the Go server (`server-go`) with GUFI, tesseract and the embedding model, and no Node or Python. Installed copies of v1.188 and earlier move to it through their normal update ([`docs/UPDATES.md`](docs/UPDATES.md), "The Go version"). So is the container image on ghcr.io, built from the release's Linux app with `deploy/app-go.def`.

**On Windows:** the Linux app runs inside WSL2 (Windows Subsystem for Linux), in its own window through WSLg or in a Windows browser, and indexes Windows folders through `/mnt/c`. There is no native Windows build, and this setup has been tested only in containers so far. A browser can also open a Studio that runs on a Linux machine. See [`docs/WINDOWS.md`](docs/WINDOWS.md).

**On ACTIVATE:** run the workflow in [`deploy/workflow.yaml`](deploy/workflow.yaml) on a connected resource and set its "Knowledge Base Directory" to your folder. It builds the index and opens the Studio as a session. The platform's models work with no setup. A Studio opened in a browser can be installed as an app in its own window with **Install app**; with no address bar there, its navigation has **Reload**, which keeps the page you are on.

**On your own machine** (Linux or macOS, with git, Node 26, pnpm and Go 1.26 or newer; on Ubuntu or Debian `indexer/setup_gufi.sh` installs the build tools and libraries it needs with apt, so it asks for sudo unless run as root; on macOS it uses Homebrew):

```
git clone https://github.com/parallelworks/activate-studio && cd activate-studio
pnpm install && pnpm build
indexer/setup_gufi.sh                      # once: builds the GUFI index engine (release 0.8.1)
export KB_ROOT=/path/to/your/folder
export OPENAI_BASE_URL=https://api.openai.com/v1 OPENAI_API_KEY=<your key>
indexer/reindex.sh                         # indexes the folder (or later: Settings, Indexing, Libraries, Build index)
pnpm start                                 # builds and starts the Go server; then open http://localhost:4080
```

Without `KB_ROOT`, it opens a small sample folder. `pnpm start` runs the Go server, as the apps do; `pnpm start:node` runs the Node reference server. Any OpenAI-compatible endpoint works in place of OpenAI's, including a site's AI portal; Settings, Accounts takes the headers, model names and query string a portal may need, and its Test says whether the model calls tools, which chat needs to search your files. An endpoint that speaks Anthropic's Messages API (Anthropic's own, or a proxy) is a switch in the same card, which caches prompts between turns and keeps the model's thinking. A clone on a Mac is covered in [`docs/MACOS.md`](docs/MACOS.md) too.

## What it does

- **Assistant** answers from your files and links each source. Type @ to hand it a file from the library and / for its commands, set how long the model reasons with Effort, ask it to save a report or table as a PDF, Word or Excel file (with images from the library in a PDF or Word report; justified black text with no divider lines, and a paragraph's leading label in italic with a colon; a centered, unnumbered cover page, left-aligned text, landscape pages, a font, size, margins, line spacing, page breaks or a header and footer line when you ask for them; a check of the writing that the assistant weighs before it hands the report over; a report asked for in several formats is written once as Markdown and the others are made from it, and a later change is an edit to that file, with the PDF and Word documents made again), and have it move, rename, copy or delete library files (a delete waits for your approval). A chat goes into a library only when you save it, with **Save** or by asking the assistant, to My library by default or to another library you choose; the shared main library is a choice that says everyone can read it, and the assistant saves there only when you ask.
- **Search** finds file names, the words inside files, and, where it is on, meaning: passages that say the same thing in other words. It also reads the text and vectors GUFI's own extraction writes, in GUFI's common external database schema, in an index Studio did not build. Each library's search stops at a time limit, 20 seconds unless set longer in Settings for very large indexes, and a running search can be stopped; either way its query ends on the library's host too.
- **Library** browses and views documents, CSV tables, images, PDFs, office files, and 3D models, zooms a document's pages or an image in place up to 400% without zooming the rest of the window, makes and edits text files (**New file** and **Edit**), takes files and whole folders with their structure, uploads into a folder, downloads a file or a whole folder as a zip from its right-click menu, and copies files and folders to another library through Transfers, and describes the folder you select: its size, contents, and labels. **Copy link** gives a file or folder a link to send to others: it holds an opaque ID and no name or path, grants nothing, follows renames and moves made in the Studio, and opens only for a signed-in person who can open the item themselves. **New pw code chat here**, on a right-click of a folder or file, starts a pw code chat in that folder, on the machine that holds it and as you; where it cannot, the menu says why. A library can name a second host over ssh that has its files, for an index whose own host does not. Each library says what you may do in it: read/write, read only, or shared, and on which system. Any library can be renamed from its menu or in Settings; the name is a label only, so links, settings and saved queries keep working, and on a Studio people share, a person's name for a library that is not theirs is theirs alone. **Add a library** takes a computer (this one, one of your clusters, or a host over ssh) and a folder on it, checks the folder by itself, and indexes it with a default for every setting. On a system you reach, a library is read as you, and one the Studio builds there is written as you where your account may write. Your ACTIVATE buckets, listed by name and read with your own ACTIVATE sign-in, and a bucket of any other S3 compatible store, on AWS or on premises, through rclone, can be indexed from their listing alone, each object read only when opened, and the objects' text read when you ask, after a preview of what that reads and costs (Preview). Libraries can be exported as a library list file that others import into their own Studio, from the Library's Add menu, in setup, or in Settings, so an administrator shares one setup, including an index built as root, and each person connects as themselves and sees what their own permissions allow. Each person can have a folder of their own on any of their systems, written and indexed as their own account, and share folders in it with other accounts or groups through POSIX ACLs (Preview). In the Mac and Linux apps the main library is your own folder, called My library, and a folder on a remote computer is another library named by its folder; on a Studio people sign in to, the main library is the Shared library, marked "(shared)" wherever its name is shown, and My library is each person's folder on a remote computer. A bucket library is marked "(bucket)" the same way.
- **Transfers** copies, moves and syncs files between libraries, folders on this computer, your ACTIVATE clusters, saved ssh locations (including accounts that allow SFTP only), the remotes of your installed rclone (used with its existing configuration, which Studio never changes; sign-in off only) and CONDUIT, with a plan to confirm before each one starts and a list of every transfer and its progress. It also keeps a local copy of a folder in a location, indexed and kept in step, which makes a host that allows SFTP only, such as an upload drop, searchable.
- **Query** answers structured questions about the files, such as the largest or newest, or runs read-only SQL. Query and search results export to CSV.
- **Stats** maps each library, here or on another system: its folders by size, and its files by what they say.
- **Workflows**, on ACTIVATE, runs chosen platform workflows from their own forms, and opens the sessions they start. Your ACTIVATE desktop sessions show inside the Studio too: in the side view, full screen, or under their card in a chat, with clipboard, Ctrl+Alt+Del, picture quality and reconnect.
- **pw code answers the chat** under ACTIVATE by default: the ACTIVATE agent harness, in a pw code session of the person chatting, which uses the Studio's own tools through its MCP server (search and statistics from the index, reading and writing library files, labels, platform workflows; the Studio checks the session has them before each message, and answers itself when it cannot), works in files, and runs the commands they approve, in the chat or in PW Code on the web, where the same session opens. The status panel counts the session's tokens as pw code in a terminal does: the context in use against the model's window, and input and output for the session, its main conversation and each subagent. A new chat starts in read-only mode, and its permission picker offers the modes up to the machine's remote permission ceiling. Its folder picker lists your libraries on the chosen machine first, by name and path. The Studio answers elsewhere, and either can be chosen for each chat.
- **pw code from the chat**: ask the assistant to have pw code do a piece of work, such as a report built with code. The agent works in a library folder when it runs where the library is, and the assistant waits for it, then indexes and links what it wrote. It also finds your existing sessions by name or topic, follows them, and gives them direction.
- **Code**, on ACTIVATE, lists your pw code sessions across the platform's machines, shows each one's conversation, starts new ones on the Studio's own machine (marked **(this Studio)**) or any of your machines and your user workspace (a cluster whose login host runs a pw code of yours that connected by itself is one machine, that pw code), with the Studio's tools there when you add them (a machine that cannot reach this Studio says why: DNS, a firewall or proxy, or TLS), approves or denies a call it waits on, opens it in ACTIVATE, and continues a session in Assistant, whose chats open their sessions here. Without an ACTIVATE sign-in it is not shown.
- **Delegation** hands a piece of work to pw code: a session in a library folder with the agent instructions you choose in its `AGENTS.md` and a goal it works toward; it shows on the Code page, and what it writes is indexed when it finishes. Tasks of the earlier task engine stay readable on the Agents tab under Earlier tasks.
- **Standing agents** on the Fleet page are long-lived pw code sessions, each in its own library folder with its instructions and goal in `AGENTS.md`, woken on a schedule, by ended runs, by changed files, or by a message, and bounded by turns, wake-ups and tokens.
- **Agent instructions** are written once and applied to folders: the Studio writes them into the folder's `AGENTS.md` (and skills into `.agents/skills`), which pw code reads in every session working there, and a pw code chat with a persona works in that persona's folder.
- **Getting started** is a checklist at the foot of the page for each person: sign in with ACTIVATE, move your data, add an index, use pw code. Each step ticks itself when the Studio sees it done, and has one button to where it is done ([`docs/HELP.md`](docs/HELP.md), Getting started).
- **Sign-in**, on a Studio several people share: through the ACTIVATE session proxy, or through ACTIVATE or any other OpenID Connect provider ([`docs/DEPLOY.md`](docs/DEPLOY.md)). Administrators choose a strict posture, the bucket endpoints, and whether people see each other's chats, and have a log of links made and opened; the role gives no access to people's own files ([`docs/MULTI-USER.md`](docs/MULTI-USER.md)). Each person can also sign in with ACTIVATE under Settings, Accounts, which the Studio renews and uses as their own credential for models, the platform, and My library, a folder of theirs on any of their clusters, written as them ([`docs/MULTI-USER.md`](docs/MULTI-USER.md)). On such a Studio everyone signed in may add files and folders to the main library, which is written by the Studio's account and read by everyone, and only its administrators (the deployment's owner and `STUDIO_ADMINS`) change what is there; Settings can keep adding to administrators too.
- **Notices** lists what needs you across the Studio (chats waiting on you or with a reply you have not seen, pw code sessions and Fleet agents waiting on you, delegated work that ended, failed transfers and library indexes), each with a link; the menu's counts and the chat list's state marks read the same list.
- **Other tools**, such as pw code, can search and read the same knowledge base over MCP (search, the text the index holds, and the original files) or an OpenAI-compatible endpoint.

### Index depth

Each library the Studio builds has an index depth, set on a scale in Settings, Indexing, Libraries, in setup, and when the library is added. Each stop adds to the one before and takes longer to index:

| Depth | What the index holds |
|---|---|
| Names | Names, sizes, dates and owners of every file and folder. |
| Text | The words inside files: text, code, PDFs and Office documents. |
| Text + OCR | Text in images and scanned PDF pages, read by tesseract. |
| Meaning on documents | Search by meaning over the first four passages of each PDF, Office, text, Markdown and image file. The default for the main folder and the libraries the Studio builds, here or on a remote computer, computed last, after names and text are searchable. |
| Meaning on all files | Search by meaning over up to twelve passages of every file with text. |
| Meaning on whole files | Search by meaning over every passage of every file with text, so a question finds a passage deep in a long file. Takes longer the longer the files are. |

Many folders (code, data, simulation output) need no more than Text. Settings, Indexing, Building also sets the speed of search by meaning: **Standard** embeds the first 256 tokens of each passage, and **Faster** the first 128, in well under half the time with slightly lower ranking. Embeddings come from all-MiniLM-L6-v2 through ONNX Runtime (int8), which the macOS app and the container carry; a clone gets it from `indexer/setup_gufi.sh`, or `python3 indexer/fetch_embed.py --deps indexer/.deps --model index/models/minilm-l6`. A build on a remote computer embeds with the same model, which the first build there sends with its packages for the Python there. An index connected as it is stays as it was built.

The in-app Help is the user guide: [`docs/HELP.md`](docs/HELP.md), with the details in [`docs/REFERENCE.md`](docs/REFERENCE.md). Its What's new page shows [`CHANGELOG.md`](CHANGELOG.md).

## Documentation

The same documents, grouped by what you want to do, are listed in [`docs/README.md`](docs/README.md).

| Document | Covers |
|---|---|
| [`docs/HELP.md`](docs/HELP.md) | the user guide, shown in the app and read by the assistant |
| [`docs/REFERENCE.md`](docs/REFERENCE.md) | the details behind the user guide, part by part |
| [`docs/DEPLOY.md`](docs/DEPLOY.md) | running it on ACTIVATE, in a container, or as a plain server, and connecting models |
| [`docs/CUSTOMIZATION.md`](docs/CUSTOMIZATION.md) | settings, branding, identity, and the assistant's tools |
| [`docs/LIBRARIES.md`](docs/LIBRARIES.md) | several indexes at once, building an index of a folder here or on a remote computer over ssh or pw ssh (whose login shell may be sh, bash, zsh, csh or tcsh), library lists to export and import, the Library's Details card, and which parts of the app appear |
| [`docs/WORKFLOWS.md`](docs/WORKFLOWS.md) | the Workflows tab |
| [`docs/AGENTS.md`](docs/AGENTS.md) | delegated agents, and agent instructions in AGENTS.md |
| [`docs/ACCESS-CONTROL.md`](docs/ACCESS-CONTROL.md) | who can find what: GUFI and the file system's permissions, deploying for user and group access, and an administrator's index |
| [`docs/MULTI-USER.md`](docs/MULTI-USER.md) | several people on one deployment |
| [`docs/MACOS.md`](docs/MACOS.md) | the macOS app, and running from a clone on macOS |
| [`docs/UPDATES.md`](docs/UPDATES.md) | update channels (Stable and Preview), installing another version, the state snapshot and format, and what the Go version must keep |
| [`docs/LINUX-APP.md`](docs/LINUX-APP.md) | the Linux app: per-user install, `.deb` and `.rpm`, requirements, update and uninstall, the install layout |
| [`docs/GUFI-MACOS.md`](docs/GUFI-MACOS.md) | GUFI built for macOS 14 and later: the published archive, building and checking it |
| [`docs/WINDOWS.md`](docs/WINDOWS.md) | the Linux app on Windows through WSL2: install, window or browser, Windows folders under `/mnt/c`, labels and sync there |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | how the index, retrieval, and server work |
| [`docs/EXTRACTION.md`](docs/EXTRACTION.md) | `index-extract`: reading the text of a list of files for an index, on this computer, next to the storage, or as a scheduler job array |
| [`docs/EXTDB-PREVIEW.md`](docs/EXTDB-PREVIEW.md) | the GUFI common external database schema feature preview: what it writes and where, turning it on and off, pointing `gufi_query` and `gufi_vt` at it, and its risks |

## Built on

- [GUFI](https://github.com/mar-file-system/GUFI) (Los Alamos National Laboratory): the metadata, full-text, and vector index.
- [sqlite-vec](https://github.com/asg017/sqlite-vec) and [sqlite-lembed](https://github.com/asg017/sqlite-lembed): vector storage, and embedding with a local model where ONNX Runtime is not installed.
- [ONNX Runtime](https://onnxruntime.ai/), [tokenizers](https://github.com/huggingface/tokenizers) and [all-MiniLM-L6-v2](https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2): embeddings for search by meaning.
- [@parallelworks/ui](https://www.npmjs.com/package/@parallelworks/ui): the chat interface, the platform's workflow forms and run graph, the log viewer and code editor, and the controls throughout (buttons, fields, menus, dialogs, tabs, tables).
- [Streamdown](https://github.com/vercel/streamdown), [three.js](https://threejs.org/), [occt-import-js](https://github.com/kovacsv/occt-import-js), [Tesseract](https://github.com/tesseract-ocr/tesseract), [Fastify](https://fastify.dev/), [React](https://react.dev/), and [Vite](https://vite.dev/).

## Contributing

Contributions are welcome. [`CONTRIBUTING.md`](CONTRIBUTING.md) covers setup, the repository layout, tests, pull requests, and releases. Report security issues through [`SECURITY.md`](SECURITY.md).
