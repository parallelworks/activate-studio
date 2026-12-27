//go:build !windows

package pikoinstall

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
)

// standPW is a pw whose `piko inference-servers` keeps piko's list as piko
// does (add refuses a name taken, remove leaves the token file), and
// records each call with its standard input in ran.
const standPW = `#!/bin/sh
list="${XDG_CONFIG_HOME:-$HOME/.config}/pw/inference-servers.json"
in=$(cat)
printf '%s|%s|env:%s\n' "$*" "$in" "$(env | grep -c -E '^(PW_|OPENAI|ANTHROPIC|STUDIO_)')" >> "$(dirname "$0")/ran"
shift 2
IN="$in" exec python3 -I - "$list" "$@" <<'PY'
import json, os, sys
f, cmd, args = sys.argv[1], sys.argv[2], sys.argv[3:]
os.makedirs(os.path.dirname(f), exist_ok=True)
d = json.load(open(f)) if os.path.exists(f) else {}
if cmd == "add":
    name, e, ms, i = args[-1], {}, [], 0
    while i < len(args) - 1:
        a = args[i]
        if a == "--url": e["url"] = args[i+1]; i += 2
        elif a == "--model": ms.append({"id": args[i+1]}); i += 2
        elif a == "--api-key-file": e["apiKeyFile"] = args[i+1]; i += 2
        elif a == "--api-key": e["_key"] = os.environ.get("IN", ""); i += 1
        else: i += 1
    if ms: e["models"] = ms
    if name in d: print('2026-12-23T00:00:00Z [ERROR] inference server "%s" already exists; edit inference-servers.json or remove it first' % name); sys.exit(1)
    d[name] = e
elif cmd == "remove":
    if args[0] not in d: print('[ERROR] inference server "%s" is not configured on this host' % args[0]); sys.exit(1)
    del d[args[0]]
elif cmd == "auth":
    if args and args[-1] in d: d[args[-1]]["_key"] = os.environ.get("IN", "")
elif cmd == "list":
    import time
    # As piko: fixed models, else the endpoint's; one that does not answer
    # is said on standard error, and the rest listed.
    for name, e in sorted(d.items()):
        if "slow" in e.get("url", ""): time.sleep(3)
        if "nokey" in e.get("url", ""):
            # As piko 0.9.0 with its Keychain item gone: the list stops.
            print("2026-12-23T11:15:07Z [ERROR] %s: inference server credential is unavailable on the session host" % name, file=sys.stderr)
            sys.exit(1)
        if not e.get("models") and "down" in e.get("url", ""):
            print("%s: model discovery request failed" % name, file=sys.stderr)
        if not e.get("models") and "refuses" in e.get("url", ""):
            # An endpoint that takes only tok-right, as piko says it.
            key = e.get("_key", "")
            if not key and e.get("apiKeyFile") and os.path.exists(e["apiKeyFile"]): key = open(e["apiKeyFile"]).read().strip()
            if key.strip() != "tok-right":
                print("%s: model discovery failed (HTTP 401)" % name, file=sys.stderr)
                continue
            print("inference-server/%s/coder" % name)
            continue
        url = e.get("url", "")
        # A gateway lists an embedding and a reranker first, by name.
        found = ["found"] if "up" in url else ["text-embedding-x", "bge-reranker-v2", "coder", "writer"] if "gw" in url else ["text-embedding-x", "bge-reranker-v2"] if "embeds" in url else []
        for md in e.get("models", []) or [{"id": f} for f in found]:
            print("inference-server/%s/%s" % (name, md["id"]))
    sys.exit(0)
json.dump(d, open(f, "w"), indent=2)
PY
`

type endpointBed struct {
	m    *Module
	home string
	ran  string
}

func newEndpointBed(t *testing.T, pw string) *endpointBed {
	t.Helper()
	b := &endpointBed{home: t.TempDir()}
	base := t.TempDir()
	bin := t.TempDir()
	b.ran = filepath.Join(bin, "ran")
	if pw == "" {
		pw = filepath.Join(bin, "pw")
		if err := os.WriteFile(pw, []byte(standPW), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{
		"HOME": b.home, "PATH": "/usr/bin:/bin",
		"PW_API_KEY": "pwt_studio", "OPENAI_API_KEY": "sk-studio", "STUDIO_SESSION_SECRET": "s",
	}
	b.m = &Module{Home: b.home, Base: base, Getenv: func(k string) string { return env[k] }, FindPW: func() string { return pw }}
	// A change still running when the test ends (one that failed early)
	// ends before the bed's folders go, not with them gone under it.
	t.Cleanup(func() {
		if !b.m.Settled(30 * time.Second) {
			t.Error("a change of piko's entry ran on past the test")
		}
	})
	return b
}

func (b *endpointBed) calls(t *testing.T) []string {
	t.Helper()
	d, _ := os.ReadFile(b.ran)
	os.Remove(b.ran)
	return strings.Split(strings.TrimSpace(string(d)), "\n")
}

// heldToken is the token piko holds for entry name: its file's, or on the
// Keychain's way (every Mac) the last one given piko on its standard input.
func (b *endpointBed) heldToken(t *testing.T, name string) string {
	t.Helper()
	h := b.m.readHanded()[name]
	if h.Token != "keychain" {
		tok, _ := os.ReadFile(h.File)
		return strings.TrimSpace(string(tok))
	}
	d, _ := os.ReadFile(b.ran)
	held := ""
	for _, line := range strings.Split(string(d), "\n") {
		args, rest, _ := strings.Cut(line, "|")
		if f := strings.Fields(args); len(f) > 2 && (f[2] == "add" || f[2] == "auth") && f[len(f)-1] == name {
			held, _, _ = strings.Cut(rest, "|")
		}
	}
	return strings.TrimSpace(held)
}

func (b *endpointBed) list(t *testing.T) map[string]map[string]any {
	t.Helper()
	d, err := os.ReadFile(b.m.ListFile())
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]map[string]any
	json.Unmarshal(d, &out)
	return out
}

var lab = StudioEndpoint{URL: "https://lab.example.org:8443/v1", Token: "tok-secret-1", Models: []string{"coder", "fast"}}

// The Studio's endpoint becomes an entry of piko's list by piko's own
// command, the token in a file only the person can read and never in an
// argument or the command's environment; the Studio's keys stay out.
func TestHandTheEndpointToPiko(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	name, err := b.m.Hand(context.Background(), lab, "")
	if err != nil || name != "lab" {
		t.Fatalf("%q %v", name, err)
	}
	calls := b.calls(t)
	if len(calls) != 1 || strings.Contains(calls[0], "tok-secret") || !strings.HasSuffix(calls[0], "|env:0") {
		t.Fatalf("calls %q", calls)
	}
	f := filepath.Join(b.m.pikoDir(), "tokens", "lab")
	if !strings.Contains(calls[0], "--api-key-file "+f+" lab") || !strings.Contains(calls[0], "--model coder --model fast") {
		t.Errorf("args %q", calls[0])
	}
	if d, _ := os.ReadFile(f); string(d) != "tok-secret-1\n" {
		t.Errorf("token file %q", d)
	}
	for p, want := range map[string]os.FileMode{f: 0o600, filepath.Dir(f): 0o700} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", p, fi.Mode().Perm(), err)
		}
	}
	got, _ := b.m.Endpoints()
	if len(got) != 1 || !got[0].Ours || got[0].Host != "lab.example.org:8443" || got[0].Token != "file" || !slices.Equal(got[0].Models, []string{"coder", "fast"}) {
		t.Fatalf("%+v", got)
	}
	// Handed twice, it is the one entry.
	if again, err := b.m.Hand(context.Background(), lab, ""); err != nil || again != "lab" || len(b.list(t)) != 1 {
		t.Fatalf("again: %q %v", again, err)
	}
}

