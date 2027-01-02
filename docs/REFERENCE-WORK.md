# Reference: Code, Agents, Workflows and the terminal

## Code

The Code page shows the person's piko sessions as piko on the web does. It is in the menu once the person signs in with ACTIVATE under **Settings**, **Accounts**, and can be shown or hidden in Setup's **Sidebar**. It lists sessions on the platform's machines with the person's own sign-in or key, never the Studio's account. On a Studio of one with the pw CLI signed in, it lists this computer's own sessions.

### What the page is built from

The Code page itself (`web/src/code/`) is built from the packages piko on the web uses:

- `@parallelworks/piko` for what is listed, started and changed (`createPwCodeApi`, `useSessionList`, `useSessionActions`, `useStartLocation`, `useStartSession`, `useStartPermissionMode`, `useModelPicker`, `usePathCompletion`, `useWorktreeChoice`);
- `@parallelworks/ui/ai` for how it is drawn (`ConversationSidebar`, `ChatStage`, `ChatInput`, `PermissionPicker`, `ApprovalBlock`, `RenameDialog`).

Its client calls the platform's paths, which the page's fetch moves under `/api/code-page` (`server-go/internal/codesessions/page.go`). That prefix keeps the chat-limited `/api/code/*` routes as they are.

### The page's routes under /api/code-page

Every route there goes to the platform with the person's own credential (`viewerKey`: their ACTIVATE sign-in or key where people sign in, never the deployment's), or to this computer's piko where the Code page lists it, and answers 409 with no credential:

- `GET /sessions`: the platform's `/api/code/sessions`, or this computer's sessions as one machine of kind `local`;
- `GET /machines/{m}/directories?path&filter`, `POST /machines/{m}/sessions`, and `GET /machines/{m}/claude-code/models` and `/accounts`;
- `GET /openai/models`: the platform's `/api/openai/v1/models`, for the model picker;
- `GET /where`: `{local, codeUrl, signIn}`. `signIn` is true when the platform is there but the person has no credential of their own, and the page then shows "Sign in with ACTIVATE to use this", linking to Settings, Accounts.

A session's own routes are only those piko on the web's list and menu use (`pwcode.PageRoute`, `server-go/internal/pwcode/pageroutes.go`): `GET` the session, `GET /worktree`, `GET /pull-requests`, `POST /rename`, `POST` and `DELETE /archive`, `POST` and `DELETE /pin`, `PUT` and `DELETE /group`, `POST /stop`, `POST /fork`, `DELETE` the session (with `removeWorktree`), `POST /worktree/leave` and `POST /approvals/{approval}`. Anything else, such as messages, shell, clear, settings, goal or attach, answers 404 before the platform is asked: talking to a session is done in a chat.

A new session keeps only the fields the platform takes (workspace, which must be absolute, model, effort, allocation, `claudeAccount`, `permissionMode`, prompt). Its permission mode, and the mode a plan's answer moves a session to, are held to the machine's remote ceiling as the platform lists it for the person: accept edits when none is named, read-only when the listing cannot be read or names a mode the Studio does not rank.

A request another site's page sends (a cross-site `Sec-Fetch-Site`, or an `Origin` that is not the Studio's) that changes anything answers 403. Starting, deleting, archiving, stopping, forking and leaving a worktree are logged with the person's name.

### This computer on a shared Studio

Where the Code page lists this computer for a signed-in person on a shared Studio, it lists and changes only the sessions the Studio started for them (others answer 404), and starting, forking and listing folders answer 403, since the Studio's account runs every session there.

### The list

Sessions are grouped: what needs the person, pinned, their own groups, then active and inactive, and archived last. A row shows **in a chat** (a link that opens that chat) or **delegated** where the Studio uses it, and **Delegated** filters to delegated work. A row's **⋯** menu has **Open**, **Continue in Assistant**, **Open in ACTIVATE**, **Rename**, **Pin**, **Fork**, **Stop**, **Archive** or **Restore**, **Move to group**, **Leave worktree** and **Delete**. Archiving or deleting a session in a worktree asks what to do with the worktree.

**New session**, **Open in ACTIVATE** and **How sessions appear** are at the right of the header. A session run in a terminal is listed once `/rc` is run in it, or when it was started with `pw code --remote`.

The list comes over the Studio's own feed of it, `GET /api/code-page/feed` (see [What an open page reads](REFERENCE-LIBRARY.md#what-an-open-page-reads)), while the tab shows; without the feed the package reads it every 5 seconds. The menu's Code entry counts the sessions that wait on the person (an approval, a question or a plan, archived ones left out), from the notices (`GET /api/notices`), which carry the listing, as piko on the web's menu does. **Notices** lists them too.

The start's choices (machine, mode, effort, model, model account), the person's groups and the groups folded are kept in this browser (`studio.code.*`), where piko on the web keeps them in the person's ACTIVATE account.

### Starting a session

The machine the Studio runs piko on, marked **(this Studio)**, is first and is the default until another is picked. In the folder box a path is typed, Tab opens a folder and Enter uses it. The first message may have images and may start with `/goal` or `/plan`. While it starts other sessions can be opened; a session that does not start puts the message back in its box with the reason. On the Studio's own machine a session always has the Studio's tools; on another machine it has them where piko there has this Studio added, which a mark beside the machine shows.

Opening a session from the list, the shortlist or what waits on the person continues it in Assistant, through `POST /api/chat/pwcode/continue` with the same confirm. A session started from the page is the person's own, so it continues with `confirmed: true` and opens without a second question.

### Reading sessions and answering approvals

`GET /api/code-sessions` reads the platform's `GET /api/code/sessions` as the viewer, with the credential the run pane uses, and answers `{machines, sessions, codeUrl}`. Each session has its machine's name, a title (its name, the name given from its first message, or that message without what the Studio added to it), its status, archived and pinned flags, the number of approvals waiting, and `url`, its page at `/code/<machine id>/<session id>` on the platform.

`GET /api/code-sessions/item?machine=&id=` reads `GET /api/code/machines/<machine>/sessions/<id>` and answers:

- the session and its latest 400 history items, without thinking and turn markers, a tool result cut to 1,500 characters and other text to 20,000, and `earlier`, the number left out;
- `approvals`, what the session waits on, each `{id, kind, tool, command, reason, agent}` with the command cut to 600 characters.

A 403, or a 404 for the list, means the platform's agents preview is off for the user, and says so.

`POST /api/code-sessions/approve` with `{machine, id, approval, allowed}` answers one confirm:

- on this host's daemon at `POST /v1/sessions/<id>/approvals/<approval>`;
- through the platform at `POST /api/code/machines/<machine>/sessions/<id>/approvals/<approval>` as the viewer, where the machine's daemon decides whether it takes an answer from there (a 403 says to answer where the session runs).

A denial carries "Denied from the Studio's Code page." for the agent to read. The answer never carries `allowDir` or `allowRules`, so nothing standing is granted. An approval already answered or gone answers 409.

### Machine icons

The Code page's machine icons are the platform's: `GET /api/code-page/icon?path=` (`server-go/internal/codesessions/pageicon.go`) passes on `/assets/images/icons/{compute,os}/<name>.{png,svg}` and `/api/blobs/<id>` from the platform, fetched with no credential, images of at most 1 MB only, kept six hours. `web/src/code/machineIcon.ts` picks one as piko on the web does.

### The machine the Studio runs piko on

The machine the Studio runs piko on for the person is marked `studioHome: true` in each listing the pages read: the new chat's `GET /api/chat/pwcode/start` (machine `studio`), a chat's machine record, and the Code page's `GET /api/code-page/sessions`.

- With sign-in, it is the platform's machine for the home cluster (`STUDIO_HOME_CLUSTER`, matched by name and owner; `server-go/internal/codesessions/studiohome.go`), moved first.
- Without sign-in, it is the machine whose piko daemon is this computer's (by the daemon's id, or by hostname where the listing has none; nothing is marked when that daemon does not answer).

The marked machine carries `runsAs`, the signed-in viewer's username (absent when there is none). The pages name it `<name> (this Studio)` in the machine menu and on the chip, and say in the tooltip that piko there runs as the person, naming `runsAs` and never the machine's `owner` (the home cluster's owner is the Studio's operator). They list it first and start on it when nothing else was picked (`web/src/code/studioMachine.ts`). With sign-in on and no home cluster known, the Code page's listing has an entry `studio` with status `unreachable` and `error` saying so, shown first and disabled.

### Bridges to a cluster's piko daemon

The bridges to a cluster's piko daemon (`server-go/internal/pwcode/bridge.go`) keep one `pw ssh <site> pw code daemon proxy --ensure` per viewer and machine. `pw code daemon proxy` exits when its daemon stops, so a kept bridge whose process has exited is replaced before a request is written. A request that fails on a kept bridge is sent once more on a fresh one only where it cannot have reached a daemon: its write failed, or it is a GET or HEAD and no byte of an answer came. Any other failure, such as a POST that went out and got no answer, is not sent again.

### The Studio's tools in a piko session

