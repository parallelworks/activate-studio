//go:build !windows

package pikoinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// gw is the Studio's endpoint as a gateway that lists its models (no
// fixed list): standPW's list gives coder and writer, after an embedding
// and a reranker.
var gw = StudioEndpoint{URL: "https://gw.example.org/v1", Token: "tok-secret-1"}

// sizeBed is endpointBed with the Studio's endpoint at e, whose list of
// models gives the sizes in *reported (an error where *down).
type sizeBed struct {
	*endpointBed
	mu       sync.Mutex
	e        StudioEndpoint
	reported map[string]int64
	down     bool
	asked    int
}

func newSizeBed(t *testing.T, e StudioEndpoint, reported map[string]int64) *sizeBed {
	t.Helper()
	b := &sizeBed{endpointBed: newEndpointBed(t, ""), e: e, reported: reported}
	b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "file")
	b.m.StudioEndpoint = func() *StudioEndpoint {
		b.mu.Lock()
		defer b.mu.Unlock()
		c := b.e
		return &c
	}
	b.m.EndpointWindows = func(context.Context) (map[string]int64, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.asked++
		if b.down {
			return nil, errors.New("the endpoint did not answer")
		}
		out := map[string]int64{}
		for k, v := range b.reported {
			out[k] = v
		}
		return out, nil
	}
	return b
}

func (b *sizeBed) report(r map[string]int64, down bool) {
	b.mu.Lock()
	b.reported, b.down = r, down
	b.mu.Unlock()
}

// overrides is entry name's modelOverrides in piko's list.
func (b *sizeBed) overrides(t *testing.T, name string) map[string]map[string]any {
	t.Helper()
	o, _ := b.list(t)[name]["modelOverrides"].(map[string]any)
	out := map[string]map[string]any{}
	for k, v := range o {
		out[k], _ = v.(map[string]any)
	}
	return out
}

func (b *sizeBed) sizes(t *testing.T, name string) map[string]Size {
	t.Helper()
	e, ok := b.m.entry(name)
	if !ok {
		t.Fatalf("no entry %s", name)
	}
	return e.Sizes
}

func window(o map[string]map[string]any, id string) any { return o[id]["contextWindow"] }

// Handed over, the entry is given the size its endpoint gives each model,
// in piko's own place for it (modelOverrides.<model>.contextWindow); a
// model it gives none for is left to piko's default, and an endpoint that
// gives none leaves no modelOverrides at all.
func TestTheEntryIsGivenTheSizesItsEndpointGives(t *testing.T) {
	b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000})
	ctx := context.Background()
	name, err := b.m.Hand(ctx, gw, "")
	if err != nil {
		t.Fatal(err)
	}
	o := b.overrides(t, name)
	if len(o) != 1 || window(o, "coder") != float64(1_000_000) {
		t.Errorf("overrides: %v", o)
	}
	if s := b.sizes(t, name); s["coder"] != (Size{Tokens: 1_000_000, By: byEndpoint}) || len(s) != 1 {
		t.Errorf("sizes: %v", s)
	}
	if l := b.list(t)[name]; l["url"] != gw.URL || l["apiKeyFile"] == nil {
		t.Errorf("the rest of the entry: %v", l)
	}

	none := newSizeBed(t, gw, map[string]int64{})
	name, err = none.m.Hand(ctx, gw, "")
	if err != nil {
		t.Fatal(err)
	}
	if l := none.list(t)[name]; l["modelOverrides"] != nil {
		t.Errorf("an endpoint that gives no size: %v", l)
	}
	if s := none.sizes(t, name); len(s) != 0 {
		t.Errorf("sizes said: %v", s)
	}
}