// On macOS the token goes to piko on its standard input, for the Keychain.
func TestHandTheTokenOnStdin(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.keychainHere = true
	if _, err := b.m.Hand(context.Background(), lab, ""); err != nil {
		t.Fatal(err)
	}
	calls := b.calls(t)
	if len(calls) != 1 || !strings.Contains(calls[0], "--api-key lab|tok-secret-1|") || strings.Contains(strings.SplitN(calls[0], "|", 2)[0], "tok-secret") {
		t.Fatalf("%q", calls)
	}
	if ents, _ := os.ReadDir(filepath.Join(b.m.pikoDir(), "tokens")); len(ents) != 0 {
		t.Errorf("a token file on the keychain's way: %v", ents)
	}
	if got, _ := b.m.Endpoints(); got[0].Token != "keychain" {
		t.Errorf("%+v", got)
	}
}

// A name made by hand is never overwritten: the Studio's takes another, and
// a name asked for that is taken is refused.
func TestHandNeverOverwrites(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "http://10.0.0.5/v1", "apiKeyEnv": "LAB", "extra": {"kept": true}}}`), 0o600)
	if _, err := b.m.Hand(context.Background(), lab, "lab"); err == nil || !strings.Contains(err.Error(), "left as it is") {
		t.Fatalf("taken name: %v", err)
	}
	name, err := b.m.Hand(context.Background(), lab, "")
	if err != nil || name != "lab-2" {
		t.Fatalf("%q %v", name, err)
	}
	l := b.list(t)
	if l["lab"]["url"] != "http://10.0.0.5/v1" || l["lab"]["extra"] == nil {
		t.Errorf("the person's entry changed: %v", l["lab"])
	}
	// Theirs is not the Studio's to remove.
	if err := b.m.Remove(context.Background(), "lab"); err == nil || !strings.Contains(err.Error(), "did not make") {
		t.Fatalf("removed the person's: %v", err)
	}
	if _, ok := b.list(t)["lab"]; !ok {
		t.Fatal("the person's entry is gone")
	}
	// An entry of the Studio's name whose address the person changed is
	// theirs now.
	l = b.list(t)
	l["lab-2"]["url"] = "https://elsewhere.example/v1"
	d, _ := json.Marshal(l)
	os.WriteFile(b.m.ListFile(), d, 0o600)
	if err := b.m.Remove(context.Background(), "lab-2"); err == nil {
		t.Fatal("removed an entry the person changed")
	}
}

// Remove takes the entry and its token file; nothing else of the list.
func TestRemoveTakesTheEntryAndItsToken(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"mine": {"url": "http://10.0.0.5/v1"}}`), 0o600)
	name, _ := b.m.Hand(context.Background(), lab, "")
	b.calls(t)
	if err := b.m.Remove(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	if calls := b.calls(t); len(calls) != 1 || !strings.HasPrefix(calls[0], "piko inference-servers remove lab|") {
		t.Fatalf("%q", calls)
	}
	if _, err := os.Stat(filepath.Join(b.m.pikoDir(), "tokens", name)); !os.IsNotExist(err) {
		t.Errorf("token file left: %v", err)
	}
	if l := b.list(t); len(l) != 1 || l["mine"] == nil {
		t.Errorf("list %v", l)
	}
	if b.m.Handed() != "" {
		t.Error("still handed")
	}
}

// A key changed in the Studio changes it for piko: the file rewritten, or
// piko's auth with the new one on stdin; a new address makes the entry
// again under its name; no endpoint left takes it away.
func TestTheEntryFollowsTheStudiosEndpoint(t *testing.T) {
	for _, kc := range []bool{false, true} {
		b := newEndpointBed(t, "")
		b.m.keychainHere = kc
		if !kc {
			b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
		}
		ctx := context.Background()
		b.m.Hand(ctx, lab, "")
		b.calls(t)
		e := lab
		e.Token = "tok-secret-2"
		if err := b.m.Follow(ctx, &e); err != nil {
			t.Fatal(err)
		}
		calls := b.calls(t)
		if kc {
			if len(calls) != 1 || calls[0] != "piko inference-servers auth lab|tok-secret-2|env:0" {
				t.Errorf("keychain rotate: %q", calls)
			}
		} else {
			if d, _ := os.ReadFile(filepath.Join(b.m.pikoDir(), "tokens", "lab")); string(d) != "tok-secret-2\n" || calls[0] != "" {
				t.Errorf("file rotate: %q %q", d, calls)
			}
		}
		e.URL = "https://lab2.example.org/v1"
		if err := b.m.Follow(ctx, &e); err != nil {
			t.Fatal(err)
		}
		if l := b.list(t); len(l) != 1 || l["lab"]["url"] != e.URL {
			t.Errorf("moved: %v", l)
		}
		// Not readable now is not removed: the entry stays.
		if err := b.m.Follow(ctx, nil); err != nil || len(b.list(t)) != 1 || b.m.Handed() == "" {
			t.Errorf("unreadable: %v %v", err, b.list(t))
		}
		// The person's removal takes it.
		if err := b.m.RemoveHanded(ctx); err != nil {
			t.Fatal(err)
		}
		if l := b.list(t); len(l) != 0 || b.m.Handed() != "" {
			t.Errorf("gone: %v", l)
		}
	}
}

