# Porting the server to Go

This is the plan and the state of the port of the Studio's server (`server/src`, Node and Fastify) and the indexer's Python steps (`indexer/`) to Go. The web app stays TypeScript in the browser. The Go code is the module `github.com/parallelworks/activate-studio/server-go` in `server-go/`, on the same Go version as the desktop shell (`desktop/wails`, go 1.26.0).

## Strategy

The Go server (`server-go/cmd/studio-server`) takes the Node server's place on `HOST:PORT`. It answers the routes ported to Go, serves `web/dist`, and reverse-proxies every other request to the Node server, which runs on a loopback port behind it. Routes move to Go one module at a time; at every step the web app talks to one address and works unchanged, and the same HTTP API is the conformance check.

| Path | Goes to |
|---|---|
| a route registered in `internal/server/server.go` (`routes()`) | Go |
| `/api/*`, `/v1/*`, `/internal/*`, `/manifest.webmanifest` | Node (Node's routes outside `/api` win over a static file of the same name, as in Fastify) |
| any other GET or HEAD | the file in `web/dist`, else `index.html`, with Node's cache rules (`/assets/*-<hash>.*` immutable for a year, everything else `no-store, must-revalidate`); text types of 1 KB or more brotli or gzip compressed, which Node does not do |

The proxy keeps the browser's `Host`, adds `X-Forwarded-*`, and writes `text/event-stream` responses and responses without a `Content-Length` out as it reads them, so the two event streams (`/api/chat/stream`, `/v1/chat/completions`) and the session relay are not buffered; a response of known length goes out in one write when it ends (`FlushInterval: 0`). Static files are compressed once per file and encoding, kept in memory by path, size and modification time, and carry `Vary: Accept-Encoding` and an ETag per encoding (Node's `W/"size-mtime"`, with `-br` or `-gz` for a compressed body). When Node does not answer, an API request gets a 502 with `{error}`. Node has no route that checks the client address, so being behind a proxy changes nothing for it.

Two rules decide what can move when:

1. A module's in-memory state moves with all of its routes and background jobs. Node caches files it owns: a Go route that writes one would leave Node on the old contents. So a state file moves with its writer and every caching reader, or Node first gets a reread on change. `settings.json` has one since stage 1 (below); `semanticMap.ts` does the same for the map's JSON.
2. Auth moves before the first `/api` route. `auth.ts` verifies the platform JWT (`AUTH_JWKS_URL`, `AUTH_HEADER`, `AUTH_ISSUER`, `AUTH_AUDIENCE`, `AUTH_REQUIRED`) on `/api/*` only, with a mission-token exception for `/api/mcp`, and `credentials.ts` restores personal model keys from the sealed `ade_mk`/`ade_mkp` cookies. A Go route under `/api` needs both, with the same error body (`sanitizedErrorHandler`: `KbError` status and `{error}`, 400 for validation, 500 `internal error (ref <id>)`).

Three callers reach the server over loopback and must reach whichever process owns their route: the `gufi_vt` wrapper (`POST /internal/gufi-vt`, at `HOST`/`PORT` from `gufiVt.ts:selfUrl()`), mission workers (`/api/mcp` at `STUDIO_SELF_URL`, default `http://127.0.0.1:$PORT`), and the RAG endpoint forwarder (`/v1/*` at `STUDIO_TARGET_PORT`). With Node behind the Go server, Node's `PORT` is its loopback port, so these reach Node directly; when one of those routes moves to Go, the address it is given must become the Go server's. The front marks `/internal/gufi-vt` as a bridge path (`internal/search/gufivt_bridge.go`), so a client that reaches it through the front gets 404, with Node behind or Node-free; a Go port of the route takes that registration out.

## The Go module

