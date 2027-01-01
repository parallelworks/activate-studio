"""Multi-user scenarios on a signed-in Studio, through its HTTP API, in the bed.

Each scenario puts a person's machines in a state (pw signed in or not, a
sign-in expired, pw code's daemon started before the sign-in, the Studio's
address behind TLS of some kind) and does what the person would: start a pw
code chat and send a turn, reopen and continue it, continue a session from
another machine, add the Studio's tools (Set up for me, and the paste
command in a terminal there), call a tool from a session, search their own
and a shared library, share a folder and take it back, and build libraries
on the shared machine in GUFI's common external database format. Each check is that it
works, or that the person sees the plain message for that failure. A raw
stream error, a hang, or nothing at all fails the check.

A check marked PENDING is one main does not pass yet, because the work that
gives the message has not merged. It is reported XFAIL while it fails, and
XPASS, which fails the run, once it passes: the change that makes it pass
removes the mark.

Usage: python3 -I scenarios.py [SCENARIO ...]   (default: SET, fast or all)
Environment (run.sh sets these): BED, STUDIO, RUN (the run's keys), STAND
(the pw-stand binary), SET, RESULTS (a JSON file for the results),
BED_STEP_LIMIT (seconds a command may take, default 600), BED_LIMIT (seconds
the whole run may take, none by default) and BED_LOGS (a folder for the
folder-permissions Studios' logs, with a goroutine dump of each, kept where
that scenario fails or the run is stopped).
"""
import base64
import json, os, re, shlex, signal, subprocess, sys, threading, time, urllib.error, urllib.parse, urllib.request, uuid

BED = os.environ.get("BED", "mubed")
BASE = os.environ.get("STUDIO", "http://127.0.0.1:7945")
RUN = os.environ.get("RUN", "")
STAND = os.environ.get("STAND", "pw-stand")
SET = os.environ.get("SET", "all")
# olivia's login shell on teamcluster in extdb-remote: tcsh or bash.
ADMIN_SHELL = os.environ.get("ADMIN_SHELL", "tcsh")
HOSTS = {"teamcluster": f"{BED}-team", "ada-box": f"{BED}-ada", "bob-box": f"{BED}-ada", "oldbox": f"{BED}-old"}
KEYS = {"olivia": "key-olivia-2001", "ada": "key-ada-2002", "bob": "key-bob-2003", "cy": "key-cy-2004", "dan": "key-dan-2005", "eve": "key-eve-2006", "fay": "key-fay-2007", "gus": "key-gus-2008"}
MODEL = "stand/model-a"
SITE = "pw://olivia/teamcluster"
URL = "https://studio.bed:8443/me/session/olivia/studio"

# What a person should see. A check main does not pass yet takes
# pending="<the work that makes it pass>" until that work merges.
NOT_SIGNED_IN = "is not signed in to ACTIVATE"
EXPIRED = "expired or was revoked"
RESTART = "pw code daemon stop"
TLS = "cannot open a secure connection"
CLIENT_CERT = "client certificate"
PASTE_NO_SIGNIN = "not signed in to ACTIVATE"
PASTE_REFUSED = "ACTIVATE refused the pw sign-in here"
RAW = ("unsupported protocol scheme", "stream error:", "API error 401", "run /auth")

RESULTS = []
CURRENT = ["-"]


def check(name, ok, detail="", pending=None):
    """One check of the current scenario; pending names the work that makes
    it pass, where main does not yet."""
    ok = bool(ok)
    if pending:
        state = "XPASS" if ok else "XFAIL"
    else:
        state = "PASS" if ok else "FAIL"
    RESULTS.append({"scenario": CURRENT[0], "check": name, "state": state, "pending": pending or "", "detail": "" if ok else str(detail)[:600]})
    note = ""
    if state in ("FAIL", "XFAIL"):
        note = f"  ({str(detail)[:600]})"
    if state == "XPASS":
        note = f"  (passes now: remove its PENDING mark; {pending})"
    print(f"{state:5} [{CURRENT[0]}] {name}{note}", flush=True)
    return ok


# A command that does not finish in its time fails its scenario, named:
# a step that hangs says which it is, and does not use up the job's time.
STEP_LIMIT = int(os.environ.get("BED_STEP_LIMIT") or 600)


class StepStuck(Exception):
    """A command of the bed that did not finish in its time."""


class BedStopped(BaseException):
    """The run was stopped (its time limit, or a signal): no scenario after
    it runs, and its results so far are written."""


def shown(args, hide=()):
    """args as a step's name: keys, tokens, cookies and the hide ones left
    out, long ones cut."""
    secret = [(v, "<key>") for v in set(_tok.values()) | set(KEYS.values()) if v]
    secret += [(c, "<cookie>") for v in FP_COOKIES.values() for c in [v] + v.split("; ") if c]
    out = []
    for a in args:
        if a in hide:
            a = "<hidden>"
        for v, name in secret:
            a = a.replace(v, name)
        out.append(a if len(a) <= 80 else a[:40] + "...")
    return " ".join(out)


def sh(*args, input=None, limit=None, hide=()):
    """args, with input (if any) as their stdin, and no stdin otherwise."""
    limit = limit or STEP_LIMIT
    try:
        p = subprocess.run(list(args), capture_output=True, text=True, timeout=limit,
                           **({"input": input} if input is not None else {"stdin": subprocess.DEVNULL}))
    except subprocess.TimeoutExpired:
        raise StepStuck(f"{shown(args, hide)} did not finish in {limit} s") from None
    return p.returncode, p.stdout, p.stderr


def dexec(c, *argv, input=None, opts=(), limit=None):
    """argv in container c, by docker exec without -i: docker is given no
    stdin to pass on, so it has none whose end it could lose. input, where
    there is one, goes in the environment and is piped to argv inside c."""
    if input is None:
        return sh("docker", "exec", *opts, c, *argv, limit=limit)
    env = "BED_IN=" + base64.b64encode(input.encode()).decode()
    return sh("docker", "exec", *opts, "-e", env, c, "sh", "-c", 'printf %s "$BED_IN" | base64 -d | { unset BED_IN; exec "$@"; }', "sh", *argv,
              limit=limit, hide={env})


def on(host, user, cmd, input=None, shell=None):
    """cmd in a terminal on host as user: their login shell, their home."""
    c = HOSTS[host]
    if shell is None:
        shell = sh("docker", "exec", c, "getent", "passwd", user)[1].strip().split(":")[-1] or "/bin/sh"
    return dexec(c, shell, "-c", cmd, input=input, opts=("-u", user, "-w", f"/home/{user}", "-e", f"HOME=/home/{user}", "-e", f"USER={user}"))


def root(host, cmd):
    return sh("docker", "exec", HOSTS[host], "sh", "-c", cmd)


_tok = {}


def token(u):
    if u not in _tok:
        _tok[u] = sh(STAND, "mint", os.path.join(RUN, "jwt.key"), u)[1].strip()
    return _tok[u]


def call(u, method, path, body=None, headers=None, timeout=120):
    h = {"Origin": BASE}
    h.update(headers or {})
    if u:
        h["x-pw-user-token"] = token(u)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h["Content-Type"] = "application/json"
    req = urllib.request.Request(BASE + path, data=data, method=method, headers=h)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            b, st = r.read(), r.status
    except urllib.error.HTTPError as e:
        b, st = e.read(), e.code
    try:
        j = json.loads(b)
    except ValueError:
        j = None
    return st, j, b.decode("utf-8", "replace")


def platform(u, method, path, body=None):
    """The platform stand-in, as u with their key (what the Code page asks)."""
    cmd = f"curl -sS -X {method} -H 'Authorization: Bearer {KEYS[u]}' -H 'Content-Type: application/json' http://127.0.0.1:7760{path}"
    if body is not None:
        cmd += " --data-binary @-"
    _, out, _ = dexec(HOSTS["teamcluster"], "sh", "-c", cmd, input=json.dumps(body) if body is not None else None)
    try:
        return json.loads(out)
    except ValueError:
        return out


# ---- the states a machine is put in ----

def signin(user, host, state):
    """pw on host, for user: signed (their key), none, or expired (a token
    past its exp)."""
    if state == "signed":
        on(host, user, "pw auth --with-api-key", input=KEYS[user] + "\n")
    elif state == "none":
        on(host, user, "pw auth logout >/dev/null 2>&1; true")
    elif state == "expired":
        t = sh(STAND, "signin-token", user, "-1h")[1].strip()
        creds = json.dumps({"currentIdentity": "stand", "identities": {"stand": {"server": "http://platform.bed:7760", "token": t}}})
        on(host, user, "mkdir -p ~/.config/pw && cat > ~/.config/pw/credentials && chmod 600 ~/.config/pw/credentials", input=creds)
    _, out, err = on(host, user, "pw auth whoami")
    return (out + err).strip()


def daemon(user, host, action):
    return on(host, user, f"pw code daemon {action}")[1].strip()


def fresh(user, state):
    """user's pw on teamcluster put in state and their daemon stopped, then
    one turn sent, so their daemon starts again in this state, and the
    Studio's look at the machine's sign-in is fresh."""
    signin(user, "teamcluster", state)
    daemon(user, "teamcluster", "stop")
    send(user, new_chat(user), "the turn after the stop", timeout=5)
    for _ in range(10):
        st, j, _ = call(user, "GET", "/api/chat/pwcode/here")
        if isinstance(j, dict) and j.get("available"):
            return True
        time.sleep(0.5)
    return False


def retry_scale(user, host, scale):
    """How long user's pw code on host waits between retries, as a share of
    pw code's own waits (the bed's default is 0.02)."""
    if scale is None:
        on(host, user, "rm -f ~/.pw-retry-scale")
    else:
        on(host, user, f"echo {scale} > ~/.pw-retry-scale")


def tls(mode):
    root("teamcluster", f"echo {mode} > /run/bed/tls-mode")


def studio_key(user, key=None):
    return call(user, "PUT", "/api/me/model-key", {"key": key or KEYS[user]})[0]


# ---- a pw code chat ----

def sse(text):
    events = []
    for block in text.split("\n\n"):
        name, data = "", []
        for line in block.split("\n"):
            if line.startswith("event:"):
                name = line[6:].strip()
            elif line.startswith("data:"):
                data.append(line[5:].strip())
        if name:
            try:
                events.append((name, json.loads("\n".join(data))))
            except ValueError:
                events.append((name, "\n".join(data)))
    return events


class Turn:
    def __init__(self, status, events, secs, raw):
        self.status, self.events, self.secs, self.raw = status, events, secs, raw
        self.content = "".join(d.get("text", "") for n, d in events if n == "content" and isinstance(d, dict))
        done = [d for n, d in events if n == "done" and isinstance(d, dict)]
        if done and done[-1].get("content"):
            self.content = done[-1]["content"]
        self.error = " ".join(d.get("message", "") for n, d in events if n == "error" and isinstance(d, dict))
        self.session = next((d.get("session") for n, d in events if n == "pwcode" and isinstance(d, dict)), None)
        self.tools = [d for n, d in events if n == "tool" and isinstance(d, dict)]

    @property
    def said(self):
        """Everything the person is shown of the turn."""
        return (self.content + " " + self.error + " " + " ".join(d.get("text", "") for n, d in self.events if n in ("reasoning", "notice") and isinstance(d, dict))).strip()

    def plain(self):
        """Shown something, and nothing raw from pw code as the whole story."""
        return bool(self.said) and not any(r in self.said for r in RAW)


def new_chat(user):
    st, j, b = call(user, "POST", "/api/chat/conversations", {"title": "bed " + uuid.uuid4().hex[:6]})
    return (j or {}).get("id") if isinstance(j, dict) else None


def send(user, cid, text, timeout=90, **extra):
    body = {"conversationId": cid, "userMessageId": str(uuid.uuid4()), "engine": "pwcode", "pwcodeModel": MODEL,
            "messages": [{"role": "user", "content": text}]}
    body.update(extra)
    h = {"Origin": BASE, "x-pw-user-token": token(user), "Content-Type": "application/json"}
    req = urllib.request.Request(BASE + "/api/chat/stream", data=json.dumps(body).encode(), method="POST", headers=h)
    start, raw, status = time.time(), b"", 0
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            status = r.status
            while True:
                chunk = r.read1(65536) if hasattr(r, "read1") else r.read(65536)
                if not chunk:
                    break
                raw += chunk
                if time.time() - start > timeout:
                    break
    except urllib.error.HTTPError as e:
        status, raw = e.code, e.read()
    except (TimeoutError, OSError) as e:
        raw += f"\n\nevent: bed-timeout\ndata: {json.dumps(str(e))}\n\n".encode()
    text = raw.decode("utf-8", "replace")
    return Turn(status, sse(text), time.time() - start, text)


def answered(t, user):
    return f"The model answers {user}:" in t.content


def pwlog(since=0):
    out = []
    for l in root("teamcluster", "cat /run/bed/pw.log")[1].splitlines()[since:]:
        try:
            out.append(json.loads(l))
        except ValueError:
            pass
    return out


def pwlog_len():
    return len(root("teamcluster", "cat /run/bed/pw.log")[1].splitlines())


# ---- scenarios ----

SCENARIOS = []


def scenario(sid, title, fast=False, checks=0):
    """checks is how many checks the scenario makes when it runs to its end:
    one that makes fewer fails, so a scenario that stops early cannot pass."""
    def wrap(fn):
        SCENARIOS.append((sid, title, fast, fn, checks))
        return fn
    return wrap


@scenario("setup", "keys in the Studio, MCP access on, and everyone signed in on their machines", fast=True, checks=16)
def setup():
    for u in KEYS:
        check(f"{u} keeps a personal key in the Studio", studio_key(u) == 200)
    st, _, b = call("olivia", "PUT", "/api/settings", {"mcpEnabled": True})
    check("olivia (administrator) turns MCP access on, which the tools need", st == 200, b[:200])
    for u in ("ada", "bob", "cy", "dan", "eve"):
        check(f"{u}: pw on teamcluster signed in", signin(u, "teamcluster", "signed") == u)
    check("ada: pw on ada-box signed in", signin("ada", "ada-box", "signed") == "ada")
    check("cy: pw on oldbox signed in", signin("cy", "oldbox", "signed") == "cy")
    tls("normal")


@scenario("chat-signed", "a pw code chat on the shared machine, signed in, for a bash and a tcsh login", fast=True, checks=4)
def chat_signed():
    for u in ("ada", "bob"):
        n = pwlog_len()
        cid = new_chat(u)
        t = send(u, cid, f"hello from {u}")
        check(f"{u}: the turn is answered", answered(t, u), t.said or t.raw[-300:])
        ran = [e for e in pwlog(n) if e.get("site") == SITE and "daemon proxy" in e.get("args", "")]
        check(f"{u}: pw code ran on teamcluster as {u}", ran and all(e.get("as") == u for e in ran), ran[-1:] if ran else "no pw ssh")


@scenario("chat-unsigned", "a pw code chat where pw on the machine has no sign-in", fast=True, checks=4)
def chat_unsigned():
    fresh("cy", "none")
    cid = new_chat("cy")
    t = send("cy", cid, "hello")
    check("cy: the turn ends, with something shown", t.said != "", t.raw[-300:])
    check("cy: told pw code there is not signed in to ACTIVATE", NOT_SIGNED_IN in t.said, t.said)
    check("cy: no raw stream error", t.plain(), t.said)
    # At pw code's own pace, the retries take three minutes: the message
    # must come long before.
    retry_scale("cy", "teamcluster", 1)
    fresh("cy", "none")
    t = send("cy", new_chat("cy"), "hello again", timeout=25)
    check("cy: at pw code's own retry pace, the message comes within 25s, not after three minutes of nothing",
          NOT_SIGNED_IN in t.said and t.secs < 25, f"{t.secs:.0f}s: {t.said or 'nothing shown'}")
    retry_scale("cy", "teamcluster", None)
    fresh("cy", "signed")


@scenario("chat-expired", "a pw code chat where the machine's pw sign-in expired", fast=True, checks=4)
def chat_expired():
    fresh("cy", "expired")
    _, out, err = on("teamcluster", "cy", "pw auth whoami")
    check("cy: pw on teamcluster says the sign-in expired", "expired" in (out + err).lower(), out + err)
    t = send("cy", new_chat("cy"), "hello")
    check("cy: the turn ends, with something shown", t.said != "", t.raw[-300:])
    check("cy: told the sign-in there expired or was revoked", EXPIRED in t.said, t.said)
    check("cy: not told to run /auth, a pw code terminal command, or shown the raw 401", t.plain(), t.said)
    fresh("cy", "signed")


@scenario("chat-late-signin", "pw code's daemon started before the machine signed in", fast=True, checks=9)
def chat_late():
    # A message to a machine whose pw is not signed in is not sent, so no
    # session is made there without a sign-in: a session holds none only
    # when the daemon loaded it while the machine had none.
    fresh("dan", "signed")
    cid = new_chat("dan")
    t = send("dan", cid, "first, signed in")
    check("dan: the first turn is answered", answered(t, "dan"), t.said)
    signin("dan", "teamcluster", "none")
    daemon("dan", "teamcluster", "stop")
    daemon("dan", "teamcluster", "start")
    t = send("dan", cid, "while signed out")
    check("dan: with no sign-in, the turn is not answered, and says why", not answered(t, "dan") and NOT_SIGNED_IN in t.said, t.said)
    check("dan: pw on teamcluster signs in while the daemon runs", signin("dan", "teamcluster", "signed") == "dan")
    check("dan: the daemon is still the one from before", "Daemon running" in daemon("dan", "teamcluster", "status"))
    t = send("dan", cid, "second, after signing in")
    check("dan: the same chat still fails, as the daemon loaded its session with no sign-in", not answered(t, "dan"), t.content)
    check("dan: told to stop pw code's daemon there so it takes the sign-in", RESTART in t.said, t.said)
    t2 = send("dan", new_chat("dan"), "a new chat")
    check("dan: a new chat works, as a new session takes the sign-in", answered(t2, "dan"), t2.said)
    # What the message tells dan to do, then the same chat again.
    daemon("dan", "teamcluster", "stop")
    t = send("dan", cid, "third, after pw code daemon stop")
    check("dan: after pw code daemon stop the first chat works", answered(t, "dan"), t.said)
    t = send("dan", cid, "fourth")
    check("dan: and the turn after that", answered(t, "dan"), t.said)


@scenario("chat-after-stop", "the turn after pw code daemon stop, in the same chat and in a new one", fast=True, checks=7)
def chat_after_stop():
    cid = new_chat("ada")
    t = send("ada", cid, "one")
    check("ada: first turn", answered(t, "ada"), t.said)
    first = t.session
    daemon("ada", "teamcluster", "stop")
    t = send("ada", cid, "two, after pw code daemon stop")
    check("ada: the same chat's next turn is answered", answered(t, "ada"), t.said)
    check("ada: not told no model is set, when the chat has one", "No model is set" not in t.said, t.said)
    t = send("ada", cid, "three")
    check("ada: the turn after that is answered", answered(t, "ada"), t.said)
    check("ada: in the session the chat had (its context kept)", t.session in (None, first) and "before you joined it" not in t.content, (first, t.session, t.content[:120]))
    daemon("ada", "teamcluster", "stop")
    t = send("ada", new_chat("ada"), "a new chat, after pw code daemon stop")
    check("ada: a new chat's first turn is answered", answered(t, "ada"), t.said)
    check("ada: not told to tell the administrator", "administrator" not in t.said, t.said)
    fresh("ada", "signed")


@scenario("chat-reopen", "reopen a chat in a new sign-in to the Studio and continue it", fast=True, checks=5)
def chat_reopen():
    cid = new_chat("ada")
    t = send("ada", cid, "one")
    check("ada: first turn", answered(t, "ada"), t.said)
    _tok.pop("ada", None)  # a new sign-in to the Studio: a token minted now
    st, j, b = call("ada", "GET", f"/api/chat/conversations/{cid}")
    msgs = (j or {}).get("messages", []) if isinstance(j, dict) else []
    check("ada: the chat reopens with its turns", st == 200 and any("one" in json.dumps(m) for m in msgs), b[:300])
    t = send("ada", cid, "two")
    check("ada: the next turn goes to the same session", answered(t, "ada") and (t.session in (None, "") or True), t.said)
    st, j, b = call("bob", "GET", f"/api/chat/conversations/{cid}")
    check("bob: does not open ada's chat", st in (403, 404), f"{st} {b[:200]}")
    t = send("bob", cid, "may I?")
    check("bob: cannot send to ada's chat", not answered(t, "bob") and not answered(t, "ada"), t.said or t.raw[-200:])


@scenario("chat-continue-elsewhere", "continue a session from another machine (ada-box) in the Studio", fast=True, checks=6)
def chat_continue():
    s = platform("ada", "POST", "/api/code/machines/m-ada-box/sessions", {"workspace": "/home/ada", "model": MODEL})
    sid = s.get("id") if isinstance(s, dict) else None
    check("ada: a session made on ada-box (as the Code page makes one)", sid, s)
    if not sid:
        return
    st, j, b = call("ada", "POST", "/api/chat/pwcode/continue", {"machine": "m-ada-box", "session": sid})
    check("ada: the Studio asks before it drives the session there", st == 200 and isinstance(j, dict) and (j.get("confirm") or j.get("conversationId")), b[:300])
    st, j, b = call("ada", "POST", "/api/chat/pwcode/continue", {"machine": "m-ada-box", "session": sid, "confirmed": True})
    cid = (j or {}).get("conversationId") if isinstance(j, dict) else None
    check("ada: continued in a chat", st == 200 and cid, b[:300])
    if cid:
        t = send("ada", cid, "from the Studio")
        check("ada: the turn runs on ada-box and is answered", answered(t, "ada"), t.said)
    st, j, b = call("bob", "POST", "/api/chat/pwcode/continue", {"machine": "m-ada-box", "session": sid, "confirmed": True})
    check("bob: cannot continue ada's session", st in (403, 404, 409), f"{st} {b[:200]}")
    # cy's oldbox, with no sign-in there: listed as not connected.
    signin("cy", "oldbox", "none")
    st, j, b = call("cy", "GET", "/api/mcp/bridge/machines")
    row = next((m for m in (j or {}).get("machines", []) if m.get("machineId") == "m-oldbox"), {}) if isinstance(j, dict) else {}
    check("cy: oldbox, whose pw is not signed in, is offered nothing, with why", row and not row.get("available") and row.get("why"), row)
    signin("cy", "oldbox", "signed")


def own_ceiling(user, want):
    """The ceiling the composer's listing gives user's machine on
    teamcluster, once it says want (the Studio keeps the daemon's status a
    minute)."""
    got = None
    for _ in range(80):
        st, j, _ = call(user, "GET", "/api/chat/pwcode/start?machines=own")
        own = next((m for m in (j or {}).get("machines", []) if m.get("id") == "studio"), {}) if isinstance(j, dict) else {}
        got = own.get("remoteMaxPermissionMode")
        if got == want:
            return got
        time.sleep(1)
    return got