// A size the endpoint changes is followed; one the person set is kept
// through any the endpoint gives, and Clear goes back to the endpoint's.
// A size the endpoint no longer gives is taken away, unless the endpoint
// could not be read, when the last one stays.
func TestSizesFollowTheEndpointUnlessThePersonSetOne(t *testing.T) {
	b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000, "writer": 200_000})
	ctx := context.Background()
	name, _ := b.m.Hand(ctx, gw, "")
	b.report(map[string]int64{"coder": 2_000_000, "writer": 200_000}, false)
	if err := b.m.SyncSizes(ctx); err != nil {
		t.Fatal(err)
	}
	if o := b.overrides(t, name); window(o, "coder") != float64(2_000_000) {
		t.Errorf("followed: %v", o)
	}
	if err := b.m.SetSize(ctx, name, "coder", 500_000); err != nil {
		t.Fatal(err)
	}
	b.report(map[string]int64{"coder": 3_000_000, "writer": 200_000}, false)
	b.m.SyncSizes(ctx)
	if o, s := b.overrides(t, name), b.sizes(t, name); window(o, "coder") != float64(500_000) || s["coder"].By != byYou {
		t.Errorf("the person's: %v %v", o, s)
	}
	// Read down: the last sizes stay.
	b.report(nil, true)
	b.m.SyncSizes(ctx)
	if o := b.overrides(t, name); window(o, "writer") != float64(200_000) || window(o, "coder") != float64(500_000) {
		t.Errorf("endpoint down: %v", o)
	}
	// No longer given: piko's default again.
	b.report(map[string]int64{"coder": 3_000_000}, false)
	b.m.SyncSizes(ctx)
	if o, s := b.overrides(t, name), b.sizes(t, name); o["writer"] != nil || s["writer"] != (Size{}) {
		t.Errorf("writer no longer given: %v %v", o, s)
	}
	if err := b.m.SetSize(ctx, name, "coder", 0); err != nil {
		t.Fatal(err)
	}
	if o, s := b.overrides(t, name), b.sizes(t, name); window(o, "coder") != float64(3_000_000) || s["coder"].By != byEndpoint {
		t.Errorf("cleared: %v %v", o, s)
	}
	// A size for a model the endpoint gives none for, then cleared: none.
	b.m.SetSize(ctx, name, "writer", 64_000)
	if s := b.sizes(t, name); s["writer"] != (Size{Tokens: 64_000, By: byYou}) {
		t.Errorf("set: %v", s)
	}
	b.m.SetSize(ctx, name, "writer", 0)
	if o := b.overrides(t, name); o["writer"] != nil {
		t.Errorf("cleared to none: %v", o)
	}
	for _, bad := range []int64{-1, MaxWindow + 1} {
		if err := b.m.SetSize(ctx, name, "coder", bad); err == nil {
			t.Errorf("%d taken", bad)
		}
	}
}