// An endpoint with a setting piko cannot take is not handed over.
func TestHandRefusesWhatPikoCannotTake(t *testing.T) {
	b := newEndpointBed(t, "")
	e := lab
	e.Why = "its key goes in an x-api-key header"
	if _, err := b.m.Hand(context.Background(), e, ""); err == nil || !strings.Contains(err.Error(), "x-api-key") {
		t.Fatal(err)
	}
	if _, err := os.Stat(b.ran); !os.IsNotExist(err) {
		t.Error("piko was run")
	}
}

func TestNameFor(t *testing.T) {
	for u, want := range map[string]string{
		"https://lab.example.org:8443/v1": "lab",
		"http://10.1.2.3:8000/v1":         "endpoint",
		"http://[::1]:8000/v1":            "endpoint",
		"http://localhost:11434/v1":       "localhost",
		"https://My_GPU.example/v1":       "my_gpu",
	} {
		if got := nameFor(u); got != want {
			t.Errorf("%s: %q", u, got)
		}
	}
}

func withEnv(get func(string) string, k, v string) func(string) string {
	return func(x string) string {
		if x == k {
			return v
		}
		return get(x)
	}
}

// routed is the bed's module offered, with the Studio's endpoint e, and a
// mux of its routes.
func (b *endpointBed) routed(t *testing.T, e *StudioEndpoint) *http.ServeMux {
	t.Helper()
	get := b.m.Getenv
	b.m.Getenv = func(k string) string {
		switch k {
		case "STUDIO_PIKO_SETUP":
			return "on"
		case "STUDIO_PIKO_TOKEN":
			return "file"
		}
		return get(k)
	}
	b.m.Shown = func(*http.Request) bool { return true }
	b.m.Connected = func(*http.Request) bool { return false }
	b.m.LoginPath = func() string { return "" }
	b.m.StudioEndpoint = func() *StudioEndpoint { return e }
	mux := http.NewServeMux()
	b.m.Routes(mux)
	return mux
}

// The offer and the routes: the Studio's endpoint by its host until it is
// handed over, then piko answers from its list; no token ever in a
// response; a page of another site changes nothing.
func TestEndpointRoutesAndTheOffer(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	e := lab
	mux := b.routed(t, &e)
	offer := func() Offer {
		var o Offer
		json.Unmarshal(call(mux, "GET", "/api/piko/offer", "").Body.Bytes(), &o)
		return o
	}
	if o := offer(); o.State != StateEndpoint || o.Endpoint == nil || o.Endpoint.Host != "lab.example.org:8443" || !o.Endpoint.Carries || o.SignIn != "" {
		t.Fatalf("before: %+v", o)
	}
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`, "Origin", "https://other.example", "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
		t.Fatalf("another site: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "POST", "/api/piko/endpoints", `{}`); w.Code != http.StatusBadRequest {
		t.Fatalf("nothing asked: %d", w.Code)
	}
	w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`)
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), "tok-secret") {
		t.Fatalf("hand: %d %s", w.Code, w.Body)
	}
	var v endpointsView
	json.Unmarshal(w.Body.Bytes(), &v)
	if len(v.Endpoints) != 1 || v.Studio == nil || v.Studio.Handed != "lab" {
		t.Fatalf("%+v", v)
	}
	if o := offer(); o.State != StateReady || o.SignIn != "endpoint" || o.Endpoint != nil {
		t.Fatalf("after: %+v", o)
	}
	if w := call(mux, "GET", "/api/piko/endpoints", ""); w.Code != 200 || strings.Contains(w.Body.String(), "tok-secret") || strings.Contains(w.Body.String(), b.m.pikoDir()) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if w := call(mux, "DELETE", "/api/piko/endpoints/lab", ""); w.Code != 200 {
		t.Fatalf("remove: %d %s", w.Code, w.Body)
	}
	if o := offer(); o.State != StateEndpoint {
		t.Fatalf("removed: %+v", o)
	}
	// One piko cannot take is offered by host with its reason, and refused.
	e.Why = "its key goes in an x-api-key header, and piko sends it as a bearer token"
	if o := offer(); o.State != StateEndpoint || o.Endpoint.Carries || !strings.Contains(o.Endpoint.Why, "x-api-key") {
		t.Fatalf("cannot carry: %+v", o)
	}
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("handed one piko cannot take: %d", w.Code)
	}
}

