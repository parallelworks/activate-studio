"""Add a library on a Studio with sign-in, through its HTTP API, in the bed.

Each person, by each name of the Studio's cluster, through each step: check,
folder list, count, build, connect an existing index, Check again, search
across their own and shared libraries, the chat's library tools (over MCP,
no model needed), and Remove. Each cell checks the result or the exact plain
message, that every session ran as the person who asked (the pw stand-in's
log), and that no reply holds another person's files.

Usage: python3 -I matrix.py [phase ...]   (default: every phase)
Environment: BED (container, default studio-libbed), STUDIO (default
http://127.0.0.1:7790).
"""
import json, os, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

BED = os.environ.get("BED", "studio-libbed")
BASE = os.environ.get("STUDIO", "http://127.0.0.1:7790")
HOME = "teamcluster"
FULL = "pw://olivia/teamcluster"
UID = {"olivia": 2001, "bob": 2002, "cy": 2003, "dot": 2004, "fay": 2005, "gil": 2006, "hal": 2007, "eve": 2008, "ivy": 2009, "quinn": 2010}
SHELL = {"bob": "tcsh", "cy": "csh", "dot": "zsh", "fay": "sh (dash)", "gil": "bash, noisy .bashrc", "hal": "tcsh, noisy .tcshrc"}
GUFI = "/opt/studio/gufi/bin"
NOT_SHARED = ("teamcluster is the cluster this Studio runs on, and it belongs to olivia on ACTIVATE. It is not shared with your "
              "ACTIVATE account, so the Studio cannot open a session there as you. Ask olivia to share teamcluster with you on "
              "ACTIVATE, then try again.")
REFUSED = "The platform refused the credential the Studio used for you on teamcluster (Unauthorized). Sign in with ACTIVATE under Settings, Accounts, then try again."

RESULTS = []


def marker(u):
    return f"{u.upper()}-ONLY-{UID[u]}"


def rec(area, name, ok, detail=""):
    RESULTS.append((area, name, bool(ok)))
    print(("PASS " if ok else "FAIL ") + f"[{area}] {name}" + ("" if ok else f"  ({str(detail)[:400]})"), flush=True)
    return ok


def docker(*args, user="root"):
    p = subprocess.run(["docker", "exec", "-u", user, BED, *args], capture_output=True, text=True)
    return p.returncode, p.stdout, p.stderr


_tok = {}


def token(u):
    if u not in _tok:
        _tok[u] = docker("/opt/stand/pw-stand", "mint", "/srv/stand/jwt.key", u)[1].strip()
    return _tok[u]


def call(u, method, path, body=None, headers=None):
    h = dict(headers or {})
    if u:
        h["x-pw-user-token"] = token(u)
    data = None
    if body is not None:
        data = json.dumps(body).encode()
        h["Content-Type"] = "application/json"
    req = urllib.request.Request(BASE + path, data=data, method=method, headers=h)
    try:
        with urllib.request.urlopen(req, timeout=300) as r:
            b, st = r.read(), r.status
    except urllib.error.HTTPError as e:
        b, st = e.read(), e.code
    try:
        j = json.loads(b)
    except Exception:
        j = None
    return st, j, b.decode("utf-8", "replace")


def leaks(who, text):
    """Other people's markers in a reply."""
    low = text.lower()
    return [u for u in UID if u != who and marker(u).lower() in low]


def pwlog():
    out = []
    for l in docker("cat", "/srv/stand/pw.log")[1].splitlines():
        try:
            out.append(json.loads(l))
        except ValueError:
            pass
    return out


def wait_lib(u, lid, secs=240):
    end, last = time.time() + secs, None
    while time.time() < end:
        _, j, _ = call(u, "GET", "/api/user-libraries")
        for l in (j or {}).get("libraries", []):
            if l.get("id") == lid:
                last = l
                if l.get("state") in ("ready", "failed"):
                    return l
        time.sleep(1.5)
    return last