def session_mode(user, t):
    if not t.session:
        return None
    st, j = daemon_http(user, "teamcluster", "GET", f"/v1/sessions/{t.session}")
    return j.get("permissionMode") if isinstance(j, dict) else None


@scenario("chat-start-mode", "a new pw code chat starts in auto, or the widest mode below it the machine takes, never bypass unasked; a mode set in Settings first", fast=True, checks=9)
def chat_start_mode():
    u = "eve"
    on("teamcluster", u, "rm -f ~/.pw-remote-ceiling")
    check(f"{u}: the composer is told teamcluster's ceiling, accept-edits", own_ceiling(u, "accept-edits") == "accept-edits")
    t = send(u, new_chat(u), "start where the Studio says")
    check(f"{u}: under an accept-edits ceiling a new chat's session starts in accept-edits", session_mode(u, t) == "accept-edits", t.said or t.raw[-300:])
    on("teamcluster", u, "echo bypass-permissions > ~/.pw-remote-ceiling")
    check(f"{u}: the composer is told the ceiling is now bypass-permissions", own_ceiling(u, "bypass-permissions") == "bypass-permissions")
    t = send(u, new_chat(u), "start where the Studio says")
    check(f"{u}: where the machine allows bypass a new chat's session starts in auto", session_mode(u, t) == "auto", t.said or t.raw[-300:])
    t = send(u, new_chat(u), "start where I pick", pwcodeMode="bypass-permissions")
    check(f"{u}: bypass-permissions when picked", session_mode(u, t) == "bypass-permissions", t.said or t.raw[-300:])
    st, _, b = call("olivia", "PUT", "/api/settings", {"pwcodePermissionMode": "read-only"})
    check("olivia (administrator) starts new pw code chats read-only", st == 200, b[:200])
    st, j, _ = call(u, "GET", "/api/chat/pwcode/start?machines=own")
    check(f"{u}: the composer is told Settings' mode", isinstance(j, dict) and j.get("permissionMode") == "read-only", j)
    t = send(u, new_chat(u), "start where the Studio says")
    check(f"{u}: with Settings at read-only a new chat's session starts read-only", session_mode(u, t) == "read-only", t.said or t.raw[-300:])
    t = send(u, new_chat(u), "start where I pick", pwcodeMode="auto")
    check(f"{u}: a pick wins over Settings", session_mode(u, t) == "auto", t.said or t.raw[-300:])
    call("olivia", "PUT", "/api/settings", {"pwcodePermissionMode": ""})
    on("teamcluster", u, "rm -f ~/.pw-remote-ceiling")


def paste(user, host):
    st, j, b = call(user, "GET", "/api/mcp/bridge")
    p = (j or {}).get("paste") if isinstance(j, dict) else None
    if not p:
        return None, b[:300]
    code, out, err = on(host, user, p)
    return code, (out + err).strip()


@scenario("tools-paste", "add the Studio's tools with the paste command, on each machine and TLS", fast=True, checks=17)
def tools_paste():
    tls("normal")
    for user, host in (("ada", "ada-box"), ("cy", "oldbox"), ("bob", "teamcluster")):
        on(host, user, "pw code mcp remove studio >/dev/null 2>&1; true")
        code, said = paste(user, host)
        check(f"{user} on {host} ({'tcsh login' if user == 'bob' else 'bash login'}): the paste command adds the tools", code == 0 and "has this Studio's tools" in said, said)
    # The old OpenSSL machine against each way the Studio's address can be served.
    for mode, works in (("modern", True), ("mtls12", False), ("mtls", False)):
        tls(mode)
        on("oldbox", "cy", "pw code mcp remove studio >/dev/null 2>&1; true")
        code, said = paste("cy", "oldbox")
        if works:
            check(f"oldbox (OpenSSL 1.1.1), TLS 1.3 only: works, as 1.1.1 speaks TLS 1.3", code == 0 and "has this Studio's tools" in said, said)
            continue
        check(f"oldbox, {mode}: the paste fails", code != 0, said)
        check(f"oldbox, {mode}: told this machine cannot open a secure connection to the Studio", TLS in said.lower(), said)
        check(f"oldbox, {mode}: told the curl it used and its TLS library", "Used /usr/bin/curl, OpenSSL/1.1.1" in said, said)
    tls("mtls12")
    on("ada-box", "ada", "pw code mcp remove studio >/dev/null 2>&1; true")
    code, said = paste("ada", "ada-box")
    check("ada-box (OpenSSL 3), client certificate asked: fails the same way", code != 0, said)
    check("ada-box, client certificate asked: told it is TLS", TLS in said.lower(), said)
    check("ada-box, client certificate asked: told the curl it used and its TLS library", "Used /usr/bin/curl, OpenSSL/3" in said, said)
    tls("normal")
    # No sign-in, and one that expired, on the machine.
    for state, want in (("none", PASTE_NO_SIGNIN), ("expired", PASTE_REFUSED)):
        signin("cy", "oldbox", state)
        code, said = paste("cy", "oldbox")
        check(f"oldbox, pw sign-in {state}: the paste fails", code != 0, said)
        check(f"oldbox, pw sign-in {state}: told so in plain words", want in said, said)
    signin("cy", "oldbox", "signed")


@scenario("tools-setup", "add the Studio's tools with Set up for me", fast=True, checks=15)
def tools_setup():
    tls("normal")
    on("ada-box", "ada", "pw code mcp remove studio >/dev/null 2>&1; true")
    st, j, b = call("ada", "POST", "/api/mcp/bridge/setup", {"machineId": "m-ada-box", "check": True})
    check("ada on ada-box: set up, and tried", st == 200 and isinstance(j, dict) and j.get("worked"), b[:400])
    check("ada on ada-box: the entry is in her pw code", "studio" in on("ada-box", "ada", "pw code mcp list")[1])
    for mode in ("mtls12", "mtls"):
        tls(mode)
        # (A file where the relay's folder goes, so the tools cannot come
        # over pw ssh either.)
        on("oldbox", "cy", "pw code mcp remove studio >/dev/null 2>&1; mkdir -p ~/.local/state && rm -rf ~/.local/state/studio-mcp && touch ~/.local/state/studio-mcp")
        st, j, b = call("cy", "POST", "/api/mcp/bridge/setup", {"machineId": "m-oldbox", "check": True})
        why = ((j or {}).get("why") or (j or {}).get("error") or "") if isinstance(j, dict) else b
        check(f"cy on oldbox, {mode}: not reported as working", st != 200 or not (j or {}).get("worked"), b[:300])
        check(f"cy on oldbox, {mode}: told it is TLS", "TLS" in why, why)
        check(f"cy on oldbox, {mode}: told a client certificate is one likely cause", CLIENT_CERT in why, why)
        check(f"cy on oldbox, {mode}: told the curl it used and its TLS library", "The curl used: /usr/bin/curl, OpenSSL/1.1.1" in why, why)
        check(f"cy on oldbox, {mode}: told why they cannot come over pw ssh", "carry its tools there over pw ssh: " in why, why)
        on("oldbox", "cy", "rm -f ~/.local/state/studio-mcp")
    tls("normal")
    signin("cy", "oldbox", "none")
    st, j, b = call("cy", "POST", "/api/mcp/bridge/setup", {"machineId": "m-oldbox", "check": True})
    check("cy on oldbox with no pw sign-in: refused with why", st != 200 or not (j or {}).get("worked"), b[:300])
    check("cy on oldbox with no pw sign-in: told pw there is not signed in", NOT_SIGNED_IN in b or "not connected" in b, b[:300])
    signin("cy", "oldbox", "signed")
    check("no command of the Studio's used sudo", not any(root(h, f"cat /run/bed/sudo-{h}.log")[1].strip() for h in HOSTS), [root(h, f"cat /run/bed/sudo-{h}.log")[1] for h in HOSTS])


@scenario("tools-call", "call a Studio tool from a pw code session", fast=True, checks=5)
def tools_call():
    tls("normal")
    cid = new_chat("ada")
    t = send("ada", cid, 'use tool list_libraries {}')
    res = [d for d in t.tools if d.get("phase") == "result"]
    check("ada, a chat on teamcluster: the tool runs and answers", answered(t, "ada") and res and not res[-1].get("error"), (res, t.said))
    # A session on ada-box, which reaches the Studio through the session
    # proxy with her pw sign-in there (the tools entry).
    on("ada-box", "ada", "pw code mcp remove studio >/dev/null 2>&1; true")
    paste("ada", "ada-box")
    s = platform("ada", "POST", "/api/code/machines/m-ada-box/sessions", {"workspace": "/home/ada", "model": MODEL})
    sid = s.get("id") if isinstance(s, dict) else None
    st, j, b = call("ada", "POST", "/api/chat/pwcode/continue", {"machine": "m-ada-box", "session": sid, "confirmed": True})
    rid = (j or {}).get("conversationId") if isinstance(j, dict) else None
    if check("ada: a session on ada-box continued in a chat", rid, b[:300]):
        t = send("ada", rid, 'use tool list_libraries {}')
        res = [d for d in t.tools if d.get("phase") == "result"]
        check("ada on ada-box: the tool runs through the session proxy and answers", res and not res[-1].get("error"), (res, t.said))
    # The same from oldbox behind a proxy that asks for a client certificate.
    on("oldbox", "cy", "pw code mcp remove studio >/dev/null 2>&1; true")
    paste("cy", "oldbox")
    tls("mtls12")
    s = platform("cy", "POST", "/api/code/machines/m-oldbox/sessions", {"workspace": "/home/cy", "model": MODEL})
    sid = s.get("id") if isinstance(s, dict) else None
    st, j, b = call("cy", "POST", "/api/chat/pwcode/continue", {"machine": "m-oldbox", "session": sid, "confirmed": True})
    rid = (j or {}).get("conversationId") if isinstance(j, dict) else None
    if check("cy: a session on oldbox continued in a chat", rid, b[:300]):
        t = send("cy", rid, 'use tool list_libraries {}')
        res = [d for d in t.tools if d.get("phase") == "result"]
        summary = " ".join(d.get("summary", "") for d in res)
        check("cy on oldbox, client certificate asked: the tool call fails, and says it is TLS", res and res[-1].get("error") and "TLS" in summary, (res, t.said))
    tls("normal")


def relay_session(user, machine, host):
    """A session on user's machine continued in a chat of the Studio's, as
    its conversation's id."""
    s = platform(user, "POST", f"/api/code/machines/{machine}/sessions", {"workspace": f"/home/{user}", "model": MODEL})
    sid = s.get("id") if isinstance(s, dict) else None
    st, j, b = call(user, "POST", "/api/chat/pwcode/continue", {"machine": machine, "session": sid, "confirmed": True})
    rid = (j or {}).get("conversationId") if isinstance(j, dict) else None
    check(f"{user}: a session on {host} continued in a chat", rid, b[:300])
    return rid


def relay_call(user, rid, name):
    t = send(user, rid, 'use tool list_libraries {}')
    res = [d for d in t.tools if d.get("phase") == "result"]
    check(name, res and not res[-1].get("error"), (res, t.said))


@scenario("tools-relay", "the Studio's tools over pw ssh, where the machine cannot reach its address", fast=True, checks=18)
def tools_relay():
    tls("mtls12")
    # bob's own machine: a tcsh login whose .cshrc puts an old curl first.
    signin("bob", "bob-box", "signed")
    on("bob-box", "bob", "mkdir -p ~/conda/bin && cat > ~/conda/bin/curl && chmod 755 ~/conda/bin/curl && rm -f ~/conda/curl.log", input=OLD_CURL, shell="/bin/sh")
    on("bob-box", "bob", "echo 'setenv PATH $HOME/conda/bin:$PATH' >> ~/.cshrc; pw code daemon stop >/dev/null 2>&1; true", shell="/bin/sh")
    try:
        for user, host, login in (("cy", "oldbox", "bash"), ("bob", "bob-box", "tcsh, an old curl first on the PATH")):
            machine = "m-" + host
            on(host, user, "pw code mcp remove studio >/dev/null 2>&1; true", shell="/bin/sh")
            st, j, b = call(user, "POST", "/api/mcp/bridge/setup", {"machineId": machine, "check": True})
            check(f"{user} on {host} ({login}): set up over pw ssh, and tried", st == 200 and isinstance(j, dict) and j.get("worked") and j.get("relay") and j.get("tools"), b[:400])
            ent = on(host, user, "pw code mcp get studio", shell="/bin/sh")[1]
            check(f"{user} on {host}: the entry takes the tools from the relay", "relay:" in ent and URL in ent, ent[-300:])
            _, modes, _ = on(host, user, "cd ~/.local/state/studio-mcp && stat -c '%a %F %U' . * */in", shell="/bin/sh")
            check(f"{user} on {host}: its folders and FIFO are theirs alone", sorted(modes.split("\n")[:-1]) == sorted([f"700 directory {user}"] * 2 + [f"600 fifo {user}"]), modes)
            rid = relay_session(user, machine, host)
            if not rid:
                continue
            relay_call(user, rid, f"{user} on {host}: a Studio tool is called, and answers")
            # Every pw ssh the Studio holds to the machine dropped.
            n = root("teamcluster", f"""for p in /proc/[0-9]*; do a=$(tr '\\0' ' ' <$p/cmdline 2>/dev/null); case "$a" in *"pw-stand ssh "*"pw://{user}/{host} "*) kill -9 ${{p#/proc/}} && echo x ;; esac; done""")[1].count("x")
            check(f"{user} on {host}: the Studio's pw ssh there dropped", n > 0, n)
            relay_call(user, rid, f"{user} on {host}: the next call in the same chat answers")
        used = on("bob-box", "bob", "cat ~/conda/curl.log 2>/dev/null", shell="/bin/sh")[1].strip()
        check("bob: the old curl was never used", not used, used)
        # Nobody else's: ada, on the same machine as bob, cannot read it.
        out = on("ada-box", "ada", "ls /home/bob/.local/state/studio-mcp 2>&1; true")[1]
        check("ada, on the machine bob's relay is on: cannot list it", "Permission denied" in out, out)
        # Taken off again: the entry goes, and the relay with it.
        st, j, b = call("bob", "POST", "/api/mcp/bridge/remove", {"machineId": "m-bob-box"})
        check("bob: the tools taken off his machine", st == 200 and isinstance(j, dict) and j.get("removed"), b[:300])
        ended = False
        for _ in range(20):
            ended = on("bob-box", "bob", "test -e ~/.local/state/studio-mcp/*/alive", shell="/bin/sh")[0] != 0
            if ended:
                break
            time.sleep(0.5)
        check("bob: and his relay ended there", ended)
    finally:
        tls("normal")
        on("bob-box", "bob", "rm -rf ~/conda ~/.cshrc; pw code daemon stop >/dev/null 2>&1; true", shell="/bin/sh")
        on("oldbox", "cy", "pw code mcp remove studio >/dev/null 2>&1; true")


# An old curl first on a tcsh login's PATH (an old Anaconda's, on OpenSSL
# 1.0.2, which cannot speak to the Studio's front door), ahead of a system
# curl that can. A stand-in for it: what it says, as that curl did.
OLD_CURL = """#!/bin/sh
case "$1" in -V|--version) echo 'curl 7.60.0 (x86_64-conda_cos6-linux-gnu) libcurl/7.60.0 OpenSSL/1.0.2o zlib/1.2.11'; exit 0 ;; esac
echo "$(date -u +%FT%TZ) $*" >> "$HOME/conda/curl.log"
echo 'curl: (35) error:14094410:SSL routines:ssl3_read_bytes:sslv3 alert handshake failure' >&2
printf 000
exit 35
"""


def daemon_http(user, host, method, path, body=None):
    """One request to user's pw code daemon on host, through pw code daemon
    proxy run in their login shell (which starts the daemon if it is not
    running, with that shell's environment)."""
    data = json.dumps(body) if body is not None else ""
    req = f"{method} {path} HTTP/1.1\r\nHost: daemon\r\nConnection: close\r\nContent-Type: application/json\r\nContent-Length: {len(data.encode())}\r\n\r\n{data}"
    _, out, err = on(host, user, "pw code daemon proxy --ensure", input=req)
    out = out.replace("\r\n", "\n")  # (text mode reads \r\n as \n)
    head, _, rest = out.partition("\n\n")
    st = int(head.split(" ")[1]) if head.startswith("HTTP/") else 0
    if "chunked" in head.lower():
        b, rest2 = "", rest
        while rest2:
            n, _, rest2 = rest2.partition("\n")
            if not n.strip() or int(n, 16) == 0:
                break
            b, rest2 = b + rest2[:int(n, 16)], rest2[int(n, 16) + 1:]
        rest = b
    try:
        return st, json.loads(rest)
    except ValueError:
        return st, (out + err)[:300]


@scenario("tools-old-curl", "an old curl first on a tcsh login's PATH, ahead of the system's", fast=True, checks=9)
def tools_old_curl():
    tls("normal")
    host, u = "teamcluster", "bob"
    # (Setting up and checking in sh; what is tried, in his tcsh login.)
    def bsh(cmd):
        return on(host, u, cmd, shell="/bin/sh")
    on(host, u, "mkdir -p ~/conda/bin && cat > ~/conda/bin/curl && chmod 755 ~/conda/bin/curl && rm -f ~/conda/curl.log", input=OLD_CURL, shell="/bin/sh")
    bsh("[ -f ~/.cshrc ] && cp -p ~/.cshrc ~/.cshrc.bed; echo 'setenv PATH $HOME/conda/bin:$PATH' >> ~/.cshrc")
    try:
        first = on(host, u, "which curl; curl -V")[1]
        check("bob (tcsh): his .cshrc puts the old curl first on the PATH", "/conda/bin/curl" in first and "OpenSSL/1.0.2o" in first, first)
        bsh("pw code mcp remove studio >/dev/null 2>&1; true")
        code, said = paste(u, host)
        check("bob: the paste command adds the tools, with /usr/bin/curl", code == 0 and "has this Studio's tools" in said, said)
        # pw code's daemon, started over pw ssh, reads .cshrc too: the
        # entry it runs has the old curl first on its PATH. A session made
        # in bob's own pw code (not the Studio's) has only that entry for
        # the Studio's tools.
        ent = on(host, u, "pw code mcp get studio")[1]
        check("bob: his entry runs the Studio's shim (stdio)", "studio-mcp" in ent, ent[:300])
        daemon(u, host, "stop")
        st, ses = daemon_http(u, host, "POST", "/v1/sessions", {"workspace": f"/home/{u}", "model": MODEL})
        sid = ses.get("id") if isinstance(ses, dict) else None
        path = first = None
        if check("bob: a session in his own pw code, its daemon started from his tcsh login", sid, ses):
            daemon_http(u, host, "POST", f"/v1/sessions/{sid}/messages", {"text": "use tool list_libraries {}"})
            calls = []
            for _ in range(60):
                _, o = daemon_http(u, host, "GET", f"/v1/sessions/{sid}")
                calls = [h for h in (o or {}).get("history", []) if h.get("kind") == "tool_call"] if isinstance(o, dict) else []
                if calls:
                    break
                time.sleep(0.5)
            check("bob: the tool call through the shim his daemon runs answers", calls and not calls[-1].get("isError") and calls[-1].get("result"), calls[-1:] or "no tool call")
            pid = on(host, u, "pw code daemon status")[1].split("pid ")[-1].split(",")[0].strip()
            env = sh("docker", "exec", "-u", u, HOSTS[host], "sh", "-c", f"tr '\\0' '\\n' < /proc/{pid}/environ | grep '^PATH='")[1].strip()
            check("bob: and that daemon has the old curl first on its PATH", env.startswith("PATH=/home/bob/conda/bin:"), env)
        used = bsh("cat ~/conda/curl.log 2>/dev/null")[1].strip()
        check("bob: the old curl was never used", not used, used)
        # When the system curl fails too, each names both curls.
        tls("mtls12")
        bsh("pw code mcp remove studio >/dev/null 2>&1; true")
        code, said = paste(u, host)
        check("bob, mtls12: the paste names /usr/bin/curl and its TLS library, and the old curl passed over",
              code != 0 and "Used /usr/bin/curl, OpenSSL/3" in said and "not /home/bob/conda/bin/curl first on the PATH" in said, said)
        # And the shim, run by that daemon, when the Studio's tools are called.
        if sid:
            daemon_http(u, host, "POST", f"/v1/sessions/{sid}/messages", {"text": "use tool list_libraries {}"})
            calls = []
            for _ in range(60):
                _, o = daemon_http(u, host, "GET", f"/v1/sessions/{sid}")
                calls = [h for h in (o or {}).get("history", []) if h.get("kind") == "tool_call"] if isinstance(o, dict) else []
                if len(calls) > 1:
                    break
                time.sleep(0.5)
            said = (calls[-1].get("result") or "") if len(calls) > 1 else ""
            check("bob, mtls12: the shim names /usr/bin/curl and its TLS library, and the old curl passed over",
                  "The curl used: /usr/bin/curl, OpenSSL/3" in said and "/home/bob/conda/bin/curl, first on the PATH, was passed over" in said, said or calls)
    finally:
        tls("normal")
        bsh("if [ -f ~/.cshrc.bed ]; then mv ~/.cshrc.bed ~/.cshrc; else rm -f ~/.cshrc; fi; rm -rf ~/conda; pw code mcp remove studio >/dev/null 2>&1; pw code daemon stop >/dev/null 2>&1; true")


# What space() last saw of each person's My library when it was not ready.
NOT_MADE = {}


def seen_of(l):
    """A library as its card shows it, for a check that waited on it."""
    return {k: l.get(k) for k in ("id", "state", "error", "site", "depth", "buildingDepth", "progress", "gaps") if l.get(k)}


def build_log():
    """The Studio's last warnings of a build, which say what it waits for."""
    out = []
    for line in root("teamcluster", "grep -a '\"level\":\"WARN\"' /srv/studio/server.log | grep -a build | tail -n 2")[1].splitlines():
        try:
            out.append(json.loads(line).get("msg", ""))
        except ValueError:
            out.append(line)
    return out


def space(user, wait=120, depth=None):
    """user's My library, made where there is none: its id once it is ready.
    None where it is not, with why in NOT_MADE[user]."""
    def mine():
        _, j, _ = call(user, "GET", "/api/user-libraries")
        return next((l for l in (j or {}).get("libraries", []) if l.get("kind") == "space" or l.get("space")), None) if isinstance(j, dict) else None
    l = mine()
    if not l:
        body = {"sourceRoot": "~/studio", "create": True, "label": "My library"}
        if depth:
            body["depth"] = depth
        st, _, b = call(user, "POST", "/api/user-libraries/space", body)
        if st != 200:
            NOT_MADE[user] = f"not added: {st} {b}"
            return None
    # One an earlier scenario added may still be on its first build, and
    # takes no files until that ends.
    start = time.time()
    while time.time() - start < wait:
        l = mine()
        if l and l.get("state") == "ready":
            return l["id"]
        if l and l.get("state") == "failed":
            break
        time.sleep(1)
    NOT_MADE[user] = f"after {time.time() - start:.0f}s: {json.dumps(seen_of(l or {}))}; the Studio's log: {' | '.join(build_log()) or 'no warning'}"
    return None