// What piko can take of the Studio's endpoint, and why not where it
// cannot.
func TestFromCred(t *testing.T) {
	base := "https://lab.example.org/v1"
	for name, c := range map[string]struct {
		o     *modelkeys.Endpoint
		why   string
		token string
	}{
		"bearer":    {nil, "", "k"},
		"models":    {&modelkeys.Endpoint{Models: []string{"a"}}, "", "k"},
		"none":      {&modelkeys.Endpoint{Auth: "none"}, "", ""},
		"x-api-key": {&modelkeys.Endpoint{Auth: "x-api-key"}, "x-api-key header", "k"},
		"headers":   {&modelkeys.Endpoint{Headers: []modelkeys.Header{{Name: "X-Team", Value: "secret-value"}}}, "X-Team", "k"},
		"query":     {&modelkeys.Endpoint{Query: "api-version=1&code=secret-value"}, "(api-version, code)", "k"},
		"anthropic": {&modelkeys.Endpoint{Protocol: "anthropic"}, "Messages API", "k"},
	} {
		e := FromCred(&modelkeys.Cred{Key: "k", BaseURL: &base, Endpoint: c.o})
		if e == nil || (c.why == "") != (e.Why == "") || !strings.Contains(e.Why, c.why) || e.Token != c.token {
			t.Errorf("%s: %+v", name, e)
		}
		if strings.Contains(e.Why, "secret-value") {
			t.Errorf("%s: a header's value shown", name)
		}
	}
	if FromCred(&modelkeys.Cred{Key: "k"}) != nil || FromCred(nil) != nil {
		t.Error("no address, no endpoint")
	}
	// A name and password in the address: said without the password,
	// before anything runs.
	withUser := "https://me:secret-value@lab.example.org/v1"
	e := FromCred(&modelkeys.Cred{Key: "k", BaseURL: &withUser})
	if e == nil || !strings.Contains(e.Why, "name and password") || strings.Contains(e.Why, "secret-value") || strings.Contains(e.Why, "me:") {
		t.Errorf("user: %+v", e)
	}
	// ACTIVATE's own address is ACTIVATE, not an endpoint.
	gw := "https://activate.example.org/api/openai/v1"
	if e := FromCred(&modelkeys.Cred{Key: "pwt_x", BaseURL: &gw}, "activate.example.org:443", ""); e == nil || !strings.Contains(e.Why, "ACTIVATE itself") {
		t.Errorf("ACTIVATE: %+v", e)
	}
	if e := FromCred(&modelkeys.Cred{Key: "k", BaseURL: &base}, "activate.example.org"); e == nil || e.Why != "" {
		t.Errorf("another host taken for ACTIVATE: %+v", e)
	}
}

// ACTIVATE is its host and its port, the scheme's own where none is
// given: an endpoint on the platform's host name at another port is an
// endpoint of the person's, which piko can take.
func TestFromCredPlatformPort(t *testing.T) {
	for _, c := range []struct {
		endpoint string
		activate []string
		platform bool
	}{
		{"https://activate.example.org/api/openai/v1", []string{"activate.example.org"}, true},
		{"https://activate.example.org:443/api/openai/v1", []string{"activate.example.org"}, true},
		{"https://activate.example.org/api/openai/v1", []string{"https://activate.example.org"}, true},
		{"https://ACTIVATE.example.org/v1", []string{"activate.example.org:443"}, true},
		{"http://127.0.0.1:7760/api/openai/v1", []string{"127.0.0.1:7760"}, true},
		{"http://127.0.0.1:7760/v1", []string{"", "http://127.0.0.1:7760"}, true},
		{"http://platform.lab/v1", []string{"http://platform.lab"}, true},
		{"http://127.0.0.1:7790/v1", []string{"127.0.0.1:7760", "http://127.0.0.1:7760"}, false},
		{"https://activate.example.org:8443/v1", []string{"activate.example.org"}, false},
		{"http://activate.example.org/v1", []string{"activate.example.org"}, false},
		{"https://activate.example.org/v1", []string{"http://activate.example.org"}, false},
		{"https://lab.example.org/v1", []string{"activate.example.org"}, false},
		{"http://[::1]:7790/v1", []string{"[::1]:7760"}, false},
		{"http://[::1]:7760/v1", []string{"[::1]:7760"}, true},
	} {
		base := c.endpoint
		e := FromCred(&modelkeys.Cred{Key: "k", BaseURL: &base}, c.activate...)
		if e == nil || strings.Contains(e.Why, "ACTIVATE itself") != c.platform {
			t.Errorf("%s with ACTIVATE at %q: ACTIVATE %v, want %v (%+v)", c.endpoint, c.activate, !c.platform, c.platform, e)
		}
	}
}

// An entry made elsewhere with a name and password in its address is
// listed without them.
func TestEndpointsListNoPassword(t *testing.T) {
	b := newEndpointBed(t, "")
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "https://me:secret-value@lab.example.org/v1"}}`), 0o600)
	got, _ := b.m.Endpoints()
	if len(got) != 1 || got[0].URL != "https://lab.example.org/v1" || got[0].Host != "lab.example.org" {
		t.Fatalf("%+v", got)
	}
	d, _ := json.Marshal(got)
	if strings.Contains(string(d), "secret-value") {
		t.Fatalf("%s", d)
	}
	e := lab
	e.URL = "https://me:secret-value@lab.example.org/v1"
	if _, err := b.m.Hand(context.Background(), e, "other"); err == nil {
		t.Fatal("handed an address with a password")
	}
	if _, err := os.Stat(b.ran); !os.IsNotExist(err) {
		t.Error("piko was run with it")
	}
}

// The same endpoint again runs nothing; changes run after the save, in the
// background, one at a time, and the newest wins.
func TestFollowRunsLaterAndTheNewestWins(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.keychainHere = true
	ctx := context.Background()
	b.m.Hand(ctx, lab, "")
	b.calls(t)
	same := lab
	b.m.FollowLater(func() *StudioEndpoint { return &same })
	if !b.m.Settled(10 * time.Second) {
		t.Fatal("not settled")
	}
	if calls := b.calls(t); calls[0] != "" {
		t.Fatalf("the same endpoint ran %q", calls)
	}
	// A slow piko: FollowLater returns at once, and of three changes made
	// while one runs, the last is what piko ends with.
	slow := filepath.Join(filepath.Dir(b.ran), "slow")
	os.WriteFile(slow, nil, 0o600)
	pw := b.m.FindPW()
	b.m.FindPW = func() string { return pw }
	os.WriteFile(pw+".real", mustRead(t, pw), 0o755)
	os.WriteFile(pw, []byte("#!/bin/sh\nsleep 1\nexec \"$0.real\" \"$@\"\n"), 0o755)
	var cur StudioEndpoint
	var mu sync.Mutex
	set := func(tok string) {
		mu.Lock()
		cur = lab
		cur.Token = tok
		mu.Unlock()
		b.m.FollowLater(func() *StudioEndpoint { mu.Lock(); defer mu.Unlock(); c := cur; return &c })
	}
	start := time.Now()
	set("tok-2")
	set("tok-3")
	set("tok-4")
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("a save waited %s", time.Since(start))
	}
	if !b.m.Settled(20 * time.Second) {
		t.Fatal("not settled")
	}
	os.WriteFile(pw, mustRead(t, pw+".real"), 0o755)
	calls := b.calls(t)
	if len(calls) > 2 || !strings.HasPrefix(calls[len(calls)-1], "piko inference-servers auth lab|tok-4|") {
		t.Fatalf("%q", calls)
	}
}

// A change that did not work is said where the Studio's endpoint is shown,
// and handing it over again does it afresh.
func TestAFailedFollowIsSaidAndDoneAgain(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.keychainHere = true
	mux := b.routed(t, nil)
	e := lab
	b.m.StudioEndpoint = func() *StudioEndpoint { return &e }
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "")
	ctx := context.Background()
	if _, err := b.m.Hand(ctx, e, ""); err != nil {
		t.Fatal(err)
	}
	pw := b.m.FindPW()
	good := mustRead(t, pw)
	os.WriteFile(pw, []byte("#!/bin/sh\necho '2026-12-23T00:00:00Z [ERROR] could not save the inference server token in the OS credential store'\nexit 1\n"), 0o755)
	e.Token = "tok-new"
	b.m.FollowLater(func() *StudioEndpoint { c := e; return &c })
	b.m.Settled(10 * time.Second)
	var v endpointsView
	json.Unmarshal(call(mux, "GET", "/api/piko/endpoints", "").Body.Bytes(), &v)
	if v.Studio == nil || !strings.Contains(v.Studio.Failed, "piko still has the key from before") || !strings.Contains(v.Studio.Failed, "credential store") || strings.Contains(v.Studio.Failed, "tok-new") {
		t.Fatalf("%+v", v.Studio)
	}
	os.WriteFile(pw, good, 0o755)
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`); w.Code != http.StatusCreated {
		t.Fatalf("again: %d %s", w.Code, w.Body)
	}
	v = endpointsView{}
	json.Unmarshal(call(mux, "GET", "/api/piko/endpoints", "").Body.Bytes(), &v)
	if v.Studio.Failed != "" || v.Studio.Keeps != "keychain" {
		t.Fatalf("after: %+v", v.Studio)
	}
	if calls := b.calls(t); !strings.Contains(strings.Join(calls, "\n"), "auth lab|tok-new|") {
		t.Fatalf("not done again: %q", calls)
	}
}

