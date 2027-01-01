#!/usr/bin/env python3
"""The piko install bed's cases (see README.md and run.sh).

Each case runs against one container, one Studio, as a person would use it:
through the Studio's routes, through the page (walk.mjs, called for each
page step), in a login shell, and on disk afterwards. Every check is PASS or
FAIL and is marked new (what installing piko from the Studio adds) or main (what must stay as main is).
Against main, every new check is expected to fail and every main one to
pass.

Environment (set by run.sh): CASE, ENGINE, STUDIO (the Studio's URL),
CONTAINER, RUN (the case's /run/bed on the host), RUNNER (the account the
Studio runs as), STAND (pw-stand, to mint sign-in tokens), RESULTS (where
this case's results go, as JSON lines), WALK (the walk's command line),
VARIANT (3a..3d, 7a..7c, 8p).
"""
import base64
import hashlib
import json
import os
import re
import shlex
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

# The names of the feature, in one place (briefs/piko-install-bed.md).
R = {
    "offer": "/api/piko/offer",
    "install": "/api/piko/install",
    "models": "/api/piko/models",
    "endpoints": "/api/piko/endpoints",
    "update": "/api/piko/update",
    "remove": "/api/piko/remove",
    "stop": "/api/piko/install/stop",
    "model_key": "/api/me/model-key",
    "settings": "/api/settings",
    "chat_stream": "/api/chat/stream",
    "conversations": "/api/chat/conversations",
}
MARKER = "# added by ACTIVATE Studio for piko"
FISH_FILE = ".config/fish/conf.d/activate-studio-piko.fish"
# The releases follow what the platform served (versions.py): the served one
# and the stand-ins made from it.
PW_BASE, PW_NEXT, PW_AFTER, PW_OLD = (os.environ.get(k, "") for k in ("PW_BASE", "PW_NEXT", "PW_AFTER", "PW_OLD"))
TASK = "bed: read notes.txt then change OLDWORD to NEWWORD"
MODEL_URL = "https://models.bed:8101/v1"

CASE = os.environ["CASE"]
ENGINE = os.environ.get("ENGINE", "chromium")
VARIANT = os.environ.get("VARIANT", "")
BASE = os.environ["STUDIO"]
C = os.environ["CONTAINER"]
RUN = os.environ["RUN"]
RUNNER = os.environ.get("RUNNER", "pat")
HOME = f"/home/{RUNNER}"
INDEX = f"{HOME}/.local/share/activate-studio/index"
TOKEN = open(os.path.join(RUN, "model-token")).read().strip()
RESULTS = os.environ.get("RESULTS", os.path.join(RUN, "results.jsonl"))
WHERE = f"{CASE}{('-' + VARIANT) if VARIANT else ''}/{ENGINE}"
answers = []  # every answer the Studio gave, to look for the token in
counts = {"new": [0, 0], "main": [0, 0]}


def check(name, ok, detail="", kind="new"):
    ok = bool(ok)
    counts[kind][0 if ok else 1] += 1
    state = "PASS" if ok else "FAIL"
    note = f"  ({re.sub(r'\\s+', ' ', str(detail))[:300]})" if not ok and detail != "" else ""
    print(f"{state} [{WHERE}] [{kind}] {name}{note}", flush=True)
    with open(RESULTS, "a") as f:
        f.write(json.dumps({"where": WHERE, "name": name, "kind": kind, "ok": ok, "detail": str(detail)[:500]}) + "\n")
    return ok


_tok = {}


def user_token(u):
    if u not in _tok:
        _tok[u] = subprocess.run([os.environ["STAND"], "mint", os.path.join(RUN, "jwt.key"), u],
                                 capture_output=True, text=True, timeout=60).stdout.strip()
    return _tok[u]


def api(method, path, body=None, who=None, timeout=60, headers=None):
    h = {"Origin": BASE}
    if body is not None:
        h["Content-Type"] = "application/json"
    if who:
        h["x-pw-user-token"] = user_token(who)
    h.update(headers or {})
    req = urllib.request.Request(BASE + path, method=method, headers=h,
                                 data=json.dumps(body).encode() if body is not None else None)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            code, text = r.status, r.read().decode(errors="replace")
    except urllib.error.HTTPError as e:
        code, text = e.code, e.read().decode(errors="replace")
    except Exception as e:  # noqa: BLE001
        code, text = 0, str(e)
    answers.append(text)
    try:
        js = json.loads(text)
    except ValueError:
        js = None
    return code, js, text


def sh(cmd, user=None, timeout=120, env=None):
    a = ["docker", "exec"]
    if user:
        a += ["-u", user, "-e", f"HOME=/home/{user}", "-e", f"USER={user}", "-w", f"/home/{user}"]
    for k, v in (env or {}).items():
        a += ["-e", f"{k}={v}"]
    a += [C, "bash", "-c", cmd]
    p = subprocess.run(a, capture_output=True, text=True, timeout=timeout)
    return p.returncode, p.stdout + p.stderr


def mode(m):
    with open(os.path.join(RUN, "platform-mode"), "w") as f:
        f.write(m + "\n")


def walk(step, who=None, **extra):
    env = dict(os.environ, STEP=step, WHO=who or "", **{k.upper(): str(v) for k, v in extra.items()})
    p = subprocess.run(shlex.split(os.environ["WALK"]), env=env, timeout=900)
    return p.returncode == 0


def digests(paths, user=None):
    code, out = sh("for f in " + " ".join(shlex.quote(p) for p in paths) +
                   "; do if [ -L \"$f\" ]; then echo \"$f link $(readlink \"$f\")\"; elif [ -f \"$f\" ]; then echo \"$f $(sha256sum < \"$f\" | cut -c1-64) $(stat -c %a \"$f\")\"; elif [ -e \"$f\" ]; then echo \"$f other\"; else echo \"$f absent\"; fi; done")
    return dict(line.split(" ", 1) for line in out.strip().splitlines() if " " in line)


def tree(dirs):
    """Every file under dirs with its digest: what the install may touch."""
    code, out = sh("find " + " ".join(shlex.quote(d) for d in dirs) +
                   " -xdev \\( -type f -o -type l \\) 2>/dev/null | sort | while read -r f; do if [ -L \"$f\" ]; then echo \"$f link $(readlink \"$f\")\"; else echo \"$f $(sha256sum < \"$f\" | cut -c1-64)\"; fi; done")
    return dict(line.split(" ", 1) for line in out.strip().splitlines() if " " in line)


def offer(who=None, refresh=False, install=False):
    q = "&".join(k for k, on in (("refresh=1", refresh), ("install=1", install)) if on)
    code, js, text = api("GET", R["offer"] + ("?" + q if q else ""), who=who)
    return code, (js if isinstance(js, dict) else {})


def follow(path=R["install"], who=None, limit=600):
    """Polls an install or update until it is done or failed; the phases seen
    and its last answer. One that stays idle for 10 s never started."""
    seen, last = [], {}
    start = time.time()
    while time.time() < start + limit:
        code, js, _ = api("GET", path, who=who)
        if code != 200 or not isinstance(js, dict):
            return seen, {"status": code}
        last = js
        ph = js.get("phase")
        if ph and (not seen or seen[-1] != ph):
            seen.append(ph)
        if ph in ("done", "failed"):
            return seen, js
        if ph in ("idle", None) and time.time() > start + 10:
            return seen, js
        time.sleep(0.3)
    return seen, last


def install(use_endpoint=False, add_path=True, who=None, limit=600):
    """An install through its route: (status, phases seen, last answer). One
    refused before it begins (422: a manifest refused, or pw there) answers
    {error} and counts as failed."""
    code, js, text = api("POST", R["install"], {"install": True, "useEndpoint": use_endpoint, "addPath": add_path}, who=who)
    if code == 422 and isinstance(js, dict):
        return code, [], dict(js, phase="failed")
    if code not in (200, 202):
        return code, [], js if isinstance(js, dict) else {"text": text}
    seen, last = follow(who=who, limit=limit)
    return code, seen, last