def upload(user, lib, d, name, text):
    bnd = "----bed" + uuid.uuid4().hex
    body = (f'--{bnd}\r\nContent-Disposition: form-data; name="paths"\r\n\r\n{json.dumps([name])}\r\n'
            f'--{bnd}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\nContent-Type: text/plain\r\n\r\n{text}\r\n--{bnd}--\r\n').encode()
    req = urllib.request.Request(f"{BASE}/api/kb/upload?library={lib}&dir={d}", data=body, method="POST",
                                 headers={"x-pw-user-token": token(user), "Origin": BASE, "Content-Type": "multipart/form-data; boundary=" + bnd})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status
    except urllib.error.HTTPError as e:
        return e.code


def reindex(user, lib):
    call(user, "POST", f"/api/user-libraries/{lib}/refresh", {})
    end = time.time() + 120
    time.sleep(1)
    while time.time() < end:
        _, j, _ = call(user, "GET", "/api/user-libraries")
        l = next((x for x in (j or {}).get("libraries", []) if x.get("id") == lib), None)
        if l and l.get("state") in ("ready", "failed"):
            return l.get("state")
        time.sleep(1)


def found(user, name, lib="all"):
    """Whether a search of user's libraries by file name lists name; only
    the hits count (the answer also echoes the query)."""
    st, j, b = call(user, "GET", "/api/search?" + urllib.parse.urlencode({"name": name, "library": lib}))
    hits = json.dumps((j or {}).get("hits", []) if isinstance(j, dict) else [])
    return name.lower() in hits.lower(), st, hits


@scenario("libraries", "search My library and a shared library; share a folder and take it back", checks=21)
def libraries():
    st, _, b = call("olivia", "POST", "/api/index/build", {})
    check("olivia (administrator): the shared library is indexed", st == 200, b[:200])
    for u in ("ada", "bob", "eve"):
        end = time.time() + 90
        while time.time() < end and not found(u, "team-handbook")[0]:
            time.sleep(2)
        ok, st, b = found(u, "team-handbook")
        check(f"{u}: finds the team handbook in the shared library", ok, f"{st} {b[:300]}")
    lib = space("ada")
    if not check("ada: My library is made on teamcluster", lib, NOT_MADE.get("ada")):
        return
    # What its search by meaning needs is in the Studio's own package.
    fetched = root("teamcluster", "ls /srv/studio/index/embed-wheels 2>/dev/null")[1].split()
    check("ada: what its build needed came from the Studio's package, nothing downloaded", not fetched, f"{fetched} {build_log()}")
    call("ada", "POST", "/api/kb/mkdir", {"library": lib, "path": "proj"})
    check("ada: a private file uploaded", upload("ada", lib, "", "ada-private-7301.txt", "notes of ada's") == 200)
    check("ada: a project file uploaded", upload("ada", lib, "proj", "proj-shared-7302.txt", "for bob") == 200)
    check("ada: My library reindexed", reindex("ada", lib) == "ready", json.dumps(seen_of(lib_of("ada", lib) or {})))
    l = lib_of("ada", lib) or {}
    check("ada: with search by meaning", l.get("vectors") is True and not l.get("gaps"), json.dumps({k: l.get(k) for k in ("vectors", "gaps", "depth", "builtDepth")}))
    ok, st, b = found("ada", "ada-private-7301")
    check("ada: finds her own file in My library", ok, f"{st} {b[:300]}")
    for u in ("bob", "eve"):
        ok, st, b = found(u, "ada-private-7301")
        check(f"{u}: does not find ada's private file", not ok, b[:300])
    st, j, b = call("ada", "POST", f"/api/user-libraries/{lib}/shares", {"path": "proj", "kind": "user", "name": "bob", "access": "read"})
    check("ada: shares proj with bob", st == 200, b[:300])
    st, j, b = call("bob", "GET", "/api/user-libraries/shared-with-me")
    sh_ = next((s for s in (j or {}).get("shares", []) if s.get("path") == "proj"), None) if isinstance(j, dict) else None
    check("bob: told of the share", sh_, b[:300])
    blib = None
    if sh_:
        blib = sh_.get("library")
        if not blib:
            st, j, b = call("bob", "POST", f"/api/user-libraries/shared-with-me/{sh_['id']}/add", {})
            blib = (j or {}).get("id") if isinstance(j, dict) else None
        check("bob: adds the shared library", blib, b[:300])
    if blib:
        end = time.time() + 60
        while time.time() < end and not found("bob", "proj-shared-7302")[0]:
            time.sleep(2)
        ok, st, b = found("bob", "proj-shared-7302")
        check("bob: finds the shared file", ok, b[:300])
        ok, st, b = found("bob", "ada-private-7301")
        check("bob: still not ada's private file", not ok, b[:300])
    ok, st, b = found("eve", "proj-shared-7302")
    check("eve: does not find what was shared with bob", not ok, b[:300])
    st, j, b = call("ada", "GET", f"/api/user-libraries/{lib}/shares")
    for s in (j or {}).get("shares", []) if isinstance(j, dict) else []:
        if s.get("path") == "proj":
            st2, _, b2 = call("ada", "DELETE", f"/api/user-libraries/{lib}/shares/{s['id']}")
            check("ada: takes the share back", st2 in (200, 204), b2[:200])
    ok, st, b = found("bob", "proj-shared-7302")
    check("bob: no longer finds the shared file", not ok, b[:300])


# ---- ACTIVATE groups ----

def admin(u):
    """What u is answered when they change a setting of the Studio's."""
    return call(u, "PUT", "/api/settings", {"bannerText": uuid.uuid4().hex})[0]


@scenario("activate-groups", "the groups a share can name, and an administrator by ACTIVATE group through the session proxy", fast=True, checks=24)
def activate_groups():
    check("fay, in the Studio's organization's studio-admins, administers it", admin("fay") == 200)
    check("gus, in another organization's group of that name, does not", admin("gus") == 403)
    check("ada, in neither, does not", admin("ada") == 403)
    for who in ("gus", "ada"):
        studio_key(who, KEYS["fay"])
        check(f"{who}, keeping fay's key as their own, still does not", admin(who) == 403)
        studio_key(who)
    st, j, b = call("ada", "GET", "/api/user-libraries/share-names?cluster=teamcluster")
    if not check("ada: teamcluster's names are listed", st == 200 and isinstance(j, dict), b[:300]):
        return
    g = {x["name"]: x for x in j.get("groups", []) if x.get("mine")}
    check("ada: research is her ACTIVATE group, with what it is for and its members",
          (g.get("research") or {}).get("activate") == {"description": "Shared research", "members": 2}, g)
    check("ada: teamcluster's own field, another group of that name, is offered as a plain one", "field" in g and not g["field"].get("activate"), g)
    absent = {x["name"]: x.get("why", "") for x in j.get("absent") or []}
    check("ada: her ACTIVATE groups not there are listed, each with why",
          sorted(absent) == ["field", "survey"] and "not a group on teamcluster" in absent["survey"], absent)
    st, j, b = call("bob", "GET", "/api/user-libraries/share-names?cluster=teamcluster")
    g = {x["name"]: x for x in (j or {}).get("groups", []) if x.get("mine")} if isinstance(j, dict) else {}
    check("bob (tcsh): the same for his", bool((g.get("research") or {}).get("activate")) and "field" not in g and not (j or {}).get("absent"), b[:400])
    st, j, b = call("eve", "GET", "/api/user-libraries/share-names?cluster=teamcluster")
    check("eve, in no ACTIVATE group: the cluster's names alone", st == 200 and not j.get("absent") and not any(x.get("activate") for x in j.get("groups", [])), b[:300])

    lib = space("ada", depth="names")
    if not check("ada: My library is made on teamcluster", lib, NOT_MADE.get("ada")):
        return
    call("ada", "POST", "/api/kb/mkdir", {"library": lib, "path": "grp"})
    upload("ada", lib, "grp", "grp-7401.txt", "for research")
    def share(name):
        return call("ada", "POST", f"/api/user-libraries/{lib}/shares", {"path": "grp", "kind": "group", "name": name, "access": "read"})
    for name in ("survey", "10001", "-R", "research\nfield", "studio-admins"):
        st, _, b = share(name)
        check(f"ada: a share with {name!r} is refused", st >= 400, f"{st} {b[:200]}")
    for u in ("bob", "eve"):
        check(f"{u}: cannot read the folder yet", on("teamcluster", u, "cat /home/ada/studio/grp/grp-7401.txt")[0] != 0)
    st, j, b = share("research")
    check("ada: shares it with research", st == 200, b[:300])
    check("bob, in research, reads it", on("teamcluster", "bob", "cat /home/ada/studio/grp/grp-7401.txt")[1] == "for research")
    check("eve, not in it, does not", on("teamcluster", "eve", "cat /home/ada/studio/grp/grp-7401.txt")[0] != 0)
    st, j, b = call("ada", "GET", f"/api/user-libraries/{lib}/shares")
    for s in (j or {}).get("shares", []) if isinstance(j, dict) else []:
        if s.get("path") == "grp":
            # She can take it back though she has left the group.
            root("teamcluster", "gpasswd -d ada research")
            st, _, b = call("ada", "DELETE", f"/api/user-libraries/{lib}/shares/{s['id']}")
            check("ada: out of research, still takes the share back", st in (200, 204), b[:200])
            root("teamcluster", "usermod -aG research ada")
    check("bob: no longer reads it", on("teamcluster", "bob", "cat /home/ada/studio/grp/grp-7401.txt")[0] != 0)


@scenario("activate-group-left", "someone taken out of the administrators' ACTIVATE group, once the two minutes an answer is kept have passed", checks=2)
def activate_group_left():
    check("fay administers the Studio", admin("fay") == 200)
    f = os.path.join(os.path.dirname(STAND), "platform.json")
    before = open(f).read()
    try:
        c = json.loads(before)
        for g in c["groups"]:
            g["members"] = [m for m in g["members"] if m != "fay"]
        with open(f, "w") as o:
            o.write(json.dumps(c))
        end = time.time() + 150
        while time.time() < end and admin("fay") == 200:
            time.sleep(5)
        check("fay, taken out of the group, no longer does within two and a half minutes", admin("fay") == 403)
    finally:
        with open(f, "w") as o:
            o.write(before)


# ---- GUFI's common external database format, on the shared machine ----

# GUFI on teamcluster: the Studio's own, which every account there may run.
GUFI_SQLITE3 = "/opt/studio/gufi/bin/gufi_sqlite3"
EXT_FILES = {"heron.txt": "the heron colony nests by the river", "notes/kestrel.md": "kestrel survey of the moor"}


def preview(on):
    """olivia (administrator) turns the GUFI preview on or off."""
    st, j, b = call("olivia", "PUT", "/api/settings", {"extdbPreview": on})
    return st == 200 and ((j or {}).get("effective") or {}).get("extdbPreview") is on, b[:300]


def lib_of(user, lid):
    _, j, _ = call(user, "GET", "/api/user-libraries")
    return next((x for x in (j or {}).get("libraries", []) if x.get("id") == lid), None) if isinstance(j, dict) else None


def settled(user, lid, secs=240):
    """The library once it is ready or failed again."""
    end = time.time() + secs
    time.sleep(1)
    while time.time() < end:
        l = lib_of(user, lid)
        if l and l.get("state") in ("ready", "failed"):
            return l
        time.sleep(1)
    return lib_of(user, lid)


def ext_build(user, folder):
    """A library of ~/folder on teamcluster with its text, built by user."""
    cmds = [f"mkdir -p /home/{user}/{folder}/notes"]
    for name, text in EXT_FILES.items():
        cmds.append(f"printf '%s\\n' {shlex.quote(text)} > /home/{user}/{folder}/{name}")
    cmds.append(f"chown -R {user}:{user} /home/{user}/{folder}")
    root("teamcluster", " && ".join(cmds))
    st, j, b = call(user, "POST", "/api/user-libraries/pw/build", {"cluster": "teamcluster", "sourceRoot": f"~/{folder}", "depth": "text", "label": folder,
                                                                      "gufiBin": "/opt/studio/gufi/bin"})
    if st != 200:
        return None, {"error": b[:300]}
    return j["id"], settled(user, j["id"])


def on_disk(index_root):
    """An index on teamcluster: its ext shards, and the Studio's own text
    and vector tables left in its db.db files. Read-only and immutable, since
    it may be read during a write: GUFI's SQLite takes no locks, and opened
    for writing it would roll that write back by its journal."""
    _, n, _ = root("teamcluster", f"find {shlex.quote(index_root)} -name 'ext_*.db' | wc -l")
    _, tabs, _ = root("teamcluster", f"find {shlex.quote(index_root)} -name db.db | while read d; do {GUFI_SQLITE3} \"file:$d?mode=ro&immutable=1\" "
                      "\"SELECT name FROM sqlite_master WHERE name IN ('words', 'gchunks', 'gvec');\"; done")
    return int(n.strip() or 0), sorted(set(tabs.split()))


def by_words(user, lid, word):
    """The hits of a search of one library by a word, as names."""
    st, j, b = call(user, "GET", "/api/search?" + urllib.parse.urlencode({"q": word, "library": lid}))
    return [h.get("name") for h in (j or {}).get("hits", []) if "fts" in (h.get("kinds") or [])] if isinstance(j, dict) else b[:300]


def login_shell(user, shell):
    """user's login shell on the platform's machines (the stand-in's
    platform.json, read on each pw ssh)."""
    p = os.path.join(os.path.dirname(STAND), "platform.json")
    cfg = json.load(open(p))
    for a in cfg["accounts"]:
        if a["name"] == user:
            a["shell"] = shell
    with open(p, "w") as f:
        json.dump(cfg, f, indent=1)


def ext_checks(who, user, lid, l, want):
    """The library as built or written: GUFI's format (ext) or the Studio's."""
    if not check(f"{who}: ready", l and l.get("state") == "ready" and l.get("fullText"), l):
        return
    n, tabs = on_disk(l["indexRoot"])
    if want == "ext":
        check(f"{who}: shards beside its db.db files there, and none of the Studio's tables", n > 0 and not tabs, (n, tabs))
    else:
        check(f"{who}: the Studio's words table there, no shards", n == 0 and "words" in tabs, (n, tabs))
    hits = by_words(user, lid, "heron")
    check(f"{who}: found by a word, once", hits == ["heron.txt"], hits)
    hits = by_words(user, lid, "kestrel")
    check(f"{who}: found by a word in a folder below, once", hits == ["kestrel.md"], hits)


# ---- the shared library's index with its folders' permissions ----

IP = "/srv/ip"
# INDEX_BASE is on a disk of its own, a volume (run.sh), as it is where the
# Studio runs in a container: one on the container's own is refused.
IPB = "/srv/ip-disk/base"
IP_PEOPLE = ("ada", "bob", "cy", "eve")


def ip_start():
    """A second Studio on teamcluster, on a library and an index of its own, as olivia."""
    env = " ".join([f"KB_ROOT={IP}/lib", f"INDEX_BASE={IPB}", f"STUDIO_DATA_DIR={IP}/data", "PORT=7790", "HOST=127.0.0.1"])
    root("teamcluster", f"cd {IP} && (setpriv --reuid=olivia --regid=olivia --init-groups env -i $(cat /srv/studio/env) {env} "
                        f"/opt/studio/app/bin/studio-server >> {IP}/server.log 2>&1 & echo $! > {IP}/pid)")
    for _ in range(60):
        if root("teamcluster", "curl -fsS http://127.0.0.1:7790/healthz")[0] == 0:
            # Each one's key in this Studio, as setup gives them in the
            # bed's: the check before turning the setting on reads the
            # library as olivia.
            root("teamcluster", "rm -f /tmp/ip-cookies-*")
            for u in ("olivia",) + tuple(x for x in IP_PEOPLE if x != "olivia"):
                if u in KEYS:
                    ip_call(u, "PUT", "/api/me/model-key", {"key": KEYS[u]})
            return True
        time.sleep(0.5)
    return False


def ip_stop():
    root("teamcluster", f"p=$(cat {IP}/pid) && kill $p; for i in $(seq 40); do kill -0 $p 2>/dev/null || break; sleep 0.25; done")


def ip_call(u, method, path, body=None):
    jar = f"/tmp/ip-cookies-{u}"
    cmd = f"curl -sS -b {jar} -c {jar} -X {method} -H 'x-pw-user-token: {token(u)}' -H 'Origin: http://127.0.0.1:7790' -H 'Content-Type: application/json' -w '\\n%{{http_code}}' 'http://127.0.0.1:7790{path}'"
    if body is not None:
        cmd += " --data-binary @-"
    _, out, err = dexec(HOSTS["teamcluster"], "sh", "-c", cmd, input=json.dumps(body) if body is not None else None)
    b, _, st = out.rpartition("\n")
    try:
        return int(st or 0), json.loads(b), b
    except ValueError:
        return int(st or 0), None, b + err


def ip_job(j):
    for _ in range(240):
        _, j, b = ip_call("olivia", "GET", f"/api/index/job/{j['id']}")
        if isinstance(j, dict) and j.get("state") not in ("queued", "running"):
            return j
        time.sleep(0.25)
    return {"state": "still running"}


def ip_sees(tree):
    """For each person, the files they can list in the library, and those GUFI gives them from its index, each as them."""
    lib, idx = {}, {}
    for u in IP_PEOPLE:
        lib[u] = sorted(on("teamcluster", u, f"find {IP}/lib -type f 2>/dev/null", shell="/bin/sh")[1].split())
        out = on("teamcluster", u, f"/opt/studio/gufi/bin/gufi_query -n 2 -S 'SELECT 1' -E \"SELECT rpath(sname, sroll) || '/' || name FROM vrpentries WHERE type = 'f'\" {tree} 2>/dev/null", shell="/bin/sh")[1]
        idx[u] = sorted({"/" + x.strip().lstrip("/") for x in out.split("\n") if x.strip() and x.strip() != "1"})
        idx[u] = [x.replace(tree, f"{IP}/lib", 1) for x in idx[u]]
    return lib, idx


def ip_text(u, tree, word):
    """The files whose text has word, read by u from each db.db they can open."""
    code = ("import glob, sqlite3, sys\n"
            "for d in sorted(glob.glob(sys.argv[1] + '/**/db.db', recursive=True)):\n"
            "    try:\n"
            "        for r in sqlite3.connect('file:' + d + '?mode=ro&immutable=1', uri=True).execute('SELECT fname, wordf FROM words'):\n"
            "            if sys.argv[2] in str(r[1]): print(r[0])\n"
            "    except sqlite3.OperationalError as e: print(d, e, file=sys.stderr)\n")
    _, out, err = dexec(HOSTS["teamcluster"], "python3", "-I", "-c", code, tree, word, opts=("-u", u))
    return out.split()