// The owner's case: an entry the Studio handed over before it gave sizes,
// whose size the person put in piko's file by hand. At the Studio's start
// (or as the entry's models are read again) the entry gets the sizes its
// endpoint gives, and the person's stays theirs: kept, said as set by
// them in the file, and never written over, whatever the endpoint gives.
func TestAnEntryHandedBeforeGetsItsSizesAndThePersonsStays(t *testing.T) {
	b := newSizeBed(t, gw, nil)
	b.m.EndpointWindows = nil // the Studio before this change
	ctx := context.Background()
	name, _ := b.m.Hand(ctx, gw, "")
	if l := b.list(t)[name]; l["modelOverrides"] != nil {
		t.Fatalf("%v", l)
	}
	// By hand, in the file, as a way round.
	l := b.list(t)
	l[name]["modelOverrides"] = map[string]any{"writer": map[string]any{"contextWindow": 1_000_000, "name": "Writer"}}
	d, _ := json.MarshalIndent(l, "", "  ")
	os.WriteFile(b.m.ListFile(), d, 0o600)

	b.m.EndpointWindows = func(context.Context) (map[string]int64, error) {
		return map[string]int64{"coder": 131_072, "writer": 32_768}, nil
	}
	b.m.SyncSizesLater()
	deadline := time.Now().Add(10 * time.Second)
	for window(b.overrides(t, name), "coder") == nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	o := b.overrides(t, name)
	if window(o, "coder") != float64(131_072) || window(o, "writer") != float64(1_000_000) || o["writer"]["name"] != "Writer" {
		t.Errorf("overrides: %v", o)
	}
	if s := b.sizes(t, name); s["writer"] != (Size{Tokens: 1_000_000, By: byFile}) || s["coder"] != (Size{Tokens: 131_072, By: byEndpoint}) {
		t.Errorf("sizes: %v", s)
	}
	// The endpoint changes its number: the person's still stands.
	b.m.EndpointWindows = func(context.Context) (map[string]int64, error) {
		return map[string]int64{"coder": 131_072, "writer": 65_536}, nil
	}
	b.m.SyncSizes(ctx)
	if o := b.overrides(t, name); window(o, "writer") != float64(1_000_000) {
		t.Errorf("written over: %v", o)
	}
	// And a number the Studio wrote, changed by hand, is the person's then.
	l = b.list(t)
	l[name]["modelOverrides"].(map[string]any)["coder"] = map[string]any{"contextWindow": 100_000}
	d, _ = json.MarshalIndent(l, "", "  ")
	os.WriteFile(b.m.ListFile(), d, 0o600)
	b.m.SyncSizes(ctx)
	if s := b.sizes(t, name); s["coder"] != (Size{Tokens: 100_000, By: byFile}) {
		t.Errorf("changed by hand: %v", s)
	}
	if h := b.m.readHanded()[name]; len(h.Sizes) != 0 {
		t.Errorf("the receipt still claims: %v", h.Sizes)
	}
}

// The sizes hold: a new key (piko's own auth keeps them), a new address
// (piko's remove and add make the entry without them: they are written
// again) and a handing over again keep them; Remove takes them with the
// entry, and an entry handed over afresh starts from its endpoint's.
func TestSizesHoldUntilTheEntryIsRemoved(t *testing.T) {
	for _, kc := range []bool{false, true} {
		b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000})
		b.m.keychainHere = kc
		if kc {
			b.m.Getenv = withEnv(b.m.Getenv, "STUDIO_PIKO_TOKEN", "")
		}
		ctx := context.Background()
		name, _ := b.m.Hand(ctx, gw, "")
		b.m.SetSize(ctx, name, "writer", 64_000)
		want := func(what string) {
			t.Helper()
			o := b.overrides(t, name)
			if window(o, "coder") != float64(1_000_000) || window(o, "writer") != float64(64_000) {
				t.Errorf("keychain %v, %s: %v", kc, what, o)
			}
		}
		e := gw
		e.Token = "tok-secret-2"
		b.mu.Lock()
		b.e = e
		b.mu.Unlock()
		if err := b.m.Follow(ctx, &e); err != nil {
			t.Fatal(err)
		}
		want("a new key")
		e.URL = "https://gw2.example.org/v1"
		b.mu.Lock()
		b.e = e
		b.mu.Unlock()
		if err := b.m.Follow(ctx, &e); err != nil {
			t.Fatal(err)
		}
		if b.list(t)[name]["url"] != e.URL {
			t.Fatalf("not moved: %v", b.list(t))
		}
		want("a new address")
		if _, err := b.m.Hand(ctx, e, ""); err != nil {
			t.Fatal(err)
		}
		want("handed over again")
		if err := b.m.RemoveHanded(ctx); err != nil {
			t.Fatal(err)
		}
		if _, ok := b.m.readHanded()[name]; ok || len(b.list(t)) != 0 {
			t.Errorf("removed: %v %v", b.m.readHanded(), b.list(t))
		}
		name, _ = b.m.Hand(ctx, e, "")
		if o := b.overrides(t, name); window(o, "coder") != float64(1_000_000) || o["writer"] != nil {
			t.Errorf("afresh: %v", o)
		}
	}
}