// hold holds the background changes at their start until the returned
// release is called.
func hold(t *testing.T) (release func()) {
	release, _ = holdTaken(t)
	return release
}

// holdTaken is hold, with word each time the worker takes a change and is
// held at its start.
func holdTaken(t *testing.T) (release func(), taken <-chan struct{}) {
	gate := make(chan struct{})
	took := make(chan struct{}, 16)
	holdFollow = func() { took <- struct{}{}; <-gate }
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(func() { release(); holdFollow = nil })
	return release, took
}

// A removal is not lost to the change the removal itself brings a moment
// after it (the endpoint gone, so nothing to follow), nor to a hand-over
// made before the worker took it; an endpoint saved after it does replace
// it, and a removal a stop came before is done at the next start.
func TestARemovalIsNotLost(t *testing.T) {
	ctx := context.Background()
	none := func() *StudioEndpoint { return nil }
	handed := func(t *testing.T) *endpointBed {
		b := newEndpointBed(t, "")
		if _, err := b.m.Hand(ctx, lab, ""); err != nil {
			t.Fatal(err)
		}
		return b
	}
	busy := func(t *testing.T, b *endpointBed) (release func()) {
		// A change that keeps the worker at its start: taken by it before
		// the next is queued, so that one waits behind it.
		release, taken := holdTaken(t)
		other := lab
		other.Token = "tok-before"
		b.m.FollowLater(func() *StudioEndpoint { c := other; return &c })
		select {
		case <-taken:
		case <-time.After(10 * time.Second):
			t.Fatal("the worker did not take the change")
		}
		return release
	}
	t.Run("the follow after it", func(t *testing.T) {
		b := handed(t)
		release := busy(t, b)
		b.m.RemoveHandedLater()
		b.m.FollowLater(none)
		release()
		if !b.m.Settled(10*time.Second) || b.m.Handed() != "" || len(b.list(t)) != 0 {
			t.Fatalf("piko keeps the endpoint the person removed: %v", b.list(t))
		}
	})
	t.Run("an endpoint saved after it", func(t *testing.T) {
		b := handed(t)
		release := busy(t, b)
		b.m.RemoveHandedLater()
		saved := lab
		saved.Token = "tok-saved-after"
		b.m.FollowLater(func() *StudioEndpoint { c := saved; return &c })
		release()
		name := b.m.Handed()
		if !b.m.Settled(10*time.Second) || name == "" || b.m.readHanded()[name].Remove {
			t.Fatalf("the endpoint saved after the removal: %q %+v", name, b.m.readHanded())
		}
		if tok := b.heldToken(t, name); tok != "tok-saved-after" {
			t.Fatalf("token %q", tok)
		}
	})
	t.Run("a hand-over after it", func(t *testing.T) {
		b := handed(t)
		release := busy(t, b)
		b.m.RemoveHandedLater()
		if _, err := b.m.Hand(ctx, lab, ""); err != nil {
			t.Fatal(err)
		}
		release()
		if !b.m.Settled(10*time.Second) || b.m.Handed() == "" {
			t.Fatal("the hand-over made after the removal is gone")
		}
	})
	t.Run("a removal already running when it is handed again", func(t *testing.T) {
		b := handed(t)
		release := hold(t)
		b.m.RemoveHandedLater() // taken by the worker, held at its start
		if _, err := b.m.Hand(ctx, lab, ""); err != nil {
			t.Fatal(err)
		}
		release()
		if !b.m.Settled(10*time.Second) || b.m.Handed() == "" {
			t.Fatal("the running removal took the entry handed again")
		}
	})
	t.Run("a stop between the two", func(t *testing.T) {
		b := handed(t)
		// The removal noted, and the Studio stopped before it ran.
		b.m.noteRemove(true)
		if b.m.Handed() == "" {
			t.Fatal("removed already")
		}
		next := &Module{Home: b.m.Home, Base: b.m.Base, Getenv: b.m.Getenv, FindPW: b.m.FindPW}
		next.RemoveNoted()
		if !next.Settled(10*time.Second) || next.Handed() != "" || len(b.list(t)) != 0 {
			t.Fatalf("the noted removal was not done at the next start: %v", b.list(t))
		}
		// Nothing noted: the next start runs nothing.
		os.Remove(b.ran)
		next.RemoveNoted()
		next.Settled(10 * time.Second)
		if calls := b.calls(t); calls[0] != "" {
			t.Fatalf("ran %q", calls)
		}
	})
}

