# Deploying

Three ways to run the Studio, how people sign in to a shared one and what its administrators set, then how it reaches a model. Settings, branding and the assistant's tools are in [Settings and the environment](#settings-and-the-environment).

## On ACTIVATE

[`deploy/workflow.yaml`](../deploy/workflow.yaml) deploys the Studio onto a connected resource from the ACTIVATE workflow form. Its GitHub and Bundle modes run the Studio's Linux app, `activate-studio-linux-x86_64.tar.gz`, the same file the Linux release ships: the Go server, the built interface, GUFI, tesseract, and the ONNX runtime with the search by meaning model. Nothing is built on the resource, and it needs no Node or Python.

| Mode | What it does |
|---|---|
| GitHub release (default) | downloads the Linux app of the release named in Release (a tag such as `v1.190`; `main` means the current Stable release) and checks it against its `.sha256` |
| Bundle | the same file from a bucket, or pre-staged at `<workdir>/bundle-prestage.tar.gz`, for systems without outbound network. `deploy/make_bundle.sh` downloads a release's file and checks it, ready to upload |
| Container | runs the Apptainer image built from the same Linux app (`deploy/app-go.def`, below) |

A relaunch from the same release or bundle file keeps the app in place unless Load Latest Bundle is set.

The form's other inputs, besides those described below:

- **App & Bundle:** **App Name**, **Brand Icon Path** and its dark mode variant, **Classification Banner** and its **Color**, and **Chat Starter Prompts** (separated by semicolons) set `APP_NAME`, `APP_ICON`, `APP_ICON_DARK`, `BANNER_TEXT`, `BANNER_COLOR` and `SUGGESTED_PROMPTS` ([Settings and the environment](#settings-and-the-environment)). A container deployment binds a Brand Icon Path on the resource into the container read only.
- **Knowledge Base:** **Knowledge Base Label** and **Mission and Context** set `KB_LABEL` and `KB_MISSION`. **Starter Directories** (`KB_STARTER_DIRS`) names the folders made in an empty knowledge base, and **Starter Knowledge Base**, in a scheduler job only, is a tarball unpacked into an empty one. **Visible Sections** (`STUDIO_SECTIONS`) and **Offered Workflows** (`STUDIO_WORKFLOWS`) choose the sections shown and the workflows offered on the Workflows tab.
- **Models:** **Serve a Model in the Job** and the vLLM inputs under it (**Model Directory**, **HuggingFace Model ID**, **HuggingFace Token**, **Served Model Name**, **vLLM Image**, **GPU IDs**, **vLLM Arguments**, **Register the Model in the Catalog** and **Model Endpoint Name**) show only with **Submit as a Scheduler Job**, and start vLLM on the job's GPUs ([`deploy/COMPUTE.md`](../deploy/COMPUTE.md)).

A deployment updates itself from Settings, General, Updates, as the Linux app does ([`HELP.md`](HELP.md#updates-for-everyone) says what its administrators see there). This holds for a GitHub release and for a bundle, since it depends on how the Studio runs and not on what launched it (below, Updates). The Studio's administrators install updates: the person who launched the workflow and those named in `STUDIO_ADMINS`, or in `STUDIO_UPDATE_OWNERS` besides. A deployment without sign-in (the `single` posture) is one person's, and that person updates it. The workflow runs the server under a run loop, `studio-serve.sh` in the workdir: after an install the server exits with status 76 and the loop starts the new copy at once, so the page reloads onto it within seconds and the session keeps its address. The previous copy is kept as `.payload.previous`, and a new version that stops three times within two minutes of starting is replaced by it, as on the desktop. A relaunch that follows Stable keeps a copy updated this way while it is not older than the Stable release; a relaunch pinned to a release tag keeps it while the tag is unchanged, and Load Latest Bundle replaces it. A relaunch from the same bundle file keeps an updated copy too. A container deployment does not update itself; it is updated by relaunching with a new image. The index, settings and credentials live in the Index Directory, by default `<workdir>/data/index`. A deployment that kept them in `<workdir>/app/index` under v1.188 or earlier has them moved there on its first launch of the Go version, so its index, labels, conversations and settings carry over. With Index on Launch set, the workflow starts a full index once the server answers, and the Studio serves while it builds.

The session method `web` serves the Studio through a platform session that outlives the workflow, `e2e` starts it, checks `/healthz`, and stops it, and `cleanup` stops the Studio of its session and no other. In `web` mode a watchdog checks the server every two minutes, and again 30 seconds later before it acts, so a restart after an update is not taken for a failure. A server that stops answering is restarted on the same port, so the session keeps its address; if the session's endpoint process is gone, the watchdog relaunches the whole deployment. The server writes `app.log` in the workdir; a launch moves the previous server's log to `app.log.prev`. The workflow can also run everything, the model server included, as one batch job on a compute node under Slurm or PBS: [`deploy/COMPUTE.md`](../deploy/COMPUTE.md).

On the platform, the assistant gains workflow tools (the account's catalog, a preview of each workflow's steps, dry-run validation, runs on request, and run monitoring) from the pw CLI. They are hidden where the CLI is absent; the knowledge base tools work everywhere.

### How the workflow runs

ACTIVATE refuses to run a workflow file over 100 KB (102,400 bytes): `workflow YAML exceeds 100KB limit`. A test (`server-go/internal/workflows/deploysize_test.go`) fails when `deploy/workflow.yaml` is over 98,500 bytes. The 3.9 KB left under the limit is the last of it: the next addition moves a step's script out of the file, into the bundle or a file the launch fetches, rather than raising the cap. So the file's comments stay a line or two and the longer reasons are here.

On the login node the jobs run in this order: `setup` and `get_ports`, `pull_software`, `build_gufi`, `index_kb`, `run_app`, `expose_session`. `build_gufi` and `index_kb` only report, since GUFI ships in the app and the server indexes once it answers. With **Submit as a Scheduler Job** on, `stage_compute` and `submit_compute` run after `setup` instead ([`deploy/COMPUTE.md`](../deploy/COMPUTE.md)).

- **A relaunch** stops the old deployment only in `run_app`, after the download has succeeded, so a failed download leaves the previous version serving. It stops the watchdog first, which would otherwise start what the relaunch stops, and only the Studio of the same work directory or session name, so other Studios of the account keep running. A process id an earlier launch recorded may since be another program's: it is stopped only when it started when the record says, or, in a record from before 10 December 2026, when its command line is a Studio's and it is no newer than the record. Cleanup stops by the same rules, and leaves the Studio in the work directory alone when that one is another session's.
- **An earlier deployment's folders** are kept. Those of the Node version (`app`, `node-runtime`, `GUFI` and others) are used no more, and the log names them so that you can delete them.
- **The platform key.** The platform revokes a run's own `PW_API_KEY` when the run completes, which for an endpoint is as soon as the page is up. With no key in the form, the Studio is started without it and uses the host's pw CLI sign-in.
- **The endpoint** is started without `--keep`: a session that outlived its server would be an address that leads nowhere and would hide that the deployment is down. Once the run has ended its credential cannot register an endpoint again, so the watchdog restarts a failed server alone and leaves the endpoint's process running. It checks that process by the id the launch recorded.
- **The first index.** Where sign-in is required the launch cannot ask for it over HTTP, so it leaves `index-on-launch` in the Index Directory, which the server takes once as it starts.
- **The run loop** clears the mark of an update (`updates/pending.json`) when a server that has been up a minute stops, except when it stopped with 76: the mark then belongs to the version it just installed, and the rollback needs it.
- **A container** has no pw CLI or sign-in, so the host's `pw` is bound into it and it is given the platform host. A login node whose kernel cannot mount the image (no squashfs) runs it from a sandbox folder, expanded once for each image.

In a scheduler job:

- **Images.** A bucket image is cached by its destination, so a changed image in the bucket is taken only with **Load Latest Bundle** on. Several sources separated by semicolons are tried in order, so one form works on systems with and without a shared copy.
- **The endpoint's process owns the Studio's**, so deleting the session ends the job and frees the node. `pw endpoints run` joins the command it is given into one string, which breaks a value with a space in it, so it is given only `launch-studio.sh`, which reads its values from `job.env`.
- **A crash** restarts the Studio, until its fifth, because ending it would end the job and the model served beside it. A clean exit ends the job.
- **A served model** is a second target beside the gateway (`SIDECAR_MODEL_URL`), so the platform's models stay in the model list.
- **At the walltime** the job's processes are killed before they can delete their sessions. The job deletes both by name as it ends, and on Slurm asks for its signal a minute early.

### Memory

A Studio shared on a cluster's node keeps itself, and every program it starts, inside one memory limit, so it cannot take the node down with it. The limit is a share of the node's memory (`10%`), an amount (`6G`, `512M`) no more than the node or container has, or `off`. An administrator sets it under **Settings, Indexing, Building, Memory limit** ([`HELP.md`](HELP.md#building)), which takes effect at once and is kept across restarts. The form's **Memory Limit**, under App & Bundle, sets the deployment's own (`STUDIO_MEMORY_LIMIT`), which the setting replaces until it is cleared; **Lock Memory Limit** (`STUDIO_MEMORY_LIMIT_LOCKED=1`) keeps the deployment's, so the people a shared Studio serves cannot raise it. With neither, the limit is half where the workflow launched the Studio, nine tenths of a scheduler job's or container's memory limit (which already keeps the node safe), and none on a person's own computer. The node's memory here is what the kernel leaves to programs: the images clusters' nodes are built from keep 4 GiB free for the kernel (`vm.min_free_kbytes`), so on a 16 GiB node half is about 5.7 GiB.

Those nodes run without swap, and when a program outgrows the memory left the kernel does not stop it: the node stalls, reclaiming file pages, until it is restarted. No root is needed for any of what follows, and none is asked for: the Studio keeps under its limit itself.

- **What counts** is the memory each process holds of its own (anonymous and shared memory), not the file pages several processes map, such as the Studio's binary each indexing program runs. The server adopts what its programs leave behind (it is their subreaper), so a daemon pw starts or a job a terminal leaves running stays counted. Where `/tmp` is held in memory, the Studio's temporary files go to a local disk with room, under the index or `/var/tmp`, and to a shared filesystem only when neither has room, as no process would hold them.
- **Near the limit, a sixteenth short of it, the server stops one program it started**, with everything that program started, never itself, so that a program growing between two of its checks is caught before the Studio crosses the limit: an indexing pass first, then work (a page being drawn, a transfer, a tool call, a terminal, each of piko's agents' programs), the one growing fastest, and a long-lived service (the query embedder, voice, piko's daemon, an endpoint) only when nothing else is left. It does the same, short of the services, when the node itself is close to stalling (processes waiting on memory a tenth of the time, or under 3% of its memory available, at least 512 MiB; inside a container or job, its own memory and the same share of its limit, at least an eighth of it up to 512 MiB) and the Studio holds half its limit or more; otherwise stopping the Studio's work would not help.
- **What the server does itself** (meshing a 3D model, drawing a page) waits while the Studio is over nine tenths of its limit, and is answered "try again in a moment".
- **A stopped indexing pass runs again**, keeping what it read: with half the workers, down to one. With one, a stop while the rest of the Studio or the node held the memory is waited out, as long as that lasts, and a document the pass was reading alone at two stops in a row is left out: listed among the files not read with that reason until it changes or the limit is raised. A terminal or a page stopped says so.
- **Pages, conversions and 3D models take turns, ahead of indexing.** A page drawn on the server (64 MiB counted), an Office conversion or a 3D model (256 MiB) starts only when what the Studio holds and what is already being drawn leave that much under the line the server stops at. Memory an indexing pass holds counts as room: the server stops the pass to make it. It waits up to 20 seconds, then answers 503, and the viewer draws a PDF's pages in the browser instead.
- **An indexing pass waits for room** after a stop that made room for other work, or for the computer, or found the rest of the Studio holding the memory: until it has 256 MiB under that line again. Only a stop for its own size reads fewer documents at a time or leaves a file out. The index's status says it is waiting for memory; it waits as long as pages and other passing work hold the room, and fails only when the server and its services alone leave it too little for 10 minutes, saying so.
- **The setting.** Administrators change it under Settings, Indexing, Building, at once, to no less than leaves an index room beside the server and its services (512 MiB at least), and are asked before turning it off. The app's value holds over restarts until the deployment sets another `memory_limit`; **Lock Memory Limit** keeps the deployment's.
- **A Studio that ended** (a crash, a restart by the session's watchdog) leaves nothing outside the limit: every program carries the server's id (`STUDIO_SERVER_ID`), and the next server stops the services and indexing passes the last one left and counts the rest (piko's daemon, a person's jobs) as its own.
- **The Go runtime** of the server collects before its quarter (at least 256 MiB), and each indexing program before four fifths of its share.

The log says when any of this happens: the server's log (`memory limit: stopped …`) and the index log (`memory limit: …`).

### Where the Studio keeps its data

Where the resource has `/shared`, `setup` puts what is left at its default in the launching account's folder there, made if it is missing:

| Input | Default | Where there is `/shared` |
|---|---|---|
| Work Directory | `${HOME}/studio-work` | `/shared/<you>/studio-work` |
| Knowledge Base Directory | `${HOME}/knowledge-base` | `/shared/<you>/knowledge-base` |

- Without `/shared`, or where that folder cannot be made or written, the default is under home. The folders made under `/shared` are closed to other accounts.
- An input that is filled in is used as given. One set to the default's own text counts as left alone.
- A folder that already holds files under home stays in use, so a relaunch never splits a deployment. A work directory that stays keeps its knowledge base under home too.

Home on a cloud cluster the platform provisions is on the cluster's own disks. It can be lost when the cluster's nodes are replaced, as for maintenance, and when the cluster is destroyed, and the Studio's data under it goes with it. A launch that uses such a home says so in the run's log, and names the folder to move to.

To move a Studio that is under home, which Settings, Indexing, **Storage and logs** also explains with the paths filled in:

1. Stop it: run the workflow with the same Session Name, and Session Method set to Cleanup.
2. Copy the work directory to your folder on shared storage, and the knowledge base if it is under home: `mkdir -p -m 700 /shared/$USER/studio-work && cp -a ~/studio-work/. /shared/$USER/studio-work/`.
3. Launch it with Work Directory, and Knowledge Base Directory, set to the copies. Delete the old folders once it runs from there: a launch that leaves the inputs at their defaults would use them again.

### Updates

What a hosted Studio's administrators see under Settings, General, Updates is in [`HELP.md`](HELP.md#updates-for-everyone). **Update now** is there when both of these hold:

- The server runs under a run loop, which starts the new version and puts the previous one back when it keeps stopping. The payload's own `studio-run.sh` is one, and the workflow's `studio-serve.sh` is another. Each tells the server it is there by setting `STUDIO_RUN_LOOP` to its process id.
- The account the Studio runs as can write to the folder that holds the payload, where the new copy is unpacked and the previous one kept.

Where either is missing, Updates says which in one line. A Studio started directly as `app/bin/studio-server` gains updates by being started with `studio-run.sh DATA_DIR` from its payload, with its settings in `DATA_DIR/studio.env` (docs/LINUX-APP.md).

A workflow record keeps the workflow file it was made with. One made before 11 November 2026 starts the server with no run loop, however often it is launched, so its Studio says to launch it again from the current copy of the workflow.

A Studio on a release from before this needs one update from outside to get it: launch its workflow again (the current copy, for updates from Settings afterwards), or replace its payload folder with the new release and start it again.

### Folder permissions

The shared library's index can follow its folders' permissions ([`ACCESS-CONTROL.md`](ACCESS-CONTROL.md#the-main-librarys-index-with-its-folders-permissions)). A version older than the first that knows the setting uses the plain index whatever the setting says, which opens the whole library to everyone who signs in. So the launch checks, before it unpacks a bundle or a release, picks an image, or hands the scheduler's image to its job:

- **Whether it is at stake.** It is where the input **Folder Permissions Required** is on (which also sets `STUDIO_FOLDER_PERMISSIONS=required`), where `INDEX_BASE/index-access.json` says on for this Knowledge Base Directory, and where that choice, or `INDEX_BASE` itself, cannot be read (each read gives up after 5 seconds). With no choice and nothing required, a choice that says off, or one made for another main folder, the launch is exactly as it was.
- **The version coming in,** from the bundle's `app/build-info.json`, or from the image's (`apptainer exec`), against the first release that knows the setting, v1.237.1. One older is not launched: the run stops with a sentence that says which version to launch instead, or else that the setting must be turned off first, under Settings, Indexing, Libraries, or, where the launch requires it, that it be launched without **Folder Permissions Required**. Nothing it staged is left to start: a bucket copy of the image and a sandbox expanded from it are removed. A build between releases counts as newer than the release it follows, and a build with no version (`dev`) as older than all of them, as for updates.
- **What it cannot tell.** Where the version coming in cannot be read (an image the login node cannot run), it is launched, with a line in the run's log saying so. The first release with the setting is named in the workflow's check (`FIRST=`, the same as `FirstFolderPermissionsRelease` in `internal/updates/versions.go`, which a test holds them to), so the launch with no version in place is checked too.

The check is written once, by the setup job, to `.folder-permissions.sh` in the Work Directory, and the three places source it. `scripts/launch-folder-permissions-dryrun.sh` runs it over folders it makes, with no resource and no network.

## In a container

`deploy/app-go.def` packages the Linux app (the Go server, the interface, GUFI, tesseract and the search by meaning model) as one Apptainer image, for container-first sites and for the compute-node workflow. Each release publishes it to ghcr.io from that release's Linux app (`.github/workflows/container-go.yml`), tagged with the version, and `latest` for the newest Stable release:

```
apptainer pull studio.sif oras://ghcr.io/parallelworks/activate-studio:latest
```

To build one, unpack a release's `activate-studio-linux-x86_64.tar.gz` so that `.container/activate-studio` is its top folder, then from the repository root, on Linux with Apptainer 1.2 or later:

```
apptainer build studio.sif deploy/app-go.def
```

Run it with the knowledge base and a writable data folder bound in. The index, settings and credentials go in `index` under the data folder:

```
apptainer run --bind /path/to/folder:/kb --env KB_ROOT=/kb \
  --bind /path/to/data:/data --env DATA_DIR=/data \
  --env PORT=4080 studio.sif
```

`INDEX_ON_START=1` starts a full index once the server answers. `deploy/app.def` builds the Node version's image, which releases no longer publish.

The deploy workflow pulls a prebuilt image from a bucket when one is configured, so most deployments never build one.

## As a plain server

The README's quick start is the whole procedure. Values that differ per deployment go in a gitignored `.env` at the repository root, starting from `.env.example`. `pnpm start` reads the environment only, not that file, so load it first: `set -a; . ./.env; set +a`. `deploy/run_endpoint.sh`, which serves a clone as a platform session, reads `.env` itself, and runs the Node server. `KB_ROOT` is the folder to work over; without it the Studio uses `/data/knowledge-base` where that exists, and otherwise a sample folder beside the code. `PORT` defaults to 4080. New and changed files are picked up every `SWEEP_INTERVAL_SEC` seconds (300 by default; 0 turns it off).

## Settings and the environment

Most of what Settings changes takes its default from the environment: a value saved in Settings wins over the variable, and is kept in `settings.json` in `INDEX_BASE`, not in the repository. The variables below are the ones not covered elsewhere in this document; model endpoints are under [Models](#models).

| Variable | Meaning |
|---|---|
| `KB_LABEL` | the main library's name in the interface; unset, a name for the Studio's mode |
| `APP_NAME` | the product name in the header and the browser tab, default `Studio` |
| `APP_ICON` | an image shown beside it, an `https://` URL or a path on the resource. It is also the installed app's icon and the iPhone and iPad Home Screen icon, for which a square PNG of 512 pixels suits. Unset, the Studio's own mark. One that cannot be shown is named in Settings, General, Appearance |
| `APP_ICON_DARK` | the icon in dark mode; unset, `APP_ICON` |
| `APP_FAVICON` | the browser tab icon; unset, `APP_ICON` (`APP_ICON_DARK` in dark mode), then the mark |
| `THEME` | `dark` makes dark the default theme; otherwise light. Each person can choose Light, Dark or System in Settings, General, Appearance |
| `BANNER_TEXT`, `BANNER_COLOR` | a banner across the top of the page, such as a classification marking, and its background as `#rrggbb`, default `#24612e` |
| `STUDIO_SECTIONS` | the sections shown, separated by commas, from `chat`, `library`, `transfers`, `search`, `query`, `overview`, `history`, `workflows`, `agents`, `code` and `terminal`; unset, the Studio's default set |
| `STUDIO_WORKFLOWS` | the workflows offered as tiles on the Workflows tab, in order, separated by commas: account workflow names, `marketplace/<slug>` or `github.com/<owner>/<repo>[/path][@ref]` |
| `KB_STARTER_DIRS` | the folders made in an empty knowledge base, separated by commas; default `papers`, `software`, `datasets` and `reports`; set and empty, none |
| `SUGGESTED_PROMPTS` | the suggested questions on an empty chat, as a JSON array |
| `KB_MISSION` | the mission and context put into the assistant's system prompt. A single-user install (sign-in off, not deployed by the platform) has defaults for this and the suggested questions, written for one person's own files |
| `APP_USER_NAME` | the name the chat greets when sign-in is off |
| `CHAT_ENGINE` | what answers in Assistant: `auto` (the default), `pwcode` (piko) or `studio`. Settings, External access, **What answers in Assistant** sets it and the next three |
| `PWCODE_MODEL` | the model new piko chats start with; empty, piko's default |
| `PWCODE_PERMISSION_MODE` | what new piko chats may do without asking: `read-only`, `accept-edits`, `auto` or `plan`; empty, the Studio's default. Bypassing permissions cannot be set here |
| `CLAUDE_CODE_ACCOUNTS` | whether piko may use the model accounts it signs in with on this Studio (Settings, Accounts): `on`, `off` or `auto` (the default), which is on for a single-user install and off where people sign in or the platform deployed the Studio, except for someone whose piko already had accounts |
| `STUDIO_MCP_URL` | the one address piko sessions reach the Studio's MCP server at, for a server behind a container's port mapping or a proxy. Unset, the Studio's own addresses are tried |
| `HELP_FILE` | a markdown file shown as Help in place of `docs/HELP.md` ([Help content](#help-content)) |
| `HOST` | the address the server listens on, default `0.0.0.0`, every interface ([Deployment postures](#deployment-postures)) |
| `STUDIO_LOG_LEVEL` | the server's log level: `debug`, `info` (the default), `warn` or `error` |
| `STUDIO_LOG_FORMAT` | `text` for plain lines; by default JSON, one object a line. The server logs to standard error |
| `STUDIO_GUFI_THREADS` | the most threads (`-n`) a `gufi_query` run on this computer uses; default one per processor core, up to 16 |
| `STUDIO_GUFI_CONCURRENCY`, `STUDIO_GUFI_QUEUE`, `STUDIO_GUFI_TIMEOUT_MS` | the most GUFI runs at once on this computer, default 2; how many may wait beyond those before a request is refused, default 256; and a run's time limit in milliseconds, default 60000 |
| `GUFI_BIN` | the folder holding `gufi_query` and the other GUFI programs; unset, the Studio looks in `STUDIO_GUFI_PREFIX/bin`, a `gufi-install/bin` beside the code or the working folder, `PATH`, `/opt/gufi/bin`, `/usr/local/bin` and `~/usr/local/bin` |
| `STUDIO_INDEX_DIR` | where the index trees and the extraction cache are kept; default `INDEX_BASE` |
| `STUDIO_NODE` | `off` runs `studio-server` on its own, as every release does: it holds the index lock, does the index work and the first-run setup. Unset, it expects the old Node server (`server/`, which no release runs) behind it and leaves the index work to it. Set `STUDIO_NODE=off` wherever you start `studio-server` yourself |
| `STUDIO_PROJECT_ROOT` | the folder the server finds `web/dist` in, and the base of the default `INDEX_BASE` (`index/`); unset, the first folder at or above the binary or the working folder that holds both `web/` and `server/`, else the working folder |
| `STUDIO_WEB_DIST` | the built web app the server serves; default `STUDIO_PROJECT_ROOT/web/dist` |
| `STUDIO_OCCT_WASM` | the prepared occt-import-js module that draws STEP previews (`scripts/occt/build.sh`); unset, an `occt/` folder beside the binary or one up, then `server-go/occt/` in the checkout |
| `STUDIO_ORT_LIB` | the ONNX Runtime library for search by meaning; unset, one beside the binary or in `lib/` beside it or one up, then one from an earlier Studio's Python packages. The system's library path is never searched |
| `STUDIO_PDF_FONT_DIR` | a folder of `.ttf` files (Regular, Bold, Italic, BoldItalic) for PDFs the assistant writes, where the system's fonts are elsewhere |
| `APP_ACCENT` | the accent color: `none` (the default), `navy`, `teal`, `forest`, `burgundy`, `violet`, `slate` or `custom:#rrggbb` |
| `APP_SURFACE` | the background tone: `warm` (the default), `cool` or `neutral` |
| `BANNER_WHEN_EMBEDDED` | `1`: draw the banner also when the Studio is open inside the platform's session frame, which by default draws its own |
| `APP_USER_ID`, `APP_USERNAME` | the person's ID and user name when sign-in is off; default `user` for each |
| `CHAT_MAX_TOKENS` | the most tokens one model reply may ask for, default 8192 |
| `CHAT_MODEL_WINDOWS` | a JSON object from part of a model's name to its context window in tokens, used to size replies; default `{"qwen":57344,"gpt-oss":65536}`, which gives way to the size a model's endpoint reports; a value set here does not |
| `CHAT_TEMPLATE_KWARGS` | a JSON object from part of a model's name to the `chat_template_kwargs` sent with its requests; default `{"qwen":{"enable_thinking":false},"gpt-oss":{"reasoning_effort":"low"}}` |
| `STUDIO_STREAM_IDLE_MS` | how long, in milliseconds, a model's reply may send nothing before it is stopped; default 300000 |
| `DELEGATION_ENABLED` | `0` turns delegation off: the assistant's `delegate` and `task_status` tools and the agent fleet |
| `MCP_ENABLED` | `0` turns off MCP access to the Studio's tools (Settings, External access) |
| `SERVE_WORKFLOWS` | a JSON object from an engine name to the workflow, and its inputs, the assistant runs to serve a model; default `vllm` with `vllm-endpoint` and `ollama` with `ollama-endpoint` |
| `HPC_STATUS_URL`, `HPC_STATUS_WORKFLOW` | the Status Monitor's address, which the assistant reads for cluster status, and the workflow it runs to launch one, default `hpc_status` |
| `HISTORY_INTERVAL_SEC`, `HISTORY_KEEP` | the least time between two snapshots of the index's history, in seconds, default 86400 (a day); and how many snapshots are kept, default 30 |
| `GITHUB_TOKEN`, else `GH_TOKEN` | a token for GitHub's API when the Studio reads workflow repositories ([`WORKFLOWS.md`](WORKFLOWS.md)) |

Other settings take defaults from variables documented with their feature: [`REFERENCE-CHAT.md`](REFERENCE-CHAT.md), [`REFERENCE-ACCOUNTS.md`](REFERENCE-ACCOUNTS.md), [`REFERENCE-LIBRARY.md`](REFERENCE-LIBRARY.md), [`REFERENCE-APP.md`](REFERENCE-APP.md), [`LIBRARIES.md`](LIBRARIES.md) and [`DELEGATION.md`](DELEGATION.md).

### Readers for other file types

Indexing reads PDFs, Office and OpenDocument files, text and images. A reader for another format, or one to use in place of a built-in reader, is a command listed in `$INDEX_BASE/extractors.json`; `STUDIO_EXTRACTORS` names another file, and `studio-server extract --extractors FILE` takes precedence over both. There is no setting for it in the interface.

```json
{"extractors": [
  {"name": "dwg", "suffixes": [".dwg", ".dxf"], "command": ["/opt/tools/dwg2text", "--plain", "{path}"], "timeoutSeconds": 300}
]}
```

The contract: `{path}` in any argument is replaced by the file's absolute path, or the path is appended when no argument has it; no shell is involved. stdin is empty, the working directory is a scratch directory removed afterwards, and the environment is the Studio's plus `OMP_THREAD_LIMIT=1`. Exit status 0 with text on stdout is the file's text (UTF-8, invalid bytes replaced, `\r\n` read as `\n`, the usual length cap). Exit 0 with only whitespace means the file has no text; any other status is a failure, and in both cases nothing is cached, so the next pass tries again, and the start of stderr goes to the index log. The command and its process group are stopped after `timeoutSeconds` (120 when absent, at most 3600). Suffixes are matched without regard to case; the plain text formats cannot be taken over. A missing `extractors.json` is ignored; a broken one is logged and the pass goes on without it. A file named by `STUDIO_EXTRACTORS` or `--extractors` has to exist and parse, or the pass exits with status 2.

### Folders left out of the index

Indexing leaves out every folder whose name is a line of `$INDEX_BASE/skip-dirs.txt`, wherever it is. `gufi_dir2index` reads the file as its `--skip-file`, and the Studio's scans and its documents and text passes read the same file. A name is matched whole, as written; an empty file leaves nothing out. Where there is no file the Studio writes one listing `.git`, `node_modules`, `.venv`, `venv`, `__pycache__`, `dist`, `build`, `.cache`, `.pytest_cache`, `screenshots`, `.ipynb_checkpoints`, `.claude` and `.github`; then the folders file servers show snapshots in, each a copy of the files around it: `.snapshot` (NetApp over NFS, PowerScale), `~snapshot` (NetApp over SMB), `.zfs` (ZFS), `.snapshots` (Btrfs with snapper) and `#snapshot` (Synology); and last the Studio's own folder, `.activate-studio`. A file that lists exactly a default an earlier Studio wrote, in its order, is one no one edited, and is written again with today's default; any other file is left as it is.

`$INDEX_BASE/skip-types.txt`, beside it, lists file types, one a line, such as `.iso` or `.vmdk` (`iso` and `*.iso` mean the same; case does not matter). A file whose name ends in one keeps its name in the index, but its text and meaning are not read.

Both are the lists for all libraries: the main folder's index uses them, and **Settings**, **Indexing**, **Building**, **What is left out** edits them (`GET` and `PUT /api/index/skip`; on a Studio with sign-in, only those who manage the main library change them).

A library built on this computer has its own pair, `skip-dirs.txt` and `skip-types.txt` in its folder under `INDEX_BASE`, which is what its passes read. Each starts as a copy of the list for all, and follows it until someone changes it. What the Studio writes in a library's list it also keeps beside it, in `.skip-dirs.txt.seed` and `.skip-types.txt.seed`: while the list still reads as its seed, it is written again when the list for all changes. A list that differs from its seed is the library's own and is not written by the Studio. **Use the lists for all libraries** on the library's card makes it a following copy again. The Add a library forms that build here take more folders and types to leave out (`leaveOut: {dirs, types}`). `GET` and `PUT /api/libraries/<id>/skip` read and change a library's lists (`{dirs}`, `{types}`, or `{follow: true}`). A change applies at the next sync.

### Tools, skills, and agent files

The assistant's tool set is managed from Settings and from files.

- Built-in tools are part of the Go server (`server-go/internal/chat`; the catalog is `toolcatalog.json`). Settings lists each one with an on/off toggle; clicking a tool's name shows what it calls and its exact specification, which you can copy as a starting point for your own.
- Custom tools defined in Settings are saved with the settings (`INDEX_BASE/settings.json`). Each is a name, a description for the model, and a command; the command runs on the Studio server and its output returns to the conversation. On a Studio with sign-in only its administrators (`PW_USER` and `STUDIO_ADMINS`) save them, and the save keeps a digest of the list beside it (`customToolsApproved`). Attached MCP servers are HTTP(S) addresses only; the Studio starts no stdio MCP server from its settings.
- File-based extensions load from `INDEX_BASE/extensions/`, read again at most every five seconds. When that folder does not exist yet, the server fills it from the repository's `extensions-starter/` (two example tools, four skills, and agent instruction files, among them an inactive template, `agents/example.md`):
  - `tools/*.json`, each `{ "name", "description", "command" }`, behave like custom tools.
  - `skills/*.md` are instruction sets the assistant loads on demand through the `use_skill` tool.
  - `agents/default.md` is appended to the system prompt on every request, as the deployment's standing instructions.

  Starter files added in a later version are copied in at the next start, unless they were copied before: `.seeded.json` in that folder lists those, so a file you delete stays deleted. Where the server cannot read `.seeded.json`, nothing is copied and the file is not written over. Where it is empty or not JSON, it is set aside and written again listing every starter file, and none is copied.

Commands run as the server's account, in the server's environment without any variable whose name marks a secret (a word such as KEY, SECRET, TOKEN, PASSWORD or CREDENTIALS), so a tool that needs a credential reads it from a file of its own. `STUDIO_CUSTOM_TOOLS=0` turns custom tools and tool files off ([`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see) says what a tool can read). Treat tool and skill files as configuration with shell access, and keep the extensions folder outside version control.

A tool the assistant calls with arguments receives them as positional parameters (`"$@"`), not as text pasted onto the end of the command line. Quoting groups words; a semicolon, a pipe, backticks or `$(...)` in a model-written argument is passed to the command as data and never read by the shell. Write commands that expect `"$1"` and the rest.

### Help content

The in-app Help page renders `docs/HELP.md`: the text before the first heading is the Overview, each `##` heading is a page, and a `#` heading groups the pages after it in the rail. A deployment given another product name shows that name in place of the word Studio, except in "ACTIVATE Studio" and in code. `<!-- kbLabel -->` becomes a line naming the knowledge base, and the older `{appName}` and `{kbLabel}` placeholders are still filled in. `HELP_FILE` names a markdown file that replaces it entirely.

### The OpenAI-compatible endpoint

What `/v1` serves, and who may call it, is in [`REFERENCE-CHAT.md`](REFERENCE-CHAT.md#using-it-from-other-tools). Its defaults, which Settings, External access overrides:

| Variable | Meaning |
|---|---|
| `RAG_ADVERTISE_AGENT_MODEL` | `0`: `/v1/models` does not list `studio-agent` |
| `RAG_ADVERTISE_RAG_MODEL` | `1`: `/v1/models` lists `studio-rag` |
| `RAG_DEFAULT_MODEL` | the underlying model for the bare `studio-agent` and `studio-rag` |
| `RAG_TOP_K` | passages retrieved for each call, default 6, from 1 to 20 |
| `RAG_FAIL_OPEN` | `false`: a retrieval error fails the call; by default the call goes on without retrieval |
| `RAG_ENDPOINT_AUTOSTART` | `1`: register the endpoint with the platform as the Studio starts |
| `RAG_PROXY_ENABLED` | `0` turns the endpoint off, and `/v1` answers 403 |
| `RAG_ENDPOINT_NAME` | the name the endpoint is registered under; unset, the product name in lower case with `-rag` added, such as `studio-rag` |

A caller can send `X-RAG-Top-K` (1 to 20), `X-RAG-Tags` (labels, separated by commas) and `X-RAG-Off: 1` (no retrieval). With `X-RAG-Tags` the blocks come only from files that carry one of the labels, their own or a folder's. Where the labels cannot be read, that is a retrieval error.

### Deployment postures

The workflow form's **Deployment Posture** chooses how a Studio tells people apart:

| Posture | What it sets |
|---|---|
| Single user (the default) | nothing: no identity, and the deployment credential is the operator's own |
| Multi-user, shared credential | from **Platform Host**, `AUTH_JWKS_URL`, `AUTH_ISSUER=pw-session-proxy` and `AUTH_REQUIRED=1`; and `DISABLE_PERSONAL_KEYS=1`, so no person's own model key is used |
| Multi-user, personal keys allowed | the same, without `DISABLE_PERSONAL_KEYS` |
| Multi-user, personal keys required | the same, and `REQUIRE_PERSONAL_KEY=1`: [the strict posture](#sign-in) |

Without sign-in the server answers anyone who reaches its port, and what it does runs on the operator's credential. It listens on every interface (`HOST=0.0.0.0`) by default, so run it where only the operator can reach it, behind the platform's session proxy or a host firewall, or set `HOST=127.0.0.1` on a workstation.

## Sign-in

A Studio serves one person unless it is told how to tell people apart. Two ways, which can be used together:

- **Behind the ACTIVATE session proxy:** set `AUTH_JWKS_URL` to `https://<platform host>/api/platform/keys`. The proxy forwards a short-lived JWT naming the user with each request, in the `X-PW-User-Token` header. The deployment workflow's multi-user postures set it ([Deployment postures](#deployment-postures)).
- **Through an OpenID Connect provider:** ACTIVATE (a feature preview) or any provider with a discovery document, such as Keycloak, Entra ID or Okta. People sign in once and the Studio keeps a session for them. The releases and the deployment workflow run the Go server, which handles sign-in; the Node server a clone starts does not.

A request that carries a valid proxy JWT is that JWT's user; otherwise the sign-in session decides. Either way the Studio runs in shared mode: setup, the pw CLI's sign-in and other deployment-level controls are closed, and each person brings their own model and platform key under Settings, Accounts.

| Variable | Meaning |
|---|---|
| `AUTH_HEADER` | the header that carries the proxy's JWT, default `x-pw-user-token` |
| `AUTH_ISSUER`, `AUTH_AUDIENCE` | when set, the JWT's `iss` must be this, and its `aud` must hold this. The workflow's multi-user postures set `AUTH_ISSUER=pw-session-proxy` |
| `OIDC_ISSUER` | the provider's issuer; discovery is read from `<issuer>/.well-known/openid-configuration`. On ACTIVATE, `https://<platform host>/api/oidc` |
| `OIDC_CLIENT_ID` | the registered application's client ID |
| `OIDC_CLIENT_SECRET` | its secret; without one the Studio signs in as a public client, with PKCE alone |
| `OIDC_REDIRECT_URI` | the registered redirect URI, `https://<studio address>/api/auth/callback`; unset, it is built from each request's address |
| `OIDC_POST_LOGOUT_REDIRECT_URI` | where the provider sends the browser after sign-out; it must be registered with the provider |
| `OIDC_SCOPES` | default `openid profile email groups`; add `offline_access` for refresh tokens |
| `OIDC_USERNAME_CLAIM` | the claim shown as the username and used for conversation ownership (default `preferred_username`, then `email`, then `sub`) |
| `AUTH_ACCOUNT_CLAIM`, `AUTH_UID_CLAIM`, `AUTH_GID_CLAIM` | claims carrying a host account name and a numeric uid and gid, where the provider releases them (for example `uidNumber` and `gidNumber` from a directory). Recorded on the signed-in user for later use; nothing acts on them yet |
| `OIDC_END_SESSION` | `1`: sign-out also ends the provider's session (its `end_session_endpoint`). By default sign-out ends the Studio's session only |
| `OIDC_SESSION_MAX_AGE_SEC` | how long a sign-in lasts, default 43200 (12 hours) |
| `STUDIO_ADMINS` | who changes the main library and the Studio's settings, and installs its updates, on a Studio with sign-in, besides the deployment's owner (`PW_USER`): user names, ids, e-mail addresses or `group:NAME`, separated by commas or spaces. `group:NAME` is an ACTIVATE group of the Studio's organization (`group:ORGANIZATION/NAME` for another's), and through the session proxy it needs the person's own ACTIVATE sign-in or key in the Studio ([`ACCESS-CONTROL.md`](ACCESS-CONTROL.md)) |
| `STUDIO_FOLDER_PERMISSIONS` | `required`: the main library's index is to follow its folders' permissions ([`ACCESS-CONTROL.md`](ACCESS-CONTROL.md#the-main-librarys-index-with-its-folders-permissions)). Until an administrator turns it on, or off, on the page, the setting is not known: nothing of the main library's index is built or opened, and Settings says the launch asks for it. Set it wherever the setting is on and `INDEX_BASE` may start without its own disk or with another in its place (a volume mounted late, a container made again with a new volume, a disk replaced): without it, such a start cannot be told from another Studio and is off, open to everyone who signs in. Unset, nothing changes |
| `STUDIO_CONFIG_DIR` | the folder of the Studio account's config, where the second record of that setting is kept (`activate-studio/index-access/`). Else `$XDG_CONFIG_HOME`, else `~/.config`; a relative path is passed over. A Studio without that setting reads nothing here that can change it |
| `STUDIO_PERSON_LOGIN_SEC` | where the shared library follows its folders' permissions, the most age in seconds of a login a person's reading goes over, default 300, from 30 to 3600. A reading takes the groups the person had at that login, so a change of groups is read within this and 90 seconds more, over plain ssh and on cloud clusters. On an existing cluster connected by the ACTIVATE agent, readings run in the person's agent, which keeps the groups it started with, and this setting does nothing for a group change there: the agent has to be started again. Below 150, a next login that hangs is dropped at four fifths of its own age, which can come after the old one retires, so readings may wait a few seconds for a login. For tests, and for sites whose logins are slow |
| `STUDIO_CUSTOM_TOOLS` | `0`: custom tools are off. Settings hides them, the server refuses a change to them, and no tool, saved or from a tool file, is offered or run; saved ones are kept. On by default. A custom tool runs a command as the Studio's account, which reads everyone's chats and kept sign-ins ([`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see)), so a deployment holding CUI should set it unless it needs them |
| `STUDIO_PIKO_OFFER` | `off` (or `STUDIO_PIKO_SETUP=off`): the Studio offers no install of piko and runs no piko for endpoints. On by default only on a Studio of one person run as their own account, with a home folder of their own, outside a Docker or Podman container; never on a Studio people sign in to (`platform.PikoOff`) |
| `REQUIRE_PERSONAL_KEY` | `1`: chat, models and **Suggest labels…** refuse the administrator's endpoint and the model served beside the Studio, so each person uses their own sign-in or key; a person's own bucket library describes its images with theirs. `DISABLE_PERSONAL_KEYS=1` is its opposite, and wins when both are set |
| `CHAT_SHARED_HISTORY` | `1`: everyone signed in can open and read everyone's chats, under **All chats**. Off by default with sign-in, and an administrator's choice in Settings, General, AI features comes first. Answers can quote files from people's own libraries |
| `OIDC_REQUIRED` or `AUTH_REQUIRED` | `1`: API requests need a signed-in user, and a page load without one goes to sign-in. `/healthz`, the app's script, style and icon files, the brand image (`APP_ICON`, `APP_FAVICON`), and a mission worker's token on `/api/mcp` stay open |

**The strict posture** is `AUTH_REQUIRED=1` and `REQUIRE_PERSONAL_KEY=1`: every request is a signed-in person's, and each person's chat runs on their own credential. The deployment workflow's **Multi-user, personal keys required** sets both and takes the platform host from the form. With it, name the administrators in `STUDIO_ADMINS`, list the bucket endpoints below, and give the Studio a fixed address. Where it holds CUI, also set `STUDIO_CUSTOM_TOOLS=0` unless it needs custom tools. The form's **Sign-in and Sharing** group sets the first two as **Administrators** and **Bucket Endpoints**, `CHAT_SHARED_HISTORY=1` as **Shared Chat History**, `STUDIO_CUSTOM_TOOLS=0` as **Custom tools** turned off, `STUDIO_FOLDER_PERMISSIONS=required` as **Folder Permissions Required** ([Folder permissions](#folder-permissions)), and sign-in through ACTIVATE as below; **Public Studio URL**, under App & Bundle, is the fixed address. Who can see what is in [`MULTI-USER.md`](MULTI-USER.md#what-administrators-set-and-see).

The username from the provider is not assumed to be an account on any host. ACTIVATE releases `sub`, `name`, `preferred_username`, `email` and `groups`, and no uid or gid; its username can differ from a person's login on a cluster. Name `AUTH_ACCOUNT_CLAIM` only for a provider whose claim is the host account.

The provider's tokens stay on the server and identify the person; they are never used to call the platform or a model. Running workflows, sessions and platform models as the person still needs their own platform key under Settings, Accounts. Sessions are kept across restarts, encrypted, in `INDEX_BASE/oidc-sessions.enc`; the key is `INDEX_BASE/.oidc-session-key`, written 0600, and deleting it ends every sign-in. Signing in again does not ask for a password while the provider's own session lasts. With `offline_access`, the Studio refreshes the provider's tokens as they expire, and a person the provider no longer admits is signed out within the access token's lifetime (an hour on ACTIVATE).

### The Studio's own addresses

A Studio without sign-in answers only at its own addresses. A request at another address, or from a page at one, is refused (403) before any route: a page load gets a short page that says so and what to set, with nothing else from the Studio in it, and an API call or a socket gets the same in JSON. Each refused address is logged once. Its own addresses are:

- `localhost`, names under `.localhost`, and an IP address the browser connected to;
- this computer's name as the system gives it, lowercased, and its first label (`node12` for `node12.cluster.example.org`); a name ending in `.local` is not one;
- the Studio's address, the first of: `STUDIO_SELF_URL`; `PW_ENDPOINT_URL`, which `pw endpoints run` gives the command it starts and a scheduler's job passes into the container; the first https address in `endpoint.log` in the folder the payload is in, which the workflow's endpoint writes on a login node; the first https address in `INDEX_BASE/self-url`, which the workflow writes for a container on a login node, since the container cannot see `endpoint.log`. The files are read again when they change, so a relaunched endpoint's address replaces the one before it.

`/healthz` and `/api/version` answer at any address. A Studio with sign-in is not checked this way. Where people reach the Studio by another name, such as a proxy's or a DNS name for the computer, set `STUDIO_SELF_URL` to that address (`https://studio.example.org`) and start it again.

A Studio the workflow started (`STUDIO_CLUSTER_PROVIDER` is set, or `.bundle` is beside the payload), or one in a container (Apptainer sets `APPTAINER_CONTAINER` in every container it starts), only logs for now, whether it knows its address or not, so that no deployment is shut out by a proxy that sends other headers than expected: it answers what it would refuse. It may know no address yet because an older workflow gave it none, its endpoint has not written one yet, or the endpoint failed. It logs each way it is reached, once each and at most 20: which of `Host` and `X-Forwarded-Host` is its own and the name of one that is not, what kind of `Origin` the request has (never its value), where its address comes from, and whether the request passes or would be refused. Nothing else of the request is logged. Even so it refuses a change or a socket the browser marks as sent from another site (`Sec-Fetch-Site` cross-site or same-site), which its own pages never send, and for a request it would refuse, the terminal and piko's limit keep the rules they had before this check: a terminal opens only at localhost, an IP address or through a proxy that names the host, and piko's limit changes only from a page at localhost or an IP address.

### ACTIVATE buckets on a Studio people sign in to

Each person can add their own ACTIVATE buckets as libraries, with nothing to set per person (Preview; [`LIBRARIES.md`](LIBRARIES.md#activate-buckets)). It is on when:

- the gateway is the platform's (`PW_GATEWAY_URL` or `OPENAI_BASE_URL`, such as `https://platform.example.com/api/openai/v1`), a Government platform the same as a commercial one;
- the `pw` CLI is on the host (`PW_CLI` names another);
- GUFI has `gufi_trace2index`, which the packages ship.

Each person signs in to ACTIVATE under Settings, Accounts (the device code, or an API key of their own) and then chooses their buckets in **Add a library**. Without one the menu says so; the deployment's credential is never used for it, with or without `REQUIRE_PERSONAL_KEY=1`. A person who keeps their sign-in has their buckets listed on schedule while they are away; one who does not has them listed when they open the Studio.

| Variable | Meaning |
|---|---|
| `AWS_USE_FIPS_ENDPOINT` | `false`: ask the regular S3 endpoints. By default FIPS endpoints are asked in GovCloud and in the US and Canada regions, as the pw CLI asks them |
| `AWS_ENDPOINT_URL_S3`, `AWS_ENDPOINT_URL` | an address every S3 bucket is asked at, such as one VPC endpoint. One that is not an address is an error in the log as the Studio starts, and AWS buckets are not read until it is corrected |
| `STUDIO_BUCKET_ENDPOINTS` | the only hosts, separated by commas, that people may choose as a bucket's endpoint, such as `bucket.vpce-0example.s3.us-gov-west-1.vpce.amazonaws.com` or `s3.storage.example.com:9443`. A host is taken at the port it is listed with, 443 where none is given. Without the list nobody chooses one. Where sign-in is off, the store's own private endpoints (S3 VPC endpoints, Google Private Service Connect) are taken besides |
| `STUDIO_SELF_URL` | the Studio's own address (`http://studio.example.com`); without sign-in the Studio answers only at its own addresses ([The Studio's own addresses](#the-studios-own-addresses)). Set it, or `OIDC_REDIRECT_URI`, where the Studio is served over plain http through a proxy that rewrites `Host` and sets no `X-Forwarded-Host`: without it a download or picture of a file in an ACTIVATE bucket looks like another site's there and is refused (403), and so is adding, changing or rebuilding a library if the proxy drops the page's `X-Studio-Request` header |
| `HTTPS_PROXY`, `NO_PROXY` | as for the Studio's other outbound requests; the pw CLI is run with them too. Put the stores' hosts in `NO_PROXY` (`.amazonaws.com`) if they are reached without it |
| `SSL_CERT_FILE` | a bundle with the network's own certificate authority, for the Studio and the pw CLI |

The host asks the platform and the store itself, so both have to be reachable from it: directly, through the proxy, or through a VPC endpoint. When one cannot be, the person is told so and the Studio's log says why. The pw CLI is run without the host's own cloud credentials (`AWS_*`, `GOOGLE_*`, `AZURE_*`, `CLOUDSDK_*`, and instance metadata on AWS). The indexes are in `INDEX_BASE/users`, about what the same number of files would take.

### Links that last

Copy link makes addresses that start with the Studio's own, so they stop working when it changes. The address is the first of these that applies:

1. `STUDIO_SELF_URL`, where it is https and not loopback (the deployment form's **Public Studio URL**).
2. `OIDC_REDIRECT_URI` without `/api/auth/callback`.
3. The address the page is open at.

Set the first to the Studio's fixed subdomain (`pw subdomains reserve <label>` gives one), or launch again under the same session name, which keeps the subdomain. The link log in `INDEX_BASE/link-log`, one file a month, has who made and opened links and when, with the ID of the item and no path; keep it with the audit logs, since nothing removes it. `INDEX_BASE/links.json` maps an ID to its path and is as sensitive as a file listing. See [`REFERENCE-LIBRARY.md`](REFERENCE-LIBRARY.md#links-to-items).

### Registering the Studio with ACTIVATE

An organization administrator registers the application once; this changes platform settings and is not done by the Studio.

1. Pick the Studio's address. The application is registered for one exact redirect URI, so the address has to be fixed: reserve a subdomain (`pw subdomains reserve <label>`) and serve the Studio's session on it, giving `https://<label>.<sessions domain>`. Links to items (Copy link) start with this address, so they last as long as it does; a Studio without its own sign-in keeps its links over a relaunch under the same session name, whose subdomain is the same.
2. Turn on the *OIDC Applications* preview in your account settings, open Organization, Settings, Applications, and add a **web** application with redirect URI `https://<label>.<sessions domain>/api/auth/callback` and post-logout redirect URI `https://<label>.<sessions domain>/`. Allow the scopes `openid`, `profile`, `email` and `groups`, and `offline_access` if sessions should refresh. Create a client secret; it is shown once. The same through the API:

   ```bash
   pw api -X POST organizations/<org>/oidc/apps --input - <<'EOF'
   {"name": "Studio", "kind": "web", "consent": "none", "subjectType": "username",
    "scopes": ["openid", "profile", "email", "groups", "offline_access"],
    "redirectUris": ["https://<label>.<sessions domain>/api/auth/callback"],
    "postLogoutRedirectUris": ["https://<label>.<sessions domain>/"]}
   EOF
   pw api -X POST organizations/<org>/oidc/apps/<clientId>/secrets
   ```

   `subjectType` `username` makes `sub` name the user, as the session proxy's JWT does, so a person keeps the same conversations and keys whichever way they arrive; check the subject the footer's identity panel shows after the first sign-in. **Allowed groups** restricts who may sign in, and **Require two-step verification** admits only sessions that completed it.
3. In the deployment form, give **Public Studio URL** (`https://<label>.<sessions domain>`), **Platform Host** under Models, and **ACTIVATE Sign-in Client ID** and **Client Secret** under **Sign-in and Sharing**; the form sets the rest. Started another way, set:

   ```
   OIDC_ISSUER=https://<platform host>/api/oidc
   OIDC_CLIENT_ID=<clientId>
   OIDC_CLIENT_SECRET=<secret>
   OIDC_REDIRECT_URI=https://<label>.<sessions domain>/api/auth/callback
   OIDC_POST_LOGOUT_REDIRECT_URI=https://<label>.<sessions domain>/
   OIDC_SCOPES="openid profile email groups offline_access"
   ```

4. Open the Studio **in its own tab**, at `https://<label>.<sessions domain>/`. Sign-in does not complete inside the platform's embedded session view; there the footer's **Sign in** opens a new tab.

## Models

The chat works with any OpenAI-compatible endpoint that serves `/models` and streaming `/chat/completions`, with tool calling for the assistant's tools.

- **Anywhere:** set `OPENAI_BASE_URL` to the endpoint's `/v1` address and `OPENAI_API_KEY` to its key. OpenAI, vLLM, the llama.cpp server, and Ollama all work.
- **A site's AI portal:** add it per person under Settings, Accounts, OpenAI-compatible endpoint, with its base URL (usually ending in `/v1`) and key. **Advanced** there takes a portal that wants the key in another header, extra headers, a query string, or typed model names when it does not serve `/models`; **Test** says whether the chosen model calls tools.
- **On ACTIVATE:** with a signed-in pw CLI on the host, nothing needs setting; the Studio uses the CLI's credential for the platform's AI gateway, and every model the account can reach appears in the model list. Otherwise set `PW_API_KEY`. The CLI's current context is used (`PW_CONTEXT` names another); on a single-user install, Settings, Accounts lists the contexts, picks one, and signs the CLI in to another platform with its device code. Models the organization shares are listed too, and each chat bills the allocation chosen beside such a model; `PW_ALLOCATION` names the one chosen first, and the one the Studio's own calls bill, which can use those models only with it.
- **Image descriptions:** `ADE_VISION_MODEL` names a vision model, which makes images findable by what they show.
