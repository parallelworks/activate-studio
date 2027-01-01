# Reference: setup, settings, updates and the app

## Getting around

The address bar follows what you are looking at, so back and forward work.

- **Search**, in the navigation, or Ctrl+K (⌘K on a Mac), opens Search from any page. While you type in the terminal those keys are the terminal's: Ctrl+K goes to the shell, where it cuts to the end of the line, and ⌘K on a Mac clears the screen. Search is then a click away in the sidebar. Escape in it gives the focus back where it was.
- In the desktop app, Ctrl+= and Ctrl+- (⌘= and ⌘- on a Mac) make everything larger or smaller, and Ctrl+0 returns to actual size. In a browser, its own zoom does this.
- The pages are under **Knowledge** and **Run**; click a group's name to fold it away. On a window 760 pixels wide or narrower, as on a phone, the navigation is a bar along the bottom, and in the Library the tree fills the page until you open a file.
- The bottom of the navigation shows who you are signed in as, whether the models are reachable, the index's file count for the library selected, and when the background sync last ran, with **Sync now** for those who may change the main library. Before the main library's first build it says **Not indexed yet**, with no **Sync now**, since a sync has nothing to bring up to date; its tooltip says where the index is built.
- A machine or cluster of yours shows its icon and name wherever the Studio names one; point at it for its host name.
- A search in a picker, such as the model picker's, ignores case: "served" finds **Served here**. It does in the Linux app run with `LANG=C.UTF-8` too, as on many clusters.
- A status reads the same everywhere: a blue pulsing lamp is work under way, green is done or ready, red is a failure, amber needs a look or an answer, and an unlit ring is idle.
- The status panel is under [Status panel](#status-panel), and the version, What's new and About under [Updates](#updates).

### Notices

**Notices**, the bell in the navigation, lists chats and sessions waiting on you or with a reply you have not seen, delegated work that ended (for people with ACTIVATE), transfers that failed in the last day, libraries whose index could not be built, folders shared with you, and files the Studio keeps that it could not read.

- A shared folder's notice says who shared it, on which machine and whether you may write in it.
- Each opens where it is dealt with, and **Dismiss** takes one off until something else happens there.
- Assistant, Code and Agents in the menu count from the same list, amber where something waits on you and blue where there is only something to read.
- Where people sign in, each person sees only their own.
- What you dismissed and saw is kept in a file of your own. Where the Studio cannot read it, the list still shows, **Dismiss** says so, and nothing is saved over it.

How a file the Studio could not read is told, and to whom, is under [Files the Studio cannot read](#files-the-studio-cannot-read).

### The installed app

**Install app**, in the navigation, installs Studio as a desktop app in its own window, with Studio's icon or the one this Studio was given. An app installed before the icon changed keeps the old one: in Chrome, open it, click **App update available** in its title bar, then **Review app update** and **Update**. In another browser, or if it was added from Safari, remove the app and install it again.

An installed app has no address bar, so its sidebar has **Reload**, under **Dark mode**, and on a phone it is in **More**. Reload keeps you on the page you were on and picks up a newer version of the Studio if one was deployed. The Studio, and an installed app, opens in your theme from its first frame: the one you chose with **Dark mode**, else your device's when it is set to dark, else the Studio's default. How the app shell is kept is under [The app shell on the device](#the-app-shell-on-the-device).

## Status panel

The status panel at the right has what is running, your libraries, the model in use and **Connections**; the panel button at the top right of each page opens it, and a card's header opens its detail. It starts closed for a person who never chose; their choice is kept in this browser (`web/src/panelState.ts`).

With the panel closed, what needs a person shows elsewhere:

- models that cannot be reached, a sign-in that ended and a failed sync: the foot of the sidebar;
- a library whose index could not be built: **Notices**;
- a chat, session or agent that waits: **Notices**, the count beside its page in the sidebar, and the chat's row in the list;
- a machine whose piko is not signed in: the machine list of a new chat;
- an MCP server that does not answer: **Settings**, where it was added.

- The Model card shows only while AI features are on. It names the model the open chat runs on: the one chosen in the message box, or, where piko answers, its session's, marked **piko**. With no chat on screen it is the one chosen in the message box.
- The Connections card shows only when there is something to list, grouped as the ACTIVATE platform, attached MCP servers, and the machines that hold remote libraries, each machine once by its `machine` name and each library counted once. A host over ssh is named as its libraries were added, by each name where they differ (`host`, `user@host` or a Host alias), with the account and host ssh reaches in the title of its icon.
- A library on another computer has the state its card in Settings has: sign-in refused, not reachable, folder gone, index gone, cannot be read, or that its last search failed (`web/src/libraryState.ts`). It comes from `GET /api/user-libraries/known`, which connects to nothing, read every ten seconds while the panel shows and there are such libraries, and at once on the page's socket when it changes ([Reference: Library](REFERENCE-LIBRARY.md)). While one is not checked yet it is read every 2 seconds, for the first 20. It is asked for as the page opens, beside the list of the person's libraries. A library whose index nothing has looked at since the server started says **not checked yet**, with a grey dot, whether or not its computer answers, and so does every library on another computer, and its row in **Connections**, until `known` has answered.
- A library built here whose last pass or listing failed has its card's words under its name, its card's colour and its count (`builtWrong` in `web/src/libraryState.ts`, which the card reads too). The header line counts it as not up to date, not as unavailable.
- A library's count is read again when its build ends (`builtNow` in `web/src/libraryWatch.ts`).

### The Tokens card

The Tokens card shows while a piko session is on screen, in a chat or on the Code page (`web/src/pwcode/session/tokenCounts.ts`). It asks for nothing of its own. The session view already has:

- the session's stored record (listing row and detail, `inputTokens` and `outputTokens`);
- the subagents' listing (each one's `usage`);
- the "state" frames on its event feed (`inputTokens`, `outputTokens`, `subagentUsage`, and `usageStatusLine`, the terminal's status line, such as `15.2K/200.0K ctx · ~$0.0421`).

Each total is the larger of the stored and the live count, so a session that ran before the page opened shows its totals. A feed opened after a session's last state frame gets none until its next reply, so until then the context is not known. The totals count the subagents' tokens, and the main conversation's are the totals less each subagent's own. The context in use and the model's window come only from the status line, rounded as it writes them, and piko reports no cache reads or writes.

### What the panel reads

While open and the tab is visible, the panel follows these every 10 seconds, all answered from the Studio's own state: `GET /api/delegated` (delegated piko sessions, working or waiting for approval), `/api/fleet`, `/api/runs`, `/api/index/status`, and `/api/settings/mcp-servers?cached=1`. It follows `GET /api/sessions` and `/api/user-libraries`, which can reach the platform, once a minute. Model health and index counts come from the navigation footer's own reads. Closed, it reads nothing.

`?cached=1` returns each attached MCP server's last known state without contacting it, with `checkedAt` null for a server not contacted since the server started or the settings changed; without the flag the route checks each server, at most once a minute, as Settings does. Agent rows follow the Agents section, and run and session rows need Workflows and a platform credential.

## Setup

Setup is for a single-user install, where nobody signs in. With sign-in on, `GET /api/setup/status` answers only `{firstRun: false, standalone: false, canRestart: false}` and the other setup routes, the icon routes included, refuse with 403.

- `GET /api/setup/status` (`?files=1` adds the indexed file count): `firstRun` (sign-in off, setup not done, and not deployed by the platform, which sets `PW_PLATFORM_HOST`), `standalone`, `canRestart` (a launcher with `STUDIO_CONFIG_FILE` and `STUDIO_RESTARTABLE=1`), `launcher`, `port` (the port the Studio listens on) and `portNext` (a different port saved for the next start, or null), `primary` (`path`, `exists`, `writable`, `indexed`, `files`), `gufi` (`found`, `bin`, `semantic`), `embedModel` (`path`, `found`), `branding`, `libraries`, and `job`, a setup index build still running.
- `branding` has `light` and `dark`, the addresses the browser loads for the icons set (`dark` only for one of its own), and `iconUrl` and `iconUrlDark`, the settings.
- `POST /api/setup/icon` (`?variant=dark` for dark mode): `multipart/form-data` with one file. PNG, JPEG, SVG or WebP, told by the file's first bytes rather than its name, at most 1 MB: over that is a 413, anything else a 415, and a body that is not multipart a 400. It answers the `branding` state.
- An SVG with a script, an event handler, a `foreignObject`, embedded content, a DOCTYPE or entity, a stylesheet or CSS import, a `javascript:` link, or an `href` or `url()` to anything but a `#fragment` or a `data:image` raster is refused with 415, naming what it found.
- The icon is stored as `INDEX_BASE/branding/icon-<16 hex of its sha256>.<type>` and set as `iconUrl` (or `iconUrlDark`), which `/api/brand-icon` and `/api/favicon` serve, so the tab icon follows; a file no setting names any more is deleted.
- `DELETE /api/setup/icon` (`?variant=dark`): clears that icon; dark mode then shows the light one, and with neither the default mark shows.
- `GET /api/setup/browse?path=`: the folders in a folder, sorted, without dot-folders, with `parent` and `writable`. `~` is the home folder, and a relative path is taken from it. A path that does not exist is a 404.
- `POST /api/setup/primary-folder {path}`: the folder must exist, be writable, and neither contain the Studio's index nor sit inside it. With a launcher that can restart it (the macOS, Windows and Linux apps) it saves `KB_ROOT` to the launcher's settings file and restarts: `{saved: true, restarting: true}`. A settings file without a restart answers `{saved: true, restarting: false, note}`; no launcher answers `{saved: false, restarting: false, note}`, naming the `KB_ROOT` to set.
- `POST /api/setup/port {port}`: a whole number from 1024 to 65535; the Studio and its MCP endpoint (`/api/mcp`) share it. With a launcher it saves `PORT` to the launcher's settings file and restarts: `{saved: true, restarting: true, port}`. A port something else listens on is a 409, as is any change while a setup index build runs.
- For the port, a settings file without a restart answers `{saved: true, restarting: false, port, note}`, and no launcher `{saved: false, restarting: false, port, note}`, naming the `PORT` to set. The port in use answers a note and drops a different saved one. Settings, General, Server then sends the page to the new address once it answers; in the desktop app's window it asks the window to follow (below).
- `POST /api/setup/index`: the whole-folder build (`POST /api/index/build`, under [Indexing](REFERENCE-LIBRARY.md#indexing)), started in the background and returned at once. A request while a build runs returns that build. Follow it with `GET /api/index/status` or `GET /api/index/job/<id>`.
- `POST /api/setup/complete`: saves `setupDone`. Finish and Finish later both send it, so setup does not open on its own again.

### The setup wizard

The wizard opens over the app on a first run, and on the `ade:setup-open` event: Settings, General, Run setup again sends it, as does the address `#view=settings:setup` (the macOS app's Run Setup… uses it), which then shows Settings, General. Where sign-in is on, that address opens Settings, General only. Each step starts from the values in effect (the configuration is read again as it opens) and saves only what is changed on it. **Skip this step** moves past one without changing it.

- The theme is this browser's choice (`ade-theme` in local storage: `light`, `dark`, or none for System), and is also saved as the `theme` setting, `light` for System, which follows the device's dark setting. With no choice in the browser, a `dark` default shows as Dark.
- AI features are off on a new install until turned on. **Test** lists the endpoint's models and whether the model calls tools. Off, the settings only Assistant and Agents use are hidden.
- Workflows starts hidden on a new install; it needs an ACTIVATE credential.
- The index build is followed while the wizard is open and never holds a step; the steps after the folder show its state in one line.
- Other libraries: a machine behind a jump host works with its Host alias, or `-J you@jumphost` in **SSH options**. A machine whose login runs only `gufi_query` can be browsed, searched and queried, but not opened or indexed.

On a single-user install (sign-in off and not deployed by the platform) the suggested questions and the mission default to ones for one person's own files: `SUGGESTED_PROMPTS` and `KB_MISSION` replace them, and saved settings replace both.

### The desktop window's requests

In the desktop app's window the page can ask the window for three things through `window.webkit.messageHandlers.studioShell.postMessage`, answered only for the Studio's own top-level page. The macOS window has the handler of its own; on Linux and Windows the shell puts the same one in the page (`desktop/wails/shell/shim.js`).

- `{action: 'chooseFolder', start, message, prompt}` opens the system's folder chooser and resolves to the folder's path, or null when cancelled.
- `{action: 'studioMoved', port, hash}` has the window load the Studio at that port of 127.0.0.1, retrying until it answers.
- `{action: 'relaunch'}` resolves true, quits, and opens the app again from its path once this process has exited (a window from before this rejects it as an unknown request).

In a browser there is no handler, and the folder step lists folders through `GET /api/setup/browse`.

### Who changes settings

On a Studio with sign-in, settings belong to the administrators: the deployment's owner and the accounts they name. Everyone else sees them read only, with that reason at the top. The theme and text size a person picks, their sidebar width, their own accounts and keys, and their own libraries stay theirs.

- `core.SettingsLocked` (`mainlib.Request`: `PW_USER` and `STUDIO_ADMINS`) decides.
- `PUT /api/settings` builds the request's result, compares the effective settings before and after (`settings.EffectiveOf`), and refuses anyone else a change to any of them, whole (403, the reason and the fields). A request that changes nothing is answered with the settings as they are and writes nothing.
- `GET /api/settings` carries `locked` (the reason) and `customToolsApproved`. `GET /api/config` carries `settingsLocked`, by which the client keeps the sidebar's width in the browser (`ade-nav-width`) and Settings shows the Studio's settings in a disabled fieldset (`Locked`).
- `POST /api/extensions/skill` and `/persona` and `POST /api/rag/endpoint/start` and `/stop` follow the same rule.

### Custom tools

An administrator's save keeps `customToolsApproved`, a digest of `customTools` (`settings.CustomToolsDigest`), beside them. The chat module's settings (`Module.eff`) drop custom tools whose digest does not match, so such a tool is neither offered nor run.

With `STUDIO_CUSTOM_TOOLS=0` (`settings.Store.CustomToolsOff`), `GET /api/settings` carries `customToolsOff`, `PUT /api/settings` refuses a change to `customTools` with 403 and leaves `customToolsApproved` as it was, and `chat.allCustomTools` returns none, so no route offers or runs one. `chat.toolEnv` is a custom tool's environment: the server's, less each variable with a secret word in its name.

### The sidebar switches

The sidebar switches save the `sections` setting (`PUT /api/settings {sections}`). An empty list shows every page, including pages a later version adds. A list saved before a page existed shows that page too: the server adds it to the list it reports, and saving the switches records which pages the list knows of (`sectionsGen`), so a page switched off since stays off. Transfers shows only when its switch is on and the server answers `/api/transfers/locations`.

The wizard's name and accent save `appName` and `accent` the same way, and its library step uses the Libraries routes ([`LIBRARIES.md`](LIBRARIES.md)), including the import of a library list.

### Brand images

Brand images (`/api/brand-icon`, `/api/favicon`) are served with `Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox` and `X-Content-Type-Options: nosniff`, so an SVG opened on its own runs nothing and loads nothing. They answer without sign-in, since a browser installing the Studio may ask for its icon without cookies. One that cannot be loaded, or is not an image (a sign-in page), is answered with the Studio's mark and `Cache-Control: no-store`; the address is asked again after a minute, and an image loaded before is kept while its server is down.

`GET /api/settings` carries `iconProblems`: for each configured icon (`light`, `dark` where it has its own, `favicon` for `APP_FAVICON`) that cannot be shown, why. Each is logged once (`configured icon cannot be shown`), and the configured icons are checked as the server starts. Settings, General, Appearance says why under Branding, and the Studio mark is shown instead.

### The page and its icons

The page (`index.html`, at every address the app routes) is written as it is served (`core.PageIcons`, `app.PageFilter`), and sent with its own content's ETag, gzip where accepted.

- Its `<link rel="icon">` is the configured tab icon's address (`BrandURL("favicon")`, the dark variant when the `ade_ground` cookie is dark or, without one, the default theme is dark) where it can be shown, else `/favicon.svg`.
- Its `<link rel="apple-touch-icon">` is `/apple-touch-icon.png?v=` with the version of what that serves.
- Safari, and every browser on an iPhone or iPad (`homeScreenBrowser`), get the same image in the page as well, as a second `apple-touch-icon` with `sizes="180x180"` and a `data:` address. WebKit asks for a Home Screen icon without the person's cookies, so behind the ACTIVATE session proxy its request is answered with the sign-in page, and the Home Screen showed the first letter of the name. Safari takes an icon from the page from version 26 on, and takes the larger; an older one asks for the address, which works where no proxy signs people in. An image at an address that is not loaded yet is left out until it is.
- `GET /apple-touch-icon.png` is the configured `APP_ICON` (or `iconUrl`) as a 180 pixel PNG: as it is when it is one, else fitted on white, or on the dark ground for a light logo (`touchIcon`), else the build's mark; `Cache-Control: no-cache`.

### Text size and touch devices

Text has a size by its role, a token in `web/src/styles.css` that every rule uses; `web/test/textSizes.test.ts` fails on a size written in pixels. In pixels at Standard, with the browser's font size at its usual 16:

| Role | Token | With a mouse | Touch device |
|---|---|---|---|
| Reading: chat messages and their tables, an open document, Help | `--t-read` | 16 | 17 |
| Interface: navigation, buttons, fields, lists | `--t-ui` | 14 | 16 |
| Secondary: notes, times, status lines | `--t-meta` | 13 | 14 |
| Dense: result tables, spreadsheets, logs, code, the Library tree | `--t-dense`, `--t-dense-sm` | 13, 12 | 14 |
| Smallest | `--t-min` | 12 | 13 |

- **Text size** in Appearance is this browser's choice (`ade-text-size` in local storage: `small`, `large`, `larger`, or none for Standard), on the root element as `data-text-size`. Small is about the size text had before there was a choice.
- The tokens are in `rem`, so the browser's own font size setting counts too, and zoom works as on any page.
- The root element has `data-touch` on a device whose main pointer is coarse, and on an iPad, an iPhone or an Android device whatever its pointer: an iPad in a keyboard case is still touched. A laptop with a touch screen, used with its mouse, has the desktop's sizes. `web/src/textSize.ts` decides it, and the `theme-boot` script by the same rules before the first frame.
- On a touch device what is pressed is 44 pixels high, by its own size or by the area around it, and no field's text is under 16 pixels, since Safari zooms the page into a smaller one. The icon buttons over the Library tree are 36 wide, and the status lines at the foot of the sidebar 32 high. On a tablet under 900 pixels high the status lines are 26 and the sidebar's group heading 30, for the pages to be in view.
- The edges a person drags (the sidebar's, the Library tree's, the terminal drawer's and the chat list's) follow one set of rules for a finger or a pencil, in `web/src/edgeTouch.ts`. On a device with a touch screen, `(any-pointer: coarse)` or one with `data-touch`, the root element has `data-finger`. Each edge then has a target 24 pixels wide, 44 by 44 at its mark, and the mark always shows.
- A touch on an edge is a drag once it has moved 6 pixels, and further across the edge than along it. Along it, nothing is sized or scrolled. A tap goes to what lies under the target; two taps where nothing takes one are the edge's double click. A cancelled drag puts the size back.
- The touch listeners that are not passive (`takeTouches`) are on the edges' own elements, since Safari asks the page before each scroll wherever such a listener lies.
- While a mouse moves on such a device the root element has `data-by-mouse`, and the targets are as narrow as without a touch screen. They widen again one second after it stops.
- The phone's **More** (`MoreSheet.tsx`) is as high as what is visible above the bottom bar, less the safe areas, and scrolls past that. It opens with the open page's row in view, and an edge with more past it fades.
- Where the window is too short for the sidebar's pages, their list scrolls (`web/src/navScroll.ts`): the row at an edge with more past it fades, and the open page is brought into view. On a touch device under 900 pixels high the sidebar's spacing is closer, and its status lines are 26 high.
- The section list of Settings and Help is a strip across the top on a window 860 pixels wide or narrower, as on an upright iPad.

### The first frame's theme

The first frame is drawn in the theme the app will show (`<script id="theme-boot">` in `index.html`, tested by `web/test/themeBoot.test.ts`): the `theme` an embed's host names, else the person's choice (`ade-theme`), else dark on a device set to dark, else the deployment's default as the last visit saw it (`ade-theme-default`), the same order `App.tsx` uses. The app's configuration starts from that remembered default too (`rememberedTheme`, `config.ts`) until `GET /api/config` answers.

- The page carries `color-scheme: light dark` and a `theme-color` tag for each device theme (`#f8f8f6`, `#1f1f1e`, the default surface's grounds). The script leaves one, in the color the app last drew for this theme (`ade-theme-color` with `ade-theme-color-for`) or this theme's ground, and the app and the desktop window's title bar follow that one.
- The manifest's `background_color` is the `ade_ground` cookie's, else the default theme's ground.
- The service worker keeps only this build's `index.html`, so a kept page runs the same script.
- The desktop shell's start page (`desktop/wails/shell/start.html`), shown while the server starts, is on the shell's own origin and cannot read the choice, so it follows the device in the same two grounds.

### The manifest

`GET /manifest.webmanifest` lists the Studio's mark (`icon-192.png`, `icon-512.png`, `icon-maskable-512.png`), or the deployment's icon alone when an installed app can have it (a square PNG, JPEG, GIF or WebP of at least 144 pixels).

- One without a ground of its own (a logo on transparency) is listed as two icons the server draws from it, since Windows and most Linux desktops show an app's icon as it is: `/api/brand-icon?app=tile` (purpose `any`), on a tile with rounded corners, and `?app=masked` (`maskable`), on the whole square. The ground is white, or the dark theme's (`#1f1f1e`) where more of the logo stands out on that.
- Every address in it is relative, so it holds under a path, and carries a hash of the file: Chrome looks at an installed app's icon again only when its address changes.
- The Studio's page itself is built for the root of its host, so an install needs an address of its own (a session subdomain).

### Files the Studio cannot read

The Studio keeps its settings file, and files of what people add and choose: the libraries added in Settings, each person's libraries and bucket libraries, the names given to libraries, labels, saved queries, saved model keys, the record of delegations and the folders shared from a library. Where it cannot read one (its permissions, another owner, a disk error, or a file that is not JSON), it never saves over it.

- A change to the file says so and names the file for an administrator (renaming or sharing a library of your own too).
- **Notices** tells administrators which file and why (below).
- Saving a setting in the launcher's `studio.env` keeps its comments and other lines as they are.

#### The settings file

- Settings and **Notices** tell its administrators which file and why.
- On a Studio with sign-in where the file has not been read since the Studio started, **Notices** tells the others in one sentence that some features may be off until an administrator puts it right.
- A file that goes bad after a read, while the Studio runs, leaves the settings read before in use, and only administrators are told.
- Once the file reads again, Save settings on a form loaded before then saves nothing and loads the form again from the file, so make the change again.
- On a Studio of one, an empty settings file counts as none.

On a Studio with sign-in, until the file can be read, what an administrator may have closed is closed: AI features and the tools, the terminal, full query exports, the grounded model's endpoint, the voice and URSA previews, delegation, MCP access, coding-agent accounts and shared chat history are off. Only administrators add and change files in the shared library, and updates are neither looked for nor installed by themselves.

#### A file that is not JSON

A file that is not JSON is left as it is while it is only read, and counts there as empty, or as it last read. When something is saved to it, it is first kept in the `unread` folder of the Studio's data folder, open to the Studio's account alone, and a new one is written. **Notices** then tells administrators where the copy is, what is out of use since and how to bring it back. A file that reads again by then is not written over: the change is refused, so it can be made again with what the file holds.

- The record of shares is kept where it is instead, and while it cannot be read nothing is shared, taken back, moved or removed that it would have to record.
- A saved model key removed while the file of saved keys cannot be read is no longer used, and the Studio says that it is still in that file and must be removed again once the file can be read.

#### Smaller records

The Studio's smaller records work the same way: the steers you gave piko that it has not shown landing, the model each person chose last for piko, the library each chat writes to, the documents made from others, and the calls waiting for your approval. Where one cannot be read, what changes meanwhile is kept until the Studio stops, nothing is written over the file, and it joins the file once that reads. A call held in the file cannot be approved until then, so none runs twice. **Notices** tells administrators which file and why.

#### How Notices tells of them

A file the Studio could not read is shown to administrators with the file's full path, why, and what to do. It goes by itself once the file reads again (looked at again every few seconds while the page is open); dismissed, it is told again if the file goes bad again after it was put right.

- A library built here that waits for one of its files is listed by the library's name, and a file all indexes read is listed once.
- For the chats file and the settings file the others see one sentence without the file's name.
- The lists of what people add and choose are shown to administrators only.
- So are the files that say what is indexed, the choice of which of this computer's ACTIVATE sign-ins the Studio uses, the secret saved keys are sealed with, and the files that keep people signed in. Each comes with what holds until it reads again: nothing indexed, no ACTIVATE sign-in of this computer used, no saved key opened or saved, or sign-ins kept only until the Studio stops.
- The files of what is indexed, and each library's own, are looked at as the Studio starts, so their notice does not wait for the first sync.
- A library's own file is listed by the name the library is shown by now, a person's file of notices as one person's record of notices, and the file of delegations as the record of delegations.
- The secret saved keys are sealed with is kept as it is when it is empty or damaged; removing it makes a new one, and the keys saved before then have to be entered again.
- The notice of the sign-in files goes only once the Studio restarts with them readable.
- Where a person's own list of libraries cannot be read, or was kept as a copy, that person is told in one sentence that some of their libraries may be missing and that an administrator can bring them back.

A copy the Studio kept of a file in the `unread` folder is listed for administrators too, read from that folder, so it is there after a restart: the full paths of the file and of the copy, what is out of use since, and how to bring it back (repair the copy, stop the Studio, put it back and start the Studio; this drops what was saved to the file since). It goes once the copy is removed, or with **Dismiss**; a later copy is a new notice.

## Getting started

The checklist at the foot of the page (`web/src/components/GettingStarted.tsx`, guide page **Getting started**) reads `GET /api/me/getting-started` (`server-go/internal/gettingstarted`): `{single, finished, steps}`, each step `{id, state, why?, optional?, at?}` in the order `signin`, `data`, `index`, `pwcode`, with `state` `done`, `todo` or `unavailable`. Each step is found from what the Studio keeps about the viewer:

- `signin`: where people sign in, the person's own ACTIVATE sign-in or key (done for anyone signed in where `DISABLE_PERSONAL_KEYS=1`, since the Studio's own account acts for everyone); on a Studio of one, the Studio's own ACTIVATE credential, and optional.
- `data`: the first file the person put into a library from the page, by upload, URL or copy (`POST /api/kb/upload`, `/upload-url`, `/copy` and a large file's `/upload-parts/{id}/finish` answered with success), kept as `addedFile` in `INDEX_BASE/users/<owner hash>/getting-started.json` (0600); a transfer of theirs that finished into a library; files counted in their own space; on a Studio of one, a file in the main library's folder.
- `index`: a library of theirs in `libraries.json` (My library, one on a cluster or host, a folder shared with them) or a bucket library of theirs; on a Studio of one, any library besides the main one.
- `pwcode`: a conversation of theirs with a piko session.

### When a step does not apply

`unavailable` carries why: no platform for `index` (where people sign in) and `pwcode`, or `chatEngine` `studio` for `pwcode`. Where the person has yet to sign in with ACTIVATE, `index` and `pwcode` stay `todo` with why, and their buttons wait. Signed out on a Studio with sign-in, every step is `todo` and only signing in is offered. `finished` is true when every step but an optional one is `done` or `unavailable`; the card is then not drawn.

### The card

- It starts folded on a phone or in a window under 640 px high.
- Whether it is open, folded or closed is kept in the browser per person (`ade-getting-started:<user id>`, `single` on a Studio of one, `visitor` before sign-in).
- It reads the steps again on each move between pages, on focus, and every 20 seconds.
- Its buttons go to Settings, Accounts (`?open=activate`), the Library's Add files panel and Add a library dialog (the `ade:library-action` event; Settings' form for a person the Library offers no dialog to), and a new piko chat started as **New piko chat here** starts one on the library's top folder.

## Settings, General

General is a page of tabs, each with an address of its own: `#view=settings:appearance`, `sidebar`, `ai`, `updates` and `server`. `#view=settings:general` opens Appearance, and `#view=settings:branding`, the address of the Branding tab before it joined Appearance, opens Appearance scrolled to its Branding group. The update notice and the footer's update link open `#view=settings:updates`.

Settings, Indexing has the tabs Libraries, Sync and search, Building, Embedding model (while that preview is on) and Storage and logs. Each setting saves as it changes, except where a **Save** shows.

- Appearance has the theme, [text size](#text-size-and-touch-devices), accent and surface tone, then Branding: the product name, the icon and the classification banner. All of it saves as it changes (the name and icon addresses once typing pauses, on leaving the box, or on Enter) except the banner, which has its own Save banner, so a marking typed a letter at a time never shows visitors a partial one.
- The tab icon, and the icon of Studio added to an iPhone or iPad Home Screen, are the Studio's brand icon where it has one. When the icon this Studio was given cannot be shown (a missing file, a file the server cannot read, an address that fails), Appearance says why under Branding ([Brand images](#brand-images)).
- The sidebar switches, the sidebar width (`navWidth`, a whole number of pixels from 200 to 400, default 240; Narrow is 200 and Wide 320; dragging the sidebar's edge does the same; with **One sidebar** the default is wider with larger text, up to 300 pixels or 22% of the window) and the AI features switch save as they change; AI features has Save settings for its other fields.
- Updates shows on a hosted Studio too ([Updates](#updates)); someone who does not administer it sees the version and who does.
- Server shows the port the Studio and its MCP endpoint share. With a launcher (the desktop apps) a new one is saved for the launcher and applied by a restart, and elsewhere it names the `PORT` variable to set (4080 when unset).

## Updates

How the macOS app checks, verifies, installs and rolls back is in [`MACOS.md`](MACOS.md), and the contract between a release and the updater (channels, the signed manifest, which versions install, Roll back, the state snapshots and relaunch) is in [`UPDATES.md`](UPDATES.md).

### Update modes

A Studio is in one of four update modes:

- `app`: the macOS app, and a Linux or Windows payload its account can replace; these install, with **Update now**.
- `clone`: a copy run from the repository, told the newest version and the commands that update it.
- `package`: a Linux package copy, told the newest version; it updates with `apt` or `dnf`.
- `hosted` (below).

### Hosted Studios

A Studio is hosted when sign-in is on or `PW_PLATFORM_HOST` is set. It is `app`, and installs, when it runs where that works: from a Linux payload whose folder its account can replace, under a run loop; or as the macOS app.

The run loop says so itself: `studio-run.sh` and the ACTIVATE workflow's loop set `STUDIO_RUN_LOOP` to their own process id, which counts when it is the server's parent (followed by ` window` when the desktop window restarts the server). `STUDIO_HOSTED_UPDATES=1` in the environment counts as a run loop too.

Such a Studio, unless it is the desktop app, reports `deployment: true`: it installs as the Linux app does, never sets `reopen`, treats a `requiresRelaunch` release as a restart, and removes from the new copy the payload's window files (`bin`, `share`, `install.sh`, `uninstall.sh`) that the copy running does not have.

Otherwise a hosted Studio is `hosted`: `latest` is given, `canInstall` is false, and `reason` is one sentence that says why and what to do (a container image, a source folder, a package, a folder its account cannot write, a launch from an older copy of the workflow, or no run loop). Having nothing to install, it checks only when an administrator's page asks for the status.

### Who sees and installs updates

Where sign-in is on, the Studio's administrators (`mainlib.Administers`: `PW_USER` and `STUDIO_ADMINS`, the same as for its settings) and the usernames in `STUDIO_UPDATE_OWNERS` (commas or spaces; a `user:` prefix is dropped; compared without case with the user's username and id) see and install updates, since installing one restarts the Studio for everyone.

For anyone else `GET /api/updates` gives `current` and `adminsOnly: true`, with who may install, and who they are signed in as, in `reason`; the other update routes answer 403. A platform administrator who impersonates a person arrives as that person (the session proxy's token names only the person impersonated, as `sub` `user:<username>`), so impersonating the Studio's owner gives their rights here.

### Update routes

- `GET /api/updates`: `mode`, `current` (`version`, `builtAt`), `policy` (`check`, `install` `manual` or `auto`, `channel` `stable` or `prerelease`), `latest` (`version`, `publishedAt`, `notes`, `url`), `releases`, `available`, `canInstall`, `reason`, `command`, `state`, `progress`, `installing`, `error`, `checkedAt`, `previous`, `reopen`.
- `installing` is the version the install under way goes to, while one is, whoever started it. `canInstall` is false meanwhile and `reason` says nothing of it: `state` and `progress` do. A page that presses **Update now**, **Install** or **Roll back** while another's install runs follows that one; for a picked version and a roll back it says, where they were pressed, that they did not start, until the one under way ends.
- A page reads it every two minutes, when its window is shown or focused, and once when the Studio answers again after the page lost it. One that finds another version running than it was loaded on reloads onto it, as a page that saw the update does; text not saved in the Library holds that.
- **Update now** refused because nothing newer is left to install shows the status as it is now in place of the refusal.
- `latest` is the newest release on the channel; for the app, the newest that carries the signed app.
- `releases` lists every release newer than the running version up to and including `latest`, newest first, each with `version`, `publishedAt`, `url` and `entries` (`title`, `pr`, `body`) parsed from its notes. A release whose macOS build failed is in the list when a later one is installable, since its changes come with it.
- `command` is the commands that update a clone of the repository (`git pull`, `pnpm install`, `pnpm build`), and null for the app, including an app its user cannot write to.
- When a check is due (15 minutes since the last one by the clock, or 5 minutes while a new release waits for its macOS build or the release server is unreachable), `GET /api/updates` starts it in the background and answers with `state: "checking"`.
- `POST /api/updates/check`, `/install`, `/rollback` answer the same status.

### The change log

- `GET /api/changelog` (`?after=vX.Y` keeps the versions newer than that): `included` (false when the build carries no change log), `current` (the running version), and `versions`, newest first, each with `version`, `date` and `entries`. Versions with no entries are left out. It answers in every mode.
- It reads `CHANGELOG.md` at the top of the app (`STUDIO_CHANGELOG_FILE` names another). The change log is regenerated after each release, so a build carries it as of the version before its own; in the app and a clone, the notes of saved releases up to the running version fill in what the file lacks.
- Release notes and the change log share one format ([`RELEASING.md`](RELEASING.md)): a `### <title> (#N)` heading per change, or `### <title> (#N, #M)` for several pull requests under one entry, its description below, and in the change log a `## vX.Y (date)` heading per version. Entries titled "Change log through vX" regenerate the change log and are left out; notes with no such headings are one entry titled "Release notes".
- `CHANGELOG.md` ships in the macOS app (`Contents/Resources/app`, checked by `deploy/mac/check_app.sh`), the Linux app that the workflow deploys (`deploy/linux/build_app.sh`), and the container image (`deploy/app-go.def`, from the Linux app; `container-go.yml`'s smoke test asks `/api/changelog` for it).

### The footer's update line

The footer's version line carries the update status, except for someone `adminsOnly` is set for; nothing shows above the page.

- While `available` is true it reads **update available** and opens the Build panel, whose **What's new** opens a dialog with `releases` and, for a clone or a package, `command`.
- During an install it reads **updating…** and follows the same flow as Settings, one poll for the page, and reloads once `/api/version` reports the new version. Where text in the Library is not saved, an install or rollback asks about it before it starts, as **Reopen now** does, and the reload or reopen after waits, with no question, until that text is saved or discarded, also where the open file is renamed or moved meanwhile; Settings, Updates says so of a reload.
- An install or rollback that ends in `state: "error"` on this page, or whose request is refused, reads **update failed**; a failed check does not.
- On the collapsed rail a dot stands for each of these and opens Settings, Updates.

### After an update: What's new and Reopen

After an update, the footer compares the running version with the last one this browser saw (`ade-seen-version`). A first visit records it and shows nothing; a newer version shows **what's new** beside the footer's version for that page load, until it is opened or the line has an update to report, and records the new one. A Studio in mode `hosted` does not show it.

With `reopen` set (the update changed the app's window), a footer line, "Update ready", has **Reopen now**, which sends `relaunch`. Where the page cannot send it (a browser, or a window that answers it with an error), the line says "Reopen to update" instead. The line shows on each page load while `reopen` is set, with a dot on the collapsed rail, and goes when a status read reports `reopen` false.

An install or rollback started on the page stores its version in session storage (`ade-reopen-after-update`) before the reload; the page that loads on that version sends `relaunch` at once without recording the version, so the reopened window shows **what's new**. An install the server started while idle does not reopen on its own.

`relaunch` carries `place`, the page's hash where it is a chat (`#chat=<id>`), a file or item open in a library (`#open=`) or the library page (`#view=library`), at most 2048 characters (`reopenPlaceOf` in `lastLocation.ts`, and `desktop/wails/reopenplace`, which accept the same forms), and `by`, the person the page is for. A window that opens again as a new program keeps both in `updates/reopen-place` (mode 0600, written beside and renamed, never logged); one that only restarts the server keeps nothing, and the page reloads with its hash. The first window of the data folder to start reads and removes the file, whether or not it can use it and whichever version it is, and its start page opens the Studio at `#reopen=<place>&by=<person>`. Before the first render the page leaves the address bare and puts the place back as a refresh's (`takeReopenPlace`): nothing for another person than the browser last had, a library place through `restoreLastHash`, and a chat only once `GET /api/chat/conversations/<id>` answers, with **New chat** until then and where it does not (deleted, or not visible to this person), with nothing said. A place kept more than 15 minutes is removed unused, so one left by an update that never reopened the app is not opened later. On Windows Reopen restarts the server, and an update that replaces the window goes through the updater's helper (`swap.ps1`), which starts the new copy with no argument. There the page sends `{action: "place", place, by}` as it moves (pushState, replaceState, hashchange; `windowPlace.ts`), only once it knows who it is for, with an empty place as it loads and as its person signs out; the window holds it in memory (`KeepPlace`) and, as it quits for the update, writes `updates/reopen-place` before `updates/open-window` (`reopenplace.BeforeSwap`), or removes an older one where it holds none.

### What's new and About

- What's new is a page of Help (`#view=help:whats-new`), also opened from the footer's version panel and Settings, Updates. It shows the first ten versions, and **Show older versions** adds twenty at a time.
- About is a page of Help too (`#view=help:about`), at the foot of its list and opened from the footer's version panel: the version and commit from `GET /api/version`, the license, the source repository, GUFI, and that ACTIVATE Studio is built and maintained by Parallel Works. It names ACTIVATE Studio whatever the deployment is called.

### Roll back and the saved state

**Roll back** downloads the earlier version again, so it needs the network; before every change of version the Studio saves its state and puts it back if an older version cannot read it. Both are in [`UPDATES.md`](UPDATES.md#the-copy-kept-beside-the-app-and-roll-back).

A version before v1.236.1 does not know piko's endpoint. Rolled back to one, piko chats on your own endpoint lose their piko session there, and their pictures and messages not sent may not show. The Studio keeps each such chat's session, endpoint and address in `conversations-endpoints.json` beside the chats file, which the older version neither reads nor writes. From the next update on, chats not written in there are as they were, and one the Studio answered there goes back to piko when piko is chosen in its menu.

### A page left open during an update

A window left open while the Studio is updated, or while it cannot be reached, keeps working. A part of the page that loads the first time it is used, such as a viewer, a form or the folder picker, waits while the Studio cannot be reached and loads once it answers.

Where it cannot come, because the Studio was updated since the window was opened or because the browser keeps a download that failed until the page reloads, that part says so with **Reload**, a line above the page says it too, and the rest of the page stays, with the message box and what was typed in it. A reply whose formatting cannot load shows as written. Should the page itself stop working, it says so with **Reload** rather than going blank; words typed in a chat's message box are kept over the reload, other changes not yet saved are not.

## The app shell on the device

A browser keeps the Studio's app shell on the device with a service worker, so an installed app or a returning tab shows the loading screen and starts the app without waiting on the network. The build writes it as `sw.js` (`web/shell/sw.js`, filled in by `shellWorker` in `web/vite.config.ts` with the build's page, entry script and stylesheet, and icons); the page registers it after it loads (`web/src/shellWorker.ts`), with the scope of the page's own folder.

The sidebar's **Reload** (`ReloadItem` in `web/src/App.tsx`) is shown where the page runs as an installed app (`display-mode` `standalone`, `window-controls-overlay` or `fullscreen`, or `navigator.standalone` from an iPhone or iPad Home Screen; `runsInstalled` in `web/src/install.ts`), and always in the phone's **More** sheet. It calls `reloadOntoNewest`, which keeps the hash and with it the page.

- `index.html` is network first: the server's answer is used when it arrives within 500 ms, so a reachable server keeps the page and its scripts on one build and a sign-in redirect is followed. On a slower network the copy kept with the build is shown, and the server's answer is still read; when it is anything but the page (the platform's sign-in redirect, a Studio sign-in redirect, an error), the window is sent there. Offline, the kept copy is shown.
- Only the page's own address with no query is answered this way; every other navigation, the platform's sign-in return among them, goes to the network untouched, and the worker uses no navigation preload, so no navigation reaches the server twice.
- Files under `assets/` whose names carry their hash are served from the cache and kept on first use; a page served in place of a missing file (`text/html`) is never kept. Nothing else is touched: `/api`, `/v1`, `/internal`, event streams, downloads, the manifest and every other request go to the network.
- Each build has its own cache (`studio-shell-<hash of index.html>`). A new build's worker installs only when the server's page names its entry files; it then waits. When the page already runs that build (the server answered the page itself), it takes over at once; otherwise the footer says **Updated to vX** with **Reload**, which puts the new worker in charge and reloads. The reload after an update installed from the page does the same.
- Older caches are removed when a new worker takes over. When the server's page is another build and the server has no worker script (a roll back to a release from before it), the worker removes itself and its caches.
- The desktop apps' windows do not register it: their page comes from a server on the same computer, and the window's local proxy writes its own script into each page, which a kept copy would hold stale.

## Feature previews

Settings, "Feature previews" turns on capabilities still in preview; each is off by default. The section is in the Studio group and shows whether AI features are on or off. Where people sign in, only administrators see its switches; others see a line saying so. **One sidebar** is the exception: it is the browser's own, and everyone has it.

### One sidebar

`web/src/oneColumn.ts` holds the layout's state, all in the browser: `ade-one-column` (on, `1`), `ade-column-more` (More open), `ade-column-kept` (the pages kept out of More, a JSON list of their ids) and `ade-column-folded`. Nothing is sent to the server. The styles are in `web/src/column.css`, every rule under a class only this layout has.

- `web/src/App.tsx` draws `Column` (`web/src/components/Column.tsx`) in place of the two-column sidebar. The pages beside it are the same elements in both, so switching keeps what is open and typed.
- The list of chats is the chat page's own, put in the column through a portal (`chatsSlot`). The chat page is mounted on every page in both layouts, so the list adds no request on the others. A chat opened from another page brings the chat page to the front, and the page before it is one step back in the browser's history.
- New chat and Search are sticky at the top of the column's one scroll, and the foot is outside it. In a window 480 pixels high or lower the two scroll with the rest, and at 260 or lower the head and the foot do too.
- A chat's row has its age in at most four letters (`shortAge` in `ChatList.tsx`), hidden on a touch device. The day in full is in the row for a screen reader, and in its tip on hover and focus.
- Settings and Help put their sections in the column the same way (`sectionsSlot`, `SectionStrip`). **Back to Studio** goes to the last address that was neither.
- The foot (`ColumnFoot`) shows the person's avatar and name where `GET /api/whoami` names one, which is on a Studio people sign in to. Else, with sign-in off or nobody signed in, it shows a gear and "Settings". The ACTIVATE account of a Studio with sign-in off is not shown: no answer the page reads names it.
- Every page has a header of its own but two. The chat page's is `ChatHeader`. The Terminal page's is the terminal's bar: `TerminalPanel` takes the column's button (`lead`) and the status panel's (`tail`) at its two ends, on the page only.
- The line at the foot is `footLine` (`web/src/footLine.ts`), one sentence, the first that applies: signed out with text not saved, not signed in, an ACTIVATE sign-in needed, the index, the models, an update that failed, reopen or reload to finish one, an update under way, one that is ready, no model set up, the index at work, no index yet, no sync finished since the server started (the first comes one interval after a start, and none while the background sync is off), else that all is up to date. It has room for few letters, so it has shorter words than the menu above it (`brief` in `indexSummary`, `aiBrief`), what is wrong first.
- Under 900 pixels wide (`NARROW_QUERY`) the same element lies over the page. The rest of the page is `inert` while it is open; a press outside, Escape or a pick closes it, and the focus goes back. There is no swipe from the edge to open it, since a browser on a phone or tablet takes that as Back.
- The Search box (`web/src/components/SearchBox.tsx`) has the chats as the list has them, newest first: 6 while it is empty, and up to 30 of those whose title has what is typed, titles that start with it first. Where more match, the heading says how many. Once something is typed it asks `GET /api/search?name=` for files, and shows up to 6. The answer's `omitted` is one line under the results, cut where it is long; it opens the Search page with the words typed, or the library's card where the Studio shows no Search page.
- On a Studio without the assistant there are no chats, and every page has its own row, with no More.

### Embedding models from an endpoint

`embedEndpointPreview`, or `EMBED_ENDPOINT_PREVIEW=1`, lets search by meaning use a model served by an OpenAI-compatible embeddings endpoint, set under Settings, Indexing, Embedding model, with each library choosing its model. Off, that tab is hidden and every library embeds with the Studio's offline model; an endpoint already saved is kept for when it is on again. [`EMBEDDING-MODELS.md`](EMBEDDING-MODELS.md) has the per-library choice, the passage cut and where the vectors live.

### GUFI common external database schema

`extdbPreview`, or `EXTDB_PREVIEW=1`, writes each library's external databases in GUFI's common schema (`ext_ur.db`, `ext_gr.db`, `ext_or.db`, `ext_<uid>_<gid>.db`, a spread tree under `ext/`, the file system id in `extra_info`), so `gufi_query` and `gufi_vt` read them with `--external-copy ext`. [`EXTDB-PREVIEW.md`](EXTDB-PREVIEW.md) has the layout, the schema, the commands for GUFI's tools, the write's locks and stops, going back to an earlier version, and the risks; issue [#1048](https://github.com/parallelworks/activate-studio/issues/1048) tracks it.

- A library is converted after its next index update, or with Write now, from what its index already holds, and is recorded in its `extdb.json`. Turned off, converted libraries stay in GUFI's format and others stay in the Studio's.
- While it is on, the section lists each library's GUFI index and `ext` spread tree with copy buttons, its format, and Write now (`GET /api/extdb`, `POST /api/extdb/{id}/write`, administrators only). Libraries built on a cluster or another computer are listed with the system's name.
- Search by words and by meaning, passage previews, the meaning map and the Query page read the new format.
- `ext_vectors` is written with the text: a folder library's own vectors (`gvec`), copied, and a bucket library's chunks, embedded when it is written, so Write now on a large bucket library takes a while. `EXTDB_VECTORS=0` leaves them out.

#### What a converted library keeps

A folder library or the main library on this computer, once its shards are read back with this computer's `gufi_query`, loses `words` from each `db.db`, and, where its vectors were written (`gufi_sqlite3` there, `EXTDB_VECTORS` not 0), `gchunks`, `gvec` and `gvecmodel`; `extdb.json` records `extOnly` and `dropped`. Where the read-back falls short, nothing is dropped and the library's row says why.

- Each later write refills only the folders whose `db.db` has those tables again, or has no shard, and drops them; the main library's write runs as an index job of kind `extdb` ("Writing GUFI's format").
- A library's first conversion removes them a few folders at a time, each index file written again beside itself and put in its place. An index file that is a link, or whose permissions or owner cannot be given to a new file, is changed in place.
- A write leaves the index files of every folder no index update touched as they are, so one changed by hand stays so until its folder is indexed again or the library is rebuilt.
- Folders whose names hold %, ? or # are converted like any other.
- A library converted by v1.217 or v1.218 (`format` set, no `extOnly`) whose index still has those tables is scheduled for the same write about 30 seconds after the Studio starts (`extConvertEarlier`, an index-work hook), with the preview on or off; a library with no record, a bucket library and one being built are left alone.
- A site that writes its own databases with `index-extract` uses one version of it for every step: the `spread` of v1.235 and earlier skips the records a later `files` wrote, and says nothing.

#### Libraries built on another system

A library built on another system (over `ssh` or `pw ssh`) is written there by the Studio's helper (`studio-remote extdb`), as its owner: the shards beside each `db.db`, and its spread tree, `ext-text.db` and `extdb.json` in `<index folder>/.extdb`.

- Its `words` table, and with vectors its `gchunks`, `gvec` and `gvecmodel`, are dropped once the shards are read back, and its build manifest (`.studio-index.json`) says what was written under `"extdb"`.
- Its builds with the preview on write the format, Write now converts it in place, and once converted it stays so with the preview off.
- Where the system's `gufi_query` cannot read the shards, it keeps the Studio's format, the build says why in one line, and its Details card says why.

### Voice conversations

`voicePreview`, or `VOICE_PREVIEW=1`, puts a Voice button in the chat's composer, beside send, for both chat engines (the Studio's own and piko). Pressed, it starts voice mode on the open chat, or on a new one bound to the chat its first request creates: the person talks, and the chat's own engine answers, with its model, tools, libraries and history, as for a typed message. The browser asks once for the microphone.

- The answer shows in the chat, and the voice tells the gist in a sentence or three: tables, code and links stay on screen, and a long answer ends with a note that the rest is in the chat.
- The voice acknowledges a request at once and keeps talking while the chat works on it, which can take minutes when the assistant runs tools.
- A bar above the composer shows whether the voice is listening, thinking or speaking, a level meter, what it heard and said, and the request it is working on in the chat. **Mute** holds the microphone.
- The Linux app's window cannot use a microphone yet, so on Linux the Studio is opened in a browser to talk with it; on a computer with no microphone the bar says none was found.

#### What voice mode sends and stops

The page declares one client tool, `ask_assistant`, run in the background (`speakrail.async_tools`, which the speakrail workflow's patch adds to Speakrail; an older service refuses the session and the bar says to update it). Each call puts the words the service heard since the previous call (its `speakrail.endpoint` events), or else the tool's `request`, into the open chat as the person's message, waits for the reply, and returns it as the tool's output. That output has Markdown, code blocks, tables, links and citations taken out and at most about 1,800 characters; the chat shows the full reply. The session's instructions carry the open chat's last turns.

- Talking over the voice, or Stop talking (`speakrail.interrupt`), stops it.
- A request the voice cancels (`speakrail.task_cancelled`) stops the chat's reply.
- End (`session.close`), the Voice button again, or opening another chat for two seconds, ends voice mode and leaves an ordinary chat; a reply still running finishes in the chat, and the chat's stop button stops it.
- The service holds one conversation at a time (`session_busy`).

#### Who may talk

Since requests run in the person's own chat with their own access, the button is offered to everyone who may chat: on a Studio of one, to its person, and where people sign in, to each person signed in (`features.voice.enabled` in `/api/config`). The audio and the chat's recent turns go to the service the administrator configured.

Settings, and a conversation that does not open, ask `GET /api/voice/status` (everyone who may chat; the address only to administrators): `answers`, and `detail`, a sentence with what the service took or what is missing. `needs: activate` with `platform` says that an ACTIVATE sign-in would help, and the page offers Connect ACTIVATE in place: the person's own sign-in where people sign in (`/api/me/platform-sign-in`), the pw CLI's device sign-in on a Studio of one (`/api/access/cli/login`). After it the check runs again, or Start again does.

A saved `voiceEnabled` or `voiceUrl`, and `VOICE_ENABLED` or `VOICE_URL`, are not read. The grounded model's `studio-voice` remains for other voice front ends.

#### The voice service and the relay

The voice is a [Speakrail](https://github.com/speakrail/speakrail) service at `voiceService` (`VOICE_SERVICE_URL`, Voice service address in Settings), as the Studio's server reaches it; empty means `http://127.0.0.1:8770`, the port the speakrail workflow serves on the Studio's host. The page opens `GET /api/voice/ws` on the Studio, which relays it to the service's live API, `/v1/live/sessions` (`internal/voice`).

- For a service on this host, the relay sends the service's token as a bearer: `VOICE_SERVICE_TOKEN`, else the token file `speakrail run` writes (`$SPEAKRAIL_HOME/config/api_token`, `~/pw/software/speakrail/config/api_token`, `~/.speakrail/config/api_token`), each tried until one is accepted.
- Only the Studio's own pages open it (the `Origin` must be the Studio's). The relay sends the service none of the browser's cookies or sign-in headers and sets the service's own `Origin`.
- In `session.start` the relay keeps of the `speakrail` options only `events`, `playback_ack` and `async_tools`, so the service never gets tools of its own in the Studio (`default_tools`, its `ask_studio`).

#### A service at an https address elsewhere

At an https address elsewhere the relay signs in as every request to an address reached for a person does (`internal/outbound`). Loopback and `http` addresses get neither credential below, and a redirect is not followed.

- Where the platform's session list (`GET /api/sessions`, read as that person) has the address, it is an ACTIVATE endpoint, their own or one shared with them, and gets their ACTIVATE credential as a bearer: their sign-in, else their key, and on a Studio of one the Studio's own. There is no token to copy.
- Any site can answer with a redirect to ACTIVATE's sign-in page, so one only says that an address is an endpoint and what is missing.
- The platform's session proxy checks the credential, removes it, and gives the service a signed token that names the person and the endpoint (`X-PW-User-Token`), which a Speakrail started from the current speakrail workflow accepts from the person who started it. Anyone else the endpoint is shared with is refused, so on a Studio several people use, only that person can talk through such an address.
- Any other https address gets the token or header an administrator stored for it under Access token (`GET` and `PUT /api/service-credential`, `{url, value}`: a token is sent as a bearer, `Name: value` as that header, and an empty value forgets it). It is sealed in `INDEX_BASE/service-credentials.json` by the address's origin, so a changed address does not get it, and is never sent back or logged.

#### Voice on this computer

Where the Studio runs on the person's own computer (the Mac or Linux app, or a Studio run by hand), Settings, Feature previews offers Set up voice (`internal/speakrail`, `internal/voice/local.go`). It is not offered on Windows, inside a container, or while another Speakrail runs on the computer, since one that starts removes the other's containers by name. A Studio that signs people in without ACTIVATE does not offer it; one ACTIVATE started runs it as a workflow (below).

- Detection looks for Apple silicon with 16 GB of memory and the command line tools (`xcode-select --install`) on a Mac, and on x86-64 Linux for an NVIDIA GPU with 12 GB or more (`nvidia-smi`), Docker with the NVIDIA runtime (`docker info`), git, 16 GB of memory and disk. Where the computer cannot run it, Feature previews says why.
- The setups it offers are Speakrail's `mac-e4b`, `nvidia-e4b-12gb`, `nvidia-e4b-16gb` and `nvidia-12b-24gb-highctx`, the largest the GPU fits first (a smaller one, on a larger GPU, takes only the memory it would on its own size of card), and never `nvidia-12b-24gb`, whose voice may not be used commercially.

| Route (administrators) | Does |
|---|---|
| `GET /api/voice/local` (`?check=1` looks at the computer again) | What fits, what is set up, the download's progress, and whether it runs |
| `POST /api/voice/local/setup` (`{"setup": "<id>"}`) | Installs or updates it as a job, sets `voicePreview` on and `voiceService` empty, and starts it |
| `POST /api/voice/local/cancel` | Stops a setup; a later one goes on from what came down |
| `POST /api/voice/local/start`, `stop` | Starts or stops the service |
| `POST /api/voice/local/remove` | Stops it, deletes its folder and the images it pulled, and sets `voicePreview` off |

#### What a local install holds

It is installed in `<data folder>/speakrail`, or `~/.activate-studio/speakrail` where the data folder's path has a space, as on a Mac; `SPEAKRAIL_HOME` there is this folder, and `logs/studio-setup.log` and `logs/studio-run.log` are its logs.

- What it holds is pinned: Speakrail's source by commit, with a patch for background client tools; uv and the model files by checksum (a setup whose files differ fails); Python packages to those published before a date; and the container images by digest. A Studio release that moves a pin shows Update.
- Disk: the models are 13 to 17 GB to download by setup, and with the software (2 GB) take 15 to 19 GB; on Linux the container images take 23 GB more once unpacked.
- An install without the internet is not offered: it would need uv, its Python, the packages, Speakrail's source (with audio.cpp and mlx-lm on a Mac), the models, and the images carried over.

#### How the local service runs

The service is a child of the Studio. It starts when a conversation opens (the voice socket tells the page what it loads meanwhile) and stops with Stop, when the preview is turned off, or when the Studio quits. Speakrail unloads its models after 10 minutes without a conversation on a Mac and 30 on Linux. The next conversation loads them first: Speakrail's own loading on a connection ends one that waits for more than 20 seconds.

It listens on free ports of `127.0.0.1` chosen at each start; Speakrail's own interface takes its token, and its model servers, on their own ports, take none, so other people signed in to the same computer can reach those. The local service is used while it is set up and `voiceService` is empty or the default.

#### Voice on a Studio ACTIVATE started

On a Studio ACTIVATE started (`PW_PLATFORM_HOST` and `PW_RUN_SLUG` set, and not in a scheduler's job), the same routes launch the speakrail workflow in place of installing (`internal/voice/hosted.go`). If a service already runs on the host, switching the preview on is the only step.

- `setup` runs `github.com/parallelworks/workflows/workflows/speakrail/yamls/general.yaml@canary`, or the workflow `VOICE_WORKFLOW` names for a platform that cannot read GitHub, as the administrator who asks, with the setup, page port 8770, and the Studio's host (`resource`, a `pw://` address, which the Studio reads from its own run and otherwise asks for).
- The answer's `trust` is what the person has to approve first (the workflow's access to their account variables); the page sends `"trust": true` once they have.
- `stop` cancels a run still starting and deletes the endpoint `speakrail-<run>`, which ends the service; `remove` also turns the preview off, and leaves what the workflow installed on the host. The service holds the host's GPU memory until it is stopped.
- The service runs in the account that launched it, and the Studio reads its token there, so where `STUDIO_UPDATE_OWNERS` names who started the Studio, only they may start or stop it.

The run's slug is kept in `voice-run.json` in the index folder. Where the Studio cannot read it, it cannot tell whether a run goes on: Feature previews says so, nothing is started, stopped or removed, and **Notices** tells administrators which file and why. An administrator makes it readable or repairs it; or, once sure on ACTIVATE that no run of the voice service goes on (an empty file holds nothing to repair), removes the file.

### URSA in chat

`ursaPreview`, or `URSA_PREVIEW=1`, adds URSA, the [`ursa-ai`](https://pypi.org/project/ursa-ai/) package on PyPI (tested with 0.18.1), to what can answer a chat. URSA plans scientific work, writes and runs code, and proposes and tests explanations, and it writes files and runs commands without asking first.

- It needs Python 3.11 or newer, and on Linux the `bubblewrap` package to run commands. The code it writes runs in the same Python, so what that code should have (such as `numpy` and `matplotlib`) is installed there too.
- `ursaDashboard` (`URSA_DASHBOARD`) is the path of its `ursa-dashboard` command, or the http(s) address of a dashboard that runs already, whose bearer is `URSA_DASHBOARD_TOKEN`; no other program is accepted. Empty looks on the PATH, then in `~/.local/bin`, `~/.ursa/venv`, `~/ursa/venv` and `~/ursa/.venv`.
- It runs as the Studio's own account, so on a Studio with sign-in it answers only the person the Studio runs as: the signed-in username, or the id without `user:`, equals `PW_USER`, compared without case. Anyone else, `STUDIO_ADMINS` included, is refused with a sentence that names that person, and where `PW_USER` is unset everyone is.
- The engine id a chat keeps is `ursa`, and the chat's session, folder and agent are kept with it. The agents are plain chat (the first), Execute, Plan and execute, Research (which also searches the web, arXiv and OSTI), Hypothesize and Hypothesis symposium; a change between messages applies to the next message.

#### How URSA runs

- Dashboard: the Studio starts one, at the first message or Check, on a free loopback port with a bearer made at each start, its state in `<index>/harness/ursa` (mode 700, log `dashboard.log`), and ends it when the preview is switched off or the Studio stops. Its environment is the Studio's without any variable whose name holds KEY, TOKEN, SECRET, PASSWORD, CREDENTIAL or BEARER. A command it runs may take `URSA_COMMAND_TIMEOUT_SECONDS` (600).
- Model: `POST /api/harness/{conversation}/v1/chat/completions` on the Studio, OpenAI-compatible, which sends each call on with the chat's model, the person's sign-in, the allocation and the effort, so URSA holds no key of theirs. It answers only while a reply is being written in that chat, to a key sealed for the harness. The tool cards in the chat come from these calls. A dashboard named by its address keeps its own model.
- Tools: the Studio's MCP server with a token for that chat, its read-only tools only, in the chat's scope (the libraries chosen under the message box). URSA asks for no approval, so it gets no tool that changes anything.
- Files: it works in `ursa/<date>-<first words>` of the main library (My library on a Studio of one), or, where that is read only, `<index>/harness/ursa/work/<conversation>`. The main library is shared where people sign in, so everyone reads what it makes. The reply links up to 20 of the files the turn made or changed, and the folder is indexed after it. A chat that made none leaves no folder, and the next message goes on in the same folder.
- Events: the dashboard gives an agent's printed lines, shown as the reply's reasoning, and its answer whole at the end.
- `POST /api/harness/ursa/check` starts it and answers `{ok, detail}`.

`server-go/internal/harness` is what the Studio asks of such a harness (open a session, send, follow, cancel, list files, describe its agents), `internal/harness/ursa` the driver, and `internal/chat/harnesschat.go` the chat's side, which knows no harness by name outside `outsideHarnesses`; another is a driver and an entry there. piko and the Studio keep their own paths.