A piko chat's session lists the Studio's tools through its `studio` MCP server (`/api/mcp` with the chat's token).

- A person's chat also gets `delegate`, `agent_sites`, `agent_sessions`, `agent_status` and `task_status`, where the Studio would (delegation on, and the platform or this host as a site). `delegate` starts the delegated session through the same path as the Studio's call and runs without asking. The others only read: `agent_sessions` and `agent_status` reach a cluster's piko with `pw code daemon proxy`, without `--ensure`, so they start no daemon.
- The two actions near the tools that read, launching a Status Monitor (`launch_status_monitor`) and starting piko on a site (`start_agent_daemon`), are held for the user's approval in the Studio's chat (`server-go/internal/chat/heldtools.go`), and no piko chat gets them.
- `pw_help` runs only `pw help` with a topic.
- A standing agent's session (a `fleet:<id>` grant) gets none of them, and no chat gets the tools that start, steer, approve or stop another session.
- Beyond the built-in tools, a session lists what the Studio is offered: the deployment's own tools, `use_skill` and the attached MCP servers' tools, less those turned off. `use_skill` only reads, and the others ask first.

`initialize` answers with `instructions`: which tool to use when, for the tools that caller is listed and no others (a chat's session, a person's own, or another MCP client), under 2 KB, since piko's model client keeps no more. `server-go/internal/chat/studioguide.go` holds the text for it and for the chat prompt (`pwcodePrompt`), so the two say the same. piko (through v7.139) does not give its model a server's instructions; it has the tools' descriptions.

### The tools through the platform's session proxy

A person's own piko session on another machine reaches the same tools through the platform's session proxy: an HTTP MCP server in piko's user scope at the Studio's address on the platform (`https://<platform>/me/session/<owner>/<name>/api/mcp`) with `Authorization: Bearer <ACTIVATE API key>`. The proxy accepts a key with the platform scope, drops it, and passes the signed token naming the person (`X-PW-User-Token`), which the Studio verifies.

A request to `/api/mcp` is given the tools of a piko chat of that person's when sign-in is on, its user came from the proxy's token, it has no bearer of its own, and it carries no `Origin` or `Sec-Fetch-Site` (a browser page is never such a client). MCP access off refuses it as any other. It runs as the person with no conversation: the main library unless a call names another of theirs, and their own ACTIVATE credential. Without that credential it gets none of the platform's tools and not `show_in_viewer` (whose workflow view reads the workflow with the caller's key), so the Studio's account is never used. `save_chat_to_library` is left out. Any other request keeps the read-only tools.

`GET /api/mcp/bridge` is the chat's setup card (`web/src/components/StudioToolsSetup.tsx`): `{available, why, url, command, keyHole, keyPage, tools, ownKey, platformTools, seen}`.

- `url` is built from the proxy's `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Forwarded-Prefix`, or `STUDIO_SELF_URL` where the Studio cannot tell, and is refused when a command could not carry it as is.
- `keyPage` is `<platform>/settings/keys`.
- `seen` is `{at, method, client}` for the person's last call since the Studio started, or null.

It is available only to a person the proxy identifies, with MCP access on.

### The tools relay

The tools relay (`server-go/internal/chat/toolsrelay.go`) carries the same tools to a machine that reaches no address of the Studio's. It is used for a Studio with sign-in off (the desktop app) and a viewer signed in by OIDC, always; for one the session proxy identifies, where the machine's HTTPS probe fails. The machine opens no connection to the person's computer, so there is no command to run there and no key to make.

The Studio holds one `pw ssh --platform-host <the Studio's host> <site> sh -c <script> studio-relay relay:<id> <run>` per viewer and machine, with the viewer's own credential in `PW_API_KEY` and no `PW_CONTEXT`, so the pw CLI's current context is never used. It is refused where the Studio has no platform, the viewer no credential, or the credential is a key made on another platform. With sign-in off the viewer is `local` and the credential is the one the Studio's other platform work uses.

The Studio's host in `--platform-host`, in every pw command the Studio runs, is `platform.CLIHost` of its platform's address: for an `https` platform its host with its port (none for 443), which every pw the Studio takes (from v8.3.0) reaches as given; for one that is not `https`, its host name alone. A piko daemon the Studio starts (`platform.DaemonTarget`) leaves the flag out for a platform that is not `https`, and takes the server of the context it names.

