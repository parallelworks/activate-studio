# Reference: sign-in, accounts and access

## Sign-in

Identity comes from the session proxy's JWT (`AUTH_JWKS_URL`) or an OpenID Connect sign-in (`OIDC_ISSUER` and `OIDC_CLIENT_ID`). Either one turns sign-in on, which is what "sign-in on" means throughout this reference. The Go server checks both in `server-go/internal/auth` (`front.go` for the proxy JWT and the gate, `oidc.go` for OIDC). The variables are listed in [DEPLOY.md, Sign-in](DEPLOY.md#sign-in).

### Who a request is, and what is refused

- A request with a valid proxy JWT is that JWT's user. An invalid one is logged and the session cookie is tried. A request with neither has no user.
- With `AUTH_REQUIRED=1` or `OIDC_REQUIRED=1`, an API request without a user is a 401: `{error: 'invalid token'}` for a proxy JWT that failed, `{error: 'sign-in required', signIn: '/api/auth/login'}` where OIDC is configured, `{error: 'authentication required'}` otherwise.
- Where OIDC is configured and sign-in is required, a page load (GET or HEAD) without a user is redirected to `/api/auth/login?returnTo=<the page>`; another method gets the `sign-in required` 401. Files under `/assets/`, other script, style, image and font files, and the `/v1/` and `/internal/` paths, which keep their own checks, are served without sign-in.
- `/healthz` and the `/api/auth/` routes answer without a user, as do `GET /api/brand-icon` and `GET /api/favicon`.
- A request to `/api/mcp` with a bearer token goes on to the MCP server (`server-go/internal/chat/mcpserver.go`), which admits a piko session's chat token and answers any other with `{error: 'authentication required'}` where sign-in is required.

### Sign-in routes

Present only where OIDC is configured:

- `GET /api/auth/login?returnTo=<path>`: reads the provider's discovery document (kept an hour), keeps a pending sign-in for ten minutes (state, nonce and the PKCE verifier, in memory), sets a `studio_tx_<state>` cookie scoped to the callback path that binds it to this browser, and redirects to the provider's authorization endpoint with `response_type=code`, the scopes, `state`, `nonce`, and an S256 `code_challenge`. `returnTo` is kept only as a path on this origin; anything else returns to `/`.
- A provider whose discovery document names another issuer, lacks an endpoint, uses http other than on loopback, or lists PKCE methods without S256 is refused with a page that says sign-in did not complete. A provider whose discovery document does not list its PKCE methods is accepted, and is sent the S256 challenge all the same (`server-go/internal/auth/oidc.go`).
- `GET /api/auth/callback`: requires the state's cookie and refuses a state that is unknown, used or expired. It refuses a response whose `iss` is not the issuer, or that has none where discovery says the provider sends it (RFC 9207). It then redeems the code with the verifier, authenticating with HTTP Basic where the provider offers it and the secret in the body otherwise.
- The ID token must verify against the provider's JWKS (RS256 unless discovery lists others), name the issuer and the client ID, be unexpired (30 seconds of clock tolerance), carry the request's nonce, and name this client in `azp` when it has several audiences. Userinfo, where there is an endpoint, adds claims; a userinfo `sub` that differs from the ID token's fails the sign-in.
- The session cookie `studio_session` is then set (HttpOnly, SameSite=Lax, Path=/, Secure when the redirect URI is https, Max-Age `OIDC_SESSION_MAX_AGE_SEC`) and the browser goes to `returnTo` (303). Every sign-in makes a new session ID and ends the one the browser had.
- `GET` or `POST /api/auth/logout`: ends the session, clears the cookie, revokes the refresh token (or the access token where there is none) at the provider's revocation endpoint, and redirects to `OIDC_POST_LOGOUT_REDIRECT_URI`, or `/`. With `OIDC_END_SESSION=1` and an end-session endpoint it redirects there instead, with `id_token_hint`, `client_id` and `post_logout_redirect_uri` when configured, which also ends the provider's session.

### What a session keeps

The session keeps the ID token, the access token and the refresh token on the server, in `INDEX_BASE/oidc-sessions.enc` (AES-256-GCM, key in `INDEX_BASE/.oidc-session-key`, 0600), so sessions outlast a restart. None reaches the browser or a log, and none is used for anything but userinfo, revocation and the end-session hint.

With a refresh token, the first request after the access token's expiry (less 30 seconds, or half its lifetime when shorter) redeems it, concurrent requests waiting on the same redemption, and keeps the replacement; a refreshed ID token must name the same subject. A failed refresh ends the session. Without a refresh token the session lasts its maximum age.

### The request's user

The request's user (`User` in `server-go/internal/auth/identity.go`) has `id` (the token's `sub`), `username` (`OIDC_USERNAME_CLAIM`, else `preferred_username`, `email`, `sub`, without a `user:` prefix), `name`, `source` (`proxy` or `oidc`) and `groups` (from a `groups` claim). It has `account`, `uid` and `gid` only where `AUTH_ACCOUNT_CLAIM`, `AUTH_UID_CLAIM` and `AUTH_GID_CLAIM` name claims that are present (a uid or gid must be a whole number, as a number or a string; a claim name may be a dotted path). The same mapping applies to the proxy JWT.

