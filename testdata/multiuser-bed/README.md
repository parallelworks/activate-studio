# The multi-user bed

A Studio with sign-in, served from a Linux build, where several people are signed in at once, each with pw on their own machine and on the machine the Studio runs on. Each machine is put in a sign-in state (signed in, not signed in, a sign-in that expired, signed in after pw code's daemon started), and the Studio's address is served behind TLS of different kinds. `scenarios.py` then does what each person would through the Studio's HTTP API and checks that it works or that the person is shown the plain message for that failure. A raw stream error, a hang or nothing at all fails the check. `walk.mjs` does the same in WebKit and Chromium for the chat and the status panel, and presses Stop midway through a piko turn: the turn ends, says so, and no answer of it comes later.

Nothing here reaches a real ACTIVATE platform. Its keys, certificates and sign-in tokens are made for each run and removed with it.

## Running it

```sh
testdata/multiuser-bed/run.sh v1.215                  # a release's Linux build, downloaded and checked
testdata/multiuser-bed/run.sh path/to/activate-studio # an unpacked build
SERVER=studio-server testdata/multiuser-bed/run.sh v1.215   # that build with a server built from this tree
SERVER=studio-server WEB=web/dist testdata/multiuser-bed/run.sh v1.215   # and the web build from this tree
SERVER=studio-server WEB=web/dist REMOTE=remote testdata/multiuser-bed/run.sh v1.215   # and the helpers a build on another machine runs
SET=fast testdata/multiuser-bed/run.sh v1.215         # the scenarios pull requests run
testdata/multiuser-bed/run.sh v1.215 tools-paste      # some scenarios only (setup always runs)
WALK=1 PLAYWRIGHT_DIR=dir testdata/multiuser-bed/run.sh v1.215   # and the browser walk
```

It needs Docker, Go (to build the stand-in), Python 3, OpenSSL and, for a release, `gh`. It uses the images `ubuntu:24.04` (built into `studio-mubed:1`) and `rockylinux:8`, pulled if missing (`PULL=never` to refuse). The walk needs Node and a folder whose `node_modules` holds Playwright with its WebKit and Chromium; the repository does not depend on it, and `walk-deps` holds the version CI installs (`pnpm install --frozen-lockfile` in a copy of it outside the workspace). The Studio listens on 127.0.0.1:7945 (`PORT`). The containers, network and volume are named `mubed-*` (`BED`) and removed afterwards unless `KEEP=1`; `BED=mubed testdata/multiuser-bed/run.sh --down` removes a kept bed. The scenarios take about a minute and a half, the walk about three more. The exit status is 0 only when no check failed.

To build a server for `SERVER`: `cd server-go && CGO_ENABLED=0 go build -trimpath -o /tmp/studio-server ./cmd/studio-server`. For `REMOTE`: `cd server-go && CGO_ENABLED=0 go build -trimpath -o /tmp/remote/linux-amd64/ ./cmd/studio-remote ./cmd/studio-write`.

## What is in it

Three hosts on a Docker network of their own:

| Host | Image | Accounts | What it is |
|---|---|---|---|
| teamcluster | ubuntu:24.04 | olivia, ada (sudo), bob (tcsh), cy, dan, eve, fay, gus | where the Studio runs as olivia; shared with everyone |
| ada-box | ubuntu:24.04 | ada (sudo), bob (tcsh) | ada's own machine, OpenSSL 3; as bob-box, bob's |
| oldbox | rockylinux:8 | cy | cy's own machine: curl 7.61 and OpenSSL 1.1.1, no sudo |

The Studio runs with `AUTH_REQUIRED=1` and `REQUIRE_PERSONAL_KEY=1`: each person signs in with a token the run mints and keeps a personal key, and pw code runs as them. In front of it, as on the platform, are a session proxy (`/me/session/olivia/studio`, which takes a person's platform key or sign-in) and a TLS front at `https://studio.bed:8443`, signed by the run's CA, which every host trusts.

The stand-ins are in `server-go/internal/pwstand` (`server-go/cmd/pw-stand`):

- *The platform* holds the keys, the machines and who each is shared with. It answers who a key is, their organization and their groups, and serves the model API, the Code page's machine list (a machine is connected while pw there is signed in as its owner) and the relay to a machine's pw code daemon.
- *pw on a machine* is `pw auth` (`whoami`, `token --print`, `--with-api-key`, `logout`), `pw ssh` and `pw code` (`daemon start|stop|status|proxy`, `mcp add|get|remove|list`). It keeps its sign-in in `~/.config/pw/credentials`, as pw does.
- *pw code's daemon* serves its socket as pw code's does: sessions, their events over WebSocket, turns, interrupts and MCP servers (http and stdio). A message sent while a turn runs is the next turn, and text steered into a running turn is read at its next step, or at once with Send now. A message that says `take 20s` waits that long for its model, so a turn can be steered while it runs. Each message of the person's in a session's history has a `messageId`, as pw code's has. `~/.pw-code-lacks` makes it an older pw code's, without what it names: `direction-now` (Send now answers 404) and `turn-started` (a running session's detail does not say when its turn began, so piko's page queues what is typed in place of steering it). Its remote permission ceiling is accept-edits, pw code's own, unless `~/.pw-remote-ceiling` names another. A session holds the sign-in the machine had when it started or when the daemon loaded it. A daemon started again loads its sessions not live.

What pw 7.141.1 says in each sign-in state was captured from the real CLI and daemon, and the stand-in says it byte for byte; `daemon_test.go` holds the texts. With no sign-in, pw code retries ten times, about three minutes in all, with `Connection interrupted (executing request: Post "/api/openai/v1/chat/completions": unsupported protocol scheme "")`, then ends the turn with `stream error: …`. With an expired one it says `authentication expired or invalid (run /auth to sign in again): API error 401 …`. The bed waits 2% of pw code's retry time (`RETRY_SCALE`), or pw code's own time for a person whose `~/.pw-retry-scale` says 1.

The session proxy waits as long as the Studio takes, unless `/run/bed/proxy-wait` holds a number of seconds: past it the proxy gives up and answers 503 with nothing of the Studio's, as the platform's proxy does in front of a Studio slow to answer.

The TLS front has four modes, which a scenario switches by writing `/run/bed/tls-mode`:

| Mode | The Studio's address | From oldbox (curl 7.61, OpenSSL 1.1.1k) |
|---|---|---|
| normal | TLS 1.2 and 1.3 | works |
| modern | TLS 1.3 only | works: OpenSSL 1.1.1 speaks TLS 1.3 |
| mtls12 | asks for a client certificate, TLS 1.2 at most | `curl: (35) error:14094410:SSL routines:ssl3_read_bytes:sslv3 alert handshake failure` |
| mtls | asks for a client certificate, TLS 1.3 offered | `curl: (56) OpenSSL SSL_read: error:1409445C:SSL routines:ssl3_read_bytes:tlsv13 alert certificate required` |

## What it checks

Each scenario runs as the people it names, after `setup` (keys, MCP access, everyone signed in). `fast` marks the ones pull requests run.

| Scenario | Fast | What happens |
|---|---|---|
| setup | yes | each person keeps a key; olivia turns MCP access on; pw signed in everywhere |
| chat-signed | yes | ada (bash) and bob (tcsh) start a pw code chat on teamcluster and are answered, as themselves |
| chat-unsigned | yes | cy's pw is not signed in: she is told so plainly, and within 25 s at pw code's own retry pace |
| chat-expired | yes | cy's sign-in expired: she is told it expired or was revoked, never to run /auth |
| chat-late-signin | yes | dan's daemon loads his session while pw is signed out, and he signs in after: the same chat is told to run `pw code daemon stop`, a new chat works at once, and after the stop the first chat works |
| chat-after-stop | yes | the turn after `pw code daemon stop`, in the same chat and a new one |
| chat-reopen | yes | ada reopens a chat with a new Studio sign-in and goes on; bob cannot open or send to it |
| chat-continue-elsewhere | yes | ada continues a session from ada-box; bob cannot; cy's unsigned oldbox is offered nothing, with why |
| chat-start-mode | yes | eve's new chats on teamcluster, with no mode picked, start in accept-edits under pw code's ceiling there (accept-edits), and in auto once `~/.pw-remote-ceiling` says bypass-permissions, which a chat starts in only when picked; with Settings at read-only one starts read-only, and a pick wins over it |
| tools-paste | yes | the paste command on each host and login shell, each TLS mode from oldbox and ada-box, and with pw signed out and expired |
| tools-setup | yes | Set up for me on ada-box, and on oldbox signed out, and behind a client-certificate proxy where the tools cannot come over pw ssh either; nothing used sudo |
| tools-call | yes | a Studio tool called from a chat on teamcluster, from a session on ada-box, and from oldbox behind a client-certificate proxy |
| tools-relay | yes | the Studio's address behind a client-certificate proxy, so neither cy on oldbox nor bob on bob-box (tcsh, with an old curl first on the PATH) reaches it: Set up for me adds the tools over a pw ssh the Studio holds, in a folder only they can read; a session there continued in a chat calls a Studio tool, and again once every pw ssh to the machine is killed; the old curl is never used, and taking the tools off ends the relay there |
| tools-old-curl | yes | bob (tcsh) with an old curl (a stand-in for an Anaconda curl on OpenSSL 1.0.2 that fails every handshake) first on the PATH from his `.cshrc`: the paste adds the tools and a Studio tool answers through the shim his own pw code daemon runs, with /usr/bin/curl; behind a client-certificate proxy both name /usr/bin/curl, its TLS library and the curl passed over |
| libraries | no | everyone finds the shared library's file; ada's My library, with search by meaning from what the Studio's package holds and nothing downloaded (the workflow blocks every host it does not list), which only she finds; a folder shared with bob, found by him and not eve, then taken back |
| activate-groups | yes | fay administers the Studio through `group:studio-admins` of its organization; gus, in another organization's group of that name, does not, and neither does gus or ada with fay's key kept as their own. The share names of teamcluster mark research as an ACTIVATE group of ada's and bob's, offer teamcluster's own field as a plain group, and list ada's field and survey as not available, with why. ada shares a folder with research: bob reads it, eve does not, and ada takes it back after leaving the group. Names that are a number, an option or two lines are refused |
| activate-group-left | no | fay is taken out of the group on the platform and no longer administers the Studio within two and a half minutes |
| make-folder | yes | a folder to index under root's `/lab/projects` on teamcluster: for ada (sudo without a password) the check says it is made with sudo, owned by her, makes nothing, and refuses until she confirms; then it is hers, mode 700, and sudo ran only `mkdir -p`, `chown` and `chmod 700` of it, and the library is built. For cy (no sudo) one plain line says her account cannot write there, and sudo is asked once, not at each check. A part one or two letters off (`/lab/projcets`) is offered as the folder it likely is, for cy and bob (tcsh). With `CLUSTER_PROVIDER=aws` the form knows teamcluster is a cloud cluster |
| loose-parent | yes | a folder of cy's under `/lake` on teamcluster, which every account can write without the sticky bit, as storage attached to a cloud cluster often is: the check passes with no warning of the folder above and nothing that says to use home, and the folder can be My library; one every account can write itself is still warned of. The library is built, its card says nothing of who else can change it, and a file is written in it as her. Once bob moves her folder away and puts one of his in its place, nothing is written in either |
| cluster-gone | yes | dan's pw code sessions and folders under home are deleted, as destroying a cloud cluster does (run with `CLUSTER_PROVIDER=aws` to make teamcluster one): My library, built by file names, has a card that says its folder and its index are gone; the Code page names, in one line, the sessions the Studio opened that teamcluster no longer has, the two chats' among them; the folder picker says the chats' folder is gone and a folder never made does not exist; the next message in one chat starts a new session with its earlier messages and says why, and the Code page then names the other chat's session but not that one. With teamcluster a cloud cluster, each line adds that home there is deleted when the cluster is destroyed |
| extdb-remote | yes | with the GUFI common external database preview off, olivia (bash) and bob (tcsh) build libraries on teamcluster in the Studio's format; on, olivia's Write now (with a tcsh login) converts hers there, as her, from what its index holds; bob's rebuild and a new library of each are written in GUFI's format; off again, their rebuilds stay in it. Each is found by its words once, with shards beside its db.db files and none of the Studio's tables, and nothing used sudo |
| extdb-connected | yes | ada (bash) and bob (tcsh) each make an index on teamcluster with GUFI's own tools in its common external database format alone (gufi_dir2index, then each folder's text in `ext_assets` and `ext_bm25` in an `ext_ur.db` beside its db.db, with no `words` or `gvec`) and connect it over pw ssh: the connection test says its text is in GUFI's external databases, a search by a word finds each file once and the Query page's text condition reads the shards, and no GUFI command either answer traced names the Studio's tables or meets a missing table |
| extdb-connected-large | no | as extdb-connected, with a `gufi_query` given as the GUFI bin directory that takes 70 s over a count of the whole index, as a large index does: the connection test passes after its minute and says the top three levels keep their text in GUFI's external databases and that the count goes on (a warning, Still counting); the library is listed as being counted with its text known, found by each word once and by the Query page's text condition while it is counted, and once the count in the background ends it is listed with its folders and files and searched from its shards alone |
| extdb-local | yes | the main library, on the Studio's own machine (a signed-in Studio builds no other library of its folders): indexed in the Studio's format, then with the preview on, Write now (an index job of kind extdb) writes its shards and drops `words` (and `gchunks`, `gvec`, `gvecmodel` where it has vectors) from every db.db; a search by each word finds each file once and the Query page's text condition reads the shards, with no GUFI command naming the Studio's tables; an index job of one folder after a new file rewrites that folder's shards alone and drops its tables again; with the preview off another change is written the same way. Its depth is set to search by meaning, so where the Studio has an embedding model a search by meaning is checked too |
| delete-behind-proxy | yes | ada, who administers nothing, deletes a file in the shared library through the session proxy, which waits 0.3 s for an answer, beside 200,000 files whose re-index takes longer: the answer comes once the file is gone, the re-index runs after it as a job and finishes, a second delete of the file is a 404 (done), and a bulk delete answers at once |
| new-studio | yes | a second Studio on teamcluster with empty folders lets everyone who signs in change the shared library: ada reads the line that says so and makes a folder; once olivia leaves it to adding only, that stands at the next start |
| attach-my-library | yes | ada's chat attachment goes into her My library under `uploads/chat`, owned by her, listed, downloaded and removed by her, and not readable by eve; eve, who has no My library, is refused with how to add one |
| main-library-write | yes | ada, who administers nothing, deletes two zip files in the shared library and adds an item to a markdown file there, and bob makes a new file; a visitor deletes nothing; the Studio's log names each of them with the action and the path, and History's comparison of two snapshots lists who did what; once olivia leaves the library to adding only, ada's delete is refused with the reason and her new file still goes in |
| library-links | yes | links of the shared library to a file in it, and to a file and a folder elsewhere: everyone opens the first and no one the others until olivia names that folder under Settings, and search, the index and the list of links not opened follow |
| updates | yes | Settings, Updates: olivia, who runs the Studio, is shown the version running and that it cannot be updated from here because it runs in a container; ada and bob, who administer nothing, are shown the version, that olivia and the other administrators install updates, and who they are signed in as, and their check, install and rollback are refused |
| together | yes | ada, bob, cy and dan send at once: each is answered as themselves, each session ran as its person, in a home only they can open |

A check that main does not pass yet carries a mark naming the work that makes it pass: it is reported XFAIL while it fails and XPASS, which fails the run, once it passes, so the change that fixes it removes the mark. The walk reports its checks the same way. A check that waited for a library to be ready says what its card last showed and the Studio's last warnings of a build.

## In CI

`.github/workflows/multiuser-bed.yml` runs the fast scenarios on pull requests that change the server's pw code, chat, auth, platform, remote, libraries, user libraries, GUFI external database or remote helper code, the stand-ins, the bed, or the web code that shows these states, against the latest release's Linux build with the server, web app and remote helpers built from the pull request. Every night it runs all of them on main. It is not a required check.

## What it cannot do

Signing in to ACTIVATE itself (the browser sign-in and `pw auth`'s device code) is not modelled: a machine's sign-in here is a key or a token the run writes. Neither are the platform's own Code page, its machine agent, or a real TLS-inspecting proxy; the TLS front stands for a proxy that asks for a client certificate. Those need a real platform.