// Handed over again, the key is given again even where piko is thought to
// hold it already: its Keychain item may have been removed by hand.
func TestHandingOverAgainGivesTheKeyAgain(t *testing.T) {
	b := newEndpointBed(t, "")
	b.m.keychainHere = true
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "")
	ctx := context.Background()
	if _, err := b.m.Hand(ctx, lab, ""); err != nil {
		t.Fatal(err)
	}
	b.calls(t)
	// What piko held is gone: the token file, as an item removed by hand.
	if f := b.m.readHanded()["lab"].File; f != "" {
		os.Remove(f)
	}
	if _, err := b.m.Hand(ctx, lab, ""); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(b.calls(t), "\n")
	tok, _ := os.ReadFile(b.m.readHanded()["lab"].File)
	if !strings.Contains(calls, "auth lab|tok-secret-1|") && strings.TrimSpace(string(tok)) != "tok-secret-1" {
		t.Fatalf("the key was not given again: %q", calls)
	}
}

// The models of piko's list, under each endpoint's host, as piko lists
// them; none where piko is not here.
func TestEndpointModelsForThePicker(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	mux := b.routed(t, nil)
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "https://lab.example.org/v1", "models": [{"id": "coder"}, {"id": "Qwen/Qwen3-Coder"}]}, "box": {"url": "http://10.0.0.5:8000/v1", "models": [{"id": "fast"}]}}`), 0o600)
	w := call(mux, "GET", "/api/piko/models", "")
	var got struct{ Models []EndpointModel }
	json.Unmarshal(w.Body.Bytes(), &got)
	want := []EndpointModel{
		{ID: "inference-server/box/fast", Model: "fast", Endpoint: "box", Host: "10.0.0.5:8000"},
		{ID: "inference-server/lab/coder", Model: "coder", Endpoint: "lab", Host: "lab.example.org"},
		{ID: "inference-server/lab/Qwen/Qwen3-Coder", Model: "Qwen/Qwen3-Coder", Endpoint: "lab", Host: "lab.example.org"},
	}
	if !slices.Equal(got.Models, want) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	b.m.FindPW = func() string { return "" }
	if w := call(mux, "GET", "/api/piko/models", ""); !strings.Contains(w.Body.String(), `"models":[]`) {
		t.Fatalf("without piko: %s", w.Body)
	}
}

// One endpoint that does not answer hides no other's models, and is said
// in its own entry; piko slower than the limit gives the fixed models and
// says the rest did not answer, within the limit; and piko's commands are
// given the person's proxy and certificate settings, as the endpoint
// daemon is.
func TestEndpointModelsWhereOneDoesNotAnswer(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	mux := b.routed(t, nil)
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "https://lab.up.example/v1"}, "box": {"url": "https://box.down.example/v1"}, "pin": {"url": "https://pin.example/v1", "models": [{"id": "fixed"}]}}`), 0o600)
	// lab is the Studio's: its models say so, for the key the Studio gives
	// again.
	b.m.writeHanded(map[string]handed{"lab": {URL: "https://lab.up.example/v1", Studio: true}})
	var got struct {
		Models []EndpointModel
		Failed []EndpointError
	}
	json.Unmarshal(call(mux, "GET", "/api/piko/models", "").Body.Bytes(), &got)
	ids := []string{}
	for _, x := range got.Models {
		ids = append(ids, x.ID)
	}
	if !slices.Equal(ids, []string{"inference-server/lab/found", "inference-server/pin/fixed"}) ||
		len(got.Failed) != 1 || got.Failed[0].Endpoint != "box" || got.Failed[0].Error != "box.down.example did not list its models: model discovery request failed" {
		t.Fatalf("%+v", got)
	}
	if !got.Models[0].Ours || got.Models[1].Ours {
		t.Errorf("ours: %+v", got.Models)
	}
	// The limit is short only for the part that waits for it: the parts
	// after it have the Studio's, as a slow computer can take longer than
	// a second only to start the stand-in pw.
	was := ListLimit
	ListLimit = time.Second
	t.Cleanup(func() { ListLimit = was })
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "https://lab.slow.example/v1"}, "pin": {"url": "https://pin.example/v1", "models": [{"id": "fixed"}]}}`), 0o600)
	start := time.Now()
	got.Models, got.Failed = nil, nil
	json.Unmarshal(call(mux, "GET", "/api/piko/models", "").Body.Bytes(), &got)
	if time.Since(start) > 2500*time.Millisecond {
		t.Fatalf("waited %s", time.Since(start))
	}
	if len(got.Models) != 1 || got.Models[0].ID != "inference-server/pin/fixed" || len(got.Failed) != 1 || !strings.Contains(got.Failed[0].Error, "lab.slow.example did not list its models within 1s") {
		t.Fatalf("slow: %+v", got)
	}
	ListLimit = was
	// piko's list stops whole at an endpoint whose key it cannot read: that
	// one says how to give it again (in Settings where the Studio gave it,
	// piko's command where the person added it), the endpoints before it
	// and those with fixed models are listed, and one it did not get to says
	// so.
	os.WriteFile(b.m.ListFile(), []byte(`{"a": {"url": "https://a.up.example/v1"}, "b": {"url": "https://b.nokey.example/v1"}, "c": {"url": "https://c.up.example/v1"}, "d": {"url": "https://d.example/v1", "models": [{"id": "fixed"}]}}`), 0o600)
	got.Models, got.Failed = nil, nil
	json.Unmarshal(call(mux, "GET", "/api/piko/models", "").Body.Bytes(), &got)
	ids = ids[:0]
	for _, x := range got.Models {
		ids = append(ids, x.ID)
	}
	said := map[string]string{}
	for _, f := range got.Failed {
		said[f.Endpoint] = f.Error
	}
	if !slices.Equal(ids, []string{"inference-server/d/fixed"}) || len(said) != 3 ||
		said["b"] != "piko has no key for b on this computer now. Run pw piko inference-servers auth b" ||
		said["a"] != "Not read, because piko stopped at b." || said["c"] != "Not read, because piko stopped at b." {
		t.Fatalf("no key: %+v", got)
	}
	if s := NoKey("lab", true); s != "piko has no key for lab on this computer now. Press Give it the key again in the notice on this chat." {
		t.Errorf("handed over: %q", s)
	}
	// The proxy and certificate settings reach piko's commands; the
	// Studio's keys do not.
	env := map[string]string{"HOME": b.home, "PATH": "/usr/bin:/bin", "HTTPS_PROXY": "http://proxy.example:3128", "SSL_CERT_FILE": "/etc/ca.pem", "PW_API_KEY": "pwt_studio"}
	b.m.Getenv = func(k string) string { return env[k] }
	got2 := strings.Join(b.m.commandEnv(), "\n")
	if !strings.Contains(got2, "HTTPS_PROXY=http://proxy.example:3128") || !strings.Contains(got2, "SSL_CERT_FILE=/etc/ca.pem") || strings.Contains(got2, "PW_API_KEY") {
		t.Fatalf("%s", got2)
	}
}

// piko reads the address at each call to the model, so piko's entry
// changes address or models only while no chat on the endpoint answers: a
// change waits, said in the offer, and is made once they end; a newer one
// goes instead; a new key alone does not wait; and a hand-over while one
// answers is done after it.
func TestFollowWaitsForTheEndpointsChats(t *testing.T) {
	was, wasLimit := IdlePoll, IdleLimit
	IdlePoll = 20 * time.Millisecond
	t.Cleanup(func() { IdlePoll, IdleLimit = was, wasLimit })
	b := newEndpointBed(t, "")
	b.m.keychainHere = true
	ctx := context.Background()
	if _, err := b.m.Hand(ctx, lab, ""); err != nil {
		t.Fatal(err)
	}
	b.calls(t)
	var busy atomic.Bool
	busy.Store(true)
	b.m.EndpointIdle = func(context.Context) bool { return !busy.Load() }
	mux := b.routed(t, nil)
	moved := lab
	moved.URL = "https://lab2.example.org/v1"
	b.m.StudioEndpoint = func() *StudioEndpoint { c := moved; return &c }
	b.m.FollowLater(func() *StudioEndpoint { c := moved; return &c })
	time.Sleep(200 * time.Millisecond)
	if calls := b.calls(t); calls[0] != "" {
		t.Fatalf("changed while a chat answers: %q", calls)
	}
	var v endpointsView
	json.Unmarshal(call(mux, "GET", "/api/piko/endpoints", "").Body.Bytes(), &v)
	if v.Studio == nil || !strings.Contains(v.Studio.Waiting, "when the chats on it finish") {
		t.Fatalf("not said: %+v", v.Studio)
	}
	// A newer change while it waits goes instead.
	newer := moved
	newer.URL = "https://lab3.example.org/v1"
	b.m.FollowLater(func() *StudioEndpoint { c := newer; return &c })
	time.Sleep(100 * time.Millisecond)
	busy.Store(false)
	if !b.m.Settled(10 * time.Second) {
		t.Fatal("not settled")
	}
	if l := b.list(t); l["lab"]["url"] != "https://lab3.example.org/v1" {
		t.Fatalf("after the chats ended: %v", l)
	}
	v = endpointsView{}
	json.Unmarshal(call(mux, "GET", "/api/piko/endpoints", "").Body.Bytes(), &v)
	if v.Studio.Waiting != "" {
		t.Fatalf("still said waiting: %+v", v.Studio)
	}
	b.calls(t)
	// A new key alone changes no address: it does not wait.
	busy.Store(true)
	rekeyed := newer
	rekeyed.Token = "tok-new"
	b.m.FollowLater(func() *StudioEndpoint { c := rekeyed; return &c })
	settled := b.m.Settled(10 * time.Second)
	calls := strings.Join(b.calls(t), "\n")
	tok, _ := os.ReadFile(b.m.readHanded()["lab"].File)
	if !settled || !strings.Contains(calls, "auth lab|tok-new|") && strings.TrimSpace(string(tok)) != "tok-new" {
		t.Fatalf("a new key waited: %q %q", calls, tok)
	}
	// A hand-over with a new address while a chat answers: done after.
	other := rekeyed
	other.URL = "https://lab4.example.org/v1"
	if name, err := b.m.Hand(ctx, other, ""); err != nil || name != "lab" {
		t.Fatalf("hand: %q %v", name, err)
	}
	if l := b.list(t); l["lab"]["url"] != "https://lab3.example.org/v1" {
		t.Fatalf("changed while a chat answers: %v", l)
	}
	busy.Store(false)
	if !b.m.Settled(10*time.Second) || b.list(t)["lab"]["url"] != "https://lab4.example.org/v1" {
		t.Fatalf("after: %v", b.list(t))
	}
	// Chats that answer for longer than the limit: said, not done.
	IdleLimit = 50 * time.Millisecond
	busy.Store(true)
	last := other
	last.URL = "https://lab5.example.org/v1"
	b.m.FollowLater(func() *StudioEndpoint { c := last; return &c })
	if !b.m.Settled(10*time.Second) || !strings.Contains(b.m.FollowError(), "were answering for") || b.list(t)["lab"]["url"] != "https://lab4.example.org/v1" {
		t.Fatalf("over the limit: %q %v", b.m.FollowError(), b.list(t))
	}
}

// piko's words for a key it cannot read, on both systems, are known; other
// errors are not taken for it.
func TestKeyUnread(t *testing.T) {
	for text, want := range map[string]bool{
		"2026-12-23T11:15:07Z [ERROR] trial: inference server credential is unavailable on the session host":   true,
		"stream error: could not read the inference server token from the OS credential store on this host":    true,
		"stream error: could not read the inference server credential file on this host":                       true,
		"stream error: executing request: Post \"http://127.0.0.1:1/v1/chat/completions\": connection refused": false,
		"API error 401 Unauthorized: {\"error\":{\"message\":\"bad token\"}}":                                  false,
	} {
		if KeyUnread(text) != want {
			t.Errorf("%q: %v", text, !want)
		}
	}
}

// The model a chat starts on with no sign-in is one of the entry the
// Studio handed piko: its first fixed model, else the first piko finds at
// its address, kept for later reads. An entry made in a terminal is never
// it.
func TestHandedModel(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"lab": {"url": "https://lab.up.example/v1"}, "pin": {"url": "https://pin.example/v1", "models": [{"id": "fixed"}]}}`), 0o600)
	if got := b.m.HandedModel(); got != "" {
		t.Fatalf("nothing handed: %q", got)
	}
	b.m.writeHanded(map[string]handed{"lab": {URL: "https://lab.up.example/v1", Studio: true}})
	if got := b.m.LearnHandedModel(context.Background()); got != "inference-server/lab/found" {
		t.Fatalf("found: %q", got)
	}
	if got := b.m.HandedModel(); got != "inference-server/lab/found" {
		t.Fatalf("kept: %q", got)
	}
	b.m.writeHanded(map[string]handed{"pin": {URL: "https://pin.example/v1", Studio: true}})
	if got := b.m.HandedModel(); got != "inference-server/pin/fixed" {
		t.Fatalf("fixed: %q", got)
	}
}