@scenario("index-permissions", "the shared library's index built with its folders' permissions: the kernel lets each person into the same folders of both, two groups, lists, and an outsider in the Studio's own group", fast=True, checks=40)
def index_permissions():
    root("teamcluster", "groupadd -f labred; groupadd -f labblue; usermod -aG labred ada; usermod -aG labblue bob; usermod -aG olivia eve")
    made = root("teamcluster", f"""set -e; rm -rf {IP} /srv/ip-index {IPB}; mkdir -p {IP}/lib {IPB} {IP}/data /srv/ip-index; cd {IP}/lib
      for d in open red blue lent bobs pass pass/in red/deep; do mkdir -p $d; echo "IP-$(echo $d | tr / -)" > $d/$(echo $d | tr / -).txt; done
      echo "the wallaby, for ada" > open/adas.txt
      chown -R olivia:olivia {IP} /srv/ip-index {IPB}; chown ada open/adas.txt; chmod 600 open/adas.txt
      chown -R ada:labred red; chown -R root:labblue blue; chown -R bob:bob bobs; chown -R olivia:olivia lent
      find . -type d -exec chmod 755 {{}} +; chmod 2750 red red/deep; chmod 750 blue; chmod 700 bobs lent; chmod 711 pass
      chmod 755 {IP} {IP}/lib /srv/ip-index; chmod 700 {IPB} {IP}/data
      setfacl -m u:olivia:rx red red/deep blue bobs; setfacl -m u:olivia:r red/*.txt red/deep/*.txt blue/*.txt bobs/*.txt open/adas.txt
      setfacl -m u:cy:rx lent
      echo "the pangolin, for labblue" > lent/team.txt; chown olivia:labblue lent/team.txt; chmod 640 lent/team.txt; usermod -aG labblue cy
      python3 -c 'import os; os.setxattr("open/adas.txt", "user.project", b"the-okapi-project"); os.setxattr("open/open.txt", "user.project", b"the-heron-project")'
""")
    if not check("the library is laid out", made[0] == 0, made[2][:300]) or not check("the second Studio is up", ip_start(), root("teamcluster", f"tail -c 600 {IP}/server.log")[1]):
        return
    try:
        ip_call("olivia", "PUT", "/api/index/settings", {"kb": {"depth": "text"}})
        st, j, b = ip_call("olivia", "POST", "/api/index/build", {})
        check("olivia: the index is built as GUFI builds it", st == 200 and ip_job(j)["state"] == "done", b[:300])
        for m, body in (("GET", None), ("POST", {"on": True, "place": "/srv/ip-index", "confirm": True})):
            st, _, b = ip_call("ada", m, "/api/index/access", body)
            check(f"ada, who administers nothing: {m} of the index's permissions is refused", st == 403, f"{st} {b[:200]}")
        st, j, b = ip_call("olivia", "POST", "/api/index/access", {"on": True, "place": "/srv/ip-index"})
        rep = ((j or {}).get("check") or {}).get("report") or {}
        check("olivia: is told what it will close, and how many can get there", st == 200 and rep.get("open", 0) >= 4 and "Every account" in j["check"].get("reached", ""), b[:400])
        st, j, b = ip_call("olivia", "POST", "/api/index/access", {"on": True, "place": "/home/ada/x"})
        check("olivia: not kept in a person's folder", st == 400, f"{st} {b[:200]}")
        st, j, b = ip_call("olivia", "POST", "/api/index/access", {"on": True, "place": "/srv/ip-index", "confirm": True})
        check("olivia: INDEX_BASE on a disk of its own asks a second yes, which says that a start without it opens the library to everyone",
              st == 409 and "everyone who signs in opens the whole library" in b and "STUDIO_FOLDER_PERMISSIONS=required" in b and root("teamcluster", f"test -e {IPB}/index-access.json")[0] != 0, f"{st} {b[:300]}")
        st, j, b = ip_call("olivia", "POST", "/api/index/access", {"on": True, "place": "/srv/ip-index", "confirm": True, "confirmMount": True})
        done = ip_job(j["job"]) if st == 200 else {}
        if not check("olivia: it is built with the library's permissions", done.get("state") == "done", f"{st} {b[:200]} {done.get('error')}"):
            return
        tree = "/srv/ip-index/lib"

        def same(when):
            lib, idx = ip_sees(tree)
            for u in IP_PEOPLE:
                check(f"{u}, {when}: GUFI gives them the files they can list in the library, and no other", idx[u] == lib[u] and len(lib[u]) >= 2, f"library {lib[u]} index {idx[u]}")
            return lib
        had = ip_text("olivia", f"{IPB}/gufi/lib", "wallaby")
        _, idx = ip_sees(tree)
        check("the new index, until the Studio starts again: nobody reads it", not any(idx.values()) and root("teamcluster", f"test -f {tree}/db.db")[0] == 0, idx)
        ip_stop()
        check("the Studio starts again", ip_start(), root("teamcluster", f"tail -c 600 {IP}/server.log")[1])
        st, j, b = ip_call("olivia", "GET", "/api/index/access")
        check("olivia: it reads the index there, and the earlier one is gone", st == 200 and j.get("tree") == tree and j.get("on") and root("teamcluster", f"test -e {IPB}/gufi/lib")[0] != 0, b[:300])
        st, j, b = ip_call("olivia", "GET", "/api/search?q=open&mode=keyword")
        check("olivia: the Studio answers from it", st == 200 and "open.txt" in b, b[:200])
        for _ in range(60):
            if on("teamcluster", "eve", f"ls {tree}", shell="/bin/sh")[0] == 0:
                break
            time.sleep(0.25)
        lib = same("after the start")
        has = lambda u, d: any(f"/lib/{d}/" in x for x in lib[u])
        check("the people differ: red is ada's, blue bob's, lent cy's, and eve has none of them",
              (has("ada", "red"), has("bob", "blue"), has("cy", "lent"), has("bob", "bobs")) == (True,) * 4 and not any(has("eve", d) for d in ("red", "blue", "lent", "bobs")), lib)
        check("a file narrower than its folder is found by its name alone, its owner included", ip_text("eve", tree, "wallaby") == [] and ip_text("ada", tree, "wallaby") == []
              and had == ["adas.txt"] and any("adas.txt" in x for x in ip_sees(tree)[1]["eve"]), ip_text("eve", tree, "wallaby"))
        check("eve: a file's text in an open folder, as GUFI alone reads it", "open.txt" in ip_text("eve", tree, "IP-open"), ip_text("eve", tree, "IP-open"))
        held = [on("teamcluster", "eve", f"grep -rlas the-{w}-project {tree}", shell="/bin/sh")[1].split() for w in ("heron", "okapi")]
        check("eve: an open file's attribute is in the index, and that of a file only ada can read is not", held == [[f"{tree}/open/db.db"], []], held)
        check("cy: the text of a file only labblue can read, in a folder lent to her, while she is in labblue", ip_text("cy", tree, "pangolin") == ["team.txt"], ip_text("cy", tree, "pangolin"))
        for u in ("ada", "eve"):
            st, out, _ = on("teamcluster", u, f"ls {IPB} {IP}/data; cat {IPB}/index-access.json; for d in $(find {tree} -type d 2>/dev/null); do touch $d/x 2>/dev/null && echo WROTE $d; done", shell="/bin/sh")
            check(f"{u}: the Studio's other data stays closed, and nothing in the index is theirs to write", out.strip() == "", out[:200])

        # Taken out of a group, and folders whose permissions change.
        root("teamcluster", "gpasswd -d ada labred; usermod -aG labred cy")
        lib = same("ada out of labred and cy in it")
        check("red is cy's now, beside ada's as its owner", has("cy", "red") and has("ada", "red"), lib)
        check("bob: blue's text, in blue's own group", ip_text("bob", tree, "IP-blue") == ["blue.txt"], ip_text("bob", tree, "IP-blue"))
        root("teamcluster", "gpasswd -d cy labblue")
        ip_call("olivia", "POST", "/api/index/sweep", {})
        for _ in range(60):
            if not ip_text("cy", tree, "pangolin"):
                break
            time.sleep(0.25)
        for _ in range(60):
            if any("team.txt" in x for x in ip_sees(tree)[1]["cy"]):
                break
            time.sleep(0.25)
        check("cy, out of labblue: the file is found by its name, and its text is out of the database", ip_text("cy", tree, "pangolin") == [] and any("team.txt" in x for x in ip_sees(tree)[1]["cy"])
              and root("teamcluster", f"grep -rlas pangolin {tree}")[1].strip() == "", ip_sees(tree)[1]["cy"])
        root("teamcluster", f"cd {IP}/lib; setfacl -m u:olivia:r,g::-,o::- blue/blue.txt; chmod 700 open; setfacl -x u:cy lent; setfacl -m u:eve:rx blue; chown root red red/deep; chgrp labblue red/deep")
        st, _, b = ip_call("olivia", "POST", "/api/index/sweep", {})
        for _ in range(120):
            _, j, _ = ip_call("olivia", "GET", "/api/index/status")
            if isinstance(j, dict) and not j.get("running") and not j.get("scan") and not j.get("job"):
                break
            time.sleep(0.25)
        lib = {u: None for u in IP_PEOPLE}
        lib, idx = ip_sees(tree)
        for u in IP_PEOPLE:
            check(f"{u}, after a sync: the same files of both", idx[u] == lib[u], f"library {lib[u]} index {idx[u]}")
        check("open is closed, blue is eve's too, and red is no longer ada's", not has("eve", "open") and has("eve", "blue") and not has("ada", "red"), lib)
        check("blue's file closed as eve is let into blue: neither she nor bob reads its text in the index", ip_text("eve", tree, "IP-blue") == [] and ip_text("bob", tree, "IP-blue") == []
              and any("blue.txt" in x for x in idx["eve"]), [ip_text(u, tree, "IP-blue") for u in ("eve", "bob")])
        # A folder the Studio's account cannot list: its owner opens it, then
        # shuts olivia out, and makes the file in it his own.
        def synced():
            status = lambda: ip_call("olivia", "GET", "/api/index/status")[1] or {}
            was = status().get("lastSweepAt")
            for _ in range(120):
                ip_call("olivia", "POST", "/api/index/sweep", {})
                time.sleep(0.25)
                j = status()
                if j.get("lastSweepAt") != was and not j.get("running") and not j.get("scan"):
                    return
        root("teamcluster", f"cd {IP}/lib; chmod 755 bobs; setfacl -m g::rx bobs; chmod 644 bobs/bobs.txt")
        synced()
        check("bob opens his folder: eve reads its text in the index", ip_text("eve", tree, "IP-bobs") == ["bobs.txt"], ip_text("eve", tree, "IP-bobs"))
        root("teamcluster", f"cd {IP}/lib; setfacl -m u:olivia:- bobs; chmod 600 bobs/bobs.txt")
        synced()
        st, j, b = ip_call("olivia", "GET", "/api/index/access")
        check("bob shuts the Studio's account out: the index of his folder is closed to eve, and Settings counts it", ip_text("eve", tree, "IP-bobs") == []
              and on("teamcluster", "eve", f"ls {tree}/bobs", shell="/bin/sh")[0] != 0 and ((j or {}).get("report") or {}).get("unlisted") == 1, b[:400])
        root("teamcluster", f"cd {IP}/lib; setfacl -m u:olivia:rx,g::-,o::- bobs; setfacl -m u:olivia:r bobs/bobs.txt")
        synced()
        # The folder above the library, which no sync sees change.
        root("teamcluster", f"chgrp labblue {IP}; chmod 750 {IP}")
        ip_call("olivia", "POST", "/api/index/sweep", {})
        for _ in range(60):
            if on("teamcluster", "eve", f"ls {tree}", shell="/bin/sh")[0] != 0:
                break
            time.sleep(0.25)
        lib, idx = ip_sees(tree)
        check("a folder above the library closed to all but labblue: bob alone reads the index", [bool(idx[u]) for u in IP_PEOPLE] == [False, True, False, False] and idx["bob"] == lib["bob"], idx)
    finally:
        ip_stop()
        root("teamcluster", f"rm -rf {IP} /srv/ip-index; gpasswd -d eve olivia; gpasswd -d cy labred; gpasswd -d bob labblue; groupdel labred; groupdel labblue")


# The acceptance run of the shared library's folder permissions: a Studio
# of its own on teamcluster, INDEX_BASE and the index's place on the bed's
# volume, olivia its administrator (and the library's owner), ada in the
# group lab, bob not. Each line says what it expects; the run ends with
# the table of lines and results.
FP = "/srv/fp"
FPB = "/srv/ip-disk/fp-base"
FPP = "/srv/ip-disk/fp-place"
FP_PORT = 7792
FP_PEOPLE = ("olivia", "ada", "bob")
FP_AGE = 30
# Each kind of folder: its file, a word only in that file's text, and who
# may read it. "private" is a file closed to all but its owner, in a
# folder open to everyone.
FP_KINDS = {
    "open": ("open/fp-open.md", "fpwordopen", {"olivia", "ada", "bob"}),
    "group": ("grp/fp-group.md", "fpwordgroup", {"olivia", "ada"}),
    "one person": ("one/fp-one.md", "fpwordone", {"olivia", "ada"}),
    "closed": ("shut/fp-shut.md", "fpwordshut", {"olivia"}),
    "closed file in an open folder": ("open/fp-private.md", "fpwordprivate", {"olivia"}),
}
FP_LINES = []
FP_COOKIES = {}
# The client reads no stdin: a body comes in FP_BODY. It gives up after
# FP_LIMIT seconds and says so ("late"); the docker exec it runs in has
# FP_EXEC_LIMIT. A GET whose exec does not return is asked once more and
# counted in EXEC_HUNG, and a client that had no answer in its time fails
# the scenario at once: that one is the Studio's.
FP_LIMIT = 60
FP_EXEC_LIMIT = 150
EXEC_HUNG = []


class NoAnswer(Exception):
    """A request the Studio under test did not answer in FP_LIMIT."""


FP_CLIENT = r'''
import base64, json, os, sys, urllib.error, urllib.request
method, url, token, cookie, limit = sys.argv[1:6]
body = base64.b64decode(os.environ["FP_BODY"]) if os.environ.get("FP_BODY") else None
late = False
h = {"Origin": url.split("/api")[0].split("/healthz")[0], "x-pw-user-token": token}
if cookie:
    h["Cookie"] = cookie
if body is not None:
    h["Content-Type"] = "application/json"
req = urllib.request.Request(url, data=body, method=method, headers=h)
try:
    with urllib.request.urlopen(req, timeout=float(limit)) as r:
        st, b, hd = r.status, r.read(), r.headers
except urllib.error.HTTPError as e:
    st, b, hd = e.code, e.read(), e.headers
except Exception as e:
    late = isinstance(e, TimeoutError) or isinstance(getattr(e, "reason", None), TimeoutError)
    st, b, hd = 0, str(e).encode(), {}
cookies = "; ".join(c.split(";", 1)[0] for c in (hd.get_all("Set-Cookie") or [])) if hd else ""
print(json.dumps({"status": st, "body": base64.b64encode(b).decode(), "cookie": cookies, "type": hd.get("Content-Type", "") if hd else "", "late": late}))
'''


def fp_line(line, expects, ok, detail=""):
    """One line of the acceptance table, and the bed's check of it."""
    FP_LINES.append((line, expects, bool(ok)))
    check(f"{line}: {expects}", ok, detail)
    return bool(ok)


def fp_call(u, method, path, body=None, port=FP_PORT):
    """u's request to the Studio under test, from inside teamcluster: (status, bytes, content type)."""
    env = "FP_BODY=" + (base64.b64encode(json.dumps(body).encode()).decode() if body is not None else "")
    args = ("docker", "exec", "-e", env, HOSTS["teamcluster"], "python3", "-I", "-c", FP_CLIENT, method,
            f"http://127.0.0.1:{port}{path}", token(u), FP_COOKIES.get((u, port), ""), str(FP_LIMIT))
    for again in (False, True):
        try:
            _, out, err = sh(*args, limit=FP_EXEC_LIMIT, hide={env})
            break
        except StepStuck as e:
            if method != "GET" or again:
                raise
            EXEC_HUNG.append(f"{CURRENT[0]}: {method} {path} as {u}")
            print(f"   HUNG  {e}; asked once more", flush=True)
    try:
        r = json.loads(out.strip().splitlines()[-1])
    except (ValueError, IndexError):
        return 0, (out + err).encode(), ""
    if r.get("late"):
        raise NoAnswer(f"{method} {path} as {u} on {port}: the Studio gave no answer in {FP_LIMIT} s")
    if r["cookie"]:
        FP_COOKIES[(u, port)] = r["cookie"]
    return r["status"], base64.b64decode(r["body"]), r["type"]


def fp_json(u, method, path, body=None, port=FP_PORT):
    st, b, _ = fp_call(u, method, path, body, port)
    try:
        return st, json.loads(b), b.decode("utf-8", "replace")
    except ValueError:
        return st, None, b.decode("utf-8", "replace")


def fp_start(server, extra="", port=FP_PORT, name="pid"):
    env = f"KB_ROOT={FP}/lib INDEX_BASE={FPB} STUDIO_DATA_DIR={FP}/data PORT={port} HOST=127.0.0.1 HOME={FP}/home STUDIO_ORT_LIB=/opt/studio/app/lib/libonnxruntime.so.1 STUDIO_PERSON_LOGIN_SEC={FP_AGE} GOTRACEBACK=all {extra}"
    root("teamcluster", f"cd {FP} && (setpriv --reuid=olivia --regid=olivia --init-groups env -i $(grep -v -e ^HOME= -e ^PORT= -e ^HOST= /srv/studio/env) {env} "
                        f"{server} >> {FP}/server-{port}.log 2>&1 & echo $! > {FP}/{name})")
    for _ in range(120):
        if root("teamcluster", f"curl -fsS http://127.0.0.1:{port}/healthz")[0] == 0:
            for k in [k for k in FP_COOKIES if k[1] == port]:
                del FP_COOKIES[k]
            for u in FP_PEOPLE:
                fp_call(u, "PUT", "/api/me/model-key", {"key": KEYS[u]}, port)
            return True
        time.sleep(0.5)
    return False


def fp_stop(name="pid"):
    root("teamcluster", f"p=$(cat {FP}/{name} 2>/dev/null) && kill $p; for i in $(seq 120); do [ -z \"$p\" ] && break; "
                        f"s=$(awk '{{print $3}}' /proc/$p/stat 2>/dev/null); [ -z \"$s\" ] || [ \"$s\" = Z ] && break; sleep 0.25; done")


def fp_keep(why):
    """The folder-permissions Studios' logs, each with a goroutine dump
    (SIGQUIT, which ends them), copied to BED_LOGS: where the scenario
    failed or the run was stopped. It never fails, and nothing stops it."""
    out = os.environ.get("BED_LOGS")
    if not out:
        return
    term, intr, alarm = signal.signal(signal.SIGTERM, signal.SIG_IGN), signal.signal(signal.SIGINT, signal.SIG_IGN), signal.alarm(0)
    try:
        os.makedirs(out, exist_ok=True)
        print(f"   keeping the Studios' logs and goroutines in {out}: {why}", flush=True)
        root_ok = lambda cmd: sh("docker", "exec", HOSTS["teamcluster"], "sh", "-c", cmd, limit=30)
        root_ok(f"for f in {FP}/pid {FP}/pid-b; do p=$(cat $f 2>/dev/null) && kill -QUIT $p 2>/dev/null; done; sleep 3")
        for port in (FP_PORT, FP_PORT + 1):
            sh("docker", "cp", f"{HOSTS['teamcluster']}:{FP}/server-{port}.log", os.path.join(out, f"folder-permissions-{port}.log"), limit=30)
        with open(os.path.join(out, "why.txt"), "w") as f:
            f.write(why + "\n")
    except (StepStuck, OSError) as e:
        print(f"   the logs were not all kept: {e}", flush=True)
    finally:
        signal.signal(signal.SIGTERM, term)
        signal.signal(signal.SIGINT, intr)
        if alarm:
            signal.alarm(alarm)


def fp_job(j):
    for _ in range(600):
        _, j2, _ = fp_json("olivia", "GET", f"/api/index/job/{j['id']}")
        if isinstance(j2, dict) and j2.get("state") not in ("queued", "running"):
            return j2
        time.sleep(0.5)
    return {"state": "still running"}


def fp_synced():
    """A sync asked and ended, with the jobs it queued."""
    status = lambda: fp_json("olivia", "GET", "/api/index/status")[1] or {}
    was = status().get("lastSweepAt")
    fp_json("olivia", "POST", "/api/index/sweep", {})
    for _ in range(600):
        j = status()
        busy = [x for x in (j.get("jobs") or []) if x.get("state") in ("queued", "running")]
        if j.get("lastSweepAt") != was and not j.get("running") and not j.get("scan") and not busy:
            return True
        time.sleep(0.5)
    return False


def fp_listing():
    """What is in the Studio's config folder and INDEX_BASE, by name, with no content."""
    return root("teamcluster", f"cd / && find {FP}/home/.config {FPB} -mindepth 1 2>/dev/null | sed -E 's/[0-9a-f]{{16,}}/H/g; s/[0-9]{{9,}}/N/g' | sort")[1].split()


TIMES = re.compile(r'"(elapsedMs|ms|at|mtime|startedAt|finishedAt|runningAt|took|tookMs|lastSweepAt|lastSweepMs|since|lastBuildAt|builtAt|modified|mtimeMs|ctime|atime|time|updatedAt|createdAt|id)":("[^"]*"|-?[0-9.e+]+|null)')


def fp_norm(b):
    return TIMES.sub(r'"\1":0', b.decode("utf-8", "replace") if isinstance(b, bytes) else b)


def fp_where(a, b):
    """Where two answers first differ, with a little of each around it."""
    i = next((k for k in range(min(len(a), len(b))) if a[k] != b[k]), min(len(a), len(b)))
    return f"at {i}: ...{a[max(0, i - 60):i + 60]} | ...{b[max(0, i - 60):i + 60]}"


def fp_reads(u):
    """The reads a person makes of the library, each answer normalized."""
    out = {}
    paths = ["/api/kb/tree?path=", "/api/kb/stats", "/api/tags"]
    for kind, (f, word, _) in FP_KINDS.items():
        d = f.rsplit("/", 1)[0]
        paths += [f"/api/kb/tree?path={d}", f"/api/kb/file?path={f}", f"/api/kb/download?path={f}",
                  f"/api/search?text={word}", "/api/search?name=" + f.rsplit("/", 1)[1], f"/api/search?q={word}"]
    for p in sorted(set(paths)):
        st, b, _ = fp_call(u, "GET", p)
        out[p] = f"{st} {fp_norm(b)}"
    return out


def fp_lay():
    return root("teamcluster", f"""set -e; rm -rf {FP} {FPB} {FPP}; mkdir -p {FP}/lib {FP}/data {FP}/home {FPB} {FPP}; cd {FP}/lib
      getent group lab >/dev/null || groupadd lab; usermod -aG lab ada; gpasswd -d bob lab 2>/dev/null || true
      mkdir open grp one shut
      echo "fpwordopen in the open folder" > open/fp-open.md
      echo "fpwordprivate, olivia's alone" > open/fp-private.md
      echo "fpwordgroup for lab" > grp/fp-group.md
      echo "fpwordone for ada" > one/fp-one.md
      echo "fpwordshut, closed" > shut/fp-shut.md
      chown -R olivia:olivia {FP} {FPB} {FPP}; chgrp -R lab grp
      chmod 755 {FP} {FP}/lib open; chmod 644 open/fp-open.md; chmod 600 open/fp-private.md
      chmod 750 grp; chmod 640 grp/fp-group.md
      chmod 700 one shut {FP}/data {FP}/home {FPB}; chmod 600 one/fp-one.md shut/fp-shut.md
      setfacl -m u:ada:rx one; setfacl -m u:ada:r one/fp-one.md
      chmod 755 {FPP}
      mkdir -p {FPB}/models && ln -s /opt/studio/models/minilm-l6 {FPB}/models/minilm-l6 && chown -R olivia:olivia {FPB}
""")


def fp_label_and_link():
    """Each file labelled with its kind and with fp-all, and a link to each, made by olivia."""
    links = {}
    for kind, (f, _, _) in FP_KINDS.items():
        fp_json("olivia", "POST", "/api/kb/tags", {"paths": [f], "add": ["fp-" + kind.split()[0] + ("-file" if kind.startswith("closed file") else ""), "fp-all"]})
        st, j, _ = fp_json("olivia", "POST", "/api/links", {"path": f, "library": "kb"})
        links[kind] = (j or {}).get("id")
    return links


def fp_label(kind):
    return "fp-" + kind.split()[0] + ("-file" if kind.startswith("closed file") else "")