def failed_detail(j):
    if not isinstance(j, dict):
        return ""
    if j.get("error"):
        return j["error"]
    for s in j.get("steps") or []:
        if not s.get("ok"):
            return s.get("detail", "")
    return ""


def mcp(u, tool, args):
    st, j, b = call(u, "POST", "/api/mcp", {"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": tool, "arguments": args}})
    text = ""
    if isinstance(j, dict) and isinstance(j.get("result"), dict):
        text = "".join(c.get("text", "") for c in j["result"].get("content", []) if isinstance(c, dict))
    return st, text, b


# ---------------------------------------------------------------- setup
def setup():
    for _ in range(60):
        try:
            if urllib.request.urlopen(BASE + "/healthz", timeout=5).status == 200:
                break
        except Exception:
            time.sleep(1)
    for u in UID:
        st, _, b = call(u, "PUT", "/api/me/model-key", {"key": f"key-{u}-{UID[u]}"})
        rec("setup", f"{u} keeps a platform key", st == 200, b)
    st, _, b = call("olivia", "PUT", "/api/settings", {"mcpEnabled": True})
    rec("setup", "olivia (administrator) turns MCP access on for the chat's tools", st == 200, b)


# ---------------------------------------------------------------- the matrix
def steps_for(name, who):
    return [
        ("check", "POST", "/api/user-libraries/space/test", {"cluster": name, "sourceRoot": "~/work"}),
        ("folder list", "GET", "/api/user-libraries/folders?" + urllib.parse.urlencode({"cluster": name, "path": "~"}), None),
        ("count", "POST", "/api/user-libraries/space/count", {"cluster": name, "sourceRoot": "~/work"}),
        ("connect check", "POST", "/api/user-libraries/pw/test", {"cluster": name, "indexRoot": "~/idx/work", "gufiBin": GUFI}),
    ]


def own_flow(area, who, name, build=True):
    """Every step as someone the cluster is shared with (or its owner)."""
    ok_all = True
    for what, method, path, body in steps_for(name, who):
        st, j, b = call(who, method, path, body)
        rec(area, f"{who} by {name}: {what} as themselves", not leaks(who, b), f"holds {leaks(who, b)}")
        if what in ("check", "connect check"):
            ok_all &= rec(area, f"{who} by {name}: {what} passes", st == 200 and isinstance(j, dict) and j.get("ok") is True, f"{st} {failed_detail(j) or b[:300]}")
        elif what == "folder list":
            ok_all &= rec(area, f"{who} by {name}: folder list shows their home", st == 200 and '"work"' in b, f"{st} {b[:300]}")
        else:
            ok_all &= rec(area, f"{who} by {name}: {what}", st == 200, f"{st} {b[:300]}")
    if not build:
        return ok_all
    st, j, b = call(who, "POST", "/api/user-libraries/space", {"cluster": name, "sourceRoot": "~/work", "create": True, "depth": "names", "label": f"Work of {who}"})
    made = st == 200 and isinstance(j, dict) and j.get("id")
    rec(area, f"{who} by {name}: build starts", made, f"{st} {b[:300]}")
    ids = []
    if made:
        lid = j["id"]
        ids.append(lid)
        l = wait_lib(who, lid) or {}
        rec(area, f"{who} by {name}: built", l.get("state") == "ready", l.get("error") or l)
        rec(area, f"{who} by {name}: the library is their own folder", l.get("sourceRoot") == f"/home/{who}/work", l.get("sourceRoot"))
        owner = docker("stat", "-c", "%U %a", f"/home/{who}/.activate-studio")[1].split()
        rec(area, f"{who} by {name}: the Studio's files in their home are theirs alone", owner[:2] == [who, "700"], owner)
        st, j2, b = call(who, "POST", f"/api/user-libraries/{lid}/refresh", {})
        l = wait_lib(who, lid) if st == 200 else {}
        rec(area, f"{who} by {name}: Check again", st == 200 and (l or {}).get("state") == "ready", f"{st} {b[:200]}")
    st, j, b = call(who, "POST", "/api/user-libraries/pw", {"cluster": name, "indexRoot": "~/idx/work", "gufiBin": GUFI, "label": f"Index of {who}"})
    conn = st == 200 and isinstance(j, dict) and j.get("id")
    rec(area, f"{who} by {name}: connect an existing index", conn and j.get("indexRoot") == f"/home/{who}/idx/work", f"{st} {b[:300]}")
    if conn:
        ids.append(j["id"])
        st, _, b = call(who, "POST", f"/api/user-libraries/{j['id']}/refresh", {})
        rec(area, f"{who} by {name}: Check again, connected index", st == 200, b[:200])
    search_and_tools(area, who, name, ids)
    for lid in ids:
        st, j, b = call(who, "DELETE", f"/api/user-libraries/{lid}")
        rec(area, f"{who} by {name}: Remove {lid}", st == 200 and isinstance(j, dict) and j.get("ok") is True, b[:200])
    st, j, b = call(who, "GET", "/api/user-libraries")
    left = [l["id"] for l in (j or {}).get("libraries", []) if l.get("id") in ids]
    rec(area, f"{who} by {name}: nothing left after Remove", not left, left)
    # A second name for the same cluster reuses the session the first opened,
    # so the person's sessions so far are checked, not only this name's.
    sessions = [e for e in pwlog() if e.get("key") == who and e.get("args", "").startswith("ssh")]
    wrong = [e for e in sessions if e.get("as") != who or e.get("site") != FULL or e.get("home") != f"/home/{who}"]
    rec(area, f"{who} by {name}: every session ran as {who}, on {FULL}, in their home", sessions and not wrong, wrong[:2] or "no session")
    return ok_all