// An entry the person made in a terminal is shown with the sizes they set
// in the file, and the Studio changes nothing in it: neither a size asked
// for in Settings, nor its endpoint's.
func TestAnEntryMadeInATerminalIsLeftAsItIs(t *testing.T) {
	b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000})
	ctx := context.Background()
	os.MkdirAll(strings.TrimSuffix(b.m.ListFile(), "/inference-servers.json"), 0o700)
	body := `{"mine": {"url": "https://gw.example.org/v1", "apiKeyEnv": "MY_KEY", "modelOverrides": {"big": {"contextWindow": 1000000}}}}`
	os.WriteFile(b.m.ListFile(), []byte(body), 0o600)
	if s := b.sizes(t, "mine"); s["big"] != (Size{Tokens: 1_000_000, By: byFile}) {
		t.Errorf("sizes: %v", s)
	}
	if err := b.m.SetSize(ctx, "mine", "big", 5); !errors.Is(err, errNotOurs) {
		t.Errorf("set: %v", err)
	}
	b.m.SyncSizes(ctx)
	if d, _ := os.ReadFile(b.m.ListFile()); string(d) != body {
		t.Errorf("changed: %s", d)
	}
}

// The Studio's write waits for piko's own lock on its list (a piko
// command changing it now), reads the list again under it, and changes
// that entry's modelOverrides alone: every other entry, and every other
// field of the entry, piko's and ones the Studio does not know, as they
// were; the list stays readable by the person alone.
func TestTheWriteTakesPikosLockAndKeepsTheRest(t *testing.T) {
	b := newSizeBed(t, gw, nil)
	ctx := context.Background()
	name, _ := b.m.Hand(ctx, gw, "")
	l := b.list(t)
	l["other"] = map[string]any{"url": "http://localhost:8000/v1", "futureField": []any{1, "two"}, "modelOverrides": map[string]any{"x": map[string]any{"contextWindow": 7}}}
	l[name]["futureField"] = "kept"
	d, _ := json.MarshalIndent(l, "", "  ")
	os.WriteFile(b.m.ListFile(), d, 0o600)

	lock, err := os.OpenFile(b.m.ListFile()+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.m.SetSize(ctx, name, "coder", 1_000_000) }()
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("written while piko held its lock: %v", err)
	default:
	}
	// piko's command, under its lock, adds an entry: the Studio's write,
	// after, keeps it.
	l["added-meanwhile"] = map[string]any{"url": "http://localhost:9000/v1"}
	d, _ = json.MarshalIndent(l, "", "  ")
	os.WriteFile(b.m.ListFile(), d, 0o600)
	unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	after := b.list(t)
	if after["added-meanwhile"] == nil || after["other"]["futureField"] == nil || after[name]["futureField"] != "kept" {
		t.Errorf("lost: %v", after)
	}
	if o, _ := json.Marshal(after["other"]); !bytes.Contains(o, []byte(`"contextWindow":7`)) {
		t.Errorf("another entry's size: %s", o)
	}
	if o := b.overrides(t, name); window(o, "coder") != float64(1_000_000) {
		t.Errorf("not written: %v", o)
	}
	if fi, _ := os.Stat(b.m.ListFile()); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// Held past ListLock: said, nothing written.
	unix.Flock(int(lock.Fd()), unix.LOCK_EX)
	was := ListLock
	ListLock = 200 * time.Millisecond
	defer func() { ListLock = was }()
	if err := b.m.SetSize(ctx, name, "coder", 2_000_000); err == nil || !strings.Contains(err.Error(), "being changed by piko") {
		t.Errorf("held: %v", err)
	}
	unix.Flock(int(lock.Fd()), unix.LOCK_UN)
}

