# ACTIVATE Studio

[![ci](https://github.com/parallelworks/activate-studio/actions/workflows/ci.yml/badge.svg)](https://github.com/parallelworks/activate-studio/actions/workflows/ci.yml)

ACTIVATE Studio is a workspace for the files a research or engineering team already has. It indexes them where they are and puts search, browsing, structured queries and an AI assistant over that index. It runs as a macOS app, a Linux app, or a server that people open in a browser, and on the Parallel Works ACTIVATE platform it also runs workflows and agents on connected HPC and cloud systems.

## Why

Teams keep their work in files: documents, code, data and simulation output, spread over laptops, cluster file systems and object stores, often millions of files under many owners. Finding one means knowing where it is. An AI assistant can use those files only once they are copied to a service that reads them, which moves data off the systems that hold it and leaves the file system's permissions behind. The clusters and cloud systems that produce and process the files are reached through separate tools again.

## What it does

The Studio indexes each folder in place with [GUFI](https://github.com/mar-file-system/GUFI), the file system index from Los Alamos National Laboratory: names and metadata, the text inside files, and, where it is on, vectors for search by meaning. Queries run on the system that holds the files, as the account that reaches it, so the file system's permissions decide what is found. The assistant answers from the index with links to its sources and works with any OpenAI-compatible model or Anthropic's Messages API, including models a site runs itself.

| Part | What you do there |
|---|---|
| Search | Find files by name, by the words inside them, and by meaning, across every library at once. |
| Library | Browse and view documents, tables, images, PDFs, office files and 3D models; add, edit, upload and download files, and send links that open only for people who may open the file. |
| Assistant | Ask questions answered from your files with sources, have it write reports as PDF, Word or Excel files, and have it organize files, with deletes waiting for your approval. |
| Query and Stats | Ask structured questions, such as the largest or newest files, or run read-only SQL, and map each library by size and by what its files say. |
| Transfers | Copy, move and sync between libraries, this computer, clusters, ssh and SFTP locations, rclone remotes and CONDUIT, with a plan to confirm before each starts. |
| Workflows | On ACTIVATE, run platform workflows from their own forms, and open the desktop and other sessions they start inside the Studio. |
| Agents | Run piko, the ACTIVATE coding agent, in a library folder from the chat, hand it work with a goal, and keep standing agents that wake on a schedule or when files change. |
| Sharing | Run one Studio for several people, signed in through ACTIVATE or any OpenID Connect provider, with each person's systems read as their own account and a folder of their own. |
| Other tools | Search and read the same index from other tools over MCP or an OpenAI-compatible endpoint. |

The user guide, [`docs/HELP.md`](docs/HELP.md), covers each part and is also the app's Help page. Its What's new page shows [`CHANGELOG.md`](CHANGELOG.md).

## How it works

```mermaid
flowchart TB
  U["Mac, Linux or Windows app, or a browser"] --> S["Studio server, one Go program"]
  T["Other tools"] -- "MCP or /v1" --> S
  S --> L1[("Library on this computer")]
  S -- "ssh or pw ssh" --> L2[("Library on a cluster or host,<br/>indexed beside its files")]
  S -- "rclone" --> L3[("Bucket library,<br/>indexed from its listing")]
  S --> M["Models: OpenAI-compatible,<br/>Anthropic, or a site's own"]
  S -- "ACTIVATE" --> P["Workflows, sessions and<br/>piko agents on HPC and cloud"]
```

The server is one Go program. The apps carry it with GUFI, tesseract for OCR and the embedding model, so they need no Node or Python installed. The interface is React, built on the [@parallelworks/ui](https://www.npmjs.com/package/@parallelworks/ui) components.

A library is a GUFI index of one folder, with one SQLite database per directory. The Studio builds and refreshes an index on the computer that holds the files, over ssh or `pw ssh` for a cluster, or reads an index a site already keeps. With the GUFI format preview on, the text and vectors go in GUFI's common external databases beside each directory's database, where GUFI's own tools read them too ([`docs/EXTDB-PREVIEW.md`](docs/EXTDB-PREVIEW.md)). A search runs `gufi_query` on each library's host and merges the results. [`index-extract`](docs/EXTRACTION.md) reads the text of a site's files for an index the Studio did not build, on one machine or as a scheduler job array.

Each library has an index depth. Each step adds to the one before and takes longer to build:

| Depth | What the index holds |
|---|---|
| Names | Names, sizes, dates and owners of every file and folder. |
| Text | The words inside files: text, code, PDFs and Office documents. |
| Text + OCR | Text in images and scanned PDF pages. |
| Meaning on documents | Search by meaning over the first four passages of each document and image. The default for libraries the Studio builds. |
| Meaning on all files | Search by meaning over up to twelve passages of every file with text. |
| Meaning on whole files | Search by meaning over every passage, so a question finds a passage deep in a long file. |

Many folders of code, data or simulation output need no more than Text. [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) covers the index, retrieval and server in detail.

## Direction

Work under way and planned:

- GUFI's common external database format becomes the default when its preview ends, so indexes the Studio builds and indexes a site's own tools build are read the same way.
- Search by meaning that embeds every passage whole at each depth, with embedding models from any OpenAI-compatible endpoint beside the built-in one.
- Indexing and incremental refresh for trees of millions of files.
- A terminal into clusters and hosts, from a terminal component shared with the ACTIVATE web app.
- Work on HPC from the chat: choosing where a run starts soonest, parameter sweeps that rerun what fails, and studies that plan each round from the results of the last.
- Readers for HPC and AI data (HDF5, NetCDF, Zarr, Parquet, safetensors, GGUF, notebooks and more) that index each file's variables, shapes, units, schema or model details from its header, for search and Query.
- Studio editions for a domain, such as digital engineering (meshes, simulation cases, rendering next to the data), electronic design automation, and science.
- Open-weight models built, checked and served at the site, and an install and update that work with no network.

## Get started

**Mac** (Apple silicon or Intel, macOS 14 or later): this installs the app in `~/Applications` with no administrator rights. The disk image on the [macOS release](https://github.com/parallelworks/activate-studio/releases/tag/macos) page does the same. See [`docs/MACOS.md`](docs/MACOS.md).

```
curl -fsSL https://github.com/parallelworks/activate-studio/releases/download/macos/install.sh | bash
```

**Linux** (x86_64, glibc 2.28 or newer: RHEL 8 and 9, Ubuntu 20.04 and later, Debian 11 and later): a per-user install with no administrator rights, from `activate-studio-linux-x86_64.tar.gz` on the [Linux release](https://github.com/parallelworks/activate-studio/releases/tag/linux). The `.deb` and `.rpm` packages are built in CI and not published. See [`docs/LINUX-APP.md`](docs/LINUX-APP.md).

**Windows** (Windows 11, or Windows 10 22H2, on x64 or ARM64): download `ACTIVATE-Studio-Setup.exe` (or `ACTIVATE-Studio-Setup-arm64.exe`) from the [Windows release](https://github.com/parallelworks/activate-studio/releases/tag/windows) and run it. It installs the app for one user with no administrator rights; the app updates itself from the Stable or Preview channel, and Settings, Apps removes it and keeps your documents and data. See [`docs/WINDOWS-NATIVE.md`](docs/WINDOWS-NATIVE.md). Running the Linux app inside WSL2 instead is in [`docs/WINDOWS.md`](docs/WINDOWS.md).

**ACTIVATE:** run the workflow in [`deploy/workflow.yaml`](deploy/workflow.yaml) on a connected resource with its "Knowledge Base Directory" set to your folder. It builds the index and opens the Studio as a session, with the platform's models and no setup. Containers and plain servers are in [`docs/DEPLOY.md`](docs/DEPLOY.md).

**From a clone** (Linux or macOS, with git, Node 26, pnpm and Go 1.26 or newer):

```
git clone https://github.com/parallelworks/activate-studio && cd activate-studio
pnpm install && pnpm build
indexer/setup_gufi.sh                      # once: builds the GUFI index engine (release 0.8.1)
export KB_ROOT=/path/to/your/folder
export OPENAI_BASE_URL=https://api.openai.com/v1 OPENAI_API_KEY=<your key>
indexer/reindex.sh                         # indexes the folder (later: Settings, Indexing, Libraries, Build index)
pnpm start                                 # builds and starts the Go server; then open http://localhost:4080
```

On Windows, `deploy/windows/build_app.sh` builds the app folder from a clone, and the app is `ACTIVATE Studio.exe` in it; [`deploy/windows/run.ps1`](deploy/windows/run.ps1) runs the server from a folder laid out by hand (not the one `build_app.sh` makes); see [`docs/WINDOWS-NATIVE.md`](docs/WINDOWS-NATIVE.md). Without `KB_ROOT` it opens a small sample folder. Any OpenAI-compatible endpoint works in place of OpenAI's, and Settings, Accounts takes an Anthropic Messages API endpoint too. `indexer/setup_gufi.sh` installs build tools with apt on Ubuntu or Debian, so it asks for sudo, and with Homebrew on macOS. [`CONTRIBUTING.md`](CONTRIBUTING.md) covers the repository layout and tests.

## Documentation

The same documents, grouped by what you want to do, are listed in [`docs/README.md`](docs/README.md).

| Document | Covers |
|---|---|
| [`docs/HELP.md`](docs/HELP.md) | the user guide, shown in the app and read by the assistant |
| [`docs/REFERENCE.md`](docs/REFERENCE.md) | the details behind the user guide, part by part |
| [`docs/DEPLOY.md`](docs/DEPLOY.md) | running it on ACTIVATE, in a container, or as a plain server, and connecting models |
| [`docs/CUSTOMIZATION.md`](docs/CUSTOMIZATION.md) | settings, branding, identity, and the assistant's tools |
| [`docs/LIBRARIES.md`](docs/LIBRARIES.md) | several indexes at once, building an index here or on a remote computer over ssh or pw ssh, library lists to export and import, and which parts of the app appear |
| [`docs/TRANSFERS.md`](docs/TRANSFERS.md) | copying, moving and syncing files between libraries and locations |
| [`docs/WORKFLOWS.md`](docs/WORKFLOWS.md) | the Workflows tab |
| [`docs/AGENTS.md`](docs/AGENTS.md) | delegated agents, and agent instructions in AGENTS.md |
| [`docs/ACCESS-CONTROL.md`](docs/ACCESS-CONTROL.md) | who can find what: GUFI and the file system's permissions, deploying for user and group access, and an administrator's index |
| [`docs/MULTI-USER.md`](docs/MULTI-USER.md) | several people on one deployment |
| [`docs/MACOS.md`](docs/MACOS.md) | the macOS app, and running from a clone on macOS |
| [`docs/LINUX-APP.md`](docs/LINUX-APP.md) | the Linux app: per-user install, `.deb` and `.rpm`, requirements, update and uninstall |
| [`docs/WINDOWS-NATIVE.md`](docs/WINDOWS-NATIVE.md) | the Windows app: setup exe, install, update and uninstall |
| [`docs/WINDOWS.md`](docs/WINDOWS.md) | the Linux app on Windows through WSL2 |
| [`docs/UPDATES.md`](docs/UPDATES.md) | update channels (Stable and Preview), installing another version, and the state snapshot |
| [`docs/RELEASING.md`](docs/RELEASING.md) | landing a change, the Preview and Stable channels, and publishing a release |
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | how the index, retrieval, and server work |
| [`docs/EXTRACTION.md`](docs/EXTRACTION.md) | `index-extract`: reading the text of a list of files for an index, on one machine or as a scheduler job array |
| [`docs/EXTDB-PREVIEW.md`](docs/EXTDB-PREVIEW.md) | the GUFI common external database schema preview: what it writes, turning it on and off, and its risks |
| [`docs/GUFI-MACOS.md`](docs/GUFI-MACOS.md) | GUFI built for macOS 14 and later |
| [`docs/GO-PORT.md`](docs/GO-PORT.md) | the port of the server from Node and Python to Go |

## Built on

- [GUFI](https://github.com/mar-file-system/GUFI) (Los Alamos National Laboratory): the metadata, full-text, and vector index.
- [sqlite-vec](https://github.com/asg017/sqlite-vec) and [sqlite-lembed](https://github.com/asg017/sqlite-lembed): vector storage, and embedding with a local model where ONNX Runtime is not installed.
- [ONNX Runtime](https://onnxruntime.ai/), [tokenizers](https://github.com/huggingface/tokenizers) and [all-MiniLM-L6-v2](https://huggingface.co/sentence-transformers/all-MiniLM-L6-v2): embeddings for search by meaning.
- [@parallelworks/ui](https://www.npmjs.com/package/@parallelworks/ui): the chat interface, the platform's workflow forms and run graph, the log viewer and code editor, and the controls throughout.
- [Streamdown](https://github.com/vercel/streamdown), [three.js](https://threejs.org/), [occt-import-js](https://github.com/kovacsv/occt-import-js), [Tesseract](https://github.com/tesseract-ocr/tesseract), [Fastify](https://fastify.dev/), [React](https://react.dev/), and [Vite](https://vite.dev/).

## Contributing

Contributions are welcome. [`CONTRIBUTING.md`](CONTRIBUTING.md) covers setup, the repository layout, tests and pull requests, and [`docs/RELEASING.md`](docs/RELEASING.md) how a change lands and ships. Report security issues through [`SECURITY.md`](SECURITY.md).