// The model a piko chat starts on with the entry the Studio handed is the
// one the Studio's assistant uses, where piko finds it there; else the
// first that is not plainly an embedding or a reranker; else none.
func TestHandedModelIsTheStudiosModel(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	os.WriteFile(b.m.ListFile(), []byte(`{"gw": {"url": "https://gw.example/v1"}, "vec": {"url": "https://embeds.example/v1"}, "pin": {"url": "https://pin.example/v1", "models": [{"id": "text-embedding-3-small"}, {"id": "chat-1"}, {"id": "chat-2"}]}}`), 0o600)
	b.m.writeHanded(map[string]handed{"gw": {URL: "https://gw.example/v1", Studio: true}})
	for _, c := range []struct{ studio, want string }{
		{"writer", "inference-server/gw/writer"},
		{"coder", "inference-server/gw/coder"},
		{"elsewhere-model", "inference-server/gw/coder"},
		{"", "inference-server/gw/coder"},
	} {
		b.m.SetChatModel(c.studio)
		if got := b.m.LearnHandedModel(context.Background()); got != c.want {
			t.Errorf("the Studio on %q: learned %q, want %q", c.studio, got, c.want)
		}
		if got := b.m.HandedModel(); got != c.want {
			t.Errorf("the Studio on %q: %q, want %q", c.studio, got, c.want)
		}
	}
	// The Studio's model is kept with the entry: a Studio started again
	// picks it still.
	b.m.SetChatModel("writer")
	again := &Module{Home: b.m.Home, Base: b.m.Base, Getenv: b.m.Getenv, FindPW: b.m.FindPW}
	if got := again.LearnHandedModel(context.Background()); got != "inference-server/gw/writer" {
		t.Errorf("after a restart: %q", got)
	}
	if h := again.readHanded()["gw"]; h.Chat != "writer" || !h.Studio {
		t.Errorf("kept %+v", h)
	}
	// Only an embedding and a reranker: none, and the chat asks for one.
	b.m.writeHanded(map[string]handed{"vec": {URL: "https://embeds.example/v1", Studio: true}})
	b.m.SetChatModel("coder")
	if got := b.m.LearnHandedModel(context.Background()); got != "" {
		t.Errorf("nothing fits: %q", got)
	}
	// The entry's fixed models are picked from the same way.
	b.m.writeHanded(map[string]handed{"pin": {URL: "https://pin.example/v1", Studio: true}})
	b.m.SetChatModel("chat-2")
	if got := b.m.HandedModel(); got != "inference-server/pin/chat-2" {
		t.Errorf("fixed, the Studio's: %q", got)
	}
	// "" keeps what was kept; a record with none picks the first that chats.
	b.m.SetChatModel("")
	if got := b.m.HandedModel(); got != "inference-server/pin/chat-2" {
		t.Errorf("fixed, kept: %q", got)
	}
	b.m.writeHanded(map[string]handed{"pin": {URL: "https://pin.example/v1", Studio: true}})
	if got := b.m.HandedModel(); got != "inference-server/pin/chat-1" {
		t.Errorf("fixed, first that chats: %q", got)
	}
}