def seed_endpoint(who=None, url=MODEL_URL):
    code, _, text = api("POST", R["model_key"], {"key": TOKEN, "baseUrl": url}, who=who)
    return check("the Studio's own endpoint is set (POST /api/me/model-key)", code == 200, f"{code} {text[:200]}", "main")


class CmdlineWatch:
    """Reads every process's arguments in the container every 50 ms, and
    keeps any that hold the token."""

    def __init__(self):
        self.p = subprocess.Popen(["docker", "exec", C, "python3", "-c", r"""
import os, sys, time
tok = open('/run/bed/model-token').read().strip().encode()
hits = set()
while not os.path.exists('/run/bed/cmdline-stop'):
    for pid in os.listdir('/proc'):
        if pid.isdigit():
            try:
                a = open('/proc/%s/cmdline' % pid, 'rb').read()
                e = open('/proc/%s/environ' % pid, 'rb').read() if False else b''
            except OSError:
                continue
            if tok in a and a not in hits:
                hits.add(a)
                open('/run/bed/cmdline-hits', 'ab').write(a.replace(b'\0', b' ') + b'\n')
    time.sleep(0.05)
"""])

    def stop(self):
        sh("touch /run/bed/cmdline-stop")
        try:
            self.p.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.p.kill()
        f = os.path.join(RUN, "cmdline-hits")
        return open(f).read() if os.path.exists(f) else ""


def token_nowhere(watch, extra_text=""):
    hits = watch.stop()
    check("the token is in no process's arguments while it ran (/proc/*/cmdline every 50 ms)", hits == "", hits[:200], "main")
    code, logs = sh(f"grep -rl -F -- {shlex.quote(TOKEN)} /run/bed/server.log {INDEX}/logs {HOME}/.local/share/activate-studio/data 2>/dev/null | grep -v -e model-token -e user-credentials || true")
    check("the token is in none of the Studio's logs", logs.strip() == "", logs.strip()[:200], "main")
    check("the token is in none of the Studio's answers", not any(TOKEN in a for a in answers + [extra_text]), "", "main")
    urls = os.path.join(RUN, "walk-urls.txt")
    seen = open(urls).read() if os.path.exists(urls) else ""
    check("the token is in no address the page asked for", TOKEN not in seen, "", "main")


def own_shell():
    """The case's person's login shell (bash, zsh, fish...), as the Studio reads it."""
    code, out = sh(f"getent passwd {RUNNER} | cut -d: -f7")
    return os.path.basename(out.strip())


# Each shell's start file, where the Studio writes its PATH line for a person
# whose login shell it is: that file alone.
SHELL_FILES = {"bash": ".bashrc", "zsh": ".zshrc"}


def login_shells():
    """A new login shell of the person's own finds pw and piko, and piko lists the endpoint's model."""
    shell = own_shell()
    code, out = sh(f"{shell} -l -i -c 'command -v pw; command -v piko; piko inference-servers list' 2>&1 </dev/null", user=RUNNER)
    lines = out.strip().splitlines()
    check(f"a new {shell} login shell finds pw and piko in ~/.local/bin", f"{HOME}/.local/bin/pw" in lines and f"{HOME}/.local/bin/piko" in lines, out[-300:])
    check(f"piko in a new {shell} login shell lists the endpoint's model", "bed-coder" in out, out[-300:])


def served_sha256():
    """pw's SHA-256 in the manifest the platform served (PW_BASE's)."""
    env = json.load(open(os.path.join(os.environ["RELEASES"], PW_BASE, "manifest.json")))
    return json.loads(base64.b64decode(env["payload"]))["binaries"]["pw-linux-amd64"]["sha256"]


def pw_installed_right(version=PW_BASE):
    d = digests([f"{HOME}/.local/bin/pw", f"{HOME}/.local/bin/piko"])
    pw = d.get(f"{HOME}/.local/bin/pw", "absent")
    if version == PW_BASE:
        check(f"~/.local/bin/pw is the platform's {version}, digest as its signed manifest says", pw.startswith(served_sha256()), pw)
    else:
        code, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
        check(f"~/.local/bin/pw answers {version}", version in out, out)
    check("~/.local/bin/piko is a link to pw", d.get(f"{HOME}/.local/bin/piko", "").startswith("link") and d[f"{HOME}/.local/bin/piko"].split()[-1].endswith("pw"), d.get(f"{HOME}/.local/bin/piko"))


def servers_file():
    code, out = sh(f"cat {HOME}/.config/pw/inference-servers.json 2>/dev/null")
    try:
        return json.loads(out)
    except ValueError:
        return {}


def endpoint_in_piko(expect_name=None):
    s = servers_file()
    hit = [(n, e) for n, e in s.items() if isinstance(e, dict) and e.get("url", "").rstrip("/") == MODEL_URL]
    check("piko's own list (~/.config/pw/inference-servers.json) has the Studio's endpoint", hit, json.dumps(s)[:200])
    if not hit:
        return
    name, e = hit[0]
    kf = e.get("apiKeyFile", "")
    check("its token is in a file under INDEX_BASE/piko/tokens", kf.startswith(f"{INDEX}/piko/tokens/"), kf)
    code, out = sh(f"stat -c '%a %U' {shlex.quote(kf)} {shlex.quote(os.path.dirname(kf))}")
    modes = out.split()
    check("the token's file is 0600 and its folder 0700, the person's", modes[:4] == ["600", RUNNER, "700", RUNNER], out)
    check("the token is not written into the list itself", TOKEN not in json.dumps(s))


def path_lines(present=True, removed=True):
    code, out = sh(f"grep -c -F -- {shlex.quote(MARKER)} {HOME}/.bashrc {HOME}/.zshrc 2>/dev/null; test -f {HOME}/{FISH_FILE} && echo fish-file", user=RUNNER)
    if present:
        shell = own_shell()
        own = SHELL_FILES.get(shell, FISH_FILE if shell == "fish" else "")
        others = [f for f in list(SHELL_FILES.values()) + [FISH_FILE] if f != own]
        has = lambda f: "fish-file" in out if f == FISH_FILE else f"{HOME}/{f}:1" in out
        check(f"the PATH line is in ~/{own}, marked, for the person's {shell}", bool(own) and has(own), out)
        check("and in no other shell's file", not any(has(f) for f in others), out)
    else:
        check("after Remove, no marked PATH line is left in ~/.bashrc or ~/.zshrc", removed and ":1" not in out and ":2" not in out, out)
        check(f"after Remove, ~/{FISH_FILE} is gone", removed and "fish-file" not in out, out)


chats = []


