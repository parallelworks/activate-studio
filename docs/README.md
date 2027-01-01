# ACTIVATE Studio documentation

These are the guides for using, running and building the app. The app's Help page shows the [user guide](HELP.md); the assistant's `studio_docs` tool can read the user guide and several of the other pages here. The user guide calls the app Studio; a deployment with its own product name shows that name in the app.

## Using it

| Document | Covers |
|---|---|
| [User guide](HELP.md) | every page of the app, as the in-app Help shows it; the assistant reads it too |
| [Reference](REFERENCE.md) | the details behind the user guide, part by part |
| [Libraries](LIBRARIES.md) | several indexes at once, building an index of a folder here or on a remote system over ssh or pw ssh, library lists to export and import, the Library's Details card, and which parts of the app appear |
| [Workflows](WORKFLOWS.md) | the Workflows tab |
| [Delegation](DELEGATION.md) | delegated agents, standing agents (Fleet), agent instructions and skills, and piko agents at sites |

## Installing and updating

| Document | Covers |
|---|---|
| [macOS](MACOS.md) | the macOS app, and running from a clone on macOS |
| [Linux](LINUX-APP.md) | the Linux app: per-user install, `.deb` and `.rpm`, requirements, update and uninstall, the install layout |
| [Windows](WINDOWS-NATIVE.md) | the Windows app: setup exe, per-user install, requirements, update and uninstall |
| [Windows through WSL2](WINDOWS.md) | the Linux app on Windows through WSL2: install, window or browser, Windows folders under `/mnt/c`, labels and sync there |
| [Updates](UPDATES.md) | update channels (Stable and Preview), installing another version, the state snapshot and format |

## Running it for others

| Document | Covers |
|---|---|
| [Deploying](DEPLOY.md) | running it on ACTIVATE, in a container, or as a plain server; connecting models; settings, branding, sign-in and the assistant's tools |
| [Several people](MULTI-USER.md) | several people on one deployment |
| [Access control](ACCESS-CONTROL.md) | who can find what: GUFI and the file system's permissions, deploying for user and group access, and an administrator's index |

## How it is built

| Document | Covers |
|---|---|
| [Architecture](ARCHITECTURE.md) | how the index, retrieval, and server work |
| [Transfers](TRANSFERS.md) | the server side of transfers: copying, moving and syncing files between libraries, this computer, clusters, other computers over ssh or SFTP and CONDUIT: locations, plans, movers, history and settings |
| [Embedding models](EMBEDDING-MODELS.md) | the feature preview that embeds a library with a model from an OpenAI-compatible endpoint instead of the offline model |
| [Extraction](EXTRACTION.md) | `index-extract`: reading the text of a list of files for an index, on this computer, next to the storage, or as a scheduler job array |
| [GUFI external databases (preview)](EXTDB-PREVIEW.md) | the GUFI common external database schema feature preview: what it writes and where, turning it on and off, pointing `gufi_query` and `gufi_vt` at it, and its risks |
| [Go server](GO-PORT.md) | the record of the port of the server to Go, finished in 2026: its layout, and where it differs from the Node server |
| [Landing changes and releasing](RELEASING.md) | branch, required checks and squash merge; the Preview and Stable channels; publishing a release, and what to do when a build fails |
| [GUFI for macOS](GUFI-MACOS.md) | GUFI built for macOS 14 and later: the published archive, building and checking it |

What changed in each version is in the [change log](../CHANGELOG.md).