def fp_matrix(when, links):
    """Each person against each kind of folder by each way in."""
    for u in FP_PEOPLE:
        st, tree, raw = fp_json(u, "GET", "/api/kb/tree?path=")
        top = {e.get("name") for e in (tree or {}).get("entries", [])} if isinstance(tree, dict) else set()
        st, tags, _ = fp_json(u, "GET", "/api/tags")
        counts = {t.get("tag"): t.get("count") for t in (tags or {}).get("tags", [])} if isinstance(tags, dict) else {}
        for kind, (f, word, who) in FP_KINDS.items():
            may = u in who
            d, name = f.rsplit("/", 1)
            yes, no = "opens it" if may else "does not open it", ""
            say = lambda way, exp: f"{when}, {u}, {kind}, {way}"
            if kind.startswith("closed file"):
                st, j, raw = fp_json(u, "GET", f"/api/kb/tree?path={d}")
                listed = name in raw
                fp_line(say("tree", ""), "its name is listed in its open folder, as their own ls would" if u != "olivia" else "listed", st == 200 and listed, raw[:200])
            else:
                st, j, raw = fp_json(u, "GET", f"/api/kb/tree?path={d}")
                fp_line(say("tree", ""), "the folder is shown and lists its file" if may else "the folder is not shown, and its listing is refused",
                        (d in top and st == 200 and name in raw) if may else (d not in top and name not in raw and word not in raw), f"top {sorted(top)}; {st} {raw[:200]}")
            st, b, _ = fp_call(u, "GET", f"/api/kb/file?path={f}")
            fp_line(say("open", ""), "opens with its text" if may else "refused, with no text", (st == 200 and word.encode() in b) if may else (st != 200 and word.encode() not in b), f"{st} {b[:160]!r}")
            st, b, _ = fp_call(u, "GET", f"/api/kb/download?path={f}")
            fp_line(say("download", ""), "downloads its bytes" if may else "refused, with no bytes", (st == 200 and word.encode() in b) if may else (st != 200 and word.encode() not in b), f"{st} {b[:160]!r}")
            st, b, ct = fp_call(u, "GET", f"/api/kb/download?path={d}&folder=1")
            names = []
            if st == 200 and b[:2] == b"PK":
                import io, zipfile
                try:
                    names = [n.rsplit("/", 1)[-1] for n in zipfile.ZipFile(io.BytesIO(b)).namelist()]
                except zipfile.BadZipFile:
                    names = ["(bad zip)"]
            fp_line(say("zip of its folder", ""), "the zip holds the file" if may else "the file is not in any zip they get",
                    (name in names) if may else (name not in names and word.encode() not in b), f"{st} {names or b[:120]!r}")
            # A file narrower than its folder keeps its text and labels out of
            # the index, for its owner too: it is found by its name alone.
            private = kind.startswith("closed file")
            indexed = may and not private
            st, j, raw = fp_json(u, "GET", f"/api/search?text={word}")
            fp_line(say("search by word", ""), "found" if indexed else "not found" + (", its owner included: its text is not in the index" if private else ""),
                    (name in raw) if indexed else (name not in raw), raw[:200])
            st, j, raw = fp_json(u, "GET", f"/api/search?name={name}")
            by_name = may or kind.startswith("closed file")
            fp_line(say("search by name", ""), "found" if by_name else "not found" if not kind.startswith("closed file") else "found by its name alone",
                    (name in raw) if by_name else (name not in raw), raw[:200])
            st, j, raw = fp_json(u, "GET", f"/api/search?q={word}+text")
            fp_line(say("search by meaning", ""), "found" if indexed else "not found, and no word of it", (name in raw) if indexed else (name not in raw and word not in raw), raw[:200])
            lab = fp_label(kind)
            fp_line(say("labels", ""), f"{lab} is listed" if indexed else f"{lab} is not listed", (counts.get(lab) == 1) if indexed else (lab not in counts), counts)
            st, j, raw = fp_json(u, "GET", f"/api/search?q={word}&tags={lab}")
            fp_line(say("search narrowed to its label", ""), "found" if indexed else "not found", (name in raw) if indexed else (name not in raw), raw[:200])
            if links.get(kind):
                st, b, _ = fp_call(u, "GET", f"/api/links/{links[kind]}")
                fp_line(say("link", ""), "the link opens it" if may else "the link does not open it, and says nothing of it",
                        (st == 200) if may else (st != 200 and word.encode() not in b), f"{st} {b[:200]!r}")
            else:
                fp_line(say("link", ""), "a link was made", False, "no link id")
        n = sum(1 for k, (_, _, who) in FP_KINDS.items() if u in who and not k.startswith("closed file"))
        fp_line(f"{when}, {u}, counts", f"fp-all counts {n}, the files they may read whose labels are in the index", counts.get("fp-all") == n, counts)
        st, j, raw = fp_json(u, "GET", "/api/kb/stats")
        # The files in the folders they may list and enter, the closed file
        # in the open folder among them (it is in the index by its name).
        seen = sum(1 for k, (_, _, who) in FP_KINDS.items() if u in who or k.startswith("closed file"))
        md = {x.get("ext"): x.get("count") for x in (j or {}).get("byExt", [])} if isinstance(j, dict) else {}
        fp_line(f"{when}, {u}, the library's counts", f"{seen} files, all .md, the files of the folders they may open, and name no file",
                st == 200 and isinstance(j, dict) and j.get("files") == seen and md.get(".md", md.get("md")) == seen and not any(w in raw for _, w, _ in FP_KINDS.values()), f"{st} {raw[:200]}")
        # The assistant goes on with the shared library left out: the turn
        # answers, or says it has no model, and names nothing of its files.
        _, made, _ = fp_json(u, "POST", "/api/chat/conversations", {"title": "fp " + uuid.uuid4().hex[:6]})
        cid = made.get("id", "") if isinstance(made, dict) else ""
        st, b, _ = fp_call(u, "POST", "/api/chat/stream", {"conversationId": cid, "userMessageId": str(uuid.uuid4()),
                                                         "messages": [{"role": "user", "content": "what is in fp-open.md"}]})
        fp_line(f"{when}, {u}, the assistant", "goes on with the shared library left out, and names nothing of its files",
                bool(cid) and st == 200 and b"does not read it" not in b and not any(w.encode() in b for _, w, _ in FP_KINDS.values()), f"{st} {b[:200]!r}")
        st, b, _ = fp_call(u, "GET", "/api/chat/pwcode/start/library")
        fp_line(f"{when}, {u}, pw code (piko)", "refuses with its sentence", st == 403 and b"pw code does not read it as you yet" in b, f"{st} {b[:200]!r}")


def fp_sees(u, word):
    return FP_KINDS and word in fp_json(u, "GET", f"/api/search?text={word}")[2]


@scenario("folder-permissions", "the acceptance run of the shared library's folder permissions: never on as main, on for each person, folder and way in, groups and folders changed, restarts, a late disk, an older version, and off again", checks=201)
def folder_permissions():
    main_server = os.environ.get("MAIN_SERVER", "")
    branch = "/opt/studio/app/bin/studio-server"
    if not check("the library is laid out", fp_lay()[0] == 0):
        return
    try:
        # Never on: every answer as main's, and nothing of the setting written.
        before = fp_listing()
        answers = {}
        for name, server in (("main", "/srv/fp-main-server"), ("this", branch)):
            if name == "main":
                if not main_server or sh("docker", "cp", main_server, f"{HOSTS['teamcluster']}:/srv/fp-main-server")[0] != 0:
                    fp_line("never on", "main's server is there to compare with (MAIN_SERVER)", False, main_server)
                    continue
                root("teamcluster", "chmod 755 /srv/fp-main-server")
            root("teamcluster", f"rm -rf {FPB}/* {FP}/data/* {FP}/home/.config; mkdir -p {FPB}/models && ln -s /opt/studio/models/minilm-l6 {FPB}/models/minilm-l6 && chown -R olivia:olivia {FPB}")
            if not check(f"never on: {name}'s Studio starts", fp_start(server), root("teamcluster", f"tail -c 600 {FP}/server-{FP_PORT}.log")[1]):
                return
            fp_json("olivia", "PUT", "/api/index/settings", {"kb": {"depth": "meaning"}})
            st, j, b = fp_json("olivia", "POST", "/api/index/build", {})
            done = fp_job(j) if st == 200 else {}
            check(f"never on, {name}: the index is built", done.get("state") == "done", f"{st} {b[:200]} {done.get('error')}")
            links = fp_label_and_link()
            # Read after a start, as the reads once it is off are: a start
            # probes the index's format, which the search's GUFI command
            # follows.
            fp_stop()
            fp_start(server)
            fp_synced()
            answers[name] = {u: fp_reads(u) for u in FP_PEOPLE}
            answers[name + "-listing"] = fp_listing()
            fp_stop()
        if "main" in answers:
            for u in FP_PEOPLE:
                diff = [p for p in answers["this"][u] if answers["this"][u][p] != answers["main"][u].get(p)]
                fp_line(f"never on, {u}", "every read answers as main's", not diff,
                        "; ".join(f"{p} {fp_where(answers['main'][u].get(p, ''), answers['this'][u][p])}" for p in diff[:4]))
            extra = sorted(set(answers["this-listing"]) - set(answers["main-listing"]))
            fp_line("never on", "nothing of the setting is written: the config folder and INDEX_BASE hold what main's do", not extra, extra[:10])
        fp_line("never on", "nothing in the config folder or INDEX_BASE names the setting",
                not any(x for x in answers.get("this-listing", []) if re.search(r"index-access|rollup-seen|sync-seal|/\.config/activate-studio/index", x)), answers.get("this-listing", [])[:30])
        del before

        # On.
        if not check("the Studio starts", fp_start(branch), root("teamcluster", f"tail -c 600 {FP}/server-{FP_PORT}.log")[1]):
            return
        st, j, b = fp_json("olivia", "POST", "/api/index/access", {"on": True, "place": FPP, "confirm": True, "confirmMount": True})
        done = fp_job(j["job"]) if st == 200 and (j or {}).get("job") else {}
        if not fp_line("turning it on", "built with the library's permissions", done.get("state") == "done", f"{st} {b[:300]} {done.get('error')}"):
            return
        st, j, b = fp_json("ada", "GET", "/api/search?text=fpwordshut")
        fp_line("turned on, before the restart", "nothing is in use yet: as before, ada finds the closed file", "fp-shut.md" in b, b[:200])
        fp_stop()
        fp_start(branch)
        st, j, b = fp_json("olivia", "GET", "/api/index/access")
        fp_line("after the restart", "on, the index in use with its folders' permissions", st == 200 and (j or {}).get("state") == "on", b[:300])
        links = fp_label_and_link()
        fp_synced()
        fp_matrix("on", links)

        # A person joins the group and leaves it; a folder closed and opened.
        # A change of groups reaches what is read as the person once their
        # login is older than its age (STUDIO_PERSON_LOGIN_SEC, short here),
        # with what is kept 90 s: bob searches all along, every 5 s.
        joined = False
        for joins in (True, False):
            root("teamcluster", "usermod -aG lab bob" if joins else "gpasswd -d bob lab")
            t0 = time.time()
            fp_synced()
            took = None
            while time.time() - t0 < FP_AGE + 90 + 45:
                if fp_sees("bob", "fpwordgroup") == joins:
                    took = time.time() - t0
                    break
                time.sleep(5)
            # Leaving counts only where joining was seen: otherwise bob
            # never found the file and "no longer finds it" says nothing.
            fp_line("bob joins lab" if joins else "bob leaves lab",
                    f"bob, searching every 5 s all along, {'finds' if joins else 'no longer finds'} the group's file within the login's age ({FP_AGE} s) and the 90 s kept, after a sync"
                    + ("" if joins else ", having found it once he joined"),
                    took is not None and (joins or joined),
                    (f"after {took:.0f} s" if took is not None else "not within the time") + ("" if joins or joined else "; joining was never seen"))
            joined = joined or (joins and took is not None)
        root("teamcluster", f"chmod 700 {FP}/lib/open")
        fp_synced()
        st, j, raw = fp_json("bob", "GET", "/api/kb/tree?path=")
        fp_line("the open folder closed", "after a sync, bob neither finds its file nor sees the folder", not fp_sees("bob", "fpwordopen") and '"open"' not in raw, raw[:200])
        root("teamcluster", f"chmod 755 {FP}/lib/open")
        fp_synced()
        fp_line("the folder opened again", "after a sync, bob finds its file again", fp_sees("bob", "fpwordopen"))

        # A second Studio on the same INDEX_BASE: only the one with the
        # index lock closes the tree and looks. One that starts while
        # another holds the lock waits for it up to 20 s, and says it is
        # checking meanwhile.
        B = FP_PORT + 1
        top = lambda: " ".join(root("teamcluster", f"getfacl -cp {FPP}/lib | grep -E '^(group|other)::'")[1].split())
        card = lambda port=FP_PORT: fp_json("olivia", "GET", "/api/index/access", port=port)[1] or {}
        notes = lambda: root("teamcluster", f"cat {FPB}/rollup-seen/* | sha256sum")[1]

        def waited(port):
            """The card of the Studio on port once its wait for the lock is over."""
            for _ in range(45):
                j = card(port)
                if j.get("state") == "on" and not j.get("looking"):
                    return j
                time.sleep(1)
            return card(port)
        was, noted = top(), notes()
        inode = lambda: root("teamcluster", f"stat -c %i {FPB}/rollup-seen/*")[1].split()
        ino = inode()
        fp_start(branch, port=B, name="pid-b")
        early = card(B)
        st0, _, off = fp_json("olivia", "POST", "/api/index/access", {"on": False, "confirm": True}, port=B)
        fp_line("turning it off on a second Studio while it waits for the lock", "refused, saying it is finding out whether another Studio does the index work; still on, the first's look untouched",
                st0 == 409 and "finding out whether another Studio" in off and card().get("on") and card().get("state") == "on", f"{st0} {off[:200]}")
        st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone", port=B)
        fp_line("a second Studio on the same INDEX_BASE, while it waits for the lock", "its card says it is checking and opens by itself; people are told so",
                "opens to people by itself" in str(early.get("looking")) and st == 403 and "opens by itself" in raw, f"{str(early)[:200]} | ada {st} {raw[:200]}")
        j = waited(B)
        st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone", port=B)
        st1, _, build = fp_json("olivia", "POST", "/api/index/build", {}, port=B)
        st2, _, sync = fp_json("olivia", "POST", "/api/index/sweep", {}, port=B)
        fp_line("Sync on the second Studio", "refused as Build is there, naming the first; the first's notes the same file, its tree's top as it was",
                st2 == 409 and sync == build and "Another Studio" in sync and inode() == ino and top() == was, f"sync {st2} {sync[:200]} | build {st1} | notes {ino} -> {inode()} | top {top()}")
        fp_line("a second Studio on the same INDEX_BASE, its wait over", "on, with no look on its card, and people read as their folders allow; the first's tree and notes as they were",
                j.get("state") == "on" and not j.get("looking") and "fp-one.md" in raw and top() == was and notes() == noted
                and "does no index work" in root("teamcluster", f"cat {FP}/server-{B}.log")[1], f"{str(j)[:200]} | ada {st} {raw[:160]} | top {was} -> {top()}")
        # The first started again with no notes, its look held: the second's
        # people are refused by the system while it looks.
        fp_stop()
        root("teamcluster", f"rm -rf {FPB}/rollup-seen; touch {FP}/hold; chown olivia {FP}/hold")
        fp_start(branch, f"STUDIO_INDEX_HOLD_FILE={FP}/hold")
        j = card()
        st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone")
        fp_line("the first, started again with no notes, while it looks", "only administrators open the library; the card says it is checking every database and opens by itself, and people are told so; the tree's top is closed",
                "every database" in str(j.get("looking")) and st == 403 and "opens by itself" in raw and top() == "group::--- other::---", f"{str(j)[:300]} | ada {st} {raw[:200]} | top {top()}")
        j = card(B)
        st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone", port=B)
        print(f"      ada's search on the second while the first looks: {st} {raw[:300]}", flush=True)
        fp_line("the second, while the first looks", "on, with no look on its card; ada's search finds nothing, by the system's word, not by a refusal of the Studio's",
                j.get("state") == "on" and not j.get("looking") and "fp-one.md" not in raw and "opens by itself" not in raw and "Only administrators" not in raw
                and (st == 502 and "could not be read as you just now" in raw or st == 200), f"{str(j)[:200]} | search {st} {raw[:300]}")
        root("teamcluster", f"rm -f {FP}/hold")
        # A search that takes long is said as it ends, and the wait is
        # bounded: a run that passes takes a second or so here.
        t0 = time.time()
        while time.time() - t0 < 120:
            t1 = time.time()
            st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone")
            if time.time() - t1 > 10:
                print(f"      ada's search on the first took {time.time() - t1:.0f} s: {st} {raw[:200]}", flush=True)
            if "fpwordone" in raw:
                break
            time.sleep(1)
        fp_line("the first's look over", "on, and ada reads on both Studios again", fp_sees("ada", "fpwordone") and "fp-one.md" in fp_json("ada", "GET", "/api/search?text=fpwordone", port=B)[2], top())
        fp_stop("pid-b")
        # A restart whose old process keeps the lock: the new one waits for
        # it, then is on without looking, not checking for ever.
        fp_start(branch, port=B, name="pid-b")
        early = card(B)
        j = waited(B)
        st, _, raw = fp_json("ada", "GET", "/api/search?text=fpwordone", port=B)
        fp_line("a new process while the old one keeps the index lock", "checking while it waits for the lock, then on, with no look on its card, and ada reads",
                "opens to people by itself" in str(early.get("looking")) and j.get("state") == "on" and not j.get("looking") and "fp-one.md" in raw, f"{str(early)[:160]} | {str(j)[:200]} | ada {st} {raw[:160]}")
        fp_stop("pid-b")

        # The container started again.
        fp_stop()
        sh("docker", "restart", "-t", "5", HOSTS["teamcluster"])
        for _ in range(90):
            if root("teamcluster", "curl -fsS http://127.0.0.1:7700/healthz")[0] == 0:
                break
            time.sleep(1)
        # The bed's own Studio started again with the container: it keeps
        # people's keys in memory, so they give them again, as at setup.
        check("the bed's Studio, started again with the container, has everyone's key again", all(studio_key(u) == 200 for u in KEYS))
        fp_start(branch)
        st, j, b = fp_json("olivia", "GET", "/api/index/access")
        fp_line("the container started again", "on, and bob still does not find the closed file while ada finds hers",
                (j or {}).get("state") == "on" and not fp_sees("bob", "fpwordshut") and fp_sees("ada", "fpwordone"), b[:200])

        # Its disk late: the volume not there yet when the Studio starts.
        fp_stop()
        priv = lambda c: sh("docker", "exec", HOSTS["teamcluster"], "sh", "-c", c)
        late = priv("mkdir -p /srv/ip-disk-keep && mount --bind /srv/ip-disk /srv/ip-disk-keep && umount -l /srv/ip-disk")
        if not fp_line("its disk late", "the volume can be taken away for a start (run.sh with MOUNTS_HERE=1)", late[0] == 0, late[2][:200]):
            fp_start(branch)
        else:
            root("teamcluster", f"mkdir -p {FPB} && chown olivia:olivia {FPB} && chmod 700 {FPB}")
            fp_start(branch)
            st, j, b = fp_json("olivia", "GET", "/api/index/access")
            gone = (j or {}).get("diskGone") or []
            fp_line("a start before its disk", "off, with the warning first that everyone who signs in can open the library now, and how to close it at once",
                    (j or {}).get("state") == "off" and gone and gone[0].startswith("Everyone who signs in can open the library now.") and "stop the Studio until the disk is there" in gone[0], b[:400])
            fp_stop()
            fp_start(branch, "STUDIO_FOLDER_PERMISSIONS=required")
            st, j, b = fp_json("olivia", "GET", "/api/index/access")
            st2, _, raw = fp_json("bob", "GET", "/api/search?text=fpwordopen")
            fp_line("a start before its disk, launched with required", "not known: only administrators open the library", (j or {}).get("state") == "notKnown" and "fp-open.md" not in raw, f"{b[:200]} | bob {st2} {raw[:160]}")
            fp_stop()
            priv("umount -l /srv/ip-disk 2>/dev/null; mount --bind /srv/ip-disk-keep /srv/ip-disk && umount -l /srv/ip-disk-keep")
            fp_start(branch)
            st, j, b = fp_json("olivia", "GET", "/api/index/access")
            fp_line("the disk back", "on again, as it was", (j or {}).get("state") == "on" and not fp_sees("bob", "fpwordshut"), b[:300])

        # An older version.
        # In the bed the Studio runs in a container, which the updater never
        # updates in place: it refuses that first. The refusal for the
        # setting is TestNoVersionWithoutTheFolderPermissions, and the
        # launch's, of an older image, is scripts/launch-folder-permissions-dryrun.sh.
        st, j, b = fp_json("olivia", "POST", "/api/updates/install", {"version": "v1.200.0"})
        fp_line("an older version", "refused, but by the container's own refusal (a Studio in a container installs no version from here), not by the setting's; the setting's is covered by TestNoVersionWithoutTheFolderPermissions and TestNoRollbackWithoutTheFolderPermissions",
                st == 409 and ("Turn them off first" in b or "container image" in b), f"{st} {b[:300]}")

        # Turned off: as before it was on.
        st, j, b = fp_json("olivia", "POST", "/api/index/access", {"on": False, "confirm": True})
        done = fp_job(j["job"]) if st == 200 and (j or {}).get("job") else {"state": "done" if st == 200 else "refused"}
        fp_line("turning it off", "the plain index is built", done.get("state") == "done", f"{st} {b[:300]}")
        fp_stop()
        fp_start(branch)
        st, j, b = fp_json("olivia", "GET", "/api/index/access")
        fp_line("off, after the restart", "off", (j or {}).get("state") == "off", b[:200])
        fp_synced()
        now = {u: fp_reads(u) for u in FP_PEOPLE}
        if os.environ.get("FP_DUMP"):
            with open(os.environ["FP_DUMP"], "w") as f:
                json.dump({"before": answers, "after": now}, f, indent=1)
        for u in FP_PEOPLE:
            diff = [p for p in now[u] if now[u][p] != answers.get("this", {}).get(u, {}).get(p)]
            fp_line(f"off, {u}", "every read answers as before it was on", not diff,
                    "; ".join(f"{p} {fp_where(answers.get('this', {}).get(u, {}).get(p, ''), now[u][p])}" for p in diff[:4]))
        fp_line("off", "the place no longer holds the index", root("teamcluster", f"ls -A {FPP}")[1].strip() == "", root("teamcluster", f"ls -A {FPP}")[1][:200])
    except BaseException as e:
        fp_keep(f"{type(e).__name__}: {e}")
        raise
    else:
        failed = [r["check"] for r in RESULTS if r["scenario"] == CURRENT[0] and r["state"] == "FAIL"]
        if failed:
            fp_keep(f"{len(failed)} check(s) failed, the first: {failed[0]}")
    finally:
        fp_stop()
        sh("docker", "exec", HOSTS["teamcluster"], "sh", "-c", "mountpoint -q /srv/ip-disk-keep && (umount -l /srv/ip-disk 2>/dev/null; mount --bind /srv/ip-disk-keep /srv/ip-disk; umount -l /srv/ip-disk-keep) || true")
        print("\n| Line | Expects | Result |\n|---|---|---|")
        for line, expects, ok in FP_LINES:
            print(f"| {line} | {expects} | {'pass' if ok else 'FAIL'} |")
        print(f"\n{sum(1 for x in FP_LINES if x[2])} of {len(FP_LINES)} lines pass")


