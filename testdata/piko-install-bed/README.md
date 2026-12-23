# The piko install bed

The test bed for installing piko from the Studio (#1299, off by default). It checks the feature from what a person sees and what is on disk afterwards, not from its code. The cases, and the names of the routes, labels and test ids it reads, are listed in `scenarios.py` (the table `R` at the top) and in `walk.mjs`. Checks named `1.` to `7.` are the points of #1299's reading: another site's page, a login bash's own files, shells the Studio writes no line for and `ZDOTDIR`, notes for what did not happen, a release made while the dialog is open, one older than the Studio takes, and a stalled or cancelled download.

## What it needs

Docker, Python 3 with `cryptography`, Go (to build `pw-stand` from `server-go/cmd/pw-stand`), Node, and a folder whose `node_modules` holds Playwright with its Chromium and WebKit (`PLAYWRIGHT_DIR`). Once, it fetches pw v8.3.0 and its signed manifest from the platform into `PW_CACHE`. After that, nothing reaches outside the host: each case runs on a Docker network with no route out.

## Running it

```
testdata/piko-install-bed/run.sh PAYLOAD|RELEASE [CASE[:VARIANT] ...]
```

PAYLOAD is an unpacked Linux build (the `activate-studio` folder), or RELEASE is a tag whose Linux build is downloaded and checked against its `.sha256`. `SERVER=` and `WEB=` put a `studio-server` and a `web/dist` of your own in place of the build's. With no CASE, every case runs in Chromium and WebKit, two containers at a time (`JOBS`).

Each check prints `PASS` or `FAIL` and is marked **new** (what installing piko from the Studio adds) or **main** (what must stay as main is). With `EXPECT=main`, the exit status counts only the **main** checks, as for a run against main. Without it, every check counts. Results go to `OUT` (default `.piko-bed-out`): `results.jsonl` and the screenshots.

## The parts

| File | What it is |
|---|---|
| `run.sh` | Makes the run's CA, certificates, model token, sign-in keys and releases. Builds the image and the network, then runs each case in a container of its own. |
| `Dockerfile`, `start` | ubuntu:24.04 with bash, zsh and fish. `start` makes the accounts, trusts the run's CA, starts the stand-ins as the user `stand`, and runs the Studio as the case's person on port 7700. |
| `platform.py` | The stand-in platform at `https://platform.bed:8443`: settings, deployment, the CLI manifest and file, OpenID discovery (`oidc.json`) and a device-code issuer. Its mode is read from `/run/bed/platform-mode` on each request: a release, and a fault of wrong-digest, wrong-signature, no-manifest, half, slow, redirect, 404 or down. |
| `mkreleases.py` | v8.3.0 as the platform serves it, checked against the release key, and the stand-in v8.4.0 and v8.5.0, signed by a key made for the run. |
| `pw-upgrade.py` | `pw upgrade` for the stand-in releases. It checks manifests against the run's key, as the real pw checks them against the release key. Every other command runs the real v8.3.0. |
| `endpoint.py` | OpenAI-style model endpoints: tools, notools, wrongtoken, owncert and redirect. The tools model reads and edits a file through piko's own tools. |
| `proxy.py` | A CONNECT proxy that logs the hosts it was asked for. |
| `scenarios.py` | The cases: routes, disk, login shells, and the token looked for everywhere it must not be. |
| `walk.mjs` | The page steps of each case, in Chromium or WebKit. |
| `real-platform.sh`, `real.mjs` | The one install from the real platform, run by hand: below. |

## The real platform, once

```
PLAYWRIGHT_DIR=... testdata/piko-install-bed/real-platform.sh PAYLOAD SERVER WEB
```

One install of pw from activate.parallel.works, through the dialog as a person does it, with the PATH line on. SERVER is a release build: no key is set when it is built. The Studio runs in a container on a network with no route out; a proxy container forwards activate.parallel.works:443 alone, refuses any other host and logs each one asked for. The HOME starts empty, with no sign-in, and nothing of the host is mounted but the build, read only. It checks pw's SHA-256 and size against the platform's manifest (whose signature it checks against the release key), `piko` and `pw --version` in a new terminal of that HOME, what the install wrote in the HOME and nothing else, and the hosts asked. It is not part of `run.sh`: it reaches the real platform.

Every credential in the bed is made for the run and thrown away with it. piko runs in the container with the person's own HOME, never beside the host's.
