# The libraries bed

A Studio with sign-in, served from a Linux build, on a cluster where ten people log in, each with their own account. A stand-in for the platform holds their keys, the cluster names and who each cluster is shared with, as ACTIVATE does. `matrix.py` adds libraries as each of them through the Studio's HTTP API and checks each result or message. `walk.mjs` adds one through the Add a library dialog in WebKit and Chromium.

It is the gate before a Preview becomes Stable (docs/UPDATES.md, "Publishing a Preview release"), and any change to how the Studio reaches a cluster can be run through it first.

## Running it

```sh
testdata/libraries-bed/run.sh v1.209.1                 # a release's Linux build, downloaded and checked
testdata/libraries-bed/run.sh path/to/activate-studio  # an unpacked build
SERVER=studio-server testdata/libraries-bed/run.sh v1.209.1   # that build with a server built from this tree
WALK=1 PLAYWRIGHT_DIR=dir testdata/libraries-bed/run.sh v1.209.1   # and the browser walk
testdata/libraries-bed/run.sh v1.209.1 shells refused  # some phases only (setup always runs)
```

It needs Docker, Go (to build the stand-in), Python 3 and, for a release, `gh`. The walk needs Node and a folder whose `node_modules` holds Playwright with its WebKit and Chromium; the repository does not depend on it. The Studio listens on 127.0.0.1:7790 (`PORT`), and the container is `studio-libbed` (`BED`), removed afterwards unless `KEEP=1`. A run takes about five minutes. The exit status is 0 only when every check passed.

To build a server for `SERVER`: `cd server-go && CGO_ENABLED=0 go build -trimpath -o /tmp/studio-server ./cmd/studio-server`.

## What is in it

The cluster is named `teamcluster` and belongs to olivia, who runs the Studio. Each account's home has its own files, marked with the account's name (`BOB-ONLY-2002`), so a reply that holds another person's file is found.

| Account | Login shell | On the platform |
|---|---|---|
| olivia | bash | owns teamcluster and gpu-b; an administrator of the Studio |
| bob | tcsh | teamcluster and gpu-b shared with him |
| cy | csh | teamcluster shared |
| dot | zsh | teamcluster shared |
| fay | sh (dash) | teamcluster shared |
| gil | bash, with a `.bashrc` that prints | teamcluster shared |
| hal | tcsh, with a `.tcshrc` that prints | teamcluster shared |
| eve | bash | nothing shared; owns eve-box |
| ivy | bash | teamcluster shared, but the platform refuses her key |
| quinn | bash | teamcluster shared; her login runs only gufi_query |

The stand-in (`server-go/cmd/pw-stand`, `server-go/internal/pwstand`) answers as `pw` does. `pw ssh NAME` finds a bare name only among the key's own clusters, and `pw://OWNER/NAME` only when the owner shared it. Anything else gets `[ERROR] Cluster not found`, and a refused key gets the CLI's "Authentication has expired" line. A session runs through the account's own login shell, as that account (a root broker logs each key's account in as its own user), with `SSH_CLIENT` set so the shell reads its rc files as sshd would. Its log records, for each call, the key, the name given, the cluster it resolved to, and the account and home the session ran as.

## What it checks

`matrix.py` runs its phases in this order:

- *setup:* each person keeps a platform key; olivia turns MCP access on so the chat's tools can be called without a model.
- *matrix:* olivia, bob, eve and someone signed out, each by `teamcluster` and `pw://olivia/teamcluster`. They go through the check, folder list, count, connect check, build, Check again, connecting an existing index, search across their libraries, the chat's `list_libraries` and `search_kb`, and Remove. Owner and sharee succeed, eve gets the exact "not shared" message at every step, and the signed-out person gets 401 or 403 with no call to pw.
- *shells:* the same flow for each login shell.
- *queryonly:* quinn's check says her login runs only gufi_query, and she connects her index read only and searches it.
- *refused:* ivy is told at every step to sign in with ACTIVATE, never to run pw auth.
- *shared:* olivia shares a folder of her library with bob. He adds it and finds its files and none outside it, while eve is offered and finds nothing.
- *sharedcluster:* bob's cluster list names olivia's gpu-b in full, and he reaches it by that name. Bob by its bare name, and eve by either name, get the exact message.

In every phase, every session must have run as the person who asked, on the cluster named, in their own home, and no reply may hold another person's marker.