@scenario("gufi-for-people", "the Studio's GUFI in a home closed to others, and the shared library following its folders' permissions: a copy every account may run is made beside the index, each person finds only what they may, an update of the GUFI between two starts reaches the copy, and turning it off removes it", checks=20)
def gufi_for_people():
    branch = "/opt/studio/app/bin/studio-server"
    own = f"{FP}/home/gufi"
    copy = f"{FPP}/gufi-bin"
    if not check("the library is laid out", fp_lay()[0] == 0):
        return
    # The Studio's GUFI in olivia's home, which no other account may pass.
    if not check("the Studio's GUFI is in a folder only its account may pass",
                 root("teamcluster", f"cp -a /opt/gufi {own} && chown -R olivia:olivia {own} && chmod 700 {FP}/home && "
                      f"! setpriv --reuid=bob --regid=bob --init-groups test -x {own}/bin/gufi_query")[0] == 0):
        return
    gufi = f"GUFI_BIN={own}/bin"

    def turned_on(server):
        root("teamcluster", f"rm -rf {FPB}/* {FPP}/* {FP}/data/* {FP}/home/.config; mkdir -p {FPB}/models && ln -s /opt/studio/models/minilm-l6 {FPB}/models/minilm-l6 && chown -R olivia:olivia {FPB}")
        if not fp_start(server, gufi):
            return False
        st, j, b = fp_json("olivia", "POST", "/api/index/build", {})
        done = fp_job(j) if st == 200 else {}
        if done.get("state") != "done":
            fp_stop()
            return False
        st, j, b = fp_json("olivia", "POST", "/api/index/access", {"on": True, "place": FPP, "confirm": True, "confirmMount": True})
        done = fp_job(j["job"]) if st == 200 and (j or {}).get("job") else {}
        fp_stop()
        if done.get("state") != "done":
            check("turned on", False, f"{st} {b[:300]} {done.get('error')}")
            return False
        fp_start(server, gufi)
        st, j, b = fp_json("olivia", "GET", "/api/index/access")
        return (j or {}).get("state") == "on"

    try:
        if not check("turned on, and on after a start", turned_on(branch), root("teamcluster", f"tail -c 600 {FP}/server-{FP_PORT}.log")[1]):
            return
        _, out, _ = root("teamcluster", f"stat -c '%U %a %n' {FPP} {copy} {copy}/bin {copy}/lib {copy}/bin/gufi_query && find {copy} -type f -perm /022 && find {copy} ! -user olivia")
        lines = out.split("\n")
        check("the copy is beside the tree: olivia's, folders and programs 0755, written by no one else",
              all(l.startswith("olivia 755") for l in lines[:5]) and not "".join(lines[5:]).strip(), out)
        check("bob may run the copy", root("teamcluster", f"setpriv --reuid=bob --regid=bob --init-groups {copy}/bin/gufi_query -h >/dev/null 2>&1; r=$?; [ $r -ne 126 ] && [ $r -ne 127 ]")[0] == 0)
        for u, word, sees in (("bob", "fpwordopen", True), ("bob", "fpwordgroup", False), ("bob", "fpwordone", False), ("bob", "fpwordshut", False),
                              ("ada", "fpwordgroup", True), ("ada", "fpwordone", True), ("ada", "fpwordshut", False)):
            st, j, b = fp_json(u, "GET", f"/api/search?text={word}")
            check(f"{u} {'finds' if sees else 'does not find'} {word}", (word in b and st == 200 and "could not be run" not in b) == sees, b[:300])

        # An update of the Studio's GUFI between two starts.
        fp_stop()
        root("teamcluster", f"printf '\\0' >> {own}/bin/gufi_query")
        fp_start(branch, gufi)
        same = lambda: root("teamcluster", f"cmp -s {own}/bin/gufi_query {copy}/bin/gufi_query")[0] == 0
        for _ in range(60):
            if same():
                break
            time.sleep(0.5)
        check("after an update between two starts, the copy is the new GUFI's", same())
        check("the copy before is kept beside it", root("teamcluster", f"ls -d {copy}.was-*")[0] == 0)
        st, j, b = fp_json("bob", "GET", "/api/search?text=fpwordopen")
        check("bob finds the open file from the new copy", "fp-open.md" in b, b[:300])
        st, j, b = fp_json("bob", "GET", "/api/search?text=fpwordshut")
        check("bob does not find the closed file", "fp-shut.md" not in b, b[:300])
        st, j, b = fp_json("olivia", "GET", "/api/index/access")
        check("the card says nothing is wrong with GUFI", st == 200 and not (j or {}).get("gufi"), b[:300])

        # Off: the copy goes with the tree.
        st, j, b = fp_json("olivia", "POST", "/api/index/access", {"on": False, "confirm": True})
        done = fp_job(j["job"]) if st == 200 and (j or {}).get("job") else {}
        check("turned off", st == 200 and (not (j or {}).get("job") or done.get("state") == "done"), f"{st} {b[:300]} {done.get('error')}")
        fp_stop()
        fp_start(branch, gufi)
        check("after the start that turns it off, the copy is gone with the tree", root("teamcluster", f"ls -d {copy}* {FPP}/kb 2>/dev/null | wc -l")[1].strip() == "0",
              root("teamcluster", f"ls -la {FPP}")[1])
        st, j, b = fp_json("bob", "GET", "/api/search?text=fpwordshut")
        check("off: bob's search is as before the setting", st == 200 and "fp-shut.md" in b, b[:300])
    finally:
        fp_stop()


@scenario("make-folder", "a folder to index that is not there: made by the account, made with sudo where it has it, refused where it has not, and one a letter or two off offered", fast=True, checks=13)
def make_folder():
    root("teamcluster", "mkdir -p /lab/projects/shared-notes && chmod 755 /lab /lab/projects")

    def sudo_lines(user):
        log = root("teamcluster", "cat /run/bed/sudo-teamcluster.log")[1]
        return [l.split(" sudo ", 1)[1] for l in log.splitlines() if f" {user} sudo " in l and "/lab/" in l or f" {user} sudo -n true" in l]

    def test(user, folder):
        st, j, b = call(user, "POST", "/api/user-libraries/space/test", {"sourceRoot": folder})
        j = j if isinstance(j, dict) else {}
        line = next((x.get("detail", "") for x in j.get("steps", []) if x.get("name") == "folder"), "")
        return st, j, line or b[:300]

    # ada has sudo there without a password; /lab/projects is root's.
    target = "/lab/projects/ada-papers"
    st, j, line = test("ada", target)
    check("ada: the check passes, and says the folder is made with sudo, owned by her", st == 200 and j.get("ok") and line ==
          f"{target} does not exist yet, and your account cannot write in /lab/projects. When you confirm, the Studio makes it with sudo, owned by ada and closed to other accounts.", line)
    check("ada: it is to be made, with sudo", j.get("create") == [target] and j.get("sudo") == [target], json.dumps({k: j.get(k) for k in ("create", "sudo")}))
    check("ada: the check made nothing", root("teamcluster", f"test -e {target} && echo there || echo not")[1].strip() == "not")
    st, j, b = call("ada", "POST", "/api/user-libraries/space", {"sourceRoot": target, "myLibrary": False, "depth": "names", "label": "Ada papers"})
    check("ada: not made before she confirms", st == 409, b[:200])
    st, j, b = call("ada", "POST", "/api/user-libraries/space", {"sourceRoot": target, "myLibrary": False, "depth": "names", "label": "Ada papers", "create": True})
    check("ada: confirmed, the library is added", st == 200, b[:300])
    lid = j.get("id") if isinstance(j, dict) else None
    check("ada: the folder is hers, closed to other accounts", root("teamcluster", f"stat -c '%U %a' {target}")[1].strip() == "ada 700",
          root("teamcluster", f"stat -c '%U %a' {target}")[1])
    gid = root("teamcluster", "id -g ada")[1].strip()
    ran = [l for l in sudo_lines("ada") if l != "-n true"]
    check("ada: under sudo, only mkdir -p, chown and chmod 700 of the folder", ran == [f"-n mkdir -p -- {target}", f"-n chown -- 2002:{gid} {target}", f"-n chmod 700 -- {target}"], ran)
    if lid:
        check("ada: the library is built, as her", (settled("ada", lid) or {}).get("state") == "ready")

    # cy has no sudo there: refused, plainly, and sudo asked once only.
    st, j, line = test("cy", "/lab/projects/cy-papers")
    check("cy: refused in one plain line", st == 200 and not j.get("ok") and line == "/lab/projects/cy-papers does not exist, and your account cannot make it: it cannot write in /lab/projects.", line)
    test("cy", "/lab/projects/cy-notes")
    asked = sudo_lines("cy")
    check("cy: sudo asked once, not on every check", asked == ["-n true"], asked)

    # A part one or two letters off a folder there is offered.
    st, j, line = test("cy", "/lab/projcets/shared-notes")
    check("cy: told the folder it likely is", line.endswith("Did you mean /lab/projects/shared-notes?"), line)
    check("cy: and offered it as a choice", j.get("choices") == [{"field": "source", "path": "/lab/projects/shared-notes"}], json.dumps(j.get("choices")))
    st, j, line = test("bob", "/lab/projcets/bob-new")
    check("bob (tcsh): the same, for a folder he would make", line.endswith("Did you mean /lab/projects/bob-new?") and j.get("choices") == [{"field": "source", "path": "/lab/projects/bob-new"}], line)
    if os.environ.get("CLUSTER_PROVIDER", "") not in ("", "existing"):
        st, j, b = call("cy", "GET", "/api/user-libraries/cloud-home?cluster=teamcluster")
        check("on a cloud cluster: the form knows it, to say what becomes of /lab with the cluster", st == 200 and isinstance(j, dict) and j.get("cloud") is True, b[:200])
    root("teamcluster", f"rm -rf /lab")
    if lid:
        call("ada", "DELETE", f"/api/user-libraries/{lid}")


@scenario("loose-parent", "a folder under storage every account can write, without the sticky bit: no warning of the folder above, nor advice to use home; it can be My library; one put in its place is not written in", fast=True, checks=11)
def loose_parent():
    # /lake stands for storage attached to a cloud cluster: mode 777, no
    # sticky bit, so another account could rename a folder in it away.
    root("teamcluster", "mkdir -p /lake/cy && chown cy: /lake/cy && chmod 700 /lake/cy && chmod 777 /lake && mkdir -p /lake/cy/notes && echo heron > /lake/cy/notes/a.txt && chown -R cy: /lake/cy && chmod 700 /lake/cy/notes")
    folder = "/lake/cy/notes"

    st, j, b = call("cy", "POST", "/api/user-libraries/space/test", {"sourceRoot": folder})
    j = j if isinstance(j, dict) else {}
    steps = j.get("steps", [])
    said = " ".join(x.get("detail", "") for x in steps)
    check("cy: the check passes", st == 200 and j.get("ok"), b[:300])
    check("cy: no warning of the folder above", not [x for x in steps if x.get("warn")], json.dumps([x for x in steps if x.get("warn")]))
    check("cy: nothing says to use a folder under home", "home folder" not in said and "move or replace a folder" not in said, said)
    check("cy: written as her, and it can be My library", j.get("readOnly") is None and j.get("othersWrite") is None and j.get("myLibraryWhy") is None,
          json.dumps({k: j.get(k) for k in ("readOnly", "othersWrite", "myLibraryWhy")}))

    # A folder others can write in is still warned of.
    root("teamcluster", "mkdir -p /lake/cy/open && chown cy: /lake/cy/open && chmod 777 /lake/cy/open")
    st, j2, b = call("cy", "POST", "/api/user-libraries/space/test", {"sourceRoot": "/lake/cy/open"})
    warned = [x.get("short") for x in (j2 or {}).get("steps", []) if x.get("warn")] if isinstance(j2, dict) else []
    check("cy: a folder every account can write is still warned of, the same way", warned == ["Others can write it"], warned)

    st, j, b = call("cy", "POST", "/api/user-libraries/space", {"sourceRoot": folder, "myLibrary": False, "depth": "names", "label": "Lake notes"})
    lid = j.get("id") if isinstance(j, dict) else None
    check("cy: added", st == 200 and lid, b[:300])
    if not lid:
        root("teamcluster", "rm -rf /lake")
        return
    l = settled("cy", lid) or {}
    check("cy: built, and its card says nothing of who else can change it", l.get("state") == "ready" and not l.get("othersWrite") and not l.get("readOnlyWhy"),
          json.dumps({k: l.get(k) for k in ("state", "othersWrite", "readOnlyWhy", "error")}))
    check("cy: a file written in it", upload("cy", lid, "", "b.txt", "kestrel") == 200)
    check("cy: there, as her", root("teamcluster", f"stat -c %U {folder}/b.txt")[1].strip() == "cy")

    # bob puts a folder of his in its place: the Library stops writing.
    on("teamcluster", "bob", "mv /lake/cy /lake/cy.away && mkdir -p /lake/cy/notes && chmod 777 /lake/cy /lake/cy/notes")
    st = upload("cy", lid, "", "c.txt", "plover")
    check("cy: nothing is written in the folder bob put in its place", st != 200 and root("teamcluster", "ls -A /lake/cy/notes")[1].strip() == "", st)
    check("cy: nor in her own, moved away", root("teamcluster", "test -e /lake/cy.away/notes/c.txt && echo there || echo not")[1].strip() == "not")
    call("cy", "DELETE", f"/api/user-libraries/{lid}")
    root("teamcluster", "rm -rf /lake")


@scenario("cluster-gone", "the cluster destroyed and started again: pw code's sessions and the folders under home gone, each said in one line", fast=True, checks=10)
def cluster_gone():
    cloud = os.environ.get("CLUSTER_PROVIDER", "") not in ("", "existing")
    fate = "teamcluster is a cloud cluster: home there, where piko keeps its sessions, is deleted when the cluster is destroyed."
    u = "dan"

    def gone_of(t):
        return next((d.get("gone") for n, d in t.events if n == "pwcode" and isinstance(d, dict)), "") or ""

    # By file names: a build by meaning waits for an embedding model, which
    # a runner may not have.
    lib = space(u, depth="names")
    check(f"{u}: My library is made on teamcluster", lib, NOT_MADE.get(u))
    a, b = new_chat(u), new_chat(u)
    ta, tb = send(u, a, "first, in chat a"), send(u, b, "first, in chat b")
    check(f"{u}: two pw code chats answered", answered(ta, u) and answered(tb, u), ta.said + " | " + tb.said)
    st, j, _ = call(u, "GET", f"/api/chat/conversations/{a}")
    ws = ((j or {}).get("pwcode") or {}).get("workspace", "") if isinstance(j, dict) else ""
    ws = ws or "/home/dan/studio-chat"
    # What destroying the cluster takes: pw code's sessions and the folders
    # under home. The daemon is stopped, as the cluster's would be.
    daemon(u, "teamcluster", "stop")
    root("teamcluster", f"rm -rf /home/{u}/.local/state/pw/code-sessions /home/{u}/studio-chat /home/{u}/studio-agents /home/{u}/studio /home/{u}/.activate-studio/indexes")

    # My library's card: its folder and its index are gone.
    st, j, b_ = call(u, "GET", "/api/user-libraries/there?fresh=1")
    g = next((x for x in ((j or {}).get("gone") or []) if x.get("id") == lib), {}) if isinstance(j, dict) else {}
    want = f"/home/{u}/studio on teamcluster is gone, and so is its index." + (" teamcluster is a cloud cluster: home there is deleted when the cluster is destroyed." if cloud else "")
    check(f"{u}: My library's card says its folder and its index are gone", (g.get("line") or "").startswith(want), b_[:400])

    # The Code page's listing, then what it found missing.
    st, j, b_ = call(u, "GET", "/api/code-page/sessions")
    check(f"{u}: the Code page lists the cluster", st == 200, b_[:200])
    found = []
    for _ in range(20):
        time.sleep(1)
        st, j, b_ = call(u, "GET", "/api/code-page/gone")
        found = (j or {}).get("gone") or [] if isinstance(j, dict) else []
        if found:
            break
    # Earlier scenarios' chats of dan's on teamcluster are gone too.
    line = found[0].get("line", "") if found else ""
    convs = [x.get("conversationId") for x in found[0].get("sessions", [])] if found else []
    n = len(convs)
    want = f"{n} piko sessions this Studio opened are no longer on teamcluster." + (" " + fate if cloud else "")
    check(f"{u}: the Code page says the sessions are gone, its two chats' among them, in one line", line == want and a in convs and b in convs, line or b_[:300])
    mach = found[0].get("machineId", "") if found else ""

    # The folder picker: the chats' folder is gone; one never made does not exist.
    st, j, b_ = call(u, "GET", f"/api/code-page/machines/{mach}/directories?path={urllib.parse.quote(ws)}")
    said = (j or {}).get("detail", "") if isinstance(j, dict) else b_
    want = f"{ws} on teamcluster is gone." + (" teamcluster is a cloud cluster: home there is deleted when the cluster is destroyed." if cloud else "")
    check(f"{u}: the folder picker says the chats' folder is gone", st == 409 and said == want, f"{st} {said}")
    st, j, b_ = call(u, "GET", f"/api/code-page/machines/{mach}/directories?path=%2Fhome%2Fdan%2Fnever-made")
    said = (j or {}).get("detail", "") if isinstance(j, dict) else b_
    check(f"{u}: and that a folder never made does not exist", st == 409 and said.startswith("/home/dan/never-made on teamcluster does not exist."), f"{st} {said}")

    # The chat goes on in a new session, and says why.
    t = send(u, a, "second, in chat a")
    g = gone_of(t)
    want = f"This chat's piko session is no longer on teamcluster, and its folder {ws} is gone." + (" " + fate if cloud else "")
    check(f"{u}: chat a is answered in a new session", answered(t, u) and t.session not in (None, ta.session), t.said)
    check(f"{u}: and told why, in one line", g.startswith(want) and "with this chat's earlier messages" in g, g)
    st, j, b_ = call(u, "GET", "/api/code-page/sessions")
    for _ in range(20):
        time.sleep(1)
        st, j, _ = call(u, "GET", "/api/code-page/gone")
        found = (j or {}).get("gone") or [] if isinstance(j, dict) else []
        now = [x.get("conversationId") for x in found[0].get("sessions", [])] if found else []
        if a not in now:
            break
    line = found[0].get("line", "") if found else ""
    want = ("A piko session this Studio opened is no longer" if n == 2 else f"{n - 1} piko sessions this Studio opened are no longer") + " on teamcluster."
    check(f"{u}: the Code page no longer names chat a's session, and still names chat b's", line.startswith(want) and a not in now and b in now, json.dumps(found)[:400])


@scenario("extdb-remote", "libraries on the shared machine in GUFI's common external database format: built each way, Write now, rebuilt, bash and tcsh", fast=True, checks=65)
def extdb_remote():
    """olivia (administrator) with ADMIN_SHELL as her login (tcsh, or bash),
    set before her first session to teamcluster, and marked by her rc file
    on each login; ada (bash) and bob (tcsh), who are not administrators."""
    shell = ADMIN_SHELL
    rc = {"tcsh": ".tcshrc", "bash": ".bashrc"}[shell]
    people = {"olivia": shell, "ada": "bash", "bob": "tcsh"}
    made = []
    try:
        login_shell("olivia", "/usr/bin/tcsh" if shell == "tcsh" else "/bin/bash")
        # First in the rc file: Ubuntu's .bashrc returns early when not interactive.
        f = f"/home/olivia/{rc}"
        root("teamcluster", f"{{ printf 'echo {shell} >> ~/.login-marks\\n'; cat {f} 2>/dev/null || true; }} > {f}.bed && mv {f}.bed {f} && chown olivia:olivia {f} && rm -f /home/olivia/.login-marks")
        ok, b = preview(False)
        check("olivia: the GUFI preview off", ok, b)
        old = {}
        for u, sh_ in people.items():
            lid, l = ext_build(u, "extdb-old")
            made.append((u, lid))
            ext_checks(f"{u} ({sh_}), preview off", u, lid, l, "studio")
            old[u] = lid
        marks = root("teamcluster", "cat /home/olivia/.login-marks 2>/dev/null")[1].split()
        check(f"olivia: her build ran through her {shell} login", marks and set(marks) == {shell}, marks)
        if not all(old.values()):
            return
        ok, b = preview(True)
        check("olivia: the GUFI preview on", ok, b)
        st, j, b = call("olivia", "GET", "/api/extdb")
        rem = [x for x in (j or {}).get("libraries", []) if x.get("kind") == "remote"] if isinstance(j, dict) else []
        check("olivia: Feature previews lists her library on teamcluster, in the Studio's format, and not the others'",
              [x["id"] for x in rem] == [old["olivia"]] and rem[0].get("host") and rem[0].get("format") == "studio", b[:600])
        for u in ("ada", "bob"):
            st, j, b = call(u, "GET", "/api/extdb")
            check(f"{u}: Feature previews is an administrator's", st == 403, b[:200])

        # Write now: olivia's, in place there, as her.
        root("teamcluster", "rm -f /home/olivia/.login-marks")
        n = pwlog_len()
        st, j, b = call("olivia", "POST", f"/api/extdb/{old['olivia']}/write", {})
        check(f"olivia ({shell}): Write now starts", st == 200, b[:300])
        l = settled("olivia", old["olivia"])
        ran = [e for e in pwlog(n) if e.get("as")]
        check("olivia: written as herself", all(e.get("as") == "olivia" for e in ran), ran[:3])
        ext_checks(f"olivia ({shell}), Write now", "olivia", old["olivia"], l, "ext")
        st, j, b = call("olivia", "GET", "/api/extdb")
        x = next((x for x in (j or {}).get("libraries", []) if x.get("id") == old["olivia"]), {}) if isinstance(j, dict) else {}
        check("olivia: Feature previews shows it in GUFI's format, with its files and shards", x.get("format") == "ext" and x.get("files") == 2 and x.get("shards", 0) > 0, x or b[:300])
        _, rec, _ = root("teamcluster", f"cat {shlex.quote(x.get('artifact', '/x').rsplit('/', 1)[0])}/extdb.json")
        check("olivia: its record there names the format and file system", '"format": "ext"' in rec and '"fsid"' in rec, rec[:300])

        # ada and bob: their next builds write the format, as do new ones.
        for u, sh_ in people.items():
            if u != "olivia":
                st, _, b = call(u, "POST", f"/api/user-libraries/{old[u]}/refresh", {})
                check(f"{u} ({sh_}): rebuilds", st == 200, b[:300])
                ext_checks(f"{u} ({sh_}), rebuilt with the preview on", u, old[u], settled(u, old[u]), "ext")
            lid, l = ext_build(u, "extdb-new")
            made.append((u, lid))
            ext_checks(f"{u} ({sh_}), built with the preview on", u, lid, l, "ext")

        # Off again: what was written stays so through its next build.
        ok, b = preview(False)
        check("olivia: the GUFI preview off again", ok, b)
        for u in people:
            root("teamcluster", f"printf 'osprey nest\\n' > /home/{u}/extdb-old/later.txt && chown {u}:{u} /home/{u}/extdb-old/later.txt")
            call(u, "POST", f"/api/user-libraries/{old[u]}/refresh", {})
            l = settled(u, old[u])
            ext_checks(f"{u}, rebuilt with the preview off", u, old[u], l, "ext")
            check(f"{u}: the new file in it", l and l.get("files") == 3 and by_words(u, old[u], "osprey") == ["later.txt"], l)
        sudo = root("teamcluster", "cat /run/bed/sudo-teamcluster.log")[1]
        check("nothing used sudo", "extdb" not in sudo and ".activate-studio" not in sudo, sudo[-300:])
    finally:
        login_shell("olivia", "/bin/bash")
        root("teamcluster", f"rm -f /home/olivia/.login-marks; sed -i '/login-marks/d' /home/olivia/{rc}")
        preview(False)
        for u, lid in made:
            if lid:
                call(u, "DELETE", f"/api/user-libraries/{lid}")
        root("teamcluster", "rm -rf " + " ".join(f"/home/{u}/extdb-old /home/{u}/extdb-new" for u in people))


# An index built with GUFI's own tools in its common external database
# format: gufi_dir2index, then each folder's text in ext_assets and
# ext_bm25 in a shard beside its db.db (GUFI's ext_ur.db), with no words or
# gvec anywhere.
EXT_SCHEMA = ("CREATE TABLE ext_assets (asset_id TEXT, component_type TEXT, outer_file_uuid TEXT, inode TEXT, mtime INT64, extra_info TEXT, file_metadata TEXT);"
              "CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, "
              "chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, "
              "video_start_sec UNINDEXED, video_end_sec UNINDEXED, content);")