def hits(u, name):
    """What a search by name across every library the person may search finds: its hits only (the reply also
    shows the query it ran, which holds the name asked for)."""
    st, j, b = call(u, "GET", "/api/search?" + urllib.parse.urlencode({"name": name, "library": "all"}))
    return st, json.dumps((j or {}).get("hits", []) if isinstance(j, dict) else b).lower()


def search_and_tools(area, who, name, ids):
    mine = marker(who).lower()
    st, h = hits(who, mine)
    rec(area, f"{who} by {name}: search across their libraries finds their file", st == 200 and mine in h, f"{st} {h[:300]}")
    for other in ("olivia", "bob", "eve"):
        if other == who:
            continue
        st, h = hits(who, marker(other).lower())
        rec(area, f"{who} by {name}: search finds nothing of {other}'s", marker(other).lower() not in h, h[:300])
    st, text, b = mcp(who, "list_libraries", {})
    listed = all(i in text for i in ids)
    rec(area, f"{who} by {name}: the chat's list_libraries lists their libraries, no one else's", st == 200 and listed and not leaks(who, text), f"{st} {text[:300] or b[:300]}")
    st, text, b = mcp(who, "search_kb", {"query": mine, "library": "all"})
    rec(area, f"{who} by {name}: the chat's search_kb finds their file", st == 200 and mine in text.lower() and not leaks(who, text), f"{st} {text[:300] or b[:300]}")


def refused_flow(area, who, name, want):
    start = len(pwlog())
    for what, method, path, body in steps_for(name, who) + [("build", "POST", "/api/user-libraries/space", {"cluster": name, "sourceRoot": "~/work", "create": True})]:
        st, j, b = call(who, method, path, body)
        rec(area, f"{who} by {name}: {what} says {want[:40]}...", failed_detail(j) == want, f"{st} {failed_detail(j) or b[:300]}")
        rec(area, f"{who} by {name}: {what} shows no one's files", not leaks(who, b), leaks(who, b))
    st, j, b = call(who, "GET", "/api/user-libraries")
    rec(area, f"{who} by {name}: no library was made", st == 200 and not (j or {}).get("libraries"), b[:200])
    ran = [e for e in pwlog()[start:] if e.get("key") == who and e.get("as")]
    rec(area, f"{who} by {name}: no session ran", not ran, ran[:2])