`GET /api/whoami` adds `signIn` (`proxy`, `oidc`, `required`, `source`, `loginUrl`, `logoutUrl`) and these fields to `user`. The footer shows **Sign in** where OIDC is configured and the request has no user (in a new tab when the page is inside a frame, as in ACTIVATE's session view). The identity panel has **Sign out** for an OIDC session, which ends the session here and, without `OIDC_END_SESSION=1`, not the organization's. Where sign-in is required and the footer's minute check finds no user, the page goes to sign-in; with text in the Library not saved it waits until that is saved or discarded, and the footer says so.

Signing in to the Studio says who the person is. It does not let the Studio act for them on the platform: that takes their own **Sign in with ACTIVATE** or key under Settings, Accounts (see [Accounts and model access](#accounts-and-model-access)).

### Changes through ACTIVATE's session view

When a change goes through ACTIVATE's session view and the Studio takes too long to answer, the page says the Studio did not answer in time and the change may have been made, and reads the folder again. A delete that went anyway is done: **Delete** again closes the dialog.

## Accounts and model access

Settings, Accounts (`#view=settings:accounts`) holds the credentials below: the ACTIVATE sign-in, pw CLI context or API key, the OpenAI-compatible endpoint, and subscriptions. Settings, Model access (`#view=settings:access`) says where models come from, with the models found or what failed, and chooses between ACTIVATE and a stored endpoint.

### Settings, Accounts and Model access

- Each account is a row that opens (`AccountRow`). `#view=settings:accounts?open=endpoint`, `?open=activate` or `?open=claude-code` opens that row and scrolls to it (`accountsHref` in `web/src/accounts.ts`), and the prompt to sign in with ACTIVATE links to `?open=activate`. Where the administrator requires everyone's own account, the ACTIVATE row starts open.
- Choosing ACTIVATE under Model access while an endpoint is stored calls `POST /api/me/model-key/clear` only after the person confirms with **Remove the endpoint and use ACTIVATE**.
- `GET /api/config` carries `accounts: true` unless `DISABLE_PERSONAL_KEYS=1`. With it, the Workflows page shows where the person has no ACTIVATE credential, and asks them to sign in. The Code page (`platform` or `localCode`) and the chat's choice of piko or the Studio show only to a person who has one.
- A server message that sends the person to sign in names "Settings, Accounts", which the web app reads (`needsActivate` in `web/src/accounts.ts`) to show the same prompt, **Sign in with ACTIVATE to use this**, with **Open Accounts**. Settings, Accounts' **What it turns on in this Studio** lists each ACTIVATE part with its state, and **Sign in to use** for a part without a sign-in.
- A change of model access dispatches `ade:model-access-changed` in the page, which the chat, the footer and the app configuration (whether the Workflows page shows) read again.

### Whose credential a call uses

On a Studio several people use, every person-facing ACTIVATE call takes only the person's own sign-in or key: the Workflows page and the DAG viewer, run watching, the assistant's platform tools and workflow tools, models through the platform gateway, piko and the Code page, desktops and sessions, libraries over pw ssh, subscriptions and the RAG proxy at `/v1`. Without one, each refuses (409, naming Settings, Accounts) and calls nothing. A pw CLI run for that person gets an empty `HOME` and `PW_CREDENTIALS_DIR` and no `PW_API_KEY` or `PW_CONTEXT`, so it cannot reach the deployment's sign-in.

The deployment's credential (`PW_API_KEY`, or the pw CLI on the host) is used only for the Studio's own housekeeping, which acts as no person:

- renewing its own pw CLI sign-in;
- registering the grounded model at `/v1` into the platform's catalog. The platform's forwarder adds that key (`STUDIO_INJECT_KEY`) to a call that brings no key, such as one through the platform's gateway. With `REQUIRE_PERSONAL_KEY` it adds none, and `/v1` refuses a call with no key, the deployment's, or `X-Studio-Injected-Key: 1`;
- the deployment's icon;
- image descriptions while indexing the Studio's own libraries. With `REQUIRE_PERSONAL_KEY`, a person's own bucket library is described with its owner's sign-in (`STUDIO_VISION_KEY` in the extraction child), and not at all without one;
- reading the Studio's workflow collection (the definitions the Workflows page lists); runs, clusters and installs still take the person's own key.

The update check reads releases and uses no ACTIVATE credential. Models may still come from an OpenAI-compatible endpoint the administrator set (`OPENAI_BASE_URL` and `OPENAI_API_KEY` naming a gateway that is not an ACTIVATE platform's, reported as `admin-endpoint` and shown as **From the administrator's endpoint**) or the model served beside the Studio (`SIDECAR_MODEL_URL`). These are the only models shared with everyone. `POST /api/me/model-key/share` answers 403: no key is shared with everyone, and `ALLOW_KEY_SHARING` and `RAG_PROXY_ALLOW_DEPLOYMENT_KEY` are not read. On a Studio of one, the person and the owner are the same, so the owner's credential is the person's own.

### The order credentials are taken in

- Models: the person's own endpoint while one is saved, then their ACTIVATE sign-in, then their ACTIVATE API key; then on a Studio of one `PW_API_KEY`, then the pw CLI. On a Studio several people use, after the person's own, the administrator's endpoint or the sidecar only.
- Platform calls (the Workflows page, the DAG viewer, the assistant's platform tools, sessions): the person's own ACTIVATE sign-in or platform key (one saved without a base URL), then on a Studio of one the same chain. An endpoint never reaches the platform. With sign-in off, a platform key saved under Settings, Accounts reaches the Workflows page, sessions and libraries over pw ssh as it reaches chat. piko on this computer takes it only where neither `PW_API_KEY` nor the pw CLI gives a credential for the Studio's platform (see REFERENCE-CHAT, piko with the ACTIVATE key saved under Accounts).

On a Studio several people use, keys are sealed for the person alone in a cookie in their browser, the server holding them in memory only. With **Remember in this browser** unticked, a key is kept only in the server's memory, for about 12 hours.

### A credential ACTIVATE refuses

Where the Studio was started with a credential that acts for the person, ACTIVATE refuses that credential two things: connecting a ChatGPT plan, and, where a cluster's agent holds it for them, a desktop on their ACTIVATE workspace. The Studio then uses the person's own sign-in where it has one. On a Studio of one, it asks once more with the pw CLI's sign-in to the same platform, and only where that is the same person, in the same organization. On a Studio several people use, their **Sign in with ACTIVATE** comes before the credential it was started with.

Where a sign-in under Settings, Accounts would then be used, the page says **Sign in yourself for this, under Settings, Accounts**, with **Open Accounts**; where it would not, it says to do it in ACTIVATE in the browser, with no button.

### The ways to sign in to ACTIVATE

- **Sign in with ACTIVATE** (a Studio several people use): a code to approve on the platform. The Studio keeps it for the person alone and renews it until **Sign out**. If the platform stops accepting it, or it cannot be renewed, the **ACTIVATE** row and each page that needs it say **Sign in again**.
- **pw CLI on this computer** (a Studio of one): the pw CLI's contexts, below. **Stop using the pw CLI** and **Use it again** are `PUT /api/access/cli/use`.
- **ACTIVATE API key**: a token or key from the person's account, for models and the platform. The host is the platform's own, such as `platform.example.com`; an address with a path is an endpoint, and **Use as an endpoint** moves it there.

### The pw CLI's credential

The pw CLI's credential comes from a context in its credential file, `~/.config/pw/credentials`, or `$PW_CREDENTIALS_DIR/credentials` as the CLI reads it. With no choice made, the Studio follows the CLI: `PW_CONTEXT` as the server was started with, else the file's current context. A context chosen in Settings is saved as `pwContext` in `access.json` beside the index.

Either way the choice applies in two places: the gateway (`GATEWAY_BASE`) moves to the context's platform, `https://<server>/api/openai/v1`, unless `PW_GATEWAY_URL` or `OPENAI_BASE_URL` fixes it; and `PW_CONTEXT` is set in the server's environment, so every `pw` command it runs uses the same context. The credential is the context's API key or token from the file.

### When the pw CLI's token is renewed

A context made by `pw auth login` holds an access token the CLI renews. Within two minutes of its expiry, or when the file holds no token (the CLI keeps it in the operating system's credential store), the Studio runs `pw auth token --print -o json --context <name>`, without `PW_API_KEY` in its environment, and uses the token it prints until `expires_in` runs out.

Requests that can wait (the model list, the health check, a chat turn, the Workflows routes, the platform API) wait for the renewal, at most 5 to 15 seconds; others use the current token and the renewal finishes in the background. A renewal that fails for lack of network is not retried for 30 seconds. The Studio never renews a token itself and never sends one to the browser.

### What GET /api/access answers

- `single`, `models` and `platform`. Each of the last two has `source` (`endpoint`, `key`, `signin`, `env`, `env-endpoint`, `cli`, `sidecar`, `admin-endpoint` or `none`), with `host`, `context`, and for a stored key or endpoint `baseUrl`, `last4`, `kind`.
- `deployment`: what requests fall back to without a credential of the person's own. That is the owner's on a Studio of one, none after Stop using the pw CLI, and on a Studio several people use `admin-endpoint` or `none`.
- `gatewayHost` and `platformOrigin`.
- With sign-in off, `cli`: `available`, `version`, `path` and `source` for where the CLI runs from, `chosenPath`, `commonDirs`, `contexts`, `chosen`, `active`, `used`, `gatewayFromEnv`, `envKey`, `envKeyName`, `envModelKey`, `stopped`; and `login`. `?fresh=1` looks for the CLI again at once. With sign-in on, `cli` is null and a `cli` source names its host only: the CLI's contexts are the deployment's.
- Each context has `name`, `server`, `organization`, `kind` (`sign-in`, `api-key`, `token`, or null when the file holds no credential), `expiresAt` and `expired` for a platform token, `current`, and `renewError`.
- With sign-in off, `signedInElsewhere`: where pw on this computer is signed in to other platforms only, the sentence that says where and which platform the Studio uses, else null. Settings, Accounts shows it after **Not signed in**, and the chat's banner says the same in place of no model credential.

On a Studio of one, `env` is an ACTIVATE credential in the environment: `PW_API_KEY`, or `OPENAI_API_KEY` where the gateway is an ACTIVATE platform's (`envKey`); the source's `variable` and `cli.envKeyName` name which, and the pages say that name. `OPENAI_API_KEY` beside any other `OPENAI_BASE_URL` is that endpoint's model key (`envModelKey`): `models` and `deployment` are `env-endpoint` with its `baseUrl`, and `platform` is `none`, or `cli` where the pw CLI holds a sign-in (`HasActivate`). Settings, Accounts says Signed in only for an ACTIVATE credential. It shows such an environment endpoint under OpenAI-compatible endpoint as **In the Studio's environment**, and ACTIVATE stays **Not signed in**.

### Routes that change the pw CLI's use

All are sign-in off only.

- `PUT /api/access/source {context, clearKey}`: chooses a context, or `null` to follow the CLI. `clearKey` also removes the stored key or endpoint, which would otherwise keep taking precedence. 403 with sign-in on; an unknown context is a 400.
- `PUT /api/access/cli/use {use}`: `false` is Stop using the pw CLI. The Studio then reads none of the computer's ACTIVATE credentials: no pw CLI context, no `PW_API_KEY`, no gateway key, no piko daemon start, no image descriptions, no library keys; every pw CLI run gets an empty `HOME` and `PW_CREDENTIALS_DIR`. The CLI is never signed out. `true` is Use it again. Answers `ok`, `stopped`, `models` and `platform`.
- The choice is kept as `stopped: true` in `access.json` beside the index (with `pwContext`, which waits), and read again when the file changes. While stopped, `POST /api/access/cli/login` and `PUT /api/access/source` answer 409. Where the Studio cannot read that choice, it uses none of the computer's ACTIVATE sign-ins until it can, and Notices tells administrators which file and why.
- `PUT /api/access/cli/path {path}`: where the pw CLI is, as a full path, when the Studio does not find it; `null` forgets it. It is kept in `INDEX_BASE/pw-cli.json` and refused (400) unless the program answers `--version` as the CLI does; a location refused leaves the one chosen before.
- Every pw CLI call runs the program found in this order: `PW_CLI` (a path, taken as it is even when nothing is there, or a name looked up on `PATH`), the chosen location, `pw` on `PATH`, then `~/.local/bin`, `~/bin`, `~/pw`, `/opt/homebrew/bin`, `/usr/local/bin` and `/usr/bin`. It is looked for again whenever Settings, Accounts loads and after a call fails because the program is gone. A chosen location with no program there is passed over, and `GET /api/piko/program` says so (`chosenGone`).
- `GET /api/piko/program` is which pw the Studio runs piko from (Settings, piko, and Settings, Accounts, pw CLI: one row, `web/src/components/PwProgram.tsx`): `canChange` (sign-in off and no `PW_CLI`), `canRestart` (sign-in off), `source` (`env`, `chosen`, `path`, `common` or `none`), `inUse`, `env`, `chosenGone`, `usual` (the first on `PATH` or in the usual folders, which **Use the usual one** goes back to), and `running`: each piko daemon that answers, with `name`, `shared` (the account's, which a terminal uses too), the program it runs (`path`, from `/proc/<pid>/exe` or `ps`, and `version`), `differs`, and while it waits to start again `moving` and `turns`, or `moveError`. `?all=1` adds `found`: the chosen one, the `pw` in each `PATH` folder, the usual folders and the one the Studio installed, each once with every place it was found (`where`). Each pw has `path`, `linksTo`, `version`, `pikoVersion`, `dev` (a version that is not a platform release, or a piko built from a working copy) and `why`, the sentence of a refusal: not a full path, nothing there, a folder, built for another kind of computer, does not run, does not answer `--version` as pw does, carries no piko, or carries a piko older than 0.9.0 (pw v8.3.0) in a release.
- `PUT /api/piko/program {path}` keeps another pw, checked first (422 with the sentence, and the choice before stays), in `INDEX_BASE/pw-cli.json`; `null` goes back to the usual one. 409 where `canChange` is false, 403 from a page of another site. `POST /api/piko/program/check {path}` checks one without keeping it. After a change each of the Studio's own daemons that runs another program is stopped and started again once nothing has run in it for 10 s, by the rule the own daemon's key change waits on (`pwcode.Service.Busy`: no turn, approval, queued message or command left running, and every session idle; its sessions stay saved); piko's daemon moves by itself only when its own file is replaced, so another file, older or newer, is taken up only by a start. `POST /api/piko/program/restart {name}` does the same for the daemon named, the account's included; 404 where none of that name answers.
- An update (`POST /api/piko/update`) is not offered, and is refused, where the pw in use is a development build; where it was chosen here the offer's `update.chosen` is set and the page names the file before it replaces it. `Continue in a terminal` names a chosen pw by its full path. For a program not called `pw` the offer gives no `path` (the line that lets a new terminal find piko), since no folder on a terminal's PATH makes `pw` or `piko` run it.
- `POST /api/access/cli/login {host}`: runs `pw auth login --device <host>` and answers once the CLI prints its address and code: `login` with `host`, `state` (`starting`, `waiting`, `done`, `failed`, `canceled`), `url`, `code`, `context` and `message`. `GET /api/access/cli/login` reports it, and `POST /api/access/cli/login/cancel` stops the CLI. A host may be typed as a URL.
- On success the CLI saves the context and makes it current; a Studio following the CLI uses it from then on, and one pinned to a context is moved to it. The code expires after ten minutes.

### Why the Studio runs the pw CLI to sign in

The device flow belongs to the pw CLI. The platform's device authorization endpoint (RFC 8628, `/api/oidc/device_authorization`) is documented for the pw CLI's own client; another client ID is refused with `invalid_client`, and dynamic client registration (`/api/oidc/register`) takes an initial access token the platform issues to its own workloads. An application an organization administrator registers (`/api/organizations/<org>/oidc/apps`) signs people in, and its access token is not documented to reach the platform API or the model gateway. The Studio therefore runs the CLI for the sign-in.

### Saving an endpoint

The OpenAI-compatible endpoint covers models only, never the platform. An address on this computer is saved with no key where none is typed, and its key box then says no key is stored; where that server asks for one, Model access and the chat say so ("<host> asks for a key, and none was sent"), and its key goes in the box before the next save. An address elsewhere needs its key before **Save and use**.

**Anthropic Messages API** turns on by itself for the Anthropic preset (`https://api.anthropic.com/v1`), and is for any proxy that speaks that API; it sets `protocol: "anthropic"`, below. The setup wizard has the same switch.

### Endpoint options

An OpenAI-compatible endpoint saved under Settings, Accounts can carry options for portals that differ from the OpenAI shape, sent as `endpoint` with the key:

- `auth`, the header the key goes in: `bearer`, the default, sends `Authorization: Bearer <key>`; `api-key` and `x-api-key` send the key as that header; `none` sends no key.
- `headers`, extra headers as `{name, value}`.
- `models`, model names for an endpoint that lists none.
- `query`, a query string without the `?`, appended to every request.
- `protocol`: `anthropic` for an endpoint that speaks Anthropic's Messages API, else `openai`, the default, which is stored as nothing.

Header names must be HTTP tokens, values one line. `Host`, `Content-Type`, `Content-Length`, `Connection`, `Transfer-Encoding`, `Accept-Encoding` and `X-Allocation` are refused, as is a header named like the one the key already goes in (choose `none` to send `Authorization` as one of the headers). At most 20 headers and 100 model names.

### How endpoint options are stored

They are stored with the key and protected the same way: in the vault, encrypted with the vault's secret (`opts`, beside `blob`), with sign-in off; in memory and inside the sealed key cookie with sign-in on. They never reach the browser: `GET /api/me/model-key` and the save answer `endpoint` as `{auth, headers, models, query, protocol}` with header names only (`protocol` is `openai` for options saved before it existed), and they are never logged.

A save or test with no key keeps the stored key, for the endpoint it was stored for only; a header sent with a name and no value keeps its stored value; `endpoint` left out keeps the stored options for the same endpoint. A test with no key against another address is a 400, and the stored key is not sent there. A platform key (no base URL) carries no options.

### Where endpoint options are sent

Every request the Studio makes to the endpoint carries them: the model listing (`/api/chat/models`, Settings, label suggestions), the health check (`/api/ai/health` and the key test), chat turns, label suggestions, the tool check, and the OpenAI-compatible endpoint at `/v1`. For a signed-in caller without a bearer key, `/v1` forwards to that person's endpoint (`studio-rag` passthrough, `studio-agent` turns, `/v1/models?all=1`, and the default model for a bare `studio-agent`) and does not send the endpoint's key to the gateway. The gateway's provider probes are not run for an endpoint, and its key is never given to platform tools. Image captioning in indexing uses the deployment gateway (`PW_GATEWAY_URL`, `PW_API_KEY`), not a personal endpoint.

With `models` set, nothing asks for a model list: the names are the listing, and the health check is a streamed chat completion with the first name, read to its first frame and kept for five minutes (dropped on Re-check and on a test), since the footer asks every minute. The test answers `checked: "completion"` then, and `"models"` otherwise.

### Endpoints that speak Anthropic's Messages API

With `protocol: "anthropic"` the Studio still builds chat completions, and each one sent to `<base>/chat/completions` goes to `<base>/messages` instead, always streamed, with `anthropic-version: 2023-06-01` unless the endpoint's headers name a version. The answer comes back as a chat completion, streamed or whole as the request asked, so chat, the tool check, the health check and `/v1` work unchanged. The listing asks for `/models?limit=1000`.

Cache breakpoints go on the system prompt (or the tools, when there is none) and on the last message, so each turn reads the conversation before it from the cache. `usage.prompt_tokens` counts cached input too, with `prompt_tokens_details.cached_tokens` and Anthropic's `cache_creation_input_tokens` and `cache_read_input_tokens` beside it.

Thinking is adaptive, with summaries shown as reasoning. Its blocks come back as `thinking_blocks` on the message (or the last chunk) and go back unchanged with the assistant turn: in chat's tool loop, in `studio-agent`, and from a `/v1` client that sends them back. Thinking blocks the API no longer accepts are dropped and the turn retried.

`reasoning_effort` becomes `output_config.effort` (`none` and `minimal` as `low`). A model that refuses `max` is asked at `xhigh`, and one that refuses `xhigh` at `high`, and keeps its lower levels, while one that refuses `high` or below is asked without effort. With no `max_tokens` the cap is 32,000, and with thinking on never under 1,024, since thinking counts against it; a request without thinking (a forced tool, or a model that refuses thinking) is sent the cap it asked for.

A 400 that names something the model refuses (thinking, effort, sampling, a forced tool, an output cap above the model's, cache control) is retried without it, and the model is asked without it until the Studio restarts, for that endpoint and key only (a refused temperature or top_p is the caller's own and checked before thinking). A turn the API pauses to be continued (`pause_turn`) finishes as `length`, not `stop`: what came back is not the whole answer. Other errors pass through, with Anthropic's `error.message` where the Studio reads an OpenAI error's.

### Redirects from an endpoint

The model client follows at most 10 redirects, for every protocol (`keepKeyOnHost` in `server-go/internal/llm/llm.go`). A key sent in `x-api-key` or `api-key`, and every value the endpoint's options set, an `Authorization` of its own included, go on only where the endpoint is (`netx.KeepsCredential`, as for an MCP server's header below): to the same scheme, host name and port, or from `http` on port 80 to `https` on port 443 of the same host name. The values the Studio sends itself go on (`Accept: text/event-stream`, `Content-Type: application/json` and the Messages API's version header), so an endpoint's own `User-Agent` is dropped too. A key the Studio sends as `Authorization: Bearer` never goes from `https` to `http`; elsewhere it is left to Go's HTTP client, which drops it on a redirect to another host and keeps it on a redirect to a subdomain of the endpoint's host or to another port of it.

An attached MCP server's own header (its `header` in Settings) goes on a redirect only where the server is (`netx.KeepsCredential`, used by `server-go/internal/mcpclient/mcpclient.go`): to the same scheme, host name (lower case, without a trailing dot) and port (the scheme's own where none is given) as the server's address, or from `http` on port 80 to `https` on port 443 of the same host name. A hop from `https` to `http`, to another port, to a subdomain or to another host goes without it, whatever the header's name, `Authorization` included. Each hop is compared with the server's address. The client follows at most 10 redirects.

### The tool check

After a test that answers `ok`, one more chat completion checks tool calling and the answer carries `toolCheck: {model, result, message}`. The model is `model` from the request when the endpoint lists it (the page sends the chat's remembered model), else `ragDefaultModel` when listed, else the first id that does not look like an embedding, speech or image model. The request offers one tool, `get_utc_time`, with a prompt that needs it, `max_tokens` 256 (dropped and retried once if the provider refuses a token cap), and a 15 second limit; it streams or not as chat would for that model (`CHAT_NO_STREAM`) and carries its `chatTemplateKwargs`.

`result` is one of:

- `calls`;
- `no-call` when the model answered without calling it, with a note when it wrote the call as text, which is what a server that does not parse tool calls for the model passes through;
- `refused` when the endpoint turned the request down over the tool (vLLM without `--enable-auto-tool-choice` and a `--tool-call-parser`, or an Ollama model without tool support, say), which chat would hit on every turn;
- `failed` when the check did not complete, including a reasoning model that spent the whole cap;
- `emulated` for a model named in `CHAT_SYSTEM_IN_USER`, which chat drives through prompt-level tool emulation (`emulatedPrompt`: the tools in the prompt as a JSON envelope, and a library search run before the first turn), so its own tool calling is not asked.

Nothing is refused on the result. `tools: false` skips the check; the API key tab uses it when it asks a host's `/v1` after the platform path answered 404.

### Subscriptions through ACTIVATE

ACTIVATE connects a ChatGPT plan (the `codex-subscription` integration) and GitHub Copilot (`github-copilot`) as personal AI providers, and serves their models through its gateway as `me:<provider>/<model>`. The Studio relays the platform's own flows with the person's own platform credential: their platform key, or with sign-in off whatever the Studio runs with; never the deployment's credential on a shared deployment.

- `GET /api/access/subscriptions`: `available` (false, with `reason`, without a platform credential of the person's own), `user`, `org`, `codex` (`offered`, `providers`), and `copilot` (`offered`, `providers`, `github`: `linked`, `username`, `appConfigured`, `tokensAllowed`). It reads `/api/auth/whoami`, `/api/auth/whoami/organization`, `/api/organizations/<org>/ai-integrations`, the person's AI providers, and `/api/integrations/github/oauth/status`.
- `POST /api/access/codex {name, reconnect}` starts the platform's ChatGPT device sign-in (`/api/organizations/<org>/users/<user>/codex-device-authorizations`) and answers `id`, `url`, `code`, `expiresAt` and `intervalSec`; `POST /api/access/codex/<id>` asks how it stands, `pending` or `connected` with the provider. The name keeps lowercase letters and digits, as the platform requires.
- `POST /api/access/copilot {name}` adds a provider from the platform's `github-copilot` entry. It uses the GitHub account linked to the person's ACTIVATE account, which is linked on the platform; the Studio does not link one.

The Studio does not sign in to OpenAI or GitHub itself. A ChatGPT plan is not offered to third-party applications through OAuth, and Copilot's device flow is GitHub's own client; using another product's client ID would break its terms. GitHub Models is the supported way to use a GitHub account's models directly: a fine-grained personal access token with the Models (read) permission, as an endpoint at `https://models.github.ai/inference`, whose model list the Studio reads from `https://models.github.ai/catalog/models`.

### Models an organization shares

An ACTIVATE gateway lists the providers a person's organization shares as `org:<provider>/<model>`, and refuses a call to one without an allocation to bill (`X-Allocation`), unless the API key itself bills one. The Assistant's model list (`GET /api/chat/models`) has them, as the Code page's does; Settings' pickers (`?config=1`), which choose models for calls the Studio makes on its own, have them only where `PW_ALLOCATION` is set.

`GET /api/chat/allocations` answers `{allocations}`, the person's allocations as the platform's `/api/allocations` lists them, asked with the credential their model calls use, with the one `PW_ALLOCATION` names first; none where the models are not ACTIVATE's or the platform does not answer. The web app's chat adapter keeps those AI usage can bill (`aiAllocations` from `@parallelworks/piko`), and lists one that cannot bill now as disabled with the reason. The chat package's picker beside an `org:` model sends the chosen one as the turn's `allocation`, which the Studio sends on as `X-Allocation`. A turn that names none bills `PW_ALLOCATION`.

### The accounts piko signs in with

Settings, Accounts lists the accounts piko signs in with where it runs for the person here, with how much of each one's limits is used. They are on for a Studio of one's own; where people sign in, or ACTIVATE deployed the Studio, they are off unless the person already had some, here or on another of their machines, and the administrator chooses under **Settings**, **External access**, in the row of those accounts.

## Access, and Who can open it

On a Studio people sign in to, each library's card under **Settings**, **Indexing**, **Libraries** has **Access**, which says who can open the library and who changes its files; the Library's picker says the same under each library's name.

### Who may change files

For the shared library its administrators choose **Who may change files**: **Everyone who signs in** (the default: add, edit, rename, move, label and delete), **Everyone adds; administrators change** (others only add new files and folders), or **Administrators only** (read only for others). Files a person adds or changes are written by the Studio's account and everyone who signs in can read them. Each change is recorded in the app log with the account that made it. For My library, and other folders of a person's own on a cluster, **Access** lists the folders they shared and with whom, each with **Stop sharing**, and **Share…** shares the whole library.

### Who can open it (Preview)

**Who can open it**, on the shared library's card, is off until an administrator turns it on. **Only people the folder permissions allow** has each person open only the folders their own account on the cluster may open, in the Studio and in search. It applies to the shared library only: My library, buckets and shared folders are not changed by it. How the index carries the folders' permissions, and what the check counts before it is applied, are in [ACCESS-CONTROL.md, The main library's index with its folders' permissions](ACCESS-CONTROL.md#the-main-librarys-index-with-its-folders-permissions).

Before it is turned on:

- The index's folder, such as `/shared/studio-index`, is on a disk that outlives the machine, owned by the Studio's account, and outside the library and the Studio's data.
- **Check** says which folders close to whom, and anything that stops it. Until the restart after **Turn it on**, everything is as before: the card says **Being turned on** while the index is built, then the Studio restarts by itself, or the card says how to restart it.
- Each person needs login access to the cluster and their own ACTIVATE sign-in: **Sign in with ACTIVATE** under **Settings**, **Accounts**, or their ACTIVATE API key there.

### What closes while it is on

For everyone, administrators included, each saying why: the shared library to the assistant and its tools, attachments, personas, and to the Studio's MCP and harness tools; label suggestions, in every library for now; piko on the library; the meaning map; the move menu and the labels to add; Query's runs, saved queries and `/v1`; transfers, AGENTS.md, agents and past tasks, the assistant's agent and task tools among them. Only administrators change files. Search, the Library, My library and other libraries stay open. To use what is closed, turn the setting off. Query, **Stats** and the chat's **Attachments** say so as they open, with the reason a try would get; **Stats** names Query and the meaning map.

The assistant and piko go on with the shared library left out: with **All libraries** they read the person's other libraries; with no other library they answer without one, the line under the message box says **Searches no library**, and piko works in the person's own folder. A piko session is told so as it starts, as left out for now, and the person's messages go to it as written. Each tool call on the shared library is refused by itself. A message about the shared library alone is refused.

In the chat, before anything is typed, a line says which it is: where the chat would read only the shared library, a piko chat started in it included, that the assistant does not read it, with no starters (with other libraries, leave it out under **Scope**); that the shared library is left out; or, with no other library, that the assistant answers without one, and that a library of the person's own, added under **Settings**, **Indexing**, **Libraries**, has it read their files.

### Chats begun before it came into use

A chat with the assistant begun before the setting came into use does not go on: start a new chat for it. A piko chat from before still answers from what it holds, and the Studio's tools refuse it; a piko session from before cannot be continued in a chat. A refused message stays in its chat as not sent, with the reason and **Retry**.

That counts from the restart that put the setting in use, not from the press, so a chat begun during the build is one of them. Building it again (for the library moved too) and **Check again** change nothing. After a start with another main folder, which opens the library to everyone, it counts from the restart that puts the setting back in use. Where the Studio cannot tell when that was, it counts from its own last start.

### What each person sees

Only the folders their account may open, in the tree, in search and in label counts. A file closed to someone who may open its folder still shows them its name and size, as `ls` does, while its contents do not open and its words are not found, so a name that must be hidden belongs in a closed folder. A file closed to some of the people who may open its folder shows its label to nobody. New folders and files get the access of the folder they are put in.

### Turning it off

Choose **Everyone who signs in**: the index is built again as it was, and everything is as before from the next start. A version of the Studio from before this setting needs it turned off first: while it is on, Updates does not install a version older than v1.237.1 (`FirstFolderPermissionsRelease` in `server-go/internal/updates/versions.go`).

### When the card says something else

Where the setting or its index cannot be read at a start, only administrators open the shared library, and **Turn it off…** is always offered. The card says which case it is:

- **The setting is gone with the Studio's data folder:** **Turn it on again…**.
- **The library looks moved:** **This is the same library, moved…** shows who could open which folder now, then builds it again.
- **The index's folder is not there**, as when its disk is mounted late: restart the Studio once it is. **Check again** says what a start would find.
- **The index's record is not its own**, as after an older version ran: nothing to do; it is built again and on from the start after.
- **Launched asking for this setting:** closed to all but administrators until one of them turns it on or off.
- **Its record outside the Studio's data cannot be read or written:** the setting holds. Put the Studio account's config folder right.
- **A record from a Studio with another index folder, or another computer:** it decides nothing here.
- **A record that differs only by the index folder's disk:** everyone can open the library now; the card says how to close it. **Keep it off** ends the warning on a Studio that never had it on.
- **Looking in every database of the index:** wait; it opens by itself.
- **Made for another main folder:** off for this one; **Remove it…** removes the old folder's index.
- **Read as an administrator once it was in use, and what failed**, as when the cluster did not answer in two minutes: nothing is closed for it. **Check again** reads it as the person pressing it now.

### Groups

A change of someone's groups on the cluster reaches what they open in the Studio within about seven minutes, or longer where the cluster itself keeps their groups for a while. On an existing cluster connected by the ACTIVATE agent, it reaches it once their agent there has been started again; an administrator who takes someone out of a group ends that person's processes on the cluster, the agent among them. A folder closed to their account by name or mode closes at the next sync.

Groups are ACTIVATE groups, and they hold people, not other groups. Where one group should read a folder and only part of it should go to fewer people, use a folder below with another group on it: for example, **lab** reads `Projects`, and `Projects/Budget` is closed to all but **finance**.

## Working offline

With no network, browsing, search, query, statistics and adding material keep working, and chat does too with a model on this computer. Anything that needs the network says so in one line, such as **offline** in the model banner. A new Studio starts with AI off; turn it on in setup or Settings and point it at a model server on this computer.

### How a network failure is reported

The Studio tells a network failure (`ENOTFOUND`, `EAI_AGAIN`, `ECONNRESET`, `ECONNREFUSED`, `ETIMEDOUT`, `ENETUNREACH`, `EHOSTUNREACH`, undici's connect and socket errors, a timeout, or the pw CLI's "no such host", "connection refused", "i/o timeout" and the like) from any other failure. It reports it as "Could not reach <host> (<code>). This computer may be offline, or the server is down." with no wait beyond a short timeout:

- The model list (`GET /api/chat/models`) answers 200 with that sentence as `error` and `offline: true`, and still lists a model served beside the Studio. `GET /api/ai/health` answers `status: "offline"`, which the footer shows as **offline**. A reply through an unreachable gateway ends with the sentence. The model listing waits at most 10 seconds.
- An endpoint on this computer (`http://127.0.0.1:<port>/v1`) needs no network: the model list, health check and replies go to it alone. One that does not answer reads "Nothing answers at 127.0.0.1:<port> (ECONNREFUSED). Start the model server on this computer, or check its address." with `status: "unreachable"`, since the network has no part in it.
- The update check answers `offline: true` with `state: "idle"` and no `error`, and checks again in 5 minutes instead of 15; Settings, Updates shows **Offline; the Studio checks again later**. A download that loses its connection still fails as an error, and says to try again once online.
- Attached MCP servers are listed with a 5 second limit per step, so an unreachable one costs a chat turn a few seconds once a minute at most, and reads "Could not reach <host> (<code>)." in Settings.
- Before a pw command, the Workflows routes ask whether the platform answers at all (a `HEAD` of its address, 4 second limit, kept 30 seconds, 10 when down). When it does not, they answer 503 with the sentence at once instead of waiting out the CLI's own timeout of a minute or more. A pw command that fails for the network answers 503 the same way.

### The hosts the Studio contacts on its own

On its own, with no model, platform or MCP server set up, the Studio reaches one outside host: `api.github.com`, for the update check, which `updates.check: false` (Settings, Updates) turns off.

ONNX Runtime, the library that embeds passages and queries, carries a telemetry client that reports to Microsoft (`mobile.events.data.microsoft.com`): 1.31.0 on Linux looked that host up while a chat's searches ran, although the server calls the library's `DisableTelemetryEvents`. The server sets `ORT_DISABLE_TELEMETRY=1` when it starts, before the library loads (`server-go/internal/embed/ort/ort.go`), and its children (the Python embedder, `indexer/embed_onnx.py`, sets it too) inherit it, so the library sends nothing.

A run with only the loopback interface, a local model and a fresh library (an index build, word and meaning search, a query, a PDF's text, and a chat that searched and read the library) looked up no other host.

## Certificates and proxies

Outbound HTTPS from the server (the update check and download, model providers and gateways, the platform API, attached MCP servers) works on a network that inspects TLS with its own certificate authority, and through a proxy. The server sets this up as it starts, before anything else (`netx.Setup` in `server-go/internal/netx/trust.go`, called from `server-go/cmd/studio-server/main.go`).

### Which certificates are trusted

- The server trusts the system's trusted certificates and its bundled list (Mozilla's, from `golang.org/x/crypto/x509roots/fallback/bundle`), added to the system's pool. The system's are the system bundle on Linux (`SSL_CERT_FILE` and the usual paths), and on macOS and Windows the platform's verifier, with what an administrator or the computer's management installed (on a Mac, in Keychain Access).
- `STUDIO_SYSTEM_CA=0` trusts the bundled list alone. Where the system's certificates cannot be read, the bundled list alone is trusted and the log line says why.
- The server logs one line at start: "outbound HTTPS trusts the system's certificates (<n>) as well as the bundled list (<m>)", or "outbound HTTPS trusts the bundled certificate list (<m>)", then "through the proxy <proxy> (not for <exceptions>)" when there is one.

### Proxies

- The server's HTTP clients take the proxy from the environment (`http.ProxyFromEnvironment`, through `TransportProxy` in `server-go/internal/netx/localproxy.go`): `HTTPS_PROXY` for https requests and `HTTP_PROXY` for http ones, in either case, and never for `localhost` or a loopback address. `NO_PROXY` names the hosts that go direct. A user name and password in the proxy address are sent as Basic sign-in; any password is left out of the log.
- With a proxy set, `localhost`, `127.0.0.1` and `::1` are added to `NO_PROXY` and `no_proxy`, so the programs the server starts send models and the platform on this computer direct too.
- With `STUDIO_NO_PROXY_LOCAL=1`, a host name without a dot goes direct: Windows' "<local>" exception, which `NO_PROXY` cannot say.
- The macOS app's run loop (`deploy/mac/studio-run.sh`) reads the system proxy (`scutil --proxy`: the web and secure web proxies and the exceptions list) before each start when neither the environment nor `studio.env` names a proxy, and exports `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY`. `studio-run.sh --system-proxy` prints what it would set.
- The Windows app does the same from the per-user setting in the registry (Settings, Network & internet, Proxy, or Internet Options), and passes "<local>" on as `STUDIO_NO_PROXY_LOCAL=1` (`desktop/wails/systemproxy_windows.go`).
- On either, a proxy set by an automatic configuration (PAC) file is not followed, and the log names the file.

### What a certificate or proxy failure says

From `TrustMessage` and `ProxyMessage` in `server-go/internal/netx/netx.go`:

- A refused certificate reads "The connection to <host> used a certificate this computer does not trust (<reason>). If your network inspects HTTPS, its certificate authority has to be trusted by macOS (in Keychain Access, or installed by the Mac's management); the Studio uses the system's trusted certificates." (worded for Linux and Windows on those), with separate sentences for an expired certificate and one for another name.
- A proxy that cannot be reached reads "The proxy at <host:port> could not be reached (<code>), so <host> could not be either.", followed by where to check the setting. One that refuses the tunnel reads "The proxy at <host:port> would not open a connection to <host> (it answered <status>).", or for 407 that it asks for a sign-in, which the Studio gives only as a user name and password in the proxy address.
- Neither is taken for being offline: the update check answers `state: "error"` with the sentence and `offline: false`, the model list and health check `status: "unreachable"`, and the platform routes 503 with the sentence.

### Image descriptions

Image descriptions, asked of the gateway by the indexing's extraction child (`studio-server extract`, `server-go/internal/extract/image.go`), and embeddings asked of an endpoint, by the `embed` helper and by `studio-remote embed` and `studio-remote extdb` on a cluster, trust what the server trusts: the system's certificates and the bundled list, or with `STUDIO_SYSTEM_CA=0` the bundled list alone. They follow `HTTPS_PROXY` and the `NO_PROXY` they inherit.