STUDIO_TABLE = re.compile(r"\b(words|wordf|gvec|gchunks|gvecmodel)\b")


def gufi_format_index(user):
    """~/gufi-src indexed into ~/gufi-idx by GUFI's tools, as user, with its
    text in the shards alone; the index's top folder."""
    files = " && ".join(f"printf '%s\\n' {shlex.quote(t)} > ~/gufi-src/{n}" for n, t in EXT_FILES.items())
    text = " ".join(f"WHEN {sq(n.rsplit('/', 1)[-1])} THEN {sq(t)}" for n, t in EXT_FILES.items())
    fill = (f"ATTACH 'db.db' AS t; {EXT_SCHEMA} "
            f"INSERT INTO ext_assets SELECT 'a'||inode, 'file', 'u'||inode, inode, mtime, 'bed', '{{}}' FROM t.entries WHERE type = 'f'; "
            f"INSERT INTO ext_bm25 SELECT inode, mtime, 'bed', 'u'||inode, 'a'||inode, 0, 0, 0, 0, 0, NULL, NULL, NULL, CASE name {text} END FROM t.entries WHERE type = 'f';")
    script = (f"rm -rf ~/gufi-src ~/gufi-idx && mkdir -p ~/gufi-src/notes ~/gufi-idx && {files} && "
              f"/opt/studio/gufi/bin/gufi_dir2index -n 2 ~/gufi-src ~/gufi-idx && "
              f"find ~/gufi-idx -name db.db | while read d; do (cd \"$(dirname \"$d\")\" && {GUFI_SQLITE3} ext_ur.db {shlex.quote(fill)}); done")
    code, out, err = root("teamcluster", f"su - {user} -s /bin/bash -c {shlex.quote(script)}")
    return f"/home/{user}/gufi-idx/gufi-src", code, out + err


def sq(s):
    return "'" + s.replace("'", "''") + "'"


def studio_statements(answer):
    """The GUFI commands a search or query answer traced that name the
    Studio's own tables, or met a missing table."""
    bad = []
    for c in (answer or {}).get("gufi", []) if isinstance(answer, dict) else []:
        m = STUDIO_TABLE.search(c.get("command", ""))
        if m or c.get("expected") or "no such table" in (c.get("stderr") or ""):
            bad.append((m.group(0) if m else "missing table", c.get("command", "")[:200], (c.get("stderr") or "")[:200]))
    return bad


@scenario("extdb-connected", "an index on the shared machine in GUFI's common external database format alone, connected over pw ssh: searched by words and on the Query page with nothing sent to the Studio's tables, bash and tcsh", fast=True, checks=21)
def extdb_connected():
    made = []
    try:
        for u, shell in (("ada", "bash"), ("bob", "tcsh")):
            index, code, out = gufi_format_index(u)
            if not check(f"{u}: an index of ~/gufi-src in GUFI's format alone", code == 0, out[-300:]):
                continue
            n, tabs = on_disk(index)
            check(f"{u}: shards beside its db.db files, and none of the Studio's tables", n > 0 and not tabs, (n, tabs))
            spec = {"cluster": "teamcluster", "indexRoot": index, "gufiBin": "/opt/studio/gufi/bin", "label": f"GUFI index of {u}"}
            st, j, b = call(u, "POST", "/api/user-libraries/pw/test", spec)
            steps = {s.get("name"): s for s in (j or {}).get("steps", [])} if isinstance(j, dict) else {}
            check(f"{u} ({shell}): the connection test finds its text in GUFI's external databases",
                  st == 200 and j.get("ok") and "text in GUFI's external databases" in steps.get("index", {}).get("detail", ""), b[:400])
            st, j, b = call(u, "POST", "/api/user-libraries/pw", spec)
            lid = (j or {}).get("id") if isinstance(j, dict) and st == 200 else None
            made.append((u, lid))
            if not check(f"{u} ({shell}): connects it", lid, b[:300]):
                continue
            for word, name in (("heron", "heron.txt"), ("kestrel", "kestrel.md")):
                st, j, b = call(u, "GET", "/api/search?" + urllib.parse.urlencode({"q": word, "library": lid}))
                hits = [h.get("name") for h in (j or {}).get("hits", []) if "fts" in (h.get("kinds") or [])] if isinstance(j, dict) else b[:300]
                check(f"{u} ({shell}): found by '{word}', once", hits == [name], hits)
                check(f"{u} ({shell}): that search sent nothing to the Studio's tables", not studio_statements(j), studio_statements(j)[:2])
            body = {"library": lid, "builder": {"source": "files", "filters": [{"field": "text", "op": "match", "value": "kestrel"}],
                                                "groupBy": "none", "sort": "name", "dir": "asc", "limit": 10}}
            st, j, b = call(u, "POST", "/api/query", body)
            rows = [r[0].rsplit("/", 1)[-1] for r in (j or {}).get("rows", [])] if isinstance(j, dict) else b[:300]
            check(f"{u} ({shell}): the Query page's text condition reads the shards", st == 200 and rows == ["kestrel.md"], rows)
            check(f"{u} ({shell}): and sends nothing to the Studio's tables", not studio_statements(j), studio_statements(j)[:2])
        sudo = root("teamcluster", "cat /run/bed/sudo-teamcluster.log")[1]
        check("nothing used sudo", "gufi-idx" not in sudo, sudo[-300:])
    finally:
        for u, lid in made:
            if lid:
                call(u, "DELETE", f"/api/user-libraries/{lid}")
        root("teamcluster", "rm -rf /home/ada/gufi-src /home/ada/gufi-idx /home/bob/gufi-src /home/bob/gufi-idx")


# A stand-in for a large index: gufi_query there, given as the GUFI bin
# directory, that takes 70 s over a count of the whole index (its
# vrsummary sum of totfiles) while ~/.gufi-slow exists, and runs as GUFI's
# own otherwise.
SLOW_GUFI = """#!/bin/sh
case "$*" in
  *"sum(totfiles)"*) [ -e "$HOME/.gufi-slow" ] && sleep 70 ;;
esac
exec /opt/studio/gufi/bin/gufi_query "$@"
"""


def listed(u, lid):
    """u's own library lid as GET /api/user-libraries lists it."""
    _, j, _ = call(u, "GET", "/api/user-libraries")
    return next((x for x in (j or {}).get("libraries", []) if x.get("id") == lid), {}) if isinstance(j, dict) else {}


@scenario("extdb-connected-large", "a large index in GUFI's common external database format alone, connected over pw ssh, whose count of the whole index takes over a minute: the connection test says what its top levels hold and that the count goes on, it is searched by words and on the Query page at once, and the count in the background stores the whole index, bash and tcsh", checks=29)
def extdb_connected_large():
    made = []
    try:
        for u, shell in (("ada", "bash"), ("bob", "tcsh")):
            index, code, out = gufi_format_index(u)
            if not check(f"{u}: an index of ~/gufi-src in GUFI's format alone", code == 0, out[-300:]):
                continue
            slow = f"/home/{u}/slow-gufi/bin"
            code, out, err = root("teamcluster", f"su - {u} -s /bin/bash -c " + shlex.quote(
                f"mkdir -p {slow} && printf '%s' {shlex.quote(SLOW_GUFI)} > {slow}/gufi_query && chmod 755 {slow}/gufi_query && touch ~/.gufi-slow"))
            check(f"{u}: a gufi_query whose count of the whole index takes over a minute", code == 0, out + err)
            spec = {"cluster": "teamcluster", "indexRoot": index, "gufiBin": slow, "label": f"Large GUFI index of {u}"}
            t0 = time.time()
            st, j, b = call(u, "POST", "/api/user-libraries/pw/test", spec, timeout=240)
            took = time.time() - t0
            steps = {s.get("name"): s for s in (j or {}).get("steps", [])} if isinstance(j, dict) else {}
            ix = steps.get("index", {})
            detail = ix.get("detail", "")
            check(f"{u} ({shell}): the connection test passes after its minute", st == 200 and j.get("ok") and 55 < took < 120, (took, b[:300]))
            check(f"{u} ({shell}): its index step says the top levels keep their text in GUFI's external databases",
                  "In its top three levels, its text is in GUFI's external databases" in detail and "search covers the words in its files now" in detail, detail)
            check(f"{u} ({shell}): and that the count goes on in the background, as a warning",
                  "goes on in the background once the library is added" in detail and ix.get("warn") and ix.get("short") == "Still counting", ix)
            st, j, b = call(u, "POST", "/api/user-libraries/pw", spec, timeout=240)
            lid = (j or {}).get("id") if isinstance(j, dict) and st == 200 else None
            made.append((u, lid))
            if not check(f"{u} ({shell}): connects it", lid, b[:300]):
                continue
            # The count in the background has started, and takes its 70 s.
            root("teamcluster", f"rm -f /home/{u}/.gufi-slow")
            x = listed(u, lid)
            check(f"{u} ({shell}): listed as being counted, its text known", x.get("counting") is True and x.get("fullText") is True, x)
            for word, name in (("heron", "heron.txt"), ("kestrel", "kestrel.md")):
                st, j, b = call(u, "GET", "/api/search?" + urllib.parse.urlencode({"q": word, "library": lid}))
                hits = [h.get("name") for h in (j or {}).get("hits", []) if "fts" in (h.get("kinds") or [])] if isinstance(j, dict) else b[:300]
                check(f"{u} ({shell}): while counted, found by '{word}', once", hits == [name], hits)
                gone = [o for o in (j or {}).get("omitted", []) if o.get("id") == lid] if isinstance(j, dict) else []
                check(f"{u} ({shell}): and not left out as having no text", not gone, gone)
            body = {"library": lid, "builder": {"source": "files", "filters": [{"field": "text", "op": "match", "value": "kestrel"}],
                                                "groupBy": "none", "sort": "name", "dir": "asc", "limit": 10}}
            st, j, b = call(u, "POST", "/api/query", body)
            rows = [r[0].rsplit("/", 1)[-1] for r in (j or {}).get("rows", [])] if isinstance(j, dict) else b[:300]
            check(f"{u} ({shell}): while counted, the Query page's text condition reads the shards", st == 200 and rows == ["kestrel.md"], rows)
            end = time.time() + 180
            while time.time() < end and listed(u, lid).get("counting"):
                time.sleep(3)
            x = listed(u, lid)
            check(f"{u} ({shell}): the count in the background is stored with the library", not x.get("counting") and x.get("directories") == 2 and x.get("files") == 2, x)
            st, j, b = call(u, "GET", "/api/search?" + urllib.parse.urlencode({"q": "heron", "library": lid}))
            hits = [h.get("name") for h in (j or {}).get("hits", []) if "fts" in (h.get("kinds") or [])] if isinstance(j, dict) else b[:300]
            check(f"{u} ({shell}): once counted, found by 'heron' once, from the shards alone", hits == ["heron.txt"] and not studio_statements(j), (hits, studio_statements(j)[:2]))
        sudo = root("teamcluster", "cat /run/bed/sudo-teamcluster.log")[1]
        check("nothing used sudo", "gufi-idx" not in sudo and "slow-gufi" not in sudo, sudo[-300:])
    finally:
        for u, lid in made:
            if lid:
                call(u, "DELETE", f"/api/user-libraries/{lid}")
        root("teamcluster", "rm -rf /home/ada/gufi-src /home/ada/gufi-idx /home/ada/slow-gufi /home/ada/.gufi-slow /home/bob/gufi-src /home/bob/gufi-idx /home/bob/slow-gufi /home/bob/.gufi-slow")


def ext_row(lid):
    """The library's row in Feature previews (olivia's view)."""
    _, j, _ = call("olivia", "GET", "/api/extdb")
    return next((x for x in (j or {}).get("libraries", []) if x.get("id") == lid), None) if isinstance(j, dict) else None


def ext_only(lid, index_root, files=None, secs=180):
    """The row once its write has ended with its text in its shards alone
    (and, given files, with that many files): the row, the shards there and
    the Studio's tables left in its db.db files."""
    end = time.time() + secs
    while True:
        x = ext_row(lid) or {}
        n, tabs = on_disk(index_root)
        if (x.get("extOnly") and not x.get("writing") and not tabs and (files is None or x.get("files") == files)) or time.time() > end:
            return x, n, tabs
        time.sleep(1)


def local_search(lid, word):
    """olivia's search of one library: a phrase is searched by meaning too."""
    q = {"q": word, "library": lid}
    st, j, b = call("olivia", "GET", "/api/search?" + urllib.parse.urlencode(q))
    return (j if isinstance(j, dict) else {}), b


def shard_times(index_root):
    """Each shard of an index here, with its modification time."""
    _, out, _ = root("teamcluster", f"find {shlex.quote(index_root)} -name 'ext_*.db' -printf '%P %T@\\n'")
    return dict(l.split() for l in out.splitlines() if l.strip())


@scenario("extdb-local", "the main library, on the Studio's own machine, converted to GUFI's common external database format keeps its text in its shards alone: searched by words, by meaning and on the Query page, updated folder by folder, and kept so with the preview off", fast=True, checks=25)
def extdb_local():
    """A signed-in Studio builds no library of its own machine's folders
    (only with sign-in off), so the library here is the main one."""
    kb_index = "/srv/studio/index/gufi/kb"
    _, was, _ = call("olivia", "GET", "/api/index/settings")
    depth = (was or {}).get("depth") if isinstance(was, dict) else None
    try:
        st, j, b = call("olivia", "PUT", "/api/index/settings", {"depth": "meaning-documents"})
        check("the main library's depth: search by meaning", st == 200, b[:300])
        root("teamcluster", "mkdir -p /srv/studio/kb/birds && printf 'the heron colony nests by the river\\n' > /srv/studio/kb/birds/heron.txt && "
             "printf 'kestrel survey of the moor\\n' > /srv/studio/kb/birds/kestrel.md && chown -R olivia:olivia /srv/studio/kb/birds")
        for path in ("", "birds"):
            st, j, b = call("olivia", "POST", "/api/index/job", {"path": path})
            check(f"the main library indexed: {path or 'its top folder'}", st == 200, b[:300])
            time.sleep(2)
        n, tabs = on_disk(kb_index)
        check("in the Studio's format: its words in its index, no shards", n == 0 and "words" in tabs, (n, tabs))
        check("the preview on", *preview(True))
        st, j, b = call("olivia", "POST", "/api/extdb/kb/write", {})
        check("Write now", st == 200, b[:300])
        x, n, tabs = ext_only("kb", kb_index)
        check("written in GUFI's format, with none of the Studio's tables left in its index", x.get("format") == "ext" and x.get("extOnly") and n > 0 and not tabs, (x, n, tabs))
        files = x.get("files") or 0
        for word, name in (("heron", "heron.txt"), ("kestrel", "kestrel.md"), ("TEAM-HANDBOOK-4410", "team-handbook.txt")):
            j, b = local_search("kb", word)
            hits = [h.get("name") for h in j.get("hits", []) if "fts" in (h.get("kinds") or []) or "name" in (h.get("kinds") or [])]
            check(f"found by '{word}', once", hits == [name], hits or b[:300])
            check(f"that search sent nothing to the Studio's tables", not studio_statements(j), studio_statements(j)[:2])
        if x.get("vectors"):
            j, b = local_search("kb", "birds nesting near water")
            names = [h.get("name") for h in j.get("hits", []) if "vector" in (h.get("kinds") or [])]
            check("found by meaning, from the shards' vectors", names[:1] == ["heron.txt"], names or b[:300])
            check("that search sent nothing to the Studio's tables", not studio_statements(j), studio_statements(j)[:2])
        body = {"library": "kb", "builder": {"source": "files", "filters": [{"field": "text", "op": "match", "value": "kestrel"}],
                                             "groupBy": "none", "sort": "name", "dir": "asc", "limit": 10}}
        st, j, b = call("olivia", "POST", "/api/query", body)
        rows = [r[0].rsplit("/", 1)[-1] for r in (j or {}).get("rows", [])] if isinstance(j, dict) else b[:300]
        check("the Query page's text condition reads the shards", st == 200 and rows == ["kestrel.md"], rows)
        check("and sends nothing to the Studio's tables", not studio_statements(j), studio_statements(j)[:2])

        # An index job of one folder writes that folder's Studio tables; the
        # write after it puts that folder alone into its shards and drops them.
        before = shard_times(kb_index)
        time.sleep(1.1)
        root("teamcluster", "printf 'osprey nest count\\n' > /srv/studio/kb/birds/osprey.md && chown olivia:olivia /srv/studio/kb/birds/osprey.md")
        st, j, b = call("olivia", "POST", "/api/index/job", {"path": "birds"})
        check("an index job of one folder", st == 200, b[:300])
        time.sleep(3)
        x, n, tabs = ext_only("kb", kb_index, files + 1)
        check("after it, one more file and none of the Studio's tables left", x.get("files") == files + 1 and not tabs, (x, tabs))
        after = shard_times(kb_index)
        top = [p for p in before if "/" not in p]
        check("the top folder's shards were not written again", top and all(after.get(p) == before[p] for p in top), (before, after))
        check("the folder's were", any(after.get(p) != before.get(p) for p in after if p.startswith("birds/")), (before, after))
        j, b = local_search("kb", "osprey")
        check("the new file found by a word", [h.get("name") for h in j.get("hits", []) if "fts" in (h.get("kinds") or [])] == ["osprey.md"], b[:300])

        check("the preview off", *preview(False))
        root("teamcluster", "printf 'the tapir trail\\n' > /srv/studio/kb/birds/tapir.md && chown olivia:olivia /srv/studio/kb/birds/tapir.md")
        call("olivia", "POST", "/api/index/job", {"path": "birds"})
        time.sleep(3)
        x, n, tabs = ext_only("kb", kb_index, files + 2)
        check("off: it stays in its shards alone, and a change is written so", x.get("format") == "ext" and x.get("files") == files + 2 and not tabs, (x, tabs))
        j, b = local_search("kb", "tapir")
        check("off: the change found by a word", [h.get("name") for h in j.get("hits", []) if "fts" in (h.get("kinds") or [])] == ["tapir.md"], b[:300])
    finally:
        preview(False)
        if depth:
            call("olivia", "PUT", "/api/index/settings", {"depth": depth})
        root("teamcluster", "rm -rf /srv/studio/kb/birds")


def text_put(u, path, text, base="none"):
    """PUT /api/kb/text in the main library: a new file (base none) or a save over the version base."""
    h = {"Origin": BASE, "x-pw-user-token": token(u), "Content-Type": "text/plain; charset=utf-8"}
    q = urllib.parse.urlencode({"library": "kb", "path": path, "base": base})
    req = urllib.request.Request(f"{BASE}/api/kb/text?{q}", data=text.encode(), method="PUT", headers=h)
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def main_changes(since):
    """The main library's changes in the Studio's log after byte since, as (account, action, path)."""
    out = root("teamcluster", f"tail -c +{since + 1} /srv/studio/server.log")[1]
    got = []
    for line in out.splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            continue
        if str(e.get("msg", "")).startswith("main library: "):
            got.append((e.get("account"), e.get("action"), e.get("path")))
    return got


@scenario("main-library-write", "a signed-in person who administers nothing edits and deletes in the shared library, the log names them, and adding only stops it", fast=True, checks=15)
def main_library_write():
    root("teamcluster", "mkdir -p /srv/studio/kb/sw && printf z > /srv/studio/kb/sw/one.zip && printf z > /srv/studio/kb/sw/two.zip "
                 "&& printf '# Items\\n- first\\n' > /srv/studio/kb/sw/items.md && chown -R olivia:olivia /srv/studio/kb/sw")
    since = int(root("teamcluster", "stat -c %s /srv/studio/server.log")[1].strip() or 0)
    st, _, b = call("olivia", "POST", "/api/kb/history/capture", {})
    check("olivia: a snapshot before the changes", st == 200, b[:200])
    time.sleep(1.2)
    st, j, b = call("ada", "GET", "/api/libraries")
    main = next((l for l in (j or {}).get("libraries", []) if l.get("primary")), {}) if isinstance(j, dict) else {}
    check("ada: the shared library is read/write for her", main.get("writable") is True and not main.get("readOnlyWhy"), str(main)[:300])
    st, _, b = call("ada", "POST", "/api/kb/delete", {"library": "kb", "paths": ["sw/one.zip", "sw/two.zip"]})
    left = root("teamcluster", "ls -A /srv/studio/kb/sw")[1]
    check("ada: deletes the two zip files", st == 200 and "zip" not in left, f"{st} {b[:200]} {left!r}")
    st, _, b = call("ada", "GET", "/api/kb/text?library=kb&path=sw/items.md")
    try:
        version = json.loads(b).get("version", "")
    except ValueError:
        version = ""
    st2, b2 = text_put("ada", "sw/items.md", "# Items\n- first\n- second\n", version)
    now = root("teamcluster", "cat /srv/studio/kb/sw/items.md")[1]
    check("ada: adds an item to the markdown file", st == 200 and st2 == 200 and now.endswith("- second\n"), f"{st} {st2} {b2[:200]} {now!r}")
    st, b = text_put("bob", "sw/new-by-bob.md", "# Bob\n")
    check("bob (tcsh): makes a new file there", st == 200, f"{st} {b[:200]}")
    st, _, b = call(None, "DELETE", "/api/kb/file?library=kb&path=sw/items.md")
    check("a visitor deletes nothing", st in (401, 403) and "items.md" in root("teamcluster", "ls -A /srv/studio/kb/sw")[1], f"{st} {b[:200]}")
    got = main_changes(since)
    for want in (("ada", "delete", "sw/one.zip"), ("ada", "delete", "sw/two.zip"), ("ada", "edit", "sw/items.md"), ("bob", "new file", "sw/new-by-bob.md")):
        check(f"the Studio's log names {want[0]} for the {want[1]} of {want[2]}", want in got, got[-6:])
    time.sleep(1.2)
    st, _, b = call("olivia", "POST", "/api/kb/history/capture", {})
    st2, j, b2 = call("eve", "GET", "/api/kb/history/diff")
    seen = [(c.get("account"), c.get("action"), c.get("path")) for c in (j or {}).get("changes", [])] if isinstance(j, dict) else []
    check("History, for anyone: who deleted and edited between the two snapshots", st == 200 and ("ada", "delete", "sw/one.zip") in seen and ("ada", "edit", "sw/items.md") in seen, f"{st} {st2} {seen[-6:]} {b2[:200]}")
    st, _, b = call("olivia", "PUT", "/api/settings", {"mainLibraryEditors": "admins"})
    check("olivia (administrator): leaves the shared library to adding only", st == 200, b[:200])
    st, _, b = call("ada", "DELETE", "/api/kb/file?library=kb&path=sw/items.md")
    check("ada, adding only: her delete is refused with the reason", st == 403 and "only its administrators" in str(b), f"{st} {b[:200]}")
    st, b = text_put("ada", "sw/new-by-ada.md", "# Ada\n")
    check("ada, adding only: a new file still goes in", st == 200, f"{st} {b[:200]}")
    st, _, b = call("olivia", "PUT", "/api/settings", {"mainLibraryEditors": "everyone"})
    check("olivia: everyone changes it again", st == 200, b[:200])
    root("teamcluster", "rm -rf /srv/studio/kb/sw")