```
server-go/
  go.mod                         module .../server-go, go 1.26.0
  cmd/studio-server/             the server: config, Node behind it, signals
  cmd/semantic-map/              port of indexer/semantic_map.py, same CLI
  internal/config/               env vars, as server/src/config.ts reads them
  internal/server/               routing, static files, reverse proxy, access log
  internal/nodeproc/             starts and stops the Node server
  internal/semanticmap/          the semantic map (package; the CLI wraps it)
  internal/maps/                 the map routes, the rebuild schedule and remote maps (semanticMap.ts, remoteMap.ts)
  internal/apierr/               the API error body (sanitizedErrorHandler)
  internal/settings/             settings.json and effectiveSettings(), reread on change
  internal/auth/                 proxy JWT and JWKS, OIDC sign-in, sessions, the hand-off to Node
  internal/keycookie/            the sealed personal-key cookies (credentials.ts's format)
  internal/gufi/                 GUFI plans, output parsing, executor and admission runner
  scripts/golden/                Node scripts that write the golden files the Go tests compare with
  internal/extract/              the document extraction pass (preextract plus enrich.py's extraction):
                                 downmark in process, OCR, helpers, cache, external hook
  internal/extract/cli/          `studio-server extract`, the pass's command line
  internal/extract/xls/          Excel 97-2003 text, as enrich.py's extract_xls
  internal/extract/odf/          OpenDocument text, as enrich.py's extract_odf
  internal/extract/ppt/          PowerPoint 97-2003 text, as enrich.py's extract_ppt
  internal/extract/mail/         email text from Apple Mail .emlx and .eml files (new in Go)
  internal/extract/cfb/          OLE2 compound files, read as olefile reads them
  internal/extract/render/       PDF pages drawn for OCR where pdftoppm is missing
  third_party/giraffesyo-pdf/    giraffesyo/pdf v0.6.0 with the reader fixes listed in its README
  internal/extract/pytext/       Python and JavaScript string semantics for the readers
  scripts/compare_semantic_map.py  Python against Go on the same inputs
  scripts/crossvet.sh            go vet ./... for every target platform
```

