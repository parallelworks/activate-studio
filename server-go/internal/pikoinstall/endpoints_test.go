//go:build !windows

package pikoinstall

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
exec python3 -I - "$list" "$@" <<'PY'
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
        elif a == "--api-key": i += 1
        else: i += 1
    if ms: e["models"] = ms
    if name in d: print('2026-12-23T00:00:00Z [ERROR] inference server "%s" already exists; edit inference-servers.json or remove it first' % name); sys.exit(1)
    d[name] = e
elif cmd == "remove":
    if args[0] not in d: print('[ERROR] inference server "%s" is not configured on this host' % args[0]); sys.exit(1)
    del d[args[0]]
elif cmd == "auth":
    pass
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
	return b
}

func (b *endpointBed) calls(t *testing.T) []string {
	t.Helper()
	d, _ := os.ReadFile(b.ran)
	os.Remove(b.ran)
	return strings.Split(strings.TrimSpace(string(d)), "\n")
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
		if err := b.m.Follow(ctx, nil); err != nil {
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
	if w := call(mux, "POST", "/api/piko/endpoints", `{"use":"studio"}`, "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusForbidden {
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
		"query":     {&modelkeys.Endpoint{Query: "api-version=1"}, "api-version=1", "k"},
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
}