// A write of piko's list that fails (its lock held past ListLock) leaves
// the receipt as it was: the size in the list, which the Studio wrote, is
// still the Studio's, not taken for the person's, and once the lock is
// free the entry follows the endpoint again.
func TestAWriteThatFailsLeavesTheReceiptAsItWas(t *testing.T) {
	b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000})
	ctx := context.Background()
	name, err := b.m.Hand(ctx, gw, "")
	if err != nil {
		t.Fatal(err)
	}
	was := ListLock
	ListLock = 200 * time.Millisecond
	defer func() { ListLock = was }()
	lock, err := os.OpenFile(b.m.ListFile()+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	b.report(map[string]int64{"coder": 2_000_000}, false)
	if err := b.m.SyncSizes(ctx); err == nil {
		t.Error("the sync wrote while piko held its lock")
	}
	if err := b.m.SetSize(ctx, name, "coder", 500_000); err == nil {
		t.Error("the size was set while piko held its lock")
	}
	if got := b.m.readHanded()[name].Sizes["coder"]; got != (Size{Tokens: 1_000_000, By: byEndpoint}) {
		t.Errorf("receipt after the failed writes: %v", got)
	}
	if s := b.sizes(t, name); s["coder"] != (Size{Tokens: 1_000_000, By: byEndpoint}) {
		t.Errorf("said after the failed writes: %v", s)
	}
	unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	if err := b.m.SyncSizes(ctx); err != nil {
		t.Fatal(err)
	}
	if o, s := b.overrides(t, name), b.sizes(t, name); window(o, "coder") != float64(2_000_000) || s["coder"].By != byEndpoint {
		t.Errorf("not followed once the lock was free: %v %v", o, s)
	}
}

// PUT /api/piko/endpoints/{name}/sizes sets a size and answers with the
// list as GET does, the size said with who set it; a page of another site
// changes nothing.
func TestTheSizesRoute(t *testing.T) {
	b := newSizeBed(t, gw, map[string]int64{"coder": 1_000_000})
	e := gw
	mux := b.routed(t, &e)
	b.m.EndpointWindows = func(context.Context) (map[string]int64, error) { return map[string]int64{"coder": 1_000_000}, nil }
	name, _ := b.m.Hand(context.Background(), gw, "")
	put := func(body string, other bool) (int, map[string]any) {
		req := httptest.NewRequest("PUT", "/api/piko/endpoints/"+name+"/sizes", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if other {
			req.Header.Set("Origin", "https://elsewhere.example")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := put(`{"model":"writer","tokens":400000}`, false)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, out)
	}
	ents, _ := out["endpoints"].([]any)
	got, _ := json.Marshal(ents)
	if !bytes.Contains(got, []byte(`"sizes":{"coder":{"by":"endpoint","tokens":1000000},"writer":{"by":"you","tokens":400000}}`)) {
		t.Errorf("answer: %s", got)
	}
	if code, _ := put(`{"model":"writer","tokens":5}`, true); code != http.StatusForbidden {
		t.Errorf("another site: %d", code)
	}
	if code, _ := put(`{"tokens":5}`, false); code != http.StatusBadRequest {
		t.Errorf("no model: %d", code)
	}
	if code, out := put(`{"model":"writer","tokens":-3}`, false); code != http.StatusUnprocessableEntity {
		t.Errorf("negative: %d %v", code, out)
	}
}

// Every model an entry's modelOverrides names is given, whatever it sets,
// so Settings can say one the endpoint does not list.
func TestAnEntrySaysEveryModelItsFileNames(t *testing.T) {
	b := newSizeBed(t, gw, nil)
	list := map[string]any{"lab": map[string]any{
		"url":            "http://127.0.0.1:9/v1",
		"models":         []any{map[string]any{"id": "coder"}},
		"modelOverrides": map[string]any{"coder": map[string]any{"contextWindow": 32_768}, "granite-3b": map[string]any{"name": "Granite"}},
	}}
	d, _ := json.Marshal(list)
	os.MkdirAll(filepath.Dir(b.m.ListFile()), 0o700)
	if err := os.WriteFile(b.m.ListFile(), d, 0o600); err != nil {
		t.Fatal(err)
	}
	es, err := b.m.Endpoints()
	if err != nil || len(es) != 1 {
		t.Fatalf("%v %v", es, err)
	}
	if got := es[0].Overrides; len(got) != 2 || got[0] != "coder" || got[1] != "granite-3b" {
		t.Fatalf("overrides: %v", got)
	}
}