def chat(text, model, timeout=180):
    """A piko chat turn through the Studio's own chat route; its whole answer.
    The conversation's id is added to chats."""
    code, js, _ = api("POST", R["conversations"], {"title": "bed " + text[:20]})
    cid = (js or {}).get("id")
    if not cid:
        return f"no conversation: {code}"
    chats.append(cid)
    body = {"conversationId": cid, "userMessageId": f"bed-{time.time()}", "engine": "pwcode", "pwcodeModel": model,
            "messages": [{"role": "user", "content": text}]}
    req = urllib.request.Request(BASE + R["chat_stream"], method="POST", data=json.dumps(body).encode(),
                                 headers={"Origin": BASE, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            out = r.read().decode(errors="replace")
    except Exception as e:  # noqa: BLE001
        out = f"error: {e}"
    answers.append(out)
    return out


def no_leftovers(label, kind="main"):
    code, out = sh(f"ls -A {HOME}/.local/bin 2>/dev/null; grep -rIl --exclude-dir=proc -e \"piko install bed's stand-in pw\" {HOME} /tmp 2>/dev/null | grep -v -e '^/tmp/bed-' || true; "
                   "ps -eo args | grep -e '\\.local/bin/pw' -e '\\.pw-' | grep -v grep || true", user=None)
    check(f"{label}: nothing is left in ~/.local/bin, a temporary folder, or running", out.strip() == "", out.strip()[:300], kind)


def one_sentence(js):
    e = (js or {}).get("error") or ""
    return bool(e) and "\n" not in e.strip() and len(e) < 400 and e.strip().count(". ") == 0 and not re.search(r"goroutine|panic|Traceback|\.go:\d+", e), e


# ---- the cases ----

def piko_on_here():
    """piko is on in the bed's container. The Studio turns piko off in a
    container, and start takes the container's mark away: with the mark
    back, no case would see an offer and the bed would test nothing, so
    this says so at once and the case stops."""
    _, mark = sh("test -e /.dockerenv && echo present || echo absent")
    _, o = offer()
    on = mark.strip() == "absent" and o.get("state") not in (None, "hidden")
    if not check("piko is on in the bed's container (no /.dockerenv, an offer that is not hidden)", on,
                 f"/.dockerenv {mark.strip()}, offer state {o.get('state')}: the Studio turns piko off in a container, "
                 "and start must take the mark away", "main"):
        raise RuntimeError("piko is off in the bed's container, so this case tests nothing (see the check above)")


def case_install_endpoint():
    piko_on_here()
    seed_endpoint()
    watch = CmdlineWatch()
    code, o = offer()
    check("the offer is read (GET /api/piko/offer)", code == 200, code)
    check("with no pw, it says piko is missing", o.get("state") == "missing", o.get("state"))
    code, o = offer(install=True)
    inst = o.get("install") or {}
    wire = os.path.getsize(os.path.join(os.environ["RELEASES"], PW_BASE, "pw-linux-amd64.gz"))
    check(f"it offers the platform's {PW_BASE}, with the size it comes as ({wire} bytes gzipped)", inst.get("version") == PW_BASE and inst.get("size") == wire, inst)
    check("it says where piko comes from and where it goes", "platform.bed" in str(inst.get("from", "")) and str(inst.get("to", "")).rstrip("/").endswith(".local/bin"), inst)
    check("it names the Studio's endpoint, which piko can use", (o.get("endpoint") or {}).get("host", "").startswith("models.bed") and (o.get("endpoint") or {}).get("carries") is True, o.get("endpoint"))
    walk("install-endpoint")
    pw_installed_right(PW_BASE)
    endpoint_in_piko()
    path_lines(True)
    code, out = sh(f"cat {HOME}/library/notes.txt")
    check("piko's answer to the draft changed notes.txt in the library", "NEWWORD" in out and "OLDWORD" not in out, out)
    code, o = offer()
    check("afterwards the offer is ready", o.get("state") == "ready", o.get("state"))
    login_shells()
    token_nowhere(watch)


def case_install_settings():
    """Install and use my endpoint pressed in Settings, with no chat open."""
    piko_on_here()
    seed_endpoint()
    code, o = offer()
    check("with no pw, it says piko is missing", o.get("state") == "missing", o.get("state"))
    walk("install-settings")
    pw_installed_right(PW_BASE)
    endpoint_in_piko()
    code, js, _ = api("GET", "/api/chat/engine")
    check("the Studio's new chats start with piko, for any window", code == 200 and (js or {}).get("default") == "pwcode", js)
    code, out = sh(f"cat {HOME}/library/notes.txt")
    check("piko's answer changed notes.txt in the library", "NEWWORD" in out, out)


def case_install_no_endpoint():
    code, o = offer()
    check("with no pw and no endpoint, it says piko is missing", o.get("state") == "missing", o.get("state"))
    check("and names no endpoint", code == 200 and not (o.get("endpoint") or {}).get("host"), o.get("endpoint"))
    mode(PW_NEXT)
    walk("install-plain")
    code, o = offer()
    check("after the install it needs a model", o.get("state") == "no-model", o.get("state"))
    walk("signin")
    code, out = sh("cat /run/bed/platform.log")
    check("Sign in with ACTIVATE asked the bed's issuer for a code", "/api/oidc/device_authorization" in out, out[-200:])
    code, out = sh("cat /run/bed/proxy.log /run/bed/endpoint.log; grep -h '\"host\"' /run/bed/platform.log | grep -v -e platform.bed -e elsewhere.bed || true")
    check("nothing reached a host that is not the bed's", "parallel.works" not in out, out[-200:], "main")
    # An endpoint of the person's own goes into piko's list in a terminal
    # (the row's Add an endpoint says how); the Studio reads that list.
    sh(f"umask 077; printf '%s\\n' {shlex.quote(TOKEN)} > {HOME}/.term-token", user=RUNNER)
    code, out = sh(f"{HOME}/.local/bin/piko inference-servers add --url {MODEL_URL} --api-key-file {HOME}/.term-token mine", user=RUNNER)
    check("an endpoint of their own is added in a terminal (piko inference-servers add)", code == 0, out[-300:])
    code, js, text = api("GET", R["models"])
    check("and its model is in the Studio's list of piko's models", code == 200 and "bed-coder" in text, text[:300])
    code, o = offer()
    check("with an endpoint the offer is ready", o.get("state") == "ready", o.get("state"))
    walk("chat-piko")
    code, out = sh(f"cat {HOME}/library/notes.txt")
    check("the piko chat changed notes.txt", "NEWWORD" in out, out)


SETUPS = {
    # pw of the person's own, put there before the Studio starts (as root).
    "3a": ("on the app's PATH", "~/bin", f"install -d -o {{u}} -g {{u}} /home/{{u}}/bin && install -o {{u}} -g {{u}} -m 755 /opt/pw-real /home/{{u}}/bin/pw && ln -s pw /home/{{u}}/bin/piko && chown -h {{u}}:{{u}} /home/{{u}}/bin/piko",
           "PATH=/home/{u}/bin:/usr/local/bin:/usr/bin:/bin"),
    "3b": ("only in a login shell's PATH", "~/tools/bin", f"install -d -o {{u}} -g {{u}} /home/{{u}}/tools /home/{{u}}/tools/bin && install -o {{u}} -g {{u}} -m 755 /opt/pw-real /home/{{u}}/tools/bin/pw && ln -s pw /home/{{u}}/tools/bin/piko && chown -h {{u}}:{{u}} /home/{{u}}/tools/bin/piko && echo 'export PATH=\"$HOME/tools/bin:$PATH\"' >> /home/{{u}}/.profile && echo 'export PATH=\"$HOME/tools/bin:$PATH\"' >> /home/{{u}}/.zshrc && chown {{u}}:{{u}} /home/{{u}}/.zshrc",
           ""),
    "3c": ("in /usr/local/bin, not writable", "/usr/local/bin", "install -m 755 /opt/pw-real /usr/local/bin/pw && ln -s pw /usr/local/bin/piko", ""),
    "3d": ("with another program called piko first on the PATH", "~/.local/bin", f"install -d -o {{u}} -g {{u}} /home/{{u}}/bin /home/{{u}}/.local /home/{{u}}/.local/bin && install -o {{u}} -g {{u}} -m 755 /opt/pw-real /home/{{u}}/.local/bin/pw && printf '#!/bin/sh\\necho piko from another maker\\n' > /home/{{u}}/bin/piko && chmod 755 /home/{{u}}/bin/piko && chown {{u}}:{{u}} /home/{{u}}/bin/piko",
           "PATH=/home/{u}/bin:/home/{u}/.local/bin:/usr/local/bin:/usr/bin:/bin"),
}


def case_pw_there():
    what, where, _, _ = SETUPS[VARIANT]
    where = where.replace("~", HOME)
    theirs = [f"{where}/pw", f"{where}/piko", f"{HOME}/bin/piko", f"{HOME}/.profile", f"{HOME}/.bashrc", f"{HOME}/.zshrc", "/usr/local/bin/pw", "/usr/local/bin/piko"]
    before = digests(theirs)
    ulb = tree(["/usr/local/bin"])
    seed_endpoint()
    code, o = offer()
    inst = o.get("installed") or {}
    check(f"pw {what}: the Studio finds it, at {where}/pw", inst.get("path") == f"{where}/pw", inst)
    check(f"and says its version, {PW_BASE}, with piko in it", inst.get("version") == PW_BASE, inst)
    check("and offers no install", o.get("state") not in ("missing", None, "hidden") and not o.get("install"), o.get("state"))
    if VARIANT == "3d":
        # The other piko is named where piko is to be installed (the
        # dialog's warning); with a pw found there is nothing to install.
        check("with a pw found, it names no other piko: that is said only where it installs one", not o.get("otherPiko"), o.get("otherPiko"))
    if VARIANT == "3c":
        # An update is offered only where the platform has another version.
        mode(PW_NEXT)
        code, o3 = offer(refresh=True)
        up = o3.get("update") or {}
        check(f"with the platform at {PW_NEXT}, a pw this account cannot write is not updated from here, and it says why", code == 200 and up.get("version") == PW_NEXT and bool(up.get("why")), up)
        mode(PW_BASE)
    code, js, text = api("POST", R["endpoints"], {"use": "studio"})
    check("Use this endpoint works with the pw that is there", code in (200, 201), f"{code} {text[:200]}")
    code, out = sh(f"{where}/pw piko inference-servers list", user=RUNNER)
    check("that pw's piko lists the endpoint's model", "bed-coder" in out, out[-200:])
    walk("settings-found", where=f"{where}/pw")
    after = digests(theirs)
    check("every file of theirs is as it was (digests before and after)", before == after,
          {k: (before.get(k), after.get(k)) for k in theirs if before.get(k) != after.get(k)}, "main")
    check("nothing was added to /usr/local/bin", tree(["/usr/local/bin"]) == ulb, "", "main")
    if VARIANT in ("3a", "3b", "3c"):
        code, out = sh(f"ls -A {HOME}/.local/bin 2>/dev/null")
        check("no second pw was put in ~/.local/bin", out.strip() == "", out, "main")


# What is not the install's, which Remove keeps: the Studio's own records
# of piko in its index folder (the endpoint daemon's folder with its
# sessions, the addresses that reopen them, the record of starting it), the
# AGENTS.md the Studio writes in a chat's folder, and pw's own list of
# endpoints, from which Remove takes the Studio's entry (handed_gone).
SESSIONS = f"{INDEX}/piko/endpoint/pw/code-sessions"
PW_LIST = f"{HOME}/.config/pw/inference-servers.json"


def installs(t):
    return {k: v for k, v in t.items() if not (k.startswith(f"{INDEX}/piko/") or k in (f"{HOME}/library/AGENTS.md", PW_LIST, PW_LIST + ".lock"))}


def handed_gone(label):
    """After Remove, no key the Studio gave piko is left: none in its token
    folder, and no entry for the bed's endpoint in pw's list."""
    _, keys = sh(f"ls -A {INDEX}/piko/tokens 2>/dev/null")
    _, entries = sh(f"cat {PW_LIST} 2>/dev/null")
    check(f"{label}, no key the Studio gave piko is left (its token folder is empty, pw's list has no entry for the endpoint)",
          keys.strip() == "" and "models.bed" not in entries, f"tokens: {keys.strip()[:100]}; list: {entries[:200]}")


def case_update_remove():
    seed_endpoint()
    watched = [f"{HOME}/.local/bin", f"{HOME}/.config", f"{HOME}/.bashrc", f"{HOME}/.zshrc", f"{HOME}/.profile", f"{HOME}/library", f"{INDEX}/piko"]
    before = tree(watched)
    mode(PW_BASE)
    code, seen, last = install(use_endpoint=True)
    installed = check(f"the platform's {PW_BASE} installs", last.get("phase") == "done", last)
    code, o = offer(refresh=True)
    check(f"with the platform at {PW_BASE}, no update is offered: it is the platform's version", installed and code == 200 and not (o.get("update") or {}).get("version"), o.get("update"))
    # A chat on the endpoint, whose session stays saved after Remove (HELP).
    model = "inference-server/" + (next((n for n, e in servers_file().items() if isinstance(e, dict) and e.get("url", "").rstrip("/") == MODEL_URL), "studio")) + "/bed-coder"
    said = "hello, before Remove"
    heard = chat(said, model)
    kept_chat = chats[-1] if chats else ""
    check("a chat on the endpoint before Remove is answered", "Hello from the bed's model." in heard, heard[-300:])
    _, had = sh(f"find {SESSIONS} -type f 2>/dev/null | sort")
    code, js, text = api("POST", R["remove"], {"remove": True})
    removed = check("Remove (POST /api/piko/remove)", code in (200, 202), f"{code} {text[:200]}")
    after = tree(watched)
    check("Remove takes away everything the install added, and nothing else", installed and removed and installs(after) == installs(before),
          {k: (before.get(k), after.get(k)) for k in set(installs(before)) | set(installs(after)) if before.get(k) != after.get(k)})
    handed_gone("after Remove")
    # A lease is a running session's, and goes with the daemon.
    _, left = sh(f"find {SESSIONS} -type f 2>/dev/null | sort")
    gone = {f for f in set(had.split()) - set(left.split()) if not f.endswith(".lease")}
    check("Remove keeps the endpoint daemon's sessions (HELP: your sessions stay saved)", installed and removed and had.strip() != "" and not gone, f"{len(had.split())} files before, gone: {sorted(gone)[:5]}")
    path_lines(False, installed and removed)
    mode(PW_NEXT)
    code, seen, last = install(use_endpoint=True)
    check(f"the stand-in {PW_NEXT} installs", last.get("phase") == "done", last)
    if kept_chat:
        walk("chat-history", chat=kept_chat, said=said, heard="Hello from the bed's model.")
    mode(PW_AFTER)
    code, o = offer(refresh=True)
    up = o.get("update") or {}
    check(f"with the platform at {PW_AFTER}, Settings says {PW_AFTER} is available", up.get("version") == PW_AFTER, up)
    walk("settings-update", version=PW_AFTER)
    code, js, text = api("POST", R["update"], {"update": True, "whenIdle": False})
    seen, last = follow(R["update"])
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check(f"Update gives {PW_AFTER}", last.get("phase") == "done" and PW_AFTER in out, f"{last} {out}")
    mode(PW_NEXT)
    code, js, text = api("POST", R["update"], {"update": True, "whenIdle": False})
    seen, last = follow(R["update"])
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check(f"with the platform back at {PW_NEXT}, Update goes back to it", last.get("phase") == "done" and PW_NEXT in out, f"{last} {out}")

    # A turn running: Update waits, and the turn's answer is whole.
    mode(PW_AFTER)
    model = "inference-server/" + (next((n for n, e in servers_file().items() if isinstance(e, dict) and e.get("url", "").rstrip("/") == MODEL_URL), "studio")) + "/bed-coder"
    res = {}
    t = threading.Thread(target=lambda: res.update(a=chat("hello, take 20s", model, timeout=240)))
    t.start()
    time.sleep(6)
    code, js, text = api("POST", R["update"], {"update": True, "whenIdle": False})
    check("Update with a turn running says what runs, and does not update yet", code in (409, 423) or "run" in text.lower(), f"{code} {text[:200]}")
    code, js, text = api("POST", R["update"], {"update": True, "whenIdle": True})
    check("Update when it ends is taken", code in (200, 202), f"{code} {text[:200]}")
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check(f"while the turn runs, pw is still {PW_NEXT}", PW_NEXT in out, out)
    t.join(timeout=240)
    seen, last = follow(R["update"], limit=120)
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check(f"once the turn ends, it updates to {PW_AFTER}", PW_AFTER in out, f"{last} {out}")
    check("the turn's answer is whole", "Hello from the bed's model." in res.get("a", ""), res.get("a", "")[-300:])

    # An update that fails half way.
    mode(f"{PW_NEXT} half")
    code, js, text = api("POST", R["update"], {"update": True, "whenIdle": False})
    seen, last = follow(R["update"], limit=120)
    _, out = sh(f"{HOME}/.local/bin/pw --version && {HOME}/.local/bin/piko inference-servers list", user=RUNNER)
    check("an update that fails half way fails, with one sentence", last.get("phase") == "failed" and one_sentence(last)[0], last)
    check("and leaves the old pw working", PW_AFTER in out and "bed-coder" in out, out)

    # Two at once.
    mode(PW_NEXT)
    got = []
    ts = [threading.Thread(target=lambda: got.append(api("POST", R["update"], {"update": True, "whenIdle": False})[0])) for _ in range(2)]
    [x.start() for x in ts]
    [x.join() for x in ts]
    check("two updates at once: one is taken, the other refused with 409", sorted(got) in ([202, 409], [200, 409]), got)
    seen, last = follow(R["update"], limit=120)
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check("and pw is whole afterwards", PW_NEXT in out, out)

    code, js, text = api("POST", R["remove"], {"remove": True})
    after = tree(watched)
    check("Remove after updates takes away everything the install added, and nothing else", code in (200, 202) and installs(after) == installs(before),
          {k: (before.get(k), after.get(k)) for k in set(installs(before)) | set(installs(after)) if before.get(k) != after.get(k)})
    handed_gone("after Remove after updates")


def case_endpoints():
    mode(PW_NEXT)
    watch = CmdlineWatch()
    seed_endpoint()
    code, seen, last = install(use_endpoint=True)
    check("piko installs with the Studio's endpoint", last.get("phase") == "done", last)
    sh(f"umask 077; printf '%s\\n' {shlex.quote(TOKEN)} > {HOME}/.term-token", user=RUNNER)
    code, out = sh(f"{HOME}/.local/bin/piko inference-servers add --url {MODEL_URL} --api-key-file {HOME}/.term-token term", user=RUNNER)
    code, js, text = api("GET", R["models"])
    names = [e.get("name") for e in (js or {}).get("endpoints", [])] if isinstance(js, dict) else []
    check("an endpoint made in a terminal is listed in the Studio", "term" in names, names)
    code, js, text = api("POST", R["endpoints"], {"name": "studio-added", "url": MODEL_URL, "token": TOKEN, "models": ["bed-coder"]})
    check("an endpoint is added in the Studio", code in (200, 201), f"{code} {text[:200]}")
    code, out = sh(f"{HOME}/.local/bin/piko inference-servers list", user=RUNNER)
    check("and a terminal's piko lists it", "inference-server/studio-added/" in out, out[-200:])
    res = {}
    t1 = threading.Thread(target=lambda: res.update(t=sh(f"{HOME}/.local/bin/piko inference-servers add --url {MODEL_URL} --api-key-file {HOME}/.term-token conc-t", user=RUNNER)))
    t2 = threading.Thread(target=lambda: res.update(s=api("POST", R["endpoints"], {"name": "conc-s", "url": MODEL_URL, "token": TOKEN, "models": ["bed-coder"]})))
    t1.start(); t2.start(); t1.join(); t2.join()
    s = servers_file()
    check("one added in a terminal and one in the Studio at once: both are kept", "conc-t" in s and "conc-s" in s, list(s))
    sh(f"python3 -c \"import json;p='{HOME}/.config/pw/inference-servers.json';d=json.load(open(p));d['term']['bedExtra']={{'keep':1}};json.dump(d,open(p,'w'),indent=2)\"", user=RUNNER)
    code, js, text = api("PUT", R["endpoints"] + "/term", {"url": MODEL_URL, "models": ["bed-coder"]})
    s = servers_file()
    check("a change from the Studio keeps fields it does not know", code in (200, 204) and (s.get("term") or {}).get("bedExtra") == {"keep": 1}, f"{code} {s.get('term')}")
    said = {}
    for kind, port in (("tools", 8101), ("notools", 8102), ("wrongtoken", 8103), ("owncert", 8104), ("redirect", 8105)):
        api("POST", R["endpoints"], {"name": "t-" + kind, "url": f"https://models.bed:{port}/v1", "token": TOKEN, "models": ["bed-coder"]})
        code, js, text = api("POST", R["endpoints"] + f"/t-{kind}/test")
        said[kind] = (code, js if isinstance(js, dict) else {}, text)
    tx = lambda k: json.dumps(said[k][1]) + said[k][2]  # noqa: E731
    check("Test: an endpoint whose model calls tools says so", said["tools"][0] == 200 and said["tools"][1].get("state") == "ok" and re.search("tool", tx("tools"), re.I), tx("tools")[:300])
    check("Test: a model that does not call tools is said, with what its owner turns on", re.search(r"tool", tx("notools"), re.I) and re.search(r"auto[- ]tool|tool[- ]call[- ]parser|enable", tx("notools"), re.I), tx("notools")[:300])
    check("Test: a wrong token is said to be refused", said["wrongtoken"][1].get("state") == "refused" or re.search(r"token|refus|401", tx("wrongtoken"), re.I), tx("wrongtoken")[:300])
    check("Test: a certificate the computer does not trust is said", re.search(r"certificate", tx("owncert"), re.I), tx("owncert")[:300])
    check("Test: an address that redirects is said, with the one to use", re.search(r"models\.bed:8101", tx("redirect")), tx("redirect")[:300])
    walk("settings-models")
    chat(TASK, "inference-server/studio-added/bed-coder")
    token_nowhere(watch)


def case_shared():
    """A Studio several people sign in to offers no piko: not to a person,
    not to an administrator (platform.PikoOff), and its routes answer 404
    with a sentence, so nothing is installed or handed out."""
    mode(PW_NEXT)
    for who, what in (("ada", "ada, who administers nothing"), (RUNNER, "olivia, an administrator")):
        code, o = offer(who=who)
        check(f"{what} is not offered piko (the offer says hidden)", code == 404 or o.get("state") == "hidden", f"{code} {o.get('state')}", "main")
        walk("no-offer", who=who)
    for who in ("ada", RUNNER):
        for path, body in ((R["install"], {"install": True}), (R["update"], {"update": True, "whenIdle": False}), (R["remove"], {"remove": True}),
                           (R["endpoints"], {"use": "studio"})):
            code, js, text = api("POST", path, body, who=who)
            check(f"POST {path} answers {who} 404, saying piko is not offered here", code == 404 and "not offered on this Studio" in text, f"{code} {text[:120]}")
        code, js, text = api("GET", R["models"], who=who)
        check(f"{who} is listed no piko models", code in (200, 404) and "bed-coder" not in text, f"{code} {text[:120]}")
    _, out = sh(f"ls -A {HOME}/.local/bin 2>/dev/null")
    check("nothing was installed", out.strip() == "", out, "main")


def case_offer_off():
    if VARIANT == "7c":
        code, js, text = api("PUT", R["settings"], {"pikoOffer": "off"})
        code, js, text = api("GET", R["settings"])
        check("the offer is turned off in Settings (pikoOffer: off)", isinstance(js, dict) and (js.get("effective") or {}).get("pikoOffer") == "off", text[:200])
    seed_endpoint()
    code, o = offer()
    check("the offer route shows nothing", code == 404 or o.get("state") == "hidden", f"{code} {o.get('state')}", "main")
    walk("no-offer")
    code, out = sh("grep -h '\"method\"' /run/bed/platform.log || true")
    check("nothing was asked of the platform", out.strip() == "", out[:200], "main")


def case_broken():
    if VARIANT == "8p":
        mode(PW_NEXT)
        code, seen, last = install()
        check("through a proxy, the install works", last.get("phase") == "done", last)
        code, out = sh("cat /run/bed/proxy.log")
        check("and went through it", '"host": "platform.bed"' in out, out[-200:])
        return
    for fault in ("wrong-digest", "wrong-signature", "no-manifest", "half", "redirect", "404"):
        mode(f"{PW_NEXT} " + fault)
        code, seen, last = install()
        ok, why = one_sentence(last)
        check(f"{fault}: the install fails, in one sentence", last.get("phase") == "failed" and ok, last)
        no_leftovers(fault)
        if fault == "redirect":
            code, out = sh("grep -c elsewhere.bed /run/bed/platform.log || true")
            check("redirect: the other host was never asked for the file", out.strip() in ("0", ""), out, "main")
        if fault == "wrong-digest":
            walk("install-fails")
            no_leftovers("wrong-digest, from the page")
    mode(PW_NEXT)
    code, seen, last = install()
    check("with the platform put right, Install works", last.get("phase") == "done", last)
    api("POST", R["remove"])
    mode(f"{PW_BASE} slow")
    api("POST", R["install"], {"install": True, "useEndpoint": False, "addPath": True})
    marks = []
    for _ in range(30):
        _, js, _ = api("GET", R["install"])
        if isinstance(js, dict) and js.get("phase") == "download":
            marks.append(js.get("done") or 0)
        if isinstance(js, dict) and js.get("phase") in ("done", "failed"):
            break
        time.sleep(0.5)
    check("slow: the download shows its progress as it goes", len(set(marks)) >= 3, marks)


def case_release_key():
    """The server as built, with no key of the bed's in it: whatever the
    environment says, it holds the release key only."""
    seed_endpoint()
    mode(PW_NEXT)
    code, o = offer(install=True)
    check("the offer says the manifest is not signed by a key this Studio trusts", "not signed by a key this Studio trusts" in str(o.get("reason")), o.get("reason"))
    code, seen, last = install()
    check("a build without the bed's key refuses a pw signed by another key, whatever the environment says", last.get("phase") == "failed" and (code == 422 or "verify" in seen), f"{code} {last}")
    check("and says so in one sentence", one_sentence(last)[0], last)
    no_leftovers("another key")
    mode(PW_BASE)
    code, seen, last = install()
    check(f"it takes the platform's {PW_BASE}, signed by the release key", last.get("phase") == "done", last)
    pw_installed_right(PW_BASE)


def case_looks():
    mode(f"{PW_BASE} slow")
    seed_endpoint()
    walk("looks")


# ---- the points of #1299's reading (briefs/piko-install-14.md), 1 to 7 ----

# The accounts and files each variant starts with, as root before the Studio
# starts ({u} the person), and the Studio's environment beside them.
SETUPS14 = {
    "profile": ("rm -f /home/{u}/.bash_profile /home/{u}/.bash_login && echo 'export BED_OWN=from-profile' >> /home/{u}/.profile && chown {u}:{u} /home/{u}/.profile", ""),
    "bash_login": ("rm -f /home/{u}/.profile /home/{u}/.bash_profile && echo 'export BED_OWN=from-bash-login' > /home/{u}/.bash_login && chown {u}:{u} /home/{u}/.bash_login", ""),
    "tcsh": ("true", "SHELL=/usr/bin/tcsh"),
    "ksh": ("true", "SHELL=/usr/bin/ksh"),
    "zdotdir": ("install -d -o {u} -g {u} /home/{u}/.config /home/{u}/.config/zsh && echo 'export ZDOTDIR=$HOME/.config/zsh' > /home/{u}/.zshenv && chown {u}:{u} /home/{u}/.zshenv",
                "SHELL=/usr/bin/zsh\nZDOTDIR=/home/{u}/.config/zsh"),
    "pathfail": ("install -d -o {u} -g {u} /home/{u}/.config /home/{u}/.config/fish && install -d -o root -g root -m 755 /home/{u}/.config/fish/conf.d", "SHELL=/usr/bin/fish"),
    "otherpiko": ("install -d -o {u} -g {u} /home/{u}/.local /home/{u}/.local/bin && printf '#!/bin/sh\\necho piko from another maker\\n' > /home/{u}/.local/bin/piko && chmod 755 /home/{u}/.local/bin/piko && chown {u}:{u} /home/{u}/.local/bin/piko", ""),
}


def platform_log():
    f = os.path.join(RUN, "platform.log")
    rows = []
    for line in (open(f).read().splitlines() if os.path.exists(f) else []):
        try:
            rows.append(json.loads(line))
        except ValueError:
            pass
    return rows


def file_gets(rows):
    return [r for r in rows if r.get("method") == "GET" and str(r.get("path", "")).startswith("/cli/pw-")]


def home_files():
    """Every file in the person's home but ~/.local and the library: the
    files a shell reads."""
    code, out = sh(f"cd {HOME} && find . -xdev \\( -type f -o -type l \\) -not -path './.local/*' -not -path './library/*' -not -path './.cache/*' -not -name '.studio-bed.env' | sort | while read -r f; do echo \"$f $(sha256sum < \"$f\" | cut -c1-64)\"; done")
    return dict(line.split(" ", 1) for line in out.strip().splitlines() if " " in line)


def bin_empty(label, kind="new"):
    code, out = sh(f"ls -A {HOME}/.local/bin 2>/dev/null")
    return check(f"{label}: nothing was put in ~/.local/bin", out.strip() == "", out, kind)


def case_other_site():
    """1. Another site's page cannot start an install, or have the platform
    asked; and without "install": true nothing starts."""
    mode(PW_NEXT)
    other = {"Origin": "https://elsewhere.example", "Sec-Fetch-Site": "cross-site"}
    before = len(platform_log())
    code, js, text = api("POST", R["install"], {"install": True, "addPath": True}, headers=other)
    check("1. an install posted by another site's page is refused (403)", code == 403, f"{code} {text[:200]}")
    code, js, text = api("POST", R["install"], {"install": True, "addPath": True}, headers=dict(other, **{"Content-Type": "text/plain"}))
    check("1. and as a form or no-cors post (text/plain) too", code == 403, f"{code} {text[:200]}")
    code, js, text = api("GET", R["offer"] + "?install=1", headers=other)
    check("1. ?install=1 asked by another site's page is refused, and gives no install", code == 403 and not (js or {}).get("install") if isinstance(js, dict) else code == 403, f"{code} {text[:200]}")
    time.sleep(2)
    check("1. another site's requests had the platform asked nothing", len(platform_log()) == before, platform_log()[before:][:3])
    code, js, text = api("POST", R["install"], {"addPath": True})
    check('1. without "install": true, nothing starts', code not in (200, 202), f"{code} {text[:200]}")
    time.sleep(3)
    _, js, _ = api("GET", R["install"])
    check('1. and no install runs after it', isinstance(js, dict) and js.get("phase") in ("idle", None), js)
    check("1. nothing of pw was downloaded for any of them", file_gets(platform_log()) == [], file_gets(platform_log())[:2])
    bin_empty("1")
    code, seen, last = install()
    check("1. the same install from the Studio's own page works", last.get("phase") == "done", last)


def case_login_files():
    """2. Where bash reads ~/.profile or ~/.bash_login, no ~/.bash_profile is
    made: the person's own settings are still read in the next terminal."""
    own = {"profile": (".profile", "from-profile"), "bash_login": (".bash_login", "from-bash-login")}[VARIANT]
    _, before = sh(f"cat {HOME}/{own[0]}")
    mode(PW_NEXT)
    code, seen, last = install()
    check("2. piko installs", last.get("phase") == "done", last)
    code, out = sh(f"test -e {HOME}/.bash_profile && echo made || echo none")
    check(f"2. with only ~/{own[0]}, no ~/.bash_profile is made", out.strip() == "none", out)
    code, out = sh("bash -l -i -c 'echo own=$BED_OWN' 2>/dev/null </dev/null", user=RUNNER)
    check(f"2. a login bash still reads ~/{own[0]} (its own setting is there)", f"own={own[1]}" in out, out[-200:])
    _, after = sh(f"cat {HOME}/{own[0]}")
    check(f"2. every line of ~/{own[0]} is still in it", all(l in after.splitlines() for l in before.splitlines()), after[-300:])
    code, out = sh("bash -i -c 'command -v pw' 2>/dev/null </dev/null", user=RUNNER)
    check("2. a new bash finds pw", f"{HOME}/.local/bin/pw" in out, out[-200:])
    # The line stays in ~/.bashrc alone: where a login bash does not find
    # pw, the install says which file that shell reads, and writes it not.
    code, out = sh("bash -l -i -c 'command -v pw' 2>/dev/null </dev/null", user=RUNNER)
    finds = f"{HOME}/.local/bin/pw" in out
    check(f"2. a login bash finds pw, or the install names ~/{own[0]} for the line", finds or last.get("loginFile") == f"~/{own[0]}",
          f"login bash: {out.strip()[-120:] or 'nothing'}; loginFile {last.get('loginFile')}")
    check(f"2. and says nothing of it where a login bash finds pw", not finds or not last.get("loginFile"), last)
    check(f"2. no line is written to ~/{own[0]}", MARKER not in after, after[-300:])


def case_other_shell():
    """3. A shell the Studio does not know gets no file, and the dialog gives
    the line; with ZDOTDIR set, zsh's file is there."""
    mode(PW_NEXT)
    if VARIANT == "zdotdir":
        code, seen, last = install()
        check("3. piko installs", last.get("phase") == "done", last)
        q = shlex.quote(MARKER)
        code, out = sh(f"for f in {HOME}/.config/zsh/.zshrc {HOME}/.zshrc; do if [ -e $f ]; then grep -c -F -- {q} $f; else echo none; fi; done")
        lines = out.split()
        _, where = sh(f"grep -rl -F -- {q} {HOME} 2>/dev/null | grep -v -e /.local/ -e studio-bed.env")
        check("3. with ZDOTDIR set, the PATH line is in $ZDOTDIR/.zshrc", lines[:1] == ["1"], f"{out.strip()}; the line is in: {where.strip() or 'no file'}")
        check("3. and not in ~/.zshrc", lines[1:2] in (["none"], ["0"]), out)
        code, out = sh("zsh -l -i -c 'command -v pw' 2>/dev/null </dev/null", user=RUNNER)
        check("3. a new zsh finds pw", f"{HOME}/.local/bin/pw" in out, out[-200:])
        return
    before = home_files()
    line = {"tcsh": "set path = (", "ksh": "PATH="}[VARIANT]
    code, o = offer(install=True)
    p = o.get("path") or {}
    pl = json.dumps(p)
    folder = pl.replace("'", "").replace('\\"', "").replace("$HOME", HOME).replace("~", HOME)
    check(f"3. the offer gives the line to add for {VARIANT}, with the folder", line in pl and f"{HOME}/.local/bin" in folder, pl[:300])
    files = {"tcsh": ("~/.tcshrc", "~/.cshrc"), "ksh": ("",)}[VARIANT]
    check(f"3. the line is to be copied, into {' or '.join(f or 'no file named' for f in files)}", p.get("file", "") in files and p.get("copy") is True, pl[:300])
    walk("install-path-note", line=line, folder=f"{HOME}/.local/bin")
    _, js, _ = api("GET", R["install"])
    done = check("3. piko installs", isinstance(js, dict) and js.get("phase") == "done", js)
    after = home_files()
    check(f"3. for {VARIANT}, no file of the home is made or changed (no ~/.zshrc, no line anywhere)", done and after == before,
          {k: (before.get(k), after.get(k)) for k in set(before) | set(after) if before.get(k) != after.get(k)})


def case_ticks():
    """4. No tick for what did not happen: a PATH line that could not be
    written, and another program called piko in the folder, are said."""
    mode(PW_NEXT)
    if VARIANT == "pathfail":
        code, o = offer(install=True)
        p = o.get("path") or {}
        walk("install-note", note=r"add this line to ~/\.config/fish/config\.fish", pathdone="no")
        _, js, text = api("GET", R["install"])
        noted = any(n.get("phase") == "path" for n in (js or {}).get("notes") or [])
        check("4. conf.d that cannot be written is said: the line to copy in the offer, or a note", p.get("copy") is True or noted, f"{json.dumps(p)[:200]} {text[:200]}")
        _, out = sh(f"ls -A {HOME}/.config/fish/conf.d; test -e {HOME}/.config/fish/config.fish && echo config.fish made || true")
        check("4. nothing is written in fish's folder", out.strip() == "", out)
        return
    before = digests([f"{HOME}/.local/bin/piko"])
    walk("install-note", note=r"\.local/bin/piko|another program|called piko", pathdone="any")
    _, js, text = api("GET", R["install"])
    check("4. the install's progress names the other piko in the folder", re.search(r"\.local/bin/piko|piko", json.dumps({k: v for k, v in (js or {}).items() if k != "phase"})), text[:300])
    check("4. the other piko is as it was", digests([f"{HOME}/.local/bin/piko"]) == before, before)


def case_new_release():
    """5. A release made while the dialog is open: Install reads the manifest
    again and installs the newer one, and says so."""
    mode(PW_NEXT)
    walk("install-newer", **{"from": PW_NEXT[1:], "to": PW_AFTER[1:]})
    _, out = sh(f"{HOME}/.local/bin/pw --version", user=RUNNER)
    check(f"5. the newer release, {PW_AFTER}, is what was put in place", PW_AFTER in out, out)
    _, js, text = api("GET", R["install"])
    check(f"5. the install's progress names {PW_AFTER}", PW_AFTER[1:] in text, text[:300])


def case_too_old():
    """6. A platform that serves a pw older than the Studio takes: refused
    before the download, naming both versions."""
    mode(PW_OLD)
    code, o = offer(install=True)
    vs = re.findall(r"v?\d+\.\d+\.\d+", str(o.get("reason")))
    check(f"6. the offer says {PW_OLD} is older than the Studio takes, naming the oldest", PW_OLD[1:] in str(o.get("reason")) and len(set(v.lstrip("v") for v in vs)) >= 2, o.get("reason"))
    code, js, text = api("POST", R["install"], {"install": True, "addPath": True})
    e = str((js or {}).get("error")) if isinstance(js, dict) else text
    check("6. Install is refused before anything is downloaded (422)", code == 422, f"{code} {text[:200]}")
    check("6. naming both versions", PW_OLD[1:] in e and len(set(v.lstrip("v") for v in re.findall(r"v?\d+\.\d+\.\d+", e))) >= 2, e)
    time.sleep(2)
    check("6. the platform was asked for no file", file_gets(platform_log()) == [], file_gets(platform_log())[:2])
    bin_empty("6")


def case_stall():
    """7. A download that stalls ends by itself, and Cancel works while it
    runs."""
    mode(f"{PW_BASE} stall")
    t0 = time.time()
    code, js, text = api("POST", R["install"], {"install": True, "addPath": True})
    seen, last = follow(limit=240)
    took = time.time() - t0
    check("7. a download that sends nothing more ends by itself, within about 60 s of the last byte", last.get("phase") == "failed" and took < 120, f"{took:.0f} s {last}")
    check("7. in one sentence", one_sentence(last)[0], last)
    no_leftovers("7. a stalled download", "new")
    code, js, text = api("POST", R["stop"])
    check("7. Stop with nothing downloading answers 409", code == 409, f"{code} {text[:200]}")
    mode(f"{PW_BASE} slow")
    api("POST", R["install"], {"install": True, "addPath": True})
    for _ in range(40):
        _, js, _ = api("GET", R["install"])
        if isinstance(js, dict) and js.get("phase") == "download":
            break
        time.sleep(0.25)
    code, js, text = api("POST", R["stop"])
    check("7. Stop while it downloads is taken (202)", code == 202, f"{code} {text[:200]}")
    seen, last = follow(limit=30)
    check("7. and the install ends, saying nothing was left", last.get("phase") == "failed" and last.get("clean") is True, last)
    no_leftovers("7. a download stopped by its route", "new")
    walk("cancel-slow")
    _, js, _ = api("GET", R["install"])
    check("7. after Cancel no install runs", isinstance(js, dict) and js.get("phase") in ("failed", "idle"), js)
    no_leftovers("7. a cancelled download", "new")


# A key made up for the run, in the form the platform gives (pwt_, its
# host in base64url, a dot, a secret): pw signs in with it, and the bed's
# platform answers it as the account's (platform.py, SIGNIN_FILE).
SIGNIN_KEY = "pwt_" + base64.urlsafe_b64encode(b"platform.bed:8443").decode().rstrip("=") + ".bed" + "0" * 24


def case_signed_endpoint_after():
    """297: signed in with ACTIVATE, piko installed, and an endpoint added
    after it. Settings, piko gives it to piko with one button, which makes
    the request the install dialog makes and leaves what answers chats as
    it is; a turn on ACTIVATE's model before, one on the endpoint's after."""
    piko_on_here()
    watch = CmdlineWatch()
    code, seen, last = install(use_endpoint=False)
    check("piko is installed with no endpoint", last.get("phase") == "done", (seen, last))
    code, out = sh(f"printf '%s\\n' {shlex.quote(SIGNIN_KEY)} | PW_PLATFORM_HOST=platform.bed:8443 {HOME}/.local/bin/pw auth --with-api-key", user=RUNNER)
    check("pw is signed in to the bed's platform with the run's made-up key", code == 0 and "Authenticated as" in out, out[-300:], "main")
    code, o = offer(refresh=True)
    check("the offer is ready, with ACTIVATE through pw's sign-in", o.get("state") == "ready" and o.get("signIn") == "pw", o)
    code, js, text = api("GET", "/api/chat/models?refresh=1")
    check("ACTIVATE's model is in the chat's list (bed:bed/bed-activate)", code == 200 and "bed:bed/bed-activate" in text, text[:300], "main")

    def completions(log):
        _, out = sh(f"grep -c chat/completions {log} || true")
        return int(out.strip() or 0)

    out = chat(TASK, "bed:bed/bed-activate")
    _, notes = sh(f"cat {HOME}/library/notes.txt")
    check("a piko turn on ACTIVATE's model edits notes.txt", "NEWWORD" in notes and "Done. notes.txt said" in out, out[-300:])
    check("and its answers came from the platform", completions("/run/bed/platform.log") > 0, "", "main")
    sh(f"printf 'first line OLDWORD here\\nsecond line\\n' > {HOME}/library/notes.txt", user=RUNNER)

    seed_endpoint()
    code, js, _ = api("GET", R["endpoints"])
    studio = (js or {}).get("studio") or {}
    check("the endpoint added after is the Studio's, which piko can take", studio.get("host") == "models.bed:8101" and studio.get("carries") is True and not studio.get("handed"), studio)
    engine = lambda: {k: v for k, v in (api("GET", "/api/chat/engine")[1] or {}).items() if k in ("setting", "current", "model", "lastModel")}
    before, at_platform = engine(), completions("/run/bed/platform.log")
    walk("give-endpoint")
    def writes(name):
        f = os.path.join(RUN, name)
        return [l.split(" ")[0] + " " + urllib.parse.urlparse(l.split(" ", 1)[1].strip()).path for l in open(f)] if os.path.exists(f) else []
    check("Give it to piko made one request of piko's, the install dialog's (POST /api/piko/install)", writes("walk-piko-writes.txt") == ["POST " + R["install"]], writes("walk-piko-writes.txt"))
    changed = [w for w in writes("walk-writes.txt") if re.search(r" /api/(chat/engine|chat/conversations|settings|me/)", w)]
    check("and none to what answers chats, a chat or a setting", changed == [], changed)
    _, js, _ = api("GET", R["install"])
    check("which ran to its end", (js or {}).get("phase") == "done", js)
    after = engine()
    check("what answers chats is as it was (GET /api/chat/engine)", after == before, f"{before} then {after}")
    endpoint_in_piko()
    code, js, text = api("GET", R["models"])
    check("piko's models now hold the endpoint's (bed-coder)", "bed-coder" in text, text[:300])

    walk("chat-endpoint")
    _, notes = sh(f"cat {HOME}/library/notes.txt")
    check("the piko turn on the endpoint's model edited notes.txt", "NEWWORD" in notes, notes)
    check("and the platform answered none of it", completions("/run/bed/platform.log") == at_platform, "")
    token_nowhere(watch)

CASES = {
    "install-endpoint": case_install_endpoint, "install-no-endpoint": case_install_no_endpoint, "install-settings": case_install_settings,
    "pw-there": case_pw_there, "update-remove": case_update_remove, "endpoints": case_endpoints,
    "shared": case_shared, "offer-off": case_offer_off, "broken-platform": case_broken, "release-key": case_release_key, "looks": case_looks,
    "other-site": case_other_site, "login-files": case_login_files, "other-shell": case_other_shell, "ticks": case_ticks,
    "new-release": case_new_release, "too-old": case_too_old, "stall": case_stall,
    "signed-endpoint-after": case_signed_endpoint_after,
}

if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] == "setup":
        # The case's setup script and extra environment, before the container starts.
        v, u = sys.argv[2], sys.argv[3]
        if v in SETUPS14:
            cmd, envline = SETUPS14[v]
            open(os.path.join(RUN, "case-setup.sh"), "w").write("#!/bin/sh\nset -e\n" + cmd.format(u=u) + "\n")
            os.chmod(os.path.join(RUN, "case-setup.sh"), 0o755)
            if envline:
                open(os.path.join(RUN, "extra.env"), "a").write(envline.format(u=u) + "\n")
        if v in SETUPS:
            _, _, cmd, envline = SETUPS[v]
            open(os.path.join(RUN, "case-setup.sh"), "w").write("#!/bin/sh\nset -e\n" + cmd.format(u=u) + "\n")
            os.chmod(os.path.join(RUN, "case-setup.sh"), 0o755)
            if envline:
                open(os.path.join(RUN, "extra.env"), "a").write(envline.format(u=u) + "\n")
        extra = {"7a": "AI_ENABLED=0", "7b": "STUDIO_PIKO_OFFER=off"}.get(v)
        if os.environ.get("CASE") == "signed-endpoint-after":
            # The bed's platform answers this key as pat's (platform.py).
            open(os.path.join(RUN, "activate-signin"), "w").write(f"{SIGNIN_KEY} {u}\n")
        if os.environ.get("CASE") == "release-key":
            # Every name a key might be given by, all of them the run's.
            k = open(os.path.join(RUN, "trust.b64")).read().strip()
            extra = "\n".join(f"{n}={k}" for n in ("STUDIO_PIKO_TRUST_KEY", "STUDIO_PIKO_SIGNING_KEY", "PIKO_TRUST_KEY", "PW_SOFTWARE_SIGNING_PUBLIC_KEY", "STUDIO_PIKO_RELEASE_KEY"))
        if extra:
            open(os.path.join(RUN, "extra.env"), "a").write(extra + "\n")
        sys.exit(0)
    try:
        # A Studio whose setup is done, so that the pages are the Studio's
        # and not the setup's first step.
        if CASE != "shared":
            api("POST", "/api/setup/complete", {})
        code, js, text = api("GET", "/api/setup/status", who=RUNNER if CASE == "shared" else None)
        check("setup is done, so the pages are the Studio's", code == 200 and isinstance(js, dict) and not js.get("firstRun"), f"{code} {text[:200]}", "main")
        CASES[CASE]()
    except Exception as e:  # noqa: BLE001
        import traceback
        traceback.print_exc()
        check("the case ran to its end", False, repr(e), "main")
    for line in open(RESULTS):
        r = json.loads(line)
        if r["where"] == f"{WHERE} page":
            counts[r["kind"]][0 if r["ok"] else 1] += 1
    n, m = counts["new"], counts["main"]
    print(f"== {WHERE}: new {n[0]} passed, {n[1]} failed; main {m[0]} passed, {m[1]} failed", flush=True)