func TestNotChat(t *testing.T) {
	for id, want := range map[string]bool{
		"text-embedding-x": true, "nomic-embed-text": true, "BAAI/bge-m3": true, "bge-reranker-v2": true,
		"intfloat/e5-large": true, "gte-base": true, "jina-reranker-v2": true, "Cohere-rerank-v3": true,
		"coder": false, "stand/coder": false, "gpt-oss-120b": false, "qwen3-coder-30b": false, "llama-3.3-70b": false,
	} {
		if got := notChat.MatchString(id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

// HandedModel reads piko's list in the background as a job of the Studio:
// a stopping Studio ends it, and its stop waits for it.
func TestHandedModelReadEndsWithTheStudio(t *testing.T) {
	skipWindows(t)
	b := newEndpointBed(t, "")
	a := app.New(config.Config{}, slog.New(slog.DiscardHandler), nil, nil)
	ctx, stop := context.WithCancel(context.Background())
	a.Start(ctx)
	b.m.A = a
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	// "slow": the stand-in's list takes 3 seconds.
	os.WriteFile(b.m.ListFile(), []byte(`{"gw": {"url": "https://slow-gw.example/v1"}}`), 0o600)
	b.m.writeHanded(map[string]handed{"gw": {URL: "https://slow-gw.example/v1", Studio: true}})
	if got := b.m.HandedModel(); got != "" {
		t.Fatalf("before the read: %q", got)
	}
	for i := 0; !strings.Contains(readRan(b), "list"); i++ {
		if i > 200 {
			t.Fatal("the list was not read")
		}
		time.Sleep(10 * time.Millisecond)
	}
	began := time.Now()
	stop()
	a.Wait(10 * time.Second)
	if took := time.Since(began); took > 2500*time.Millisecond {
		t.Errorf("the read outlived the Studio's stop by %v", took)
	}
	b.m.handedMu.Lock()
	reading := b.m.handedReading
	b.m.handedMu.Unlock()
	if reading {
		t.Error("still reading after the stop")
	}
}

func readRan(b *endpointBed) string {
	d, _ := os.ReadFile(b.ran)
	return string(d)
}