A pw command the Studio runs with no key of the person's takes a sign-in from pw's contexts on this computer, and with `--platform-host` pw sends that sign-in to the Studio's platform. So such a command also names a context of that platform's (`platform.NoKeyContext`): one whose server is the Studio's host and port, compared as hosts are (lower case, no trailing dot, `:443` the same as none), else one whose API key that platform issued (`platform.KeyHost`, the host a `pwt_` key names before its first dot, read from the credentials file only and never shown). A sign-in by code keeps a token, not such a key, and is taken only under the Studio's own name. Where pw has contexts and none is the platform's, the command is not run, and the answer (409) names both platforms and how to go on: `pw auth` with the Studio's host, Sign in with ACTIVATE, or, for one platform under two names, `PW_GATEWAY_URL` set to the other. It is the same for `pw ssh` to a machine (`platform.PlatformFlags`, `remote.Pool`, the Studio's terminal), the sites' and the library workflow's pw commands, and the start of a piko daemon on this computer, except where `PW_API_KEY` in the Studio's environment reaches pw. Where pw has no context at all there is nothing to send, and every command runs as before, so a person not signed in yet, or with an endpoint only, still gets a daemon and the sign-in that goes through it. A command with no sign-in at all (a Studio several people use, or after Stop using the pw CLI) names the host alone, as before. `pw upgrade` (`internal/pikoinstall`) is not changed: it still runs with pw's current context.

On a machine, the contexts are read between markers of the Studio's own, the second with pw's exit status (`contextsScript`), so a line a login file prints is not taken for pw's answer. pw prints nothing and ends with 0 where it has none. Where pw there could not list them (it ended with another status, is not on the PATH, or printed something else), nothing is started there. A daemon running there is used where it is on the Studio's platform, as where its contexts are all elsewhere, and otherwise the answer says `pw on <machine> did not list its sign-ins: <why>. Run pw context ls there to see why.`

How messages pass:

- The script keeps `~/.local/state/studio-mcp/<host>-<cksum of the address>` (mode 0700) with a FIFO `in` (0600). The entry's shim, whose address is `relay:<id>`, writes a message to `q.<n>` there and `<n>` to the FIFO, and reads the answer from `a.<n>` when its own FIFO `w.<n>` says so.
- The Studio answers each message as the viewer (`relayGrant`), at most 8 at once for a machine and 15 minutes each.
- A message under way when the pw ssh drops is answered over the next one, if that opens within about two minutes; the script sends it again by its id, and the Studio runs an id once. Past that, or once the Studio restarted, it is answered with an error that it may have run.
- With no relay the shim waits 15 s for an `initialize` and 40 s for anything else, then uses its third argument, the Studio's HTTPS address, where one is given.

How the connection is kept:

- The Studio pings every 20 s, takes the relay as dropped after 70 s of nothing, and opens it again after 1 s, growing to 15 minutes; a chat's message opens it at once.
- At most 8 are held for a viewer and 64 in all. One whose viewer has not used the Studio for 24 hours is closed, and a machine used in the last 7 days has its relay opened at the viewer's first request after a start.
- The script ends 90 s after the Studio's last ping.
- Before a message to a relayed session on such a machine, the Studio asks piko there, over pw ssh, how the session's server stands and reconnects it where it failed while the relay was down.

The entry is `studio-relay` (tools `mcp__studio-relay__*`) where the Studio is reached only so, and `studio` otherwise. `GET /api/mcp/bridge` then has `relay: true` with no `url`, `command` or `paste`; a machine's `relay` and `relayDown` say its tools come so and why the connection is down; setup answers `relay`. Where the tools go over the relay and it is not open, a tool call there says the Studio is closed or its connection dropped, and to open the Studio (`whyNoRelay`, `mcpsetup.go`).

### Adding the Studio to piko on a machine

The Studio also adds itself to piko on the person's machine (`server-go/internal/chat/mcpsetup.go`). `POST /api/mcp/bridge/setup {conversationId | machineId, replace, check}` runs for the viewer's own relayed chat or one of their machines as the platform lists it to them (`/api/code/sessions`). It uses `pw ssh` as the viewer and their own platform credential (the remote pool, as remote libraries are reached), never the Studio's account. It reaches a machine of kind `cloud` or `instance` owned by them, `existing`, or their own user workspace (kind and id `workspace`, owner the viewer); a `local` computer is not reached. A user workspace that is not running answers 409: "Your user workspace is not running. Start it, then add the tools."

In the Studio, setup is offered as **Add the Studio's tools to** the machine, ticked, on the first session or chat started there, as the same question when a session there is continued, and as **Add**, **Check** and **Remove** at the end of the Code page's machine menu.

#### Which site pw ssh is given

The workspace's site is the word `workspace`, which pw ssh takes for the key's own user's workspace (`pw://<owner>/workspace` would name a cluster). Any other site is `pw://<owner>/<name>`, since pw ssh finds no cluster by a bare name. For an `existing` cluster the owner is the listing's `owner`, else the `user` (or the owner in `uri`) of the one cluster of that name and type `existing` in the viewer's own `GET /api/clusters`, asked with their key, else the viewer. Two or more of that name are refused with each site named. A failed pw ssh says the site tried.

#### What setup does on the machine

On the machine it finds pw and curl. Where the tools go over HTTPS it requires `pw auth whoami` to be the viewer: where whoami fails it answers 409 with the sign-in message (`pwcode.SignInMessageThen`, expired or not as whoami said), and another user answers 409 naming them. A relay needs neither curl nor pw's sign-in there. It then runs the reach probe; where the machine does not reach the Studio over HTTPS, the tools go over the relay, and only when the relay cannot open either does it answer 409 with both reasons, before writing anything (`mcpsetup.go` `bridgeInstall`).

It reads `pw code mcp get --scope user studio` and writes `pw code mcp add --scope user --force studio -- sh -c <shim> studio-mcp <url> <pw>`. No API key is made: the platform creates keys only from a browser session. An entry whose URL is another Studio's is replaced only with `replace`; this Studio's, or one added by hand with its URL, is kept.

It then sends one `tools/list` through the shim and answers `{done, changed, replaced, already, tools, worked, why, live}`, or `{ask, current, why}` before replacing. Where the machine lists `sessionMCPAttach`, a chat's live session is also given the server through the platform (`POST /api/code/machines/{machine}/sessions/{id}/mcp` with `platformAuth`), and `live` is `now`; otherwise `next`. A machine set up for this Studio is not opened again unless `check`.

#### The shim

The shim is a stdio MCP server that reads one JSON-RPC message a line and posts it to the Studio's endpoint through the session proxy with `pw auth token --print`. The token is fetched every four minutes and again on a 401, and written to a mode 0600 file curl reads with `-H @file`, never on a command line. A connection is given 30 s (`--connect-timeout`).

A request the Studio refused is answered with a JSON-RPC error that says why. With no HTTP answer (curl's `000`), the reason comes from curl's exit code and its `curl: (N)` line:

- 5: a proxy it cannot resolve; 6: DNS; 7: refused or no route; 28: a timeout; 52 and 56: a connection closed;
- 56 with a message naming SSL, TLS or an alert, and the TLS codes: a machine that cannot open a secure connection, with the likely causes (its curl and OpenSSL too old for the host's TLS, a certificate it does not trust, or a host that asks for a client certificate; `tlsWhy`) and `openssl s_client -connect <host>:<port>`.

Each ends `The curl used: <path>, <TLS library>`, with `; <path>, first on the PATH, was passed over` or `, as there is no /usr/bin/curl`, from the shell function `cw` (`curlUsedSh`); the reach check's `why` ends the same (`curlUsed`). With an HTTP answer, the reason comes from the status: 401 and 403 the sign-in (an empty token saying pw there is not signed in), 404 nothing at the address, 502 to 504 no Studio behind ACTIVATE. The same line goes to stderr, which piko logs. The machine must reach the address the Studio is opened at over HTTPS, as a browser does.

#### The one-line command

`GET /api/mcp/bridge` also gives `paste`, one line for the person to paste in a terminal there, with no key. It pipes `pw auth token --print` into `curl -H @-` (so the token is never on a command line) to fetch `GET /api/mcp/bridge/setup.sh?machine=<id>` through the session proxy into a temporary file, and runs it, the same `pw code mcp add ... -- sh -c <shim> studio-mcp <url> "$(command -v pw)"`. The line pastes into csh and tcsh as into bash or zsh. That route answers only a request through the session proxy and never a page of another site.

This is the way for a computer that connected itself to ACTIVATE (kind `local`), which pw ssh does not reach. A Studio on the person's own computer cannot give such a computer the tools; one opened through ACTIVATE shows the line beside the machine with **Copy**, and a chat's card has it too. Where curl is missing, **No curl there? Use an ACTIVATE API key** gives steps with a key.

What fails first is said on stderr in a line beginning `studio:` (`bridgeFetchScript`, words in `server-go/internal/chat/mcpwhy.go`):

- no token: pw missing or not signed in, with `pw auth <platform host>`;
- curl missing (exit 127);
- a TLS exit (35, 51, 53, 54, 56, 58, 59, 60, 64, 66, 77, 80, 82, 83, 90, 91);
- 401 or 403: ACTIVATE refused the sign-in;
- 409: the Studio's own reason, such as MCP access being off, which `setup.sh` answers as plain text.

Any curl failure but 127 adds `Used <path>, <TLS library>` (the fifth word of `curl -V`'s first line), then `, no /usr/bin/curl` or `, not <path> first on the PATH` where that applies. The script it fetches says the same of pw or curl missing.

#### Which curl is used

Each script the Studio runs on a machine (the paste, `setup.sh`, the shim, the reach probe and the look at the machine) uses `/usr/bin/curl` where it is there and executable, else `curl` on the PATH (`pickCurl` in `server-go/internal/chat/mcpwhy.go`). A curl earlier on a login's PATH, such as an old Anaconda curl on OpenSSL 1.0.2 set in `.cshrc`, which piko's daemon started over pw ssh also inherits, can fail a TLS handshake the system's curl completes.

#### Whether the machine reaches this Studio

`POST /api/mcp/bridge/reach {machineId, fresh}` (`server-go/internal/chat/mcpreach.go`) runs `curl -sS -o /dev/null --connect-timeout 8 --max-time 15 -w %{http_code}` on the machine against the Studio's MCP address, over pw ssh as the viewer with no credential. It answers `{ok, exit, status, why, checkedAt}`, the probe printing `@@reach <exit> <status> <curl's line>` and `@@curl <path>|<TLS library>|<first curl on the PATH>`. Any HTTP status but 404 and 5xx is `ok` (the session proxy's 401 included). It is kept per viewer, machine and address, ten minutes when `ok` and two when not, and `fresh` asks again; the offer (`bridgeOfferT.reach`) carries what is kept.

#### Read-only tools without asking

Setup and `check` also add the read-only tools to `permissions.allow` in the machine's piko user settings (`server-go/internal/chat/mcpallow.go`): `chatReadTools` by name, of those the person is listed. piko has no command for this, so an awk script edits `code.json` on the machine, under pw's lock where `flock` is there. The file's text is not sent to the Studio, and a file it does not follow is left as it is (`allowWhy`). The answer has `allows`, `allowed` (how many rules were new) and `allowWhy`, and an offer has `allows`.

piko sets saved rules aside on a turn from a remote origin, so these tools run without asking in turns typed on the machine, and a turn sent from a chat or piko on the web asks (and in read-only or plan mode does not run them). A project with its own `.mcp.json` needs the Studio added there too.

#### Removing, choices and the machine list

- `POST /api/mcp/bridge/remove {conversationId | machineId}` takes the rules and this Studio's entry back, as the owner, leaves the rest, and records the machine as declined; another Studio's entry is refused (409).
- `POST /api/mcp/bridge/prefs {machineId, add | forget}` records the choice, or forgets the machine.
- `GET /api/mcp/bridge/machines` gives `{state: set | declined | offer | command | unavailable, machine, machineId, why, available, attach, chosen, held, command, uncommand}` for each of the viewer's machines (the Code page's marks; `web/src/code/machineTools.tsx`). `command` is a machine pw ssh does not reach, with the same one line as `paste`, whose URL carries `?machine=<id>`. An `initialize` at that URL, as that person, records the machine as set up for them, and a session of theirs just started there as having the tools.

#### Setup at a session's start

A start on another machine can carry the person's choice, as `studioTools` in the Code page's create and `pwcodeTools` in a chat's first message; neither is sent on to the platform. The choice is kept (`add`, or `declined`), and with `add` the Studio runs the setup before the platform's create, for at most 45 s (`bridgeAtStart`). A start whose setup fails goes on without the tools, with the reason in the link's `toolsError`. A 409, or another Studio's entry, is kept as `held` and not tried again at a start.

Where a machine lists `sessionMCPAttach` the tools are attached to the session, and where it lists `sessionMCPCreate` (asked for of ACTIVATE) they go with the create request, as `mcpServers: [{name, url, platformAuth}]` and `allowedTools`, sent again without them on a 422. The continue route's confirm answer for a relayed session carries the same as `studioTools`; `GET /api/mcp/bridge?conversation=<id>` adds it as `setup`.

#### Where the choices are kept

What the Studio knows of each person's machines is kept in `INDEX_BASE/studio-tools-machines.json` (mode 0600): the Studio URL set up there, and whether they declined it. Where the file is there but cannot be read (its permissions, another owner, a disk error, or a file that is not JSON), the tools are added on no machine, a session started there says why, and **Add**, **Remove** and a choice are refused, so nothing is written over it. **Notices** tells administrators which file and why. It is read again at the next try (`bridgePrefStore`, `mcpsetup.go`).

#### An account several people share

What people sharing one Linux account on a machine can reach is not separated, as with any entry in that account's piko: they share its entry and the Studio's connection to it, so a session of anyone's there can use the tools of whoever set them up last.

### Whether piko on a cluster is signed in

Whether piko on a cluster is signed in to ACTIVATE (`server-go/internal/pwcode/signin.go`, `server-go/internal/chat/pwcodesignin.go`) is asked over the same `pw ssh` as the viewer: `pw auth whoami 2>&1; echo @@studio-whoami $?`, which reads no secret.

- Exit 0 is `signed_in` with the user; "no context configured" is `signed_out`; "Authentication has expired" is `expired`; no marker (pw ssh did not get there) or anything else is `unknown`, which blocks nothing.
- Answers are kept per viewer key and cluster: ten minutes signed in, one minute signed out or expired, thirty seconds unknown.
- Only machines reached as a cluster are asked (the Studio's own under sign-in, and kinds `existing`, `cloud` and `instance`); a computer connected by its own piko is signed in by being connected.

`GET /api/chat/pwcode/start`, `GET /api/code-page/sessions` and the Code page listing add `signIn {state, machine, machineId, user, host, label, message, detail, checkedAt}` to each connected cluster machine that answered within four seconds.

A message to a machine whose kept answer blocks is not sent once a fresh look agrees (a kept answer is always asked again first, so a sign-in made at the terminal is found by sending again): the stream's `error` carries `kind: pwcode` and `signIn`.

A turn whose `notice` or `error` says `unsupported protocol scheme ""`, `authentication expired or invalid`, a 401 or 403, or that no models are available is stopped once (piko would retry for about three minutes). It emits `pwcode_signin {conversationId, signIn}`, keeps the answer, and stores `signIn.message` as the reply with what piko said in its reasoning. A turn cancelled where the Studio did not stop it (`stream error: context canceled`, from Stop in the session's own view or a closed session) is stored as `Stopped.` unless the kept answer blocks.

`GET /api/chat/pwcode/signin` lists what is kept for the viewer, the Studio's own machine first. `POST /api/chat/pwcode/signin/check {machine, conversation}` asks afresh (`machine` a listing id, `studio` for the Studio's own) and, once signed in, posts `/v1/sessions/{id}/reauthenticate` for that chat's session on the Studio's own machine, which has the daemon read its own credential store again. The message and its steps are `pwcode.SignInMessage` (with `SignInMessageThen` for places with no buttons, and `DeviceOfferLabel`), the one place they are written.

### Signing piko in from the Studio

Signing piko in from the Studio is in `server-go/internal/pwcode/devicesignin.go`, with routes in `server-go/internal/chat/pwcodedevice.go`. `POST /api/chat/pwcode/signin/device {machine}` runs `pw ssh [--platform-host H] <cluster> pw auth --device <platform host>` with the viewer's own key (`PW_API_KEY` of the pw ssh process only), in its own process group. With no terminal the CLI prints the address and code on stderr, read with `platform.ParseDevicePrompt`; the route answers once they are printed (or after 25 seconds) with `{state, machine, url, code, startedAt, expiresAt}`.

- States: `starting`, `waiting`, `done` (with `user`), `expired`, `canceled`, `failed` (with `message`).
- One runs per viewer key and cluster; a second start while one is live answers that one.
- `GET /api/chat/pwcode/signin/device?machine=` answers its state (`none` when there is none), which the page polls every two seconds, and `POST .../device/cancel {machine}` ends it with SIGTERM to the recorded process group.
- The Studio ends a code nobody approved after `DeviceExpiry` (fifteen minutes); the CLI's own expiry says `expired` too.

When the CLI exits 0 the Studio asks `pw auth whoami` there afresh, and counts it `done` only when the user is the viewer's ACTIVATE username (another account's approval is `failed`, and says so). The kept answer is then `signed_in`, and each session of the viewer's daemon there that `GET /v1/sessions` lists as not closed is posted `/v1/sessions/{id}/reauthenticate` with an empty body, which has it read the credential store again.

The routes refuse other sites (`Sec-Fetch-Site`) and a viewer without an ACTIVATE sign-in of their own. No credential of the Studio's, and none of the viewer's beyond the key that opens the pw ssh, reaches the machine; the CLI there saves its own OAuth sign-in (`~/.config/pw/credentials`, mode 0600). No sign-in has an expiry the Studio can read without the secret: `pw auth whoami` and `pw context list` give none, an API key's expiry is held by the platform, and a token's is inside the token.

### What answers a conversation

What answers a conversation is kept on it (`engine`: `pwcode`, `studio`, or an outside harness's id, `ursa`), set by the engine that answers each message and by `PUT /api/chat/conversations/{id}/engine {engine}`, which answers 409 while a reply is being written. A conversation from before reads it from its last reply (`pwc-`/`pwh-` ids, or a model named `piko`, `pw code` in a chat from before the rename, are piko's). `GET /api/chat/conversations/{id}` includes it.

`GET /api/chat/engine?conversation=&last=` judges that conversation by the rule its next message is sent by (a relayed chat by the relay, any other by this Studio's own piko). It answers `default` (what a new chat starts with), `current` (the conversation's, else `last`, the browser's last choice, else `default`), `answered`, `pwcode`, `reason` and `toolsDown`. A message's `engine` overrides; `newChatEngine` (the last choice) applies only to a conversation nothing has answered. The web client sends no `engine` (a switch is the PUT), only `newChatEngine`.

On a Studio of one, the last choice is also kept on the Studio, in `chat-engine.json` in INDEX_BASE (`server-go/internal/chat/pwcodeenginekept.go`), so a new chat in another window starts with it: `PUT /api/chat/engine {engine}` (from the Studio's own pages only; 400 for an engine it does not know, 409 for one not offered here) and a switch of a conversation's engine set it, and it stands in for `last`. A Studio shared with others keeps none and answers that PUT `{"kept": false}`.

#### When piko is not for the person

Where the conversation's engine (or, for a new one, the last choice or the deployment's setting) is piko but piko is not for this person here, `current` is `studio` and `default` is `studio` for them. That is so with no ACTIVATE sign-in of their own, `STUDIO_HOME_CLUSTER` unset, piko not set up, a Studio of one without ACTIVATE, or no relay for a relayed chat.

A message that names no engine is then answered by the Studio, the stream sends `engine_fallback {conversationId, note}`, and a `note-engine-` message after the stored reply says why (its links carry `note=engine`); the conversation is then kept as `studio`. A message whose `engine` is `pwcode`, a switch to piko, and a piko chat whose piko is only down or failing still get the error.

Whether piko is offered is kept a minute per person and dropped when their ACTIVATE credential changes or the Studio's own access does. A model note an earlier build stored in its long form is read in the short one, with `modelFrom` filled from it.

For a relayed chat `GET /api/chat/pwcode/{id}` answers `tools: {relay, machineHas}` (the platform does not pass a session's MCP state on), and `POST /api/chat/pwcode/{id}/new-session` starts a session on that machine and folder through the platform, in the old session's mode, and links the chat to it with nothing seen, so its next message carries the conversation.

### Messages that did not reach piko

A message of the person's that did not reach piko is kept in the conversation with `unsent: true`. A copy sent again later names it with `sentAgainAs`. `POST /api/chat/conversations/{id}/messages/{message}/dismiss`, for the conversation's owner, puts such a message away (`dismissed: true`), and the session view's Not sent card no longer offers it (`web/src/pwcode/session/NotSent.tsx`). The message stays in the conversation. The route answers 409 for a message that was sent and 404 for one the conversation does not hold. The card's Retry for a message with files posts it to `POST /api/chat/stream` with its `attachment_ids` at the conversation's open end, as the chat sends a message with files (`web/src/pwcode/session/resendUnsent.ts`).

### The model a piko chat runs on

A piko chat's session runs on the model the person chose last or, without one, on `pwcodeModel` (Settings, External access), else on piko's own default. The Studio keeps that model for each person, with the allocation that bills it, in `pwcode-models.json` in INDEX_BASE (`server-go/internal/chat/pwcodelast.go`). It is the one picked beside a new chat's message box (`PUT /api/chat/pwcode/model {model, allocation, machine}`, sent as it is picked), or that a chat's first message, the Code page's start or a session's own composer (`PATCH .../settings {model}`) asked for. `GET /api/chat/engine` answers it as `lastModel` and `lastAllocation`, beside `model`, the one `pwcodeModel` names, and `GET /api/chat/pwcode/model` then answers that none is needed.

A model that a machine has of its own (an inference server set up there) is kept only from the machine the Studio drives and used only there, and a `claude-code/` model on another machine only where that machine runs it. When piko refuses a session for that model the Studio makes the session without it and keeps the model no longer.

#### When a platform model is moved

When the model is a platform model, `<connection>:<provider>/<model>`, that the viewer's AI connection does not list (the listing `/api/chat/models` gives), or whose call failed in the last ten minutes with the key this viewer calls with, the Studio moves the session to one it lists with `PATCH /v1/sessions/{id}/settings {model}`. It picks the model the chat request names when the listing has it and it has not just failed, else the first such platform model listed.

- A model's last failure is kept per model and per calling credential (`llm.ModelFailure(key, id)`, a hash of the key), so one person's failed call does not mark the model failing for anyone else; the picker's `callable` and the Retry choices read it the same way.
- It checks when it makes the session and before each later message. A model `pwcodeModel` names, piko's own backends (`claude-code/...`) and a continued session are left as they are.
- The conversation's `pwcode.modelNote` says what moved and why (not offered, or failed). The stream's `pwcode` event carries `model`, `modelNote`, `modelMoved` (true for the message that moved it) and `modelStuck` (true when the move was refused; the note then says so and the session stays on its model), and `GET /api/chat/pwcode/{id}` answers `model` and `modelNote`.

### A new chat's machine list

A new piko chat reads `GET /api/chat/pwcode/start` twice at once (`web/src/pwcode/NewChatTarget.tsx`). With `machines=own` the Studio answers with its own machine alone and `partial: true`, without asking the platform, so the machine and folder can be chosen while the platform is slow. The whole answer carries `remote` (the platform was asked for the person's other machines) and, where it did not list them, `remoteError`, a plain sentence; the platform's own error goes to the log. Where piko is not offered, the answer is `available: false` with its `reason`, and `stalled: true` where that is piko on this computer not answering yet: the page then reads it again every 10 seconds with `check=1`, which asks piko afresh, as a **Send** does first. While piko answers, the page asks the same way every 10 seconds while it is shown, since the Studio holds an answer that piko answers for a minute. A new chat's first **Send** goes at once where the last answer, within 15 seconds, said piko answers. Otherwise it asks first, for at most 6 seconds, a little longer than the Studio's own wait for a piko that has just stopped: where piko does not answer, the words stay in the box, what was typed after them goes on a line of its own, and the line says why. Any other answer, or none where piko was said to answer, lets the **Send** go, and the chat says what happened.

The machine menu says **Loading clusters…** until the whole answer is in, the error with **Retry** when it failed or the request itself did, and **No clusters** only when the platform was asked and listed none but the Studio's own. A machine chosen before the whole answer, as from the Library, is kept, with the chip waiting, until that answer says whether it is there.

### Folder shortcuts

The folder picker's shortcuts are `GET /api/chat/pwcode/start/machines/{machine}/shortcuts` (`server-go/internal/chat/pwcodeshortcuts.go`), read beside the folder listing so neither waits on the other (`web/src/pwcode/libraryShortcuts.ts`). It answers `{shortcuts: [{library, label, path}]}`, the main library first, then My library, then the rest in the Library's order, and the page names each by the library the Studio lists to the viewer (`libraryLabel`, with renames and "(shared)").

The libraries are those the viewer sees (`kb.LibraryRoots`): a library on this host by its folder here, and the viewer's own on their systems by the folder their definition records (`userlibs` `Root`), with no session opened. A bucket library and one read through another host have no folder and are left out. The answer only fills in the folder; the session's start checks it as it does any folder.

Which machine a library is on:

- A folder on this host is on the machine `studio` and on the home cluster as the platform lists it.
- A library on a cluster is on a machine of that cluster's name and owner: a bare name is the viewer's own cluster, or the home cluster where it has that name; `pw://<owner>/<name>` is that owner's; and a machine the listing names no owner for is the viewer's (their account from the platform's `/api/auth/session`). Another person's cluster of the same name is never the viewer's, and a computer that connected itself (kind `local`) is not told by its name.
- A library on a host over ssh is on the machine whose `daemonId` its own piko reports there (asked over ssh, kept two minutes).

### Continuing a session in Assistant

**Continue in Assistant** carries a session on in a chat, which shows its whole transcript and each turn live as it runs, whoever started it. The chat and the session have one name, and the last rename wins.

A session can go on in Assistant directly when it is on the machine whose piko daemon the chat reaches for the viewer: this host's daemon on a Studio one person uses, or, with sign-in on, their own daemon on the Studio's cluster, reached with their own ACTIVATE sign-in or key. The machine is matched by the `daemonId` the platform lists for it against the `machineId` the daemon reports at `GET /v1/status`, or by host name where the platform lists no daemon id. `GET /api/chat/pwcode/here` answers `{available, reason, daemonId, hostname, chats}`, where `chats` is the viewer's own conversations that run in a piko session.

`POST /api/chat/pwcode/continue` with `{machine, session}` checks that the platform lists the session as the viewer's on that machine, that the daemon has it, and that it is not archived, then answers `{confirm}`, the question to ask. The daemon cannot say whether a terminal has the session open, so the question is always asked, and says more when the session is `live_elsewhere` (open on another host, which continuing takes over from) or at work.

With `confirmed: true` it attaches the session to the daemon (`POST /v1/sessions/{id}/attach`) and makes a conversation linked to it (`pwcode.continued`). The conversation starts with a note linking to the session on the Code page and the session's latest 60 turns, each the person's message and one reply with the turn's text and tool calls. It answers `{conversationId, tools}`. A session that already has a chat answers with that chat.

- piko takes MCP servers only when a session is made or from its config files, so the Studio's tools are there only in a session that already has the `studio` server, which is checked and reconnected as in a chat's own session; any other session keeps its own tools.
- Before each later message the Studio checks the session is still there, not archived and not open on another host, and otherwise says so in the chat; it never archives or replaces a continued session.
- A continued chat is answered by piko unless the person chose the Studio for it.
- A chat's session opens on the Code page from **Open on the Code page** (`web/src/code/chatSession.ts`: the listing's machine for it, else the one the chat's record names), and a session's chat from **in a chat** on its row and **Open in Assistant**.

### Continuing through the platform's relay

A session on another of the viewer's machines is continued through the platform's relay instead (`server-go/internal/pwcode/relay.go`). `pwcode.Relay` is a daemon client that sends `/v1/sessions/{id}{suffix}` to `/api/code/machines/{machine}/sessions/{id}{suffix}` on the platform, with the viewer's own credential (`codesessions.ViewerKey`, as the Code page reads sessions: their ACTIVATE sign-in or key where people sign in, never the Studio's account).

It follows the session's events on the platform WebSocket `/ws/code/machines/{machine}/sessions/{id}/events?after=N&heartbeat=10`, whose frames are the daemon's own. The platform sends a `heartbeat` frame every 10 seconds there; when nothing comes for 30 seconds the link is taken as lost and the turn ends saying so, rather than waiting out the turn's limit.

The platform relays most of a session's routes, but not attach, mcp, goal or state, so such a session is never attached, moved or given the Studio's tools. The client sends only what a relayed chat's view uses, by method and route (`pwcode.ProxyRoute`, below). It refuses anything else without asking the platform, such as `DELETE` of the session, which the platform would relay.

`POST /api/chat/pwcode/continue` takes this path when the session's machine is not the daemon the chat reaches (or this Studio's own piko is not running). It reads the session through the relay, answers `{confirm, relay: true}` saying where it runs and that it stays there, and with `confirmed: true` makes the conversation with `pwcode.relay` set and `pwcode.site` `relay:<machine id>`. Its messages, `POST /api/chat/pwcode/{id}/interrupt` and `/approvals/{approval}` go through the relay; `GET /api/chat/pwcode/{id}` adds `relay` and `machine`. `GET /api/chat/pwcode/here` adds `relay` (whether the viewer can be reached this way) and `relayReason`.

#### Who directs a relayed chat

- The machine's daemon decides what it takes from the platform: a session above the machine's remote permission ceiling, or one another host holds, refuses messages and answers from there (interrupt and stop excepted), and the chat shows its refusal.
- Only the chat's owner directs it: `POST /api/chat/stream` refuses another person's message to a chat with a piko session before anything is stored or sent, as Stop and the approvals do (403 on a chat shared with them, 404 where they cannot see it), and a session the platform does not list as the viewer's is not found (404).
- Where people sign in, a relayed chat is visible only to its owner, even with shared chat history on (`conversations.Routes.VisibleTo`), since it holds the session's turns from their machine: to anyone else it is not found (404), in the list and on every route, and the question before continuing says so.

### The routes a piko chat's view uses

A piko chat is shown with `@parallelworks/piko` and `@parallelworks/ui/ai`, composed as piko web's session page composes them (`web/src/pwcode/`). The Studio serves the platform's own routes for it (`server-go/internal/chat/pwcodeproxy.go`), for the viewer's own piko chats only. `/api/code/machines/{machine}/sessions/{id}{suffix}` goes to the session through the relay as the viewer, for a relayed chat (machine is its platform id), or to the daemon the Studio reaches, for a direct one (machine `studio`).

Only what the view uses passes (`pwcode.ProxyRoute`, `server-go/internal/pwcode/proxyroutes.go`, which the relay client also uses), as piko on the web's session page uses it and the platform relays it:

- `GET` of the session, `transcript`, `history`, `search`, `palette`, `models`, `worktree`, `pull-requests`, `claude-code/accounts`, `subagents` and `subagents/{id}`, `images/{ref}` and `github-images/{asset}`;
- `POST` of `messages`, `direction`, `direction/withdraw`, `interrupt`, `stop`, `texts`, `images`, `approvals/{id}`, `background`, `recap`, `goal`, `clear`, `compact`, `plan`, `shell`, `commands`, `subagents/stop-all` and `subagents/{id}/` `messages`, `direction`, `direction/withdraw`, `stop` and `dismiss`;
- `DELETE` of `queued/{turn}`;
- `PATCH` of `settings`.

Managing the session (rename, archive, pin, group, fork, delete, leaving its worktree) is the Code page's and refused here. Anything else is refused with a problem (404) without asking the session. An approval's or queued turn's id must be one plain segment (`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`): a dot segment, encoded or not, `;`, a space or `%` is refused.

`GET /api/code/sessions` lists the viewer's piko chats' machines and sessions only; `GET /api/chat/pwcode/{id}/machine` is the chat's machine record (the platform's, with its ceiling, for a relayed chat).

#### Images

An image is passed on as bytes (`pwcode.ByteGetter`, up to 25 MB) and only as `image/png`, `image/jpeg`, `image/gif` or `image/webp`, with `X-Content-Type-Options: nosniff` and a sandboxing `Content-Security-Policy`, so a session cannot serve a page or an SVG from the Studio's origin (502 otherwise).

#### Commands and slash lines

`POST commands` is held to the chat's rules (`server-go/internal/chat/pwcodecommands.go`): `rename`, `fork`, `archive`, `resume` and `remote-control` are refused (403) by any of their names, in any case, with spaces, a slash or arguments.

- The names are a fixed list (`rc`) and the `aliases` piko gives in a session's palette, and a command the Studio does not know passes only where the session's palette lists it, so an alias new in a release is refused until it is known.
- A line that starts with one of those names is refused the same way as a message, a steer or a subagent's message, here and on `POST /api/chat/stream`.
- A request with a checked field's name in another case is refused (400), since piko takes it for that field.
- In `commands`, `permissions` with arguments must name one mode, which is checked as a settings change is and logged with `via=command`; `POST plan` is logged as a change to `plan`.
- A line that starts with `/` in a chat whose session has not seen some of its turns only opens the session, as a chat's first message does (`server-go/internal/chat/pwcodefirst.go`); the turns are kept on the link as `owed` and go before the next message sent from the view that is not a command.

In the view, **/** lists the session's commands with what each takes after its name, **!** runs a shell command on its machine, **+** or a paste adds an image, and **Ctrl+B** moves a shell command it waits on to the background. A question's **Add notes** (or **N**) on a choice sends a note with it, which piko 7.142.0 or later passes on.

`POST /api/chat/pwcode/{id}/follow` `{session}` moves the chat to the session its session was cleared into (`/clear` here, or a `cleared` event from wherever the session is directed). It takes only a session the chat's own target reaches as the viewer, in the same workspace (409 otherwise), and the move is logged.

#### The account panel for piko's model accounts

`/api/code/machines/{machine}/claude-code/{rest}` (`GET`, `POST`, `DELETE`; `pwcode.MachineRoute`) serves the account panel for the viewer's own piko on a machine: `GET accounts` and `models`, `DELETE accounts/{name}`, `POST accounts/{name}/move`, and `POST logins`, `GET`/`DELETE logins/{id}` and `POST logins/{id}/input`.

- Machine `studio` is the daemon the Studio drives for the viewer (`pwcodeDaemon`: this Studio's when no one signs in, else theirs on the home cluster with their own key, never the Studio's account).
- Any other machine id, one plain segment, goes through the platform relay as the viewer, which answers only for the person's own machines.
- Removing an account, moving its sessions and starting a sign-in are logged.
- Settings, Accounts shows the account panel for machine `studio` (`ClaudeAccountSlot`, shown when `GET /api/chat/pwcode/here` is available) and its `claudeCode` is true.

The `studio` machine record carries the daemon's `claudeCodeAllowed`, `claudeInstalled`, `claudeLogin`, `claudeAccountRemove`, `remoteStart`, `remoteMaxPermissionMode`, `sessionImages` and `version`.

#### When piko's model accounts are off

`claudeCodeAccounts` (`CLAUDE_CODE_ACCOUNTS`, `pwcode.ClaudeCode`) decides whether piko's model accounts are offered. Where they are off for the viewer:

- `/here` answers `claudeCode: false` with `claudeCodeReason`;
- every machine record (the direct one, relayed ones, and the Code page's listing) carries `claudeCodeAllowed: false`;
- the Code page's `claude-code/models` and `/accounts` answer `[]`;
- the account routes, `GET claude-code/accounts` on a session, a `PATCH settings` or `/model` to a `claude-code/` model, `/claude-code`, and a session start with such a model or a `claudeAccount` (`pwcode.CreateSession`, the Code page's `POST /machines/{m}/sessions`) answer 403.

`GET /api/settings` carries `claudeCode: {on, personal, locked}`. On a Studio with sign-in only an administrator changes it, as every setting (`core.SettingsLocked`), and a session view's refusal that names Settings, Accounts shows the shared sign-in prompt (`NeedsActivate`).

#### Whose session it is

A session in no chat of the viewer's, or named under another machine, is not found (404). Another person's chat is refused as its Stop is (403 or 404), shared history or not, so a shared Studio never drives anyone's session with its own account. On the Code page a session another person's chat started is not found; one their chat only continued is the viewer's when piko on its machine, asked with the viewer's own sign-in, has it for them (people who log in to a machine as one account share its sessions).

#### Permission modes

`PATCH settings` takes only `permissionMode`, `model` and `effort`. A relayed session's mode is refused (403) above the machine's `remoteMaxPermissionMode` from the platform's `/api/code/sessions` (`accept-edits` when it has none), modes ranked read-only, accept-edits, auto, bypass-permissions. The check fails closed: when the listing cannot be read, or names a limit the Studio does not rank, the machine is taken to allow read-only, and the refusal says why. A plan's answer that names a `mode` (`POST approvals/{id}`) is held to the same check. A session the Studio drives directly has no ceiling from the Studio, by decision: it runs on the Studio's own machine, as the Studio's terminal does, and any mode is taken.

A new chat's first message carries `pwcodeMode`, the mode its composer's picker shows, offered up to the chosen machine's `remoteMaxPermissionMode` and among its `permissionModes`, from `/api/code/sessions` (`web/src/pwcode/newChatStart.ts`).

- Until the person picks another it is `PWCODE_PERMISSION_MODE` (`permissionMode` in `GET /api/chat/pwcode/start`), else `auto`, held to the machine: the widest mode at or below it that the machine lists and its ceiling allows, `accept-edits` on a piko that lists no modes (older than auto), and `read-only` under a ceiling the Studio does not rank. It is never `bypass-permissions` unless the person picks it.
- While the listing has not described the machine, the composer shows that default and the message carries no `pwcodeMode`; a `plan` from Settings is not sent either.
- On the Studio's own machine the session starts in the mode sent, and a mode the Studio does not rank, `plan` included, is refused (400) before a session is made. With none, the server applies the same default against what the daemon's status says it takes (`defaultStartMode`, `ownStartMode`), or `PWCODE_PERMISSION_MODE` as it is where the daemon does not say.
- On another machine a mode above the machine's ceiling as the platform lists it is refused (403, `startMode`), and with none the same default applies, with a `plan` from Settings as `read-only`.

Each mode change on either path, by settings or by a plan's answer here or on `POST /api/chat/pwcode/{id}/approvals/{approval}`, is logged (`piko chat: permission mode changed`, with user, conversation, session, site, relay, mode and `via`: `settings`, `plan answer` or `chat plan answer`).

#### Messages and the turns recorded

`POST messages` on the direct path first attaches the Studio's tools as a chat's own message does, retried once after 2 s; a failure after the retry is kept as `pwcode.toolsError`, which the chat shows, and cleared on success. The message is recorded in the conversation, and the Studio follows the turn to keep it there too.

What a turn takes after the message it began with (text steered into it from the view, read at its next step or at once with Send now) is recorded from the session's history, which has each message with its turn's id (`server-go/internal/chat/pwcodehistory.go`):

- When a turn of the chat's ends, from the view or from the chat's page, the person's messages in it follow one another in the history's order and the reply follows them, before a message that waits for the next turn.
- When the view reads the session, at most once a minute for a chat, the chat's earlier turns are filled the same way, and nothing is read for chats that are not opened.
- Each is kept as `pwm-` and piko's `messageId` (where piko gives none, by its session, turn and place in the turn), so a history read again (a restart, two windows) adds nothing twice, and two messages that say the same are two.
- Text taken back before piko read it, or that piko dropped, is not in the history and so not in the chat; images and pastes are named by their placeholders, as a message sent from the view is.
- A message that began one of the chat's turns is marked with piko's turn id (`pikoTurn`); in a chat written before that, a turn is found by its first message's words and its reply, in order, and one not found so is left as it is.
- A turn begun in a terminal or in piko on the web is not recorded; a message typed there into a turn the chat began is part of that turn.

#### The event feed

The event feed the package opens at `/ws/code/...` is `/api/pwcode-feed/...`. `machines/{machine}/sessions/{id}/events?after=N&heartbeat=S` passes the session's frames on from `after` (the daemon's WebSocket, or the platform's for a relayed chat) with the Studio's own heartbeat every S seconds (1 to 60); `sessions` sends only heartbeats, so the list is polled. Both open only for the Studio's own pages (same origin, else 403).

`STUDIO_PWCODE_FORCE_RELAY=1` is for testing only, and off by default: it continues a session on the Studio's own machine through the platform relay as well, so the relayed path can be tried on one machine.

### Switching chats

`GET .../transcript` is passed on as it arrives (`pwcode.StreamGetter`, on both paths, with a 2 minute limit), gzipped for a browser that takes it, so the end the session sends first is drawn while the rest comes. Only a `200` with `application/json` passes (502 otherwise), with `nosniff` and none of the machine's or platform's other headers, after the same ownership check and route allowlist as every other route. A daemon without the route (404 or 405) is read once whole by the Studio and answered in the same form, end first (`tail`, 200 history items by default), so the page asks once rather than twice in a row.

The page asks for the end alone (`older=omit`), and for what comes before as the person reaches it:

- `GET .../history?before=&prefix=&limit=&previews=refs` is the page of history items before the ones held (`{items, start, prefix}`), and `GET .../search?q=&before=&prefix=` is where a text is in the items before (`{matches, truncated}`), which Find in the chat reads back to. `before` and `prefix` are what the transcript's end said (`historyStart`, `historyPrefix`), then what the last page said.
- Both are passed on with the checks of every other route here, and the Studio's own words are left out of a page as out of the transcript. A tool answer whose call is in another page is taken as a Studio tool's: only words with the Studio's keyed sum are left out of it.
- A session whose earlier part was rewritten meanwhile, as by a rewind, answers 409 `agents_history_changed`, and the page reads the transcript again.
- A machine, a relay or a desktop app that does not know the routes (404, 405 or 501) leaves the chat at the part it has, with no line. Any other failure says **Earlier messages could not be read**, with **Try again** (`web/src/pwcode/session/earlierMessages.tsx`).
- The place the person reads stays where it is as a page comes in, and only the rows near it are drawn, however many messages are held.

In the page:

- A chat's record (`GET /api/chat/conversations/{id}`) is read once however many parts ask at the same moment and kept for the 30 chats opened last (`web/src/chatRecord.ts`); a pointer resting on a chat in the list reads it ahead.
- A piko chat opened before shows its session from that record at once, and one never opened shows the record's messages until its transcript arrives.
- A new chat's first reply is drawn from the page's own stream as it is written, with its **Stop**, until the session's transcript arrives (`useStreamedHere` in `web/src/pwcode/PWCodeSession.tsx`), so a slow read of the transcript holds back nothing but the model's name in the message box. What the turn waits for (a command, a plan, a question) is asked under that reply until the transcript has its own card (`PWCodeApprovals`, `inline`), and a message sent meanwhile waits below it.
- The three piko chats opened last stay drawn but hidden (React `Activity`), with nothing of them running, so going back to one is immediate and its feed picks up after its last event.
- Where the session's models come from (`/api/access`) is kept for a minute.

All of it is the viewer's own: it is cleared when another person is the viewer on the page and when the ACTIVATE sign-in or key changes (`web/src/viewerCache.ts`, which also clears SWR's cache), and a read on its way at that moment is not kept.

### Answering approvals, plans and questions in a chat

`POST /api/chat/pwcode/{id}/approvals/{approval}` takes:

- `{allowed, message}` for a confirm;
- `{kind: "plan", allowed, message, mode}` for a plan. A rejection's message goes to piko as its feedback, and an approval names the mode the session leaves plan mode into (piko stays in plan mode, refusing every edit, unless the answer names one): `auto` or `accept-edits` as asked, otherwise `auto` on the direct path, as the terminal's Approve does, and `accept-edits` through the relay, since the machine refuses a remote answer whose mode is above its remote permission ceiling, which is `accept-edits` unless its owner widened it;
- `{kind: "ask", answers: [{question, picked, text}]}` for a question, an answer per question with the options picked by label or the person's own words, or `{kind: "ask", chat: true}` to talk the questions through instead.

A session the Studio cannot show for the person has its card with why, and what it waits on to answer; an archived one is restored from its menu.

## Agents

Fleet agents each have a goal, agent instructions, a budget, and triggers: a schedule, a workflow run ending, or files changing under a folder. Each is a long-lived piko session on the Studio's host in its own folder, `agents/fleet/<id>/` (the id made from its name), whose `AGENTS.md` holds its instructions and goal. An agent wakes with a message to that session and a goal bounded by turns, does one round of work with piko's tools and the Studio's, journals the outcome, and waits under **Needs you** when it asks for a decision or an approval; a message reaches it at once while it works and otherwise wakes it.

Delegation to piko, standing agents, the earlier tasks kept to read, and agents at sites are in [`DELEGATION.md`](DELEGATION.md), with how the Studio writes agent instructions and skills into a folder's `AGENTS.md` and `.agents/skills` for piko (`/api/agents-md`).

### Delegated work

A delegated piece of work is a piko session in a new folder `agents/<instructions>/<date>-<time>-<first words>`, or the folder the request names, with the chosen instructions in that folder's `AGENTS.md` and a goal it works toward until it is met. The session is on the **Code** page, marked delegated. When it finishes, the Studio indexes what it wrote. It reads the library and writes in its folder without asking; a shell command other than a few that list or print its folder (`pwd`, `ls` and its common flags, `tree`, `date`; `server-go/internal/agentsmd/rules.go`) waits for a person. Delegation is turned on under **Settings**, **External access**. See [Delegation to piko](DELEGATION.md#delegation-to-piko).

A piko agent on one of the person's clusters starts there with their key and its goal; it can be asked how it is doing, given direction, paused, resumed or have its goal cleared. `pw code attach <cluster>/<session>` opens it in a terminal. When it runs where the library is, what it writes is indexed and linked when it finishes. See [piko agents at sites](DELEGATION.md#piko-agents-at-sites).

### The Agents page

- **Earlier tasks**: tasks of the earlier engine, kept to read, with their results under `tasks/`. Delegated work is on the Code page. See [Earlier tasks (the retired task engine)](DELEGATION.md#earlier-tasks-the-retired-task-engine).
- **Fleet**: what an agent asks is named above the list, with **Approve** and **Deny**; its detail has its conversation, **Wake now**, **Pause**, **Retire**, and its session on the Code page. Agents run as the account this computer's piko is signed in to, so they need a Studio of one with ACTIVATE; on a Studio where people sign in, none run. Without ACTIVATE, **Fleet** shows only where there are agents already, to read or retire. See [Standing agents (fleet)](DELEGATION.md#standing-agents-fleet).
- **Instructions and skills**: **Apply to a folder** puts the instructions in a folder's `AGENTS.md` (or `.agents/skills` for a skill), in a library the person may write. The list below shows where each is applied, with **take off**. piko uses a folder's skills once that folder has been opened in piko and approved. Where the Studio cannot read its record of the folders it wrote in people's own libraries (`agents-md/space-folders.json`), applying or taking off in My library is refused before anything is written there, and **Notices** tells administrators. See [Agent instructions in AGENTS.md](DELEGATION.md#agent-instructions-in-agentsmd).

## Workflows

The full description, including where tiles come from, approvals for GitHub workflows, how a run belongs to the person running it, and the input types the forms support, is in [`WORKFLOWS.md`](WORKFLOWS.md).

### The form and its runs

On the ACTIVATE platform, Workflows shows the workflows administrators choose under **Settings**, **Workflows**. Runs use the person's own account. Saved configurations appear as presets at the top of the form. The form says where the workflow comes from, and one kept in a repository shows its README beside it, with **Hide README**. A workflow from GitHub that asks for the person's account variables waits until the approval is ticked. A session started from a chat also shows in that conversation. See [The form](WORKFLOWS.md#the-form) and [Sessions](WORKFLOWS.md#sessions).

### Desktops

Desktops are drawn by the Studio. The bar above one has **Fit**, **Scale** or **Actual size**, the picture quality, **Clipboard**, **Ctrl+Alt+Del** and **Logs**; **Pan** moves around a desktop larger than its view. Under **Clipboard**, **Send what this computer copied** needs the browser's leave to read the clipboard, which it gives only at an https address or on the person's own computer; elsewhere the text is pasted into the box there and sent with **Send**. A dropped connection is tried again by itself.

### Without ACTIVATE

Without ACTIVATE, workflow YAML files are run with [Meridian](https://github.com/parallelworks/meridian), the open-source workflow engine.

## Terminal

The terminal is a page of its own (`#view=terminal`, **Terminal** after **Assistant**, under the same `terminal` section switch, and on a phone in **More**) and a panel pulled up from the bottom of any other page. Open the panel with the terminal icon at the top of the navigation, beside the Studio's mark, or press Ctrl and the backquote key, and it stays open as you move between pages. Drag its top edge to make it taller or shorter. The socket it uses and its frames are in [`ARCHITECTURE.md`](ARCHITECTURE.md#terminal).

The toolbar works as ACTIVATE's does: **+** opens a shell, the chevron beside it picks where one runs, **split** puts a second shell beside the first, **…** holds **Split terminal**, **Unsplit terminal**, **Rename**, **Clear**, **Terminal settings** and **Close terminal** (which ends the tab's shells), **Open as a page** (in the drawer) and **Show as a drawer** (on the page) change its place, and **Hide terminal** (Ctrl+`) puts the drawer away with its shells still running. A double-click on the toolbar changes its place too. They take the place of Maximize and Restore: the page covers what Maximize did. Each tab holds its shells and a tab's **×** ends them. Where a tab has more than one pane, a frame marks the one that takes the typing (an outline in the system's highlight in forced colours); a lone pane has only its cursor.

**Terminal settings** has **Terminal theme** and **Terminal font size**, kept in this browser (`ade-terminal-settings`). The theme is **Match Studio** (the default: the page's effective light or dark, followed as it changes), **Dark** or **Light**, and the whole panel takes it: the toolbar, tabs and tab list, the settings, the confirm, error and rename rows, the menus opened from it, the split border, scrollbars, and the connecting and ended notes. A terminal of the other look than the page uses the default accent of its own, as the page's would not read on it. The palettes are in `web/src/terminal/palettes.ts`; body text and each of the 16 colors read at 4.5:1 or better on their background, except black on dark, which programs paint backgrounds in (`web/test/terminalPalettes.test.ts`). The light palette's white and bright white are dark greys, so text written in white reads there.

The settings are written whole, so any change of the font size stored the old default, Dark, without it being chosen. A record from before **Match Studio** has no `v`, and its Dark reads as **Match Studio**; a stored Light stays Light, and a Dark chosen since (`v: 2`) stays Dark.

A switch recolors open views in place, keeping the shell and its scrollback. xterm.js answers OSC 10 and 11 from the palette in force but has no mode 2031, so the view keeps it: a program that sets `CSI ? 2031 h` is sent `CSI ? 997 ; 1 n` (dark) or `CSI ? 997 ; 2 n` (light) once the new colors are in, `CSI ? 996 n` is answered the same way, DECRQM for 2031 says whether it is set, and a full reset clears it. piko sets it, asks for the colors again on the report and redraws its message band from the new background.

The report is a notice (frame `0x06`), not typed input. A shell here gets it only while a program it started holds the PTY's foreground, so a program killed with the mode on leaves nothing typed at the prompt. piko's own tab, ssh and `pw ssh` get every report, as the Studio cannot see who is in front there.

WebGL draws keeping its drawing buffer. WebKit, the Linux app's web view, otherwise showed each frame only once the next began: after a switch, after output with no key, and in a pane without focus, the last frame stayed unseen. What the rows leave at the foot of a view shows the terminal's background, not xterm's black.

Hidden, the panel stays in the page out of sight. Each view keeps its output, scrollback and size, takes what its shell prints, and draws nothing while it is not on screen. A view with no size is not fitted, so its shell keeps the size it had. Shown again, the active pane takes the keyboard. A view fits again when xterm's measured cell changes after a resize: the first view after a start measures its cell before Geist Mono has loaded, and a split then left one row more than fitted.

The page and the drawer are one panel (`TerminalPanel`, mounted once under the app's views): on the page it is laid out in the page's place (`page`, the `as-page` class, the other views taking no room), with nothing moved in the document and nothing made anew, so its tabs, the tab chosen, splits, shells, scrollback and focus are the same in both. The drawer's open or closed state is kept apart: the page shows the panel whatever it is, and leaving the page leaves the drawer as it was. **Show as a drawer** opens the drawer and goes back to the page the Terminal page was opened from (Assistant after a load on `#view=terminal`), or, where that page is not shown, the first page that is. Terminal is never the page shown in place of one that is not, while any other page is shown, as it starts a shell; it opens only when asked for, by the menu or its address. On the page, the sidebar's terminal icon and Ctrl+` do the same. A chat's terminal button opens the drawer, or with the page on screen shows piko's tab there and leaves the drawer as it was. Opened with no shell, the page opens the first one offered, as the drawer does; where none opens by itself or it is refused, it lists what can be opened: **+**'s shell and the chevron's list. The pages behind take no room and draw nothing while the page is shown, and the page's views draw nothing while another page is (the drawer hidden). Each browser window has its own panel and shells. The view's padding is on xterm's own element, which the fit counts: on its host, the fit took it for room, and at some heights the last row ran up to 6 px past the foot.

On a touch device (`isTouchDevice` in `web/src/textSize.ts`: an iPad in a keyboard case is one too) a row of keys sits under the panes, on the page and in the drawer: esc, tab, ctrl, the arrows, `/`, `~`, `|` and `-` (`TouchKeys.tsx`). A press keeps the terminal's focus, so the on-screen keyboard stays up, and goes through xterm as typed input. The arrows follow the program's cursor key mode (DECCKM: `ESC O` in application mode, `ESC [` otherwise, `CSI 1;5` with ctrl). Esc is ESC and tab is TAB, as the keyboard's own keys send them here also under the kitty keyboard protocol, which the Studio's xterm encodes for modified Enter only. ctrl is down for the next key, from the row or either keyboard (a letter becomes its control character), and a second press keeps it down until a third. ctrl is the row's: a pane coming to the front takes it, and the view left lets go of it, as does the view when the row leaves (put away, a mouse or trackpad taking over on a Windows tablet, or no pane). A held arrow repeats after 400 ms, every 60 ms. Where the row is wider than the panel it scrolls sideways, with the put-away button held at its right end over the keys. Put away (`ade-terminal-keys`), the row stays away in this browser until **Show the row of keys**. The app's root follows the visual viewport (`fitToVisualViewport`), so the row stays above the on-screen keyboard.

Switching **Terminal** off in Settings while this page has shells running asks first; yes ends them as **Close and end** does, no leaves the setting on. The setting is the Studio's, and the server opens no new shell once it is off. Another page open on the Studio keeps its terminal and shells until it reads the settings again (a reload, or a change of settings made there); the terminal then leaves that page and its shells end with it, unasked. A panel that leaves the page ends its shells.

Shells run with `TERM=xterm-256color` and `COLORTERM=truecolor`, replacing what the Studio inherited, since xterm.js draws 24-bit color and a program not told so keeps to the 256-color palette (piko's message band is then a fixed grey, `48;5;237` on dark). ssh and `pw ssh` forward TERM, but COLORTERM only where the client sends it (`SendEnv`) and the server takes it (`AcceptEnv`), which the usual configurations do not; a remote shell, and piko on a cluster, keep to 256 colors.

Pick a target: **This computer** (PowerShell on Windows), **Your workspace** (your ACTIVATE workspace, reached with your ACTIVATE sign-in), a library, a host the Studio already reaches over ssh, or a cluster over `pw ssh`. A workspace that is off is started first, and the shell says so while it waits. A library opens a shell in its folder, on the machine that holds it; a library on this computer is offered only where **This computer** is. **piko** opens piko on this computer with its list of chats, and a chat's terminal button, **Open in the Studio's terminal**, opens piko on that chat's session in a tab named after it, in one press. **Continue in a terminal**, in the chat's **…** menu, gives the commands. The page sends the session ID only; the server finds the chat's daemon and builds pw's command as **Continue in a terminal**'s own command does, with the environment of a shell on this computer. piko's screen there is given the flags the chat's daemon was started with (`platform.ScreenTarget`), so its header names the Studio's platform, not pw's current context; where that daemon runs on a key alone and names only the host, the screen is given none, as `--platform-host` by itself would send pw's current sign-in to the Studio's host, and the header names pw's current context. Both are offered only where **This computer** is, and not on Windows yet. A chat on a cluster the Studio drives over `pw ssh` opens there instead, with sign-in on or off: `pw ssh -t` to the cluster with the person's own ACTIVATE sign-in, running `pw code -r ID` with the pw and flags the Studio starts that chat's daemon with, so piko's screen joins the session there. It is offered once the Studio has read how that daemon is started; until then only the command shows. A relayed chat, the workspace's included, is not opened here. piko's screen never runs on the Studio's computer where people sign in: it can start an editor, and from it a shell, as the Studio's account. Where the chat runs on another computer, piko is not installed, or piko has not answered in the chat yet, a press opens **Continue in a terminal** with the server's sentence. Where it never opens (`standing`), one button opens the commands. When piko ends, the tab says so with **Open piko again**; closing the tab ends only that piko, and the chat goes on. **Split** beside piko opens a shell on this computer, not a second piko. `GET /api/terminal/libraries` says with `piko` whether the menu offers piko here.

The page asks `GET /api/terminal/ready` as a chat opens, and again whenever the Studio's settings change in that page (the terminal switched on or off), for the button's shape only, and asks again at each press, acting on that answer alone, so piko's first reply or a new install counts at once. Nothing polls. A second press while the answer is out opens nothing more, and an answer for a chat already left opens nothing.

Only clusters that are up are offered; one that is stopped or still being made waits until it answers. A cluster login uses your own ACTIVATE credential, never the Studio's, so on a Studio several people use you act as yourself there. Plain ssh logs in with the Studio user's own keys and cannot separate people, so it is offered only with sign-in off. Only sites the Studio already has are offered; if a connection still fails, the shell shows ssh's own message.

With sign-in on, **+** opens a shell on your own ACTIVATE workspace, with your own credential; it needs your ACTIVATE sign-in under **Settings**, **Accounts**. The Studio asks for your workspace to start as its page loads, as ACTIVATE does when you sign in, so it is usually up by the time you open a shell. **This computer**, ssh hosts and libraries on either are not offered then: those shells would run as the Studio's own account, which no person may borrow. Clusters and libraries on them are. The shell on this computer does not inherit the Studio's secret-named environment variables, such as its `PW_API_KEY`.