Dependencies: `modernc.org/sqlite` (pure Go SQLite, no cgo, so cross-compiling for macOS, Linux and Windows stays `GOOS=... go build`) and `gonum.org/v1/gonum` (the PCA's eigendecomposition). The server itself uses the standard library (`net/http`, `httputil.ReverseProxy`, `log/slog`) and `github.com/andybalholm/brotli` (pure Go, no dependencies outside its tests) for brotli.

```
cd server-go
go test ./...
scripts/crossvet.sh                          # go vet for Linux, macOS and Windows, amd64 and arm64
go build -o bin/studio-server ./cmd/studio-server
go build -o bin/semantic-map ./cmd/semantic-map
pnpm build                                   # at the repo root: web/dist and server/dist
STUDIO_NODE_SPAWN=1 ./bin/studio-server      # serves on PORT (4080), Node behind it
```

Stripped (`-trimpath -ldflags "-s -w"`) on linux/amd64: `studio-server` 7.8 MB, `semantic-map` 8.0 MB.

Environment the Go server reads today:

| Variable | Default | Use |
|---|---|---|
| `HOST`, `PORT` | `0.0.0.0`, 4080 | listen address, as Node |
| `KB_ROOT`, `INDEX_BASE`, `STUDIO_INDEX_DIR`, `GUFI_BIN`, `STUDIO_GUFI_PREFIX` | as `config.ts` | paths; `/healthz` reports `gufi` from them |
| `STUDIO_PROJECT_ROOT` | the folder above the binary or working directory holding `web/` and `server/` | where `web/dist` and `server/dist` are |
| `STUDIO_WEB_DIST` | `<root>/web/dist` | the built web app |
| `STUDIO_NODE_URL` | none | a Node server already running |
| `STUDIO_NODE_SPAWN` | off | `1`: start `node server/dist/main.js` on a free loopback port (`HOST=127.0.0.1`), wait until it is ready (a line Node writes once it listens on the pipe it is given as `STUDIO_READY_FD`, else its `/healthz`, polled from 5 ms up to every 100 ms), stop it first on SIGTERM (it lets open streams finish, up to 20 s) |
| `STUDIO_NODE_BIN`, `STUDIO_NODE_MAIN` | `node`, `<root>/server/dist/main.js` | how to start Node |
| `STUDIO_NODE` | on | `off`: Node-free mode. No Node is started or proxied; a route not ported answers 501 `{error}` with a log line, the unported routes are listed at start under `STUDIO_LOG_LEVEL=debug`, the starter extensions are seeded and the Go server holds the index lock |
| `STUDIO_GO_INDEX` | off | `1`: the Go server takes the index lock and runs the `OnIndexWork` hooks while Node runs; Node then runs no index jobs |
| `STUDIO_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `STUDIO_OCCT_WASM` | `<root>/server-go/occt/occt-import-js.wasm` | the prepared occt-import-js module for STEP previews (`scripts/occt/build.sh`); its `.noeh.wasm` beside it |
| `STUDIO_LOG_FORMAT` | `json` | `text` for a terminal; one access-log line per request with `via` = `go`, `node` or `static` |
| `STUDIO_SEMANTIC_MAP_BIN` | none | read by the Node server: run this binary in place of `indexer/semantic_map.py` |
| `STUDIO_FRONT_AUTH` | on with `STUDIO_NODE_SPAWN=1`, off with `STUDIO_NODE_URL` | `1`: verify identity here and hand it to Node (Stage 1); `0`: pass identity headers through to Node |
| `STUDIO_IDENTITY_ADDR` | `127.0.0.1:0` | loopback address of the key set Node verifies the hand-off with |
| `AUTH_*`, `OIDC_*` | as Node | identity, read by the Go server in front-auth mode (DEPLOY.md, Sign-in) |
| `STUDIO_EXTRACTORS` | `INDEX_BASE/extractors.json` | `studio-server extract`: the external extractor file (CUSTOMIZATION.md) |
| `STUDIO_GUFI_CONCURRENCY`, `STUDIO_GUFI_QUEUE`, `STUDIO_GUFI_TIMEOUT_MS`, `STUDIO_GUFI_THREADS` | 2, 256, 60000, cores up to 16 | the GUFI runner (Stage 1) |

When Node exits on its own the Go server exits with Node's code, so exit 76 (a relaunch after an update, `lifecycle.ts`) still reaches the launcher. The desktop shell's supervisor (`desktop/wails/supervisor.go`) starts Node by default. With `STUDIO_GO_SERVER=1` in the shell's environment it starts `studio-server` with `STUDIO_NODE_SPAWN=1` in its place and sets `STUDIO_SEMANTIC_MAP_BIN` to the `semantic-map` beside it: in the Linux payload the two binaries are `app/bin/studio-server` and `app/bin/semantic-map`, which `studio-run.sh` starts (the payload build does not put them there yet), and in a checkout `server-go/bin/`. Without the binary the shell starts Node as before. The process tree is then the shell, `studio-run.sh`, `studio-server`, Node.

## HTTP API inventory

219 method and path pairs from 212 registrations in 32 files (93 `.ts` files, about 32,800 lines in `server/src`; tests about 19,500 lines). Loops expand `act()` in `fleet.ts` to five routes, the `ssh`/`pw` loop in `userLibraries.ts` to four, and the session relay is GET and HEAD. On top of these, `main.ts` serves `web/dist` (`@fastify/static`, wildcard) with an `index.html` fallback outside `/api`, and Fastify answers HEAD for every GET. There are no websocket routes. Streams: SSE in `/api/chat/stream` (761-line handler: the agent loop) and `/v1/chat/completions`, the relay in `/api/session-proxy/:host/*`, file downloads, and multipart uploads (`/api/kb/upload`, `/api/chat/attachments`, `/api/setup/icon`, `/api/extensions/persona-icon`). Ported: `/healthz`, and in front-auth mode `/api/whoami` and the new `/api/auth/*` (Stage 1). The files track (`internal/kb`) serves the KB file, upload and label routes; see "Files and labels in Go". The index track (`internal/index`) serves the 16 routes of `indexRoutes.ts` and the 6 of `history.ts` when `STUDIO_GO_INDEX=1` or Node is off; see "The index in Go". The chat track (`internal/chat`, `internal/conversations`, `internal/modelkeys`, `internal/llm`, `internal/mcpclient`) serves 33 routes; see "Chat in Go". The platform track serves 62 routes (access, sessions and the relay, workflows, agent sites, tasks, fleet, the RAG endpoint); see "The platform track". The user libraries track (`internal/userlibs`) serves the 15 routes of `userLibraries.ts` and, where the front's identity is off, `GET /api/whoami`; see "User libraries in Go".