def signed_out(area, name):
    start = len(pwlog())
    for what, method, path, body in steps_for(name, None) + [("build", "POST", "/api/user-libraries/space", {"cluster": name, "sourceRoot": "~/work", "create": True})]:
        st, j, b = call(None, method, path, body)
        rec(area, f"signed out by {name}: {what} is refused", st in (401, 403), f"{st} {b[:200]}")
        rec(area, f"signed out by {name}: {what} shows no one's files", not leaks(None, b), leaks(None, b))
    st, h = hits(None, marker("olivia").lower())
    rec(area, f"signed out: search finds none of olivia's files", marker("olivia").lower() not in h, h[:200])
    rec(area, f"signed out by {name}: pw never ran", len(pwlog()) == start, pwlog()[start:][:2])


def matrix():
    for name in (HOME, FULL):
        own_flow("matrix", "olivia", name)
        own_flow("matrix", "bob", name)
        refused_flow("matrix", "eve", name, NOT_SHARED)
        signed_out("matrix", name)


def shells():
    for who in SHELL:
        own_flow("shells", who, HOME)


def queryonly():
    area = "query-only"
    st, j, b = call("quinn", "POST", "/api/user-libraries/space/test", {"cluster": HOME, "sourceRoot": "~/work"})
    rec(area, "quinn: the check says the login runs only gufi_query", "runs only gufi_query" in (failed_detail(j) or ""), f"{st} {b[:300]}")
    st, j, b = call("quinn", "POST", "/api/user-libraries/pw/test", {"cluster": HOME, "indexRoot": "/home/quinn/idx/work"})
    rec(area, "quinn: the connect check passes", st == 200 and (j or {}).get("ok") is True, f"{st} {failed_detail(j) or b[:300]}")
    st, j, b = call("quinn", "POST", "/api/user-libraries/pw", {"cluster": HOME, "indexRoot": "/home/quinn/idx/work", "label": "Index of quinn"})
    conn = st == 200 and isinstance(j, dict) and j.get("id")
    rec(area, "quinn: connects the index read only", conn, f"{st} {b[:300]}")
    if conn:
        search_and_tools(area, "quinn", HOME, [j["id"]])
        st, j2, b = call("quinn", "DELETE", f"/api/user-libraries/{j['id']}")
        rec(area, "quinn: Remove", st == 200, b[:200])


def refused():
    refused_flow("refused key", "ivy", HOME, REFUSED)


def shared():
    """olivia shares a folder of her library with bob: bob adds it and finds
    its files; eve is offered nothing and finds nothing."""
    area = "shared folder"
    st, j, b = call("olivia", "POST", "/api/user-libraries/space", {"cluster": HOME, "sourceRoot": "~/work", "create": True, "depth": "names", "label": "olivia work"})
    if not rec(area, "olivia makes her library", st == 200, b[:300]):
        return
    lid = j["id"]
    rec(area, "olivia's library built", (wait_lib("olivia", lid) or {}).get("state") == "ready")
    st, j, b = call("olivia", "POST", f"/api/user-libraries/{lid}/shares", {"path": "team", "kind": "user", "name": "bob", "access": "read"})
    rec(area, "olivia shares team with bob", st == 200, b[:300])
    st, j, b = call("bob", "GET", "/api/user-libraries/shared-with-me")
    offered = [s for s in (j or {}).get("shares", []) if s.get("ownerAccount") == "olivia" or s.get("from") == "olivia" or "olivia" in json.dumps(s)]
    rec(area, "bob is offered olivia's team folder", st == 200 and offered and not (j or {}).get("unreached"), b[:400])
    st, j, b = call("eve", "GET", "/api/user-libraries/shared-with-me")
    rec(area, "eve is offered nothing", st == 200 and not (j or {}).get("shares") and marker("olivia").lower() not in b.lower(), b[:300])
    added = None
    if offered:
        st, j, b = call("bob", "POST", f"/api/user-libraries/shared-with-me/{offered[0]['id']}/add", {}, headers={"Origin": BASE})
        added = j.get("id") if st == 200 and isinstance(j, dict) else None
        rec(area, "bob adds it", added, f"{st} {b[:300]}")
        if added:
            rec(area, "bob's copy is built", (wait_lib("bob", added) or {}).get("state") == "ready")
            team = (marker("olivia") + "-team").lower()
            st, h = hits("bob", team)
            rec(area, "bob's search across his libraries finds olivia's shared file", team in h, h[:300])
            st, h = hits("bob", marker("olivia").lower() + ".txt")
            rec(area, "bob finds nothing of olivia's outside the shared folder", marker("olivia").lower() + ".txt" not in h, h[:300])
            st, text, b = mcp("bob", "search_kb", {"query": team, "library": "all"})
            rec(area, "bob's chat search_kb finds the shared file", team in text.lower(), text[:300] or b[:300])
            st, h = hits("eve", team)
            rec(area, "eve's search finds nothing of it", team not in h, h[:300])
            st, text, b = mcp("eve", "search_kb", {"query": team, "library": "all"})
            rec(area, "eve's chat search_kb finds nothing of it", team not in text.lower() and team not in b.lower(), text[:300] or b[:300])
            call("bob", "DELETE", f"/api/user-libraries/{added}")
    call("olivia", "DELETE", f"/api/user-libraries/{lid}")


