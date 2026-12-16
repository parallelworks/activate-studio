# The query-only bed

A Studio built from this tree, and a GUFI server whose login runs only `gufi_query`. The server is a stand-in: `forced.sh` is the login's forced command, run through `STUDIO_REMOTE_SPAWN`. It writes each command line it is given to its own file, runs it when it starts with `gufi_query `, and refuses anything else. Its home holds an index tree made with `gufi_dir2index`, with GUFI's external databases (`ext_bm25` for text, `ext_vectors` for vectors from the Studio's own model) in some of its folders only.

`walk.mjs` adds a library there through Add a library, in Chromium and WebKit, as a person would: choose the host, type the index tree's path in the main folder box, **Connect**, then search by words and by meaning, which must find files through the external databases. Then a folder that is not an index and a path with `~`, which each get one plain line, and **Check again**. It fails on any command that does not start with `gufi_query`, apart from the one refused first session, and on "The ssh connection failed" or a red card at any point.

## Running it

```sh
pnpm build
GUFI_BIN=path/to/gufi/bin MODEL=path/to/models/minilm-l6 PLAYWRIGHT_DIR=dir testdata/queryonly-bed/run.sh
```

It needs Go, Python 3, Node, a GUFI build whose `gufi_sqlite3` has sqlite-vec, the Studio's search model, and a folder whose `node_modules` holds Playwright with its Chromium and WebKit; the repository does not depend on it. The Studio listens on 127.0.0.1:7792 (`PORT`). The screenshots go to `OUT`. The exit status is 0 only when every check passed. CI runs the same flow over HTTP, in Go (`server-go/internal/server/queryonly_test.go`).