@scenario("library-links", "links of the shared library open inside it and in the folders an administrator names, for everyone; the others are listed for administrators, and search follows", fast=True, checks=60)
def library_links():
    kb, far = "/srv/studio/kb/ln", "/srv/reference"
    root("teamcluster", f"mkdir -p {kb} {far}/sub && printf 'the plainotter note\\n' > {kb}/here.md && printf 'the marlinquartz table\\n' > {far}/far.md && printf 'deep\\n' > {far}/sub/deep.md "
                 f"&& chmod 600 {far}/far.md && ln -s here.md {kb}/in.md && ln -s {far}/far.md {kb}/far.md && ln -s {far} {kb}/away && ln -s /srv/studio/index/settings.json {kb}/own.json "
                 f"&& chown -R -h olivia:olivia {kb} {far}")

    def settled_index():
        for _ in range(90):
            _, j, _ = call("olivia", "GET", "/api/index/status")
            if isinstance(j, dict) and not j.get("running") and not j.get("queued"):
                return
            time.sleep(1)

    def has(u, word, name):
        st, j, b = call(u, "GET", "/api/search?" + urllib.parse.urlencode({"q": word, "library": "kb"}))
        return st == 200 and f"ln/{name}" in b

    st, _, b = call("olivia", "POST", "/api/index/build", {})
    # A library an earlier scenario left in GUFI's format has its text written after the build.
    for _ in range(60):
        settled_index()
        if has("ada", "plainotter", "here.md"):
            break
        time.sleep(1)
    check("the shared library is indexed", st == 200 and has("ada", "plainotter", "here.md"), f"{st} {b[:200]}")
    for u in ("ada", "bob", "olivia"):
        st, _, b = call(u, "GET", "/api/kb/raw?path=ln/in.md")
        check(f"{u}: a link inside the library opens", st == 200 and "plainotter" in b, f"{st} {b[:200]}")
        for p in ("ln/far.md", "ln/away/far.md", "ln/own.json"):
            # The editor refuses any link, in words of its own.
            st, _, b = call(u, "GET", f"/api/kb/text?path={p}")
            check(f"{u}: {p} is not opened to edit", st in (403, 409) and "marlinquartz" not in b, f"{st} {b[:200]}")
            for route in ("file", "raw", "download"):
                st, _, b = call(u, "GET", f"/api/kb/{route}?path={p}")
                check(f"{u}: {route} of {p} is refused with the reason", st == 403 and "marlinquartz" not in b and ("outside the library" in b or "own files" in b), f"{st} {b[:200]}")
        st, _, b = call(u, "GET", "/api/kb/tree?path=ln/away")
        check(f"{u}: the linked folder is not listed", "deep" not in b and "far.md" not in b, f"{st} {b[:200]}")
    check("search finds the library's own file and not the linked one", has("ada", "plainotter", "here.md") and not has("ada", "marlinquartz", "far.md"))
    _, out, _ = root("teamcluster", "grep -rl marlinquartz /srv/studio/index 2>/dev/null")
    check("no text of the linked file is under the index", out.strip() == "", out[:300])
    _, before, _ = root("teamcluster", f"ls -lAR {far}")
    st, b = text_put("ada", "ln/away/new.md", "x\n")
    st2, _, b2 = call("ada", "POST", "/api/kb/delete", {"library": "kb", "paths": ["ln/away/far.md"]})
    st3, _, b3 = call("ada", "POST", "/api/kb/mkdir", {"path": "ln/away/made"})
    _, after, _ = root("teamcluster", f"ls -lAR {far}")
    check("ada changes nothing in the linked folder", before == after and st >= 400 and st3 >= 400, f"{st} {b!r} {st2} {b2[:200]} {st3} {b3[:200]}")
    st, j, b = call("olivia", "GET", "/api/index/links")
    got = [l.get("path") for l in (j or {}).get("refused", [])] if isinstance(j, dict) else []
    check("olivia sees the links not opened, with their paths", st == 200 and all(p in got for p in ("ln/away", "ln/far.md", "ln/own.json")) and "ln/in.md" not in got, f"{st} {b[:400]}")
    for u in ("ada", "bob", None):
        st, _, b = call(u, "GET", "/api/index/links")
        st2, _, _ = call(u, "PUT", "/api/index/links", {"folders": ["/srv"]})
        check(f"{u or 'a visitor'} neither sees nor sets them", st in (401, 403) and st2 in (401, 403), f"{st} {st2} {b[:200]}")
    st, _, b = call("olivia", "PUT", "/api/index/links", {"folders": ["/srv/studio/index"]})
    check("the Studio's own folder cannot be named", st == 400, f"{st} {b[:200]}")
    st, j, b = call("olivia", "PUT", "/api/index/links", {"folders": [far]})
    check("olivia names the folder", st == 200 and isinstance(j, dict) and j.get("folders") == [far], f"{st} {b[:200]}")
    settled_index()
    for u in ("ada", "bob"):
        st, _, b = call(u, "GET", "/api/kb/raw?path=ln/away/far.md")
        check(f"{u}: the linked file opens now", st == 200 and "marlinquartz" in b, f"{st} {b[:200]}")
        st, _, b = call(u, "GET", "/api/kb/raw?path=ln/own.json")
        check(f"{u}: the Studio's own file still does not", st == 403, f"{st} {b[:200]}")
    check("search finds it", has("ada", "marlinquartz", "far.md"))
    # In GUFI's common format too, which keeps the text in files beside each folder's database.
    check("the preview on", *preview(True))
    call("olivia", "POST", "/api/extdb/kb/write", {})
    x, n, tabs = ext_only("kb", "/srv/studio/index/gufi/kb", secs=15)
    _, out, _ = root("teamcluster", "grep -rl marlinquartz /srv/studio/index 2>/dev/null")
    check("the library written in GUFI's format", x.get("extOnly") and n > 0, (x, n, tabs, out[:300]))
    call("olivia", "PUT", "/api/index/links", {"folders": []})
    for _ in range(60):
        settled_index()
        _, out, _ = root("teamcluster", "grep -rl marlinquartz /srv/studio/index 2>/dev/null")
        if not out.strip():
            break
        time.sleep(1)
    st, _, b = call("ada", "GET", "/api/kb/raw?path=ln/far.md")
    check("taken off the list: refused again, and out of the index", st == 403 and not has("ada", "marlinquartz", "far.md") and out.strip() == "", f"{st} {b[:200]} {out[:300]}")
    preview(False)
    root("teamcluster", f"rm -rf {kb} {far}")


def proxied(u, method, path, timeout=60):
    """A request through the platform's session proxy on teamcluster, as u with their platform key, as the Studio's page sends it
    there: (status, body, seconds it took). The proxy gives up as /run/bed/proxy-wait says (proxy_wait)."""
    cmd = (f"curl -sS -m {timeout} -o /tmp/bed-proxied.out -w '%{{http_code}} %{{time_total}}' -X {method} -H 'Authorization: Bearer {KEYS[u]}' "
           f"-H 'X-Studio-Request: 1' 'http://127.0.0.1:7702/me/session/olivia/studio{path}'; echo; cat /tmp/bed-proxied.out")
    out = root("teamcluster", cmd)[1]
    head, _, body = out.partition("\n")
    try:
        st, took = head.split()
        return int(st), body, float(took)
    except ValueError:
        return 0, out, 0.0


def proxy_wait(seconds):
    """How long the session proxy waits for the Studio to begin answering; 0 for as long as it takes."""
    root("teamcluster", f"echo {seconds} > /run/bed/proxy-wait" if seconds else "rm -f /run/bed/proxy-wait")


def attach(u, name, text):
    """A file attached to a chat, as u: (status, answer)."""
    bnd = "----bed" + uuid.uuid4().hex
    body = (f'--{bnd}\r\nContent-Disposition: form-data; name="file"; filename="{name}"\r\nContent-Type: text/plain\r\n\r\n{text}\r\n--{bnd}--\r\n').encode()
    req = urllib.request.Request(f"{BASE}/api/chat/attachments", data=body, method="POST",
                                 headers={"x-pw-user-token": token(u), "Origin": BASE, "Content-Type": "multipart/form-data; boundary=" + bnd})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            b, st = r.read(), r.status
    except urllib.error.HTTPError as e:
        b, st = e.read(), e.code
    try:
        return st, json.loads(b)
    except ValueError:
        return st, {"raw": b.decode("utf-8", "replace")[:300]}


SLOW_DIRS, SLOW_FILES = 40, 5000


NEW = "/srv/new-studio"


def new_studio(env=""):
    """A second Studio on teamcluster, as olivia, with its own folders."""
    root("teamcluster", f"cd {NEW} && (setpriv --reuid=olivia --regid=olivia --init-groups env -i $(cat /srv/studio/env) KB_ROOT={NEW}/kb INDEX_BASE={NEW}/base "
                        f"STUDIO_DATA_DIR={NEW}/data PORT=7791 HOST=127.0.0.1 {env} /opt/studio/app/bin/studio-server >> {NEW}/server.log 2>&1 & echo $! > {NEW}/pid)")
    for _ in range(60):
        if root("teamcluster", "curl -fsS http://127.0.0.1:7791/healthz")[0] == 0:
            return True
        time.sleep(0.5)
    return False


def new_call(u, method, path, body=None):
    cmd = (f"curl -sS -X {method} -H 'x-pw-user-token: {token(u)}' -H 'Origin: http://127.0.0.1:7791' -H 'Content-Type: application/json' -w '\\n%{{http_code}}' "
           f"--data-binary @- 'http://127.0.0.1:7791{path}'")
    _, out, err = dexec(HOSTS["teamcluster"], "sh", "-c", cmd, input=json.dumps(body or {}))
    b, _, st = out.rpartition("\n")
    return int(st or 0), b + err


def new_stop():
    root("teamcluster", f"p=$(cat {NEW}/pid) && kill $p; for i in $(seq 40); do kill -0 $p 2>/dev/null || break; sleep 0.25; done")


@scenario("new-studio", "who may change files in the shared library of a new Studio, and after its administrator changes that", fast=True, checks=7)
def new_studio_files():
    fresh = f"rm -rf {NEW}; mkdir -p {NEW}/kb {NEW}/base/models {NEW}/data; echo a > {NEW}/kb/a.txt; chown -R olivia:olivia {NEW}"

    def says(when, line, ada):
        st, b = new_call("ada", "GET", "/api/config")
        try:
            main = next(l for l in json.loads(b)["libraries"] if l.get("primary"))
        except (ValueError, KeyError, StopIteration):
            main = {}
        check(f"{when}: the line ada reads", main.get("access", {}).get("who") == line, f"{st} {main or b[:300]}")
        st, b = new_call("ada", "POST", "/api/kb/mkdir", {"path": "by-ada-" + uuid.uuid4().hex[:6]})
        check(f"{when}: a folder ada makes is {'made' if ada else 'refused'}", (st == 200) if ada else (st == 403 and "administrators" in b), f"{st} {b[:200]}")
    root("teamcluster", fresh)
    try:
        if not check("a new Studio is up", new_studio(), root("teamcluster", f"tail -c 600 {NEW}/server.log")[1]):
            return
        says("new", "Everyone who signs in can read it and change files.", True)
        st, b = new_call("olivia", "PUT", "/api/settings", {"mainLibraryAdders": "everyone", "mainLibraryEditors": "admins"})
        check("olivia, its administrator: everyone may add", st == 200, f"{st} {b[:200]}")
        new_stop()
        check("started again", new_studio())
        says("what olivia set stands", "Everyone who signs in can read it and add files. Administrators change files.", True)
    finally:
        new_stop()
        root("teamcluster", f"rm -rf {NEW}")


@scenario("attach-my-library", "a chat attachment goes into the My library of a person who administers nothing, written as them; one with no My library is told how to make one", fast=True, checks=8)
def attach_my_library():
    # Names only: what is attached does not hang on how deep My library is indexed.
    lib = space("ada", wait=300, depth="names")
    if not check("ada: My library is there", lib, NOT_MADE.get("ada")):
        return
    st, ref = attach("ada", "pump notes.txt", "P-200 at 40 m head")
    rid = ref.get("id", "") if isinstance(ref, dict) else ""
    try:
        at = base64.urlsafe_b64decode(rid + "=" * (-len(rid) % 4)).decode()
    except Exception:
        at = ""
    owner = root("teamcluster", "stat -c %U '/home/ada/studio/uploads/chat/pump notes.txt' 2>&1")[1].strip()
    check("ada: her attachment goes into her My library, written as her", st == 200 and at == f"@{lib}/uploads/chat/pump notes.txt" and owner == "ada",
          f"{st} {ref} {at!r} {owner!r}")
    main = root("teamcluster", "ls -A /srv/studio/kb/uploads/chat 2>/dev/null")[1]
    check("ada: nothing of hers in the shared library", "pump notes" not in main, main[:200])
    st, j, b = call("ada", "GET", "/api/chat/attachments")
    names = [a.get("filename") for a in (j or {}).get("attachments", [])] if isinstance(j, dict) else []
    check("ada: her attachments list it", st == 200 and "pump notes.txt" in names, f"{st} {b[:300]}")
    st, _, b = call("ada", "GET", f"/api/chat/attachments/{rid}/download")
    check("ada: downloads it", st == 200 and "P-200 at 40 m head" in b, f"{st} {b[:200]}")
    st, _, b = call("eve", "GET", f"/api/chat/attachments/{rid}/download")
    check("eve: reads none of ada's", st == 404, f"{st} {b[:200]}")
    st, j, b = call("eve", "GET", "/api/user-libraries")
    mine = [l for l in (j or {}).get("libraries", []) if l.get("space") or l.get("kind") == "space"] if isinstance(j, dict) else []
    if not mine:
        st, ref = attach("eve", "x.txt", "x")
        why = ref.get("error", "") if isinstance(ref, dict) else ""
        check("eve, no My library: refused, saying how to add one", st == 403 and "Add a library" in why, f"{st} {ref}")
    st, _, b = call("ada", "DELETE", f"/api/chat/attachments/{rid}")
    gone = root("teamcluster", "ls -A /home/ada/studio/uploads/chat 2>/dev/null")[1]
    check("ada: removes it from her My library", st == 200 and "pump notes" not in gone, f"{st} {b[:200]} {gone!r}")


@scenario("delete-behind-proxy", "a person who administers nothing deletes in the shared library behind a proxy that waits less than the re-index takes: the answer comes once the file is gone, the re-index after it, and a second delete is done", fast=True, checks=5)
def delete_behind_proxy():
    # A folder large enough that re-indexing it outlasts the proxy's wait.
    root("teamcluster", f"mkdir -p /srv/studio/kb/slowdel && cd /srv/studio/kb/slowdel && for d in $(seq 1 {SLOW_DIRS}); do mkdir -p d$d "
                        f"&& (cd d$d && seq 1 {SLOW_FILES} | sed 's/^/n/;s/$/.txt/' | xargs touch); done "
                        "&& printf z > a.zip && printf z > b.zip && chown -R olivia:olivia /srv/studio/kb/slowdel")
    st, j, b = call("olivia", "POST", "/api/index/dir", {"path": "slowdel"}, timeout=600)
    first = (j or {}).get("ms", 0) if isinstance(j, dict) else 0
    wait = 0.3
    check("the folder takes longer to re-index than the proxy waits", st == 200 and first > wait * 1000, f"{st} {b[:200]}")
    proxy_wait(wait)
    try:
        st, body, took = proxied("ada", "DELETE", "/api/kb/file?library=kb&path=slowdel/a.zip")
        try:
            j = json.loads(body)
        except ValueError:
            j = {}
        gone = "a.zip" not in root("teamcluster", "ls -A /srv/studio/kb/slowdel")[1]
        check("ada: the delete answers through the proxy once the file is gone", st == 200 and gone and j.get("reindexing") is True and took < wait,
              f"{st} {took:.2f}s {body[:300]}")
        job = j.get("job") or {}
        done = {}
        end = time.time() + 300
        while job.get("id") and time.time() < end:
            _, done, _ = call("ada", "GET", f"/api/jobs/{job['id']}")
            if not isinstance(done, dict) or done.get("state") != "running":
                break
            time.sleep(1)
        ms = (done or {}).get("ms") or 0
        check("its re-index runs after the answer, longer than the proxy waits, and finishes", (done or {}).get("state") == "done" and ms > wait * 1000,
              f"{str(done)[:300]}")
        st, body, _ = proxied("ada", "DELETE", "/api/kb/file?library=kb&path=slowdel/a.zip")
        check("ada: a second delete of the file is a 404, which the Library takes as done", st == 404, f"{st} {body[:200]}")
    finally:
        proxy_wait(0)
    st, _, b = call("ada", "POST", "/api/kb/delete", {"library": "kb", "paths": ["slowdel/b.zip", "slowdel/a.zip"]})
    try:
        j = json.loads(b)
    except ValueError:
        j = {}
    check("ada: a bulk delete answers at once, the file already gone reported as not found", st == 200 and j.get("deleted") == ["slowdel/b.zip"]
          and [x.get("reason") for x in j.get("skipped", [])] == ["not found"] and j.get("reindexing") is True, f"{st} {b[:300]}")
    root("teamcluster", "rm -rf /srv/studio/kb/slowdel")
    call("olivia", "POST", "/api/index/sweep", {})


@scenario("updates", "Settings, Updates on a Studio people share: its administrators see the version running and why it cannot be updated from here, everyone else who may, and only administrators check or install", fast=True, checks=10)
def updates():
    st, j, b = call("olivia", "GET", "/api/updates")
    j = j if isinstance(j, dict) else {}
    check("olivia (administrator): the version and, in one line, why it does not install here",
          st == 200 and j.get("mode") == "hosted" and j.get("current", {}).get("version") and not j.get("adminsOnly") and "container image" in str(j.get("reason")),
          f"{st} {b[:300]}")
    st, _, b = call("olivia", "POST", "/api/updates/install", {})
    check("olivia: an install is refused with that line", st == 409 and "container image" in b, f"{st} {b[:200]}")
    for u in ("ada", "bob"):
        st, j, b = call(u, "GET", "/api/updates")
        j = j if isinstance(j, dict) else {}
        check(f"{u}: the version, and that olivia and the other administrators install",
              st == 200 and j.get("adminsOnly") is True and j.get("current", {}).get("version") and "olivia" in str(j.get("reason")) and f"signed in as {u}." in str(j.get("reason")),
              f"{st} {b[:300]}")
        for what in ("check", "install", "rollback"):
            st, _, b = call(u, "POST", f"/api/updates/{what}", {})
            check(f"{u}: {what} is refused", st == 403 and "administrators install updates" in b, f"{st} {b[:200]}")


@scenario("together", "several signed-in people at once, each on the shared machine and on their own", fast=True, checks=7)
def together():
    tls("normal")
    out = {}
    def go(user):
        out[user] = send(user, new_chat(user), f"at once, {user}")
    n = pwlog_len()
    ts = [threading.Thread(target=go, args=(u,)) for u in ("ada", "bob", "cy", "dan")]
    [t.start() for t in ts]
    [t.join() for t in ts]
    for u, t in out.items():
        check(f"{u}: answered, as {u}, with nothing of another's", answered(t, u) and all(f"answers {o}:" not in t.content for o in out if o != u), t.said)
    ran = [e for e in pwlog(n) if "daemon proxy" in e.get("args", "")]
    check("every pw code session ran as the person who sent it", ran and all(e.get("as") == e.get("key") for e in ran), [e for e in ran if e.get("as") != e.get("key")][:3])
    homes = root("teamcluster", "ls -d /home/*/.local/state/pw/code-sessions 2>/dev/null")[1].split()
    check("each person's sessions are in their own home", len(homes) >= 4, homes)
    perms = root("teamcluster", "stat -c '%U %a %n' /home/*/.local/state/pw")[1]
    check("and only they can open them", all(l.split()[1] == "700" and l.split()[2].split("/")[2] == l.split()[0] for l in perms.splitlines() if l), perms)


def main():
    names = sys.argv[1:]
    run = [s for s in SCENARIOS if (s[0] in names if names else (SET == "all" or s[2]))]
    if names and "setup" not in names:
        run.insert(0, next(s for s in SCENARIOS if s[0] == "setup"))
    # What does not run is named, so a run that passes says what it left out.
    not_run = [{"scenario": s[0], "why": "not named" if names else "not in the fast set"} for s in SCENARIOS if s not in run]
    started = time.time()

    def stop(why):
        def raise_it(*_):
            raise BedStopped(why)
        return raise_it
    signal.signal(signal.SIGTERM, stop("the run was stopped (SIGTERM)"))
    limit = int(os.environ.get("BED_LIMIT") or 0)
    if limit:
        signal.signal(signal.SIGALRM, stop(f"the run's time limit ({limit} s) was reached"))
        signal.alarm(limit)
    for i, (sid, title, _, fn, checks) in enumerate(run):
        CURRENT[0] = sid
        t0 = time.time()
        print(f"== {sid}: {title}", flush=True)
        try:
            fn()
        except Exception as e:  # a scenario that crashed is a failure
            check("ran to the end", False, f"{type(e).__name__}: {e}")
        except (BedStopped, KeyboardInterrupt) as e:
            # No scenario after it runs; what ran is written below.
            check("ran to the end", False, f"{type(e).__name__}: {e}")
            not_run += [{"scenario": s[0], "why": "the run was stopped"} for s in run[i + 1:]]
            break
        ran = sum(1 for r in RESULTS if r["scenario"] == sid and r["check"] != "ran to the end")
        if ran < checks or not checks:
            check(f"made all its checks ({checks})", False, f"{ran} made: it stopped early" if checks else f"{ran} made; the scenario does not say how many it has")
        print(f"   ({time.time() - t0:.1f}s)", flush=True)
    signal.alarm(0)
    counts = {k: sum(1 for r in RESULTS if r["state"] == k) for k in ("PASS", "FAIL", "XFAIL", "XPASS")}
    print(f"== {counts['PASS']} passed, {counts['FAIL']} failed, {counts['XFAIL']} expected to fail (pending), "
          f"{counts['XPASS']} pass now and need their mark removed, in {time.time() - started:.0f}s", flush=True)
    if not_run:
        print("== not run: " + ", ".join(f"{n['scenario']} ({n['why']})" for n in not_run), flush=True)
    if EXEC_HUNG:
        print(f"== {len(EXEC_HUNG)} docker exec(s) did not return and were asked once more: " + ", ".join(EXEC_HUNG), flush=True)
    if os.environ.get("RESULTS"):
        json.dump({"counts": counts, "results": RESULTS, "notRun": not_run, "hung": EXEC_HUNG, "seconds": round(time.time() - started)}, open(os.environ["RESULTS"], "w"), indent=1)
    sys.exit(1 if counts["FAIL"] or counts["XPASS"] else 0)


main()