def sharedcluster():
    """A cluster olivia shared with bob that is not the Studio's own."""
    area = "shared cluster"
    st, j, b = call("bob", "GET", "/api/user-libraries/pw/systems")
    names = [s.get("name") for s in (j or {}).get("systems", [])]
    rec(area, "bob's list names olivia's gpu-b in full", "pw://olivia/gpu-b" in names, names)
    rec(area, "bob's list has nothing of eve's", not any("eve" in (n or "") for n in names), names)
    st, j, b = call("bob", "POST", "/api/user-libraries/space/test", {"cluster": "pw://olivia/gpu-b", "sourceRoot": "~/work"})
    rec(area, "bob by pw://olivia/gpu-b: check passes", st == 200 and (j or {}).get("ok") is True, f"{st} {failed_detail(j) or b[:300]}")
    gone = [e for e in pwlog() if e.get("key") == "bob" and e.get("full") == "pw://olivia/gpu-b" and e.get("as") not in (None, "bob")]
    rec(area, "bob by pw://olivia/gpu-b: ran as bob", not gone, gone[:2])
    whose = ("gpu-b belongs to olivia on ACTIVATE, and it is not shared with your account or not running. Ask olivia to share "
             "gpu-b with you on ACTIVATE and start it, or choose another.")
    mine = "gpu-b is not one of your running clusters. Start it on ACTIVATE, or choose another."
    for who, name, want in (("bob", "gpu-b", mine), ("eve", "pw://olivia/gpu-b", whose), ("eve", "gpu-b", mine)):
        for what, method, path, body in steps_for(name, who) + [("build", "POST", "/api/user-libraries/space", {"cluster": name, "sourceRoot": "~/work", "create": True})]:
            st, j, b = call(who, method, path, body)
            rec(area, f"{who} by {name}: {what} says {want[:40]}...", failed_detail(j) == want, f"{st} {failed_detail(j) or b[:300]}")
            rec(area, f"{who} by {name}: {what} shows no one's files", not leaks(who, b), leaks(who, b))


PHASES = {"setup": setup, "matrix": matrix, "shells": shells, "queryonly": queryonly, "refused": refused, "shared": shared,
          "sharedcluster": sharedcluster}

if __name__ == "__main__":
    want = sys.argv[1:] or list(PHASES)
    if "setup" not in want:
        want = ["setup"] + want
    for p in want:
        PHASES[p]()
    failed = [r for r in RESULTS if not r[2]]
    print(f"\n{len(RESULTS) - len(failed)} passed, {len(failed)} failed")
    sys.exit(1 if failed else 0)
