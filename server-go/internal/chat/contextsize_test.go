//go:build !windows

package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
)

// everyForm is an endpoint's list of models giving each model's context
// size by each name endpoints use, at the top of its entry and inside a
// model_info or limits object, a single-model llama-server's meta.n_ctx
// (the window its slots take, never n_ctx_train, the model's trained
// maximum), and models that give none, or none that counts.
const everyForm = `{"object":"list","data":[
 {"id":"a-1m","object":"model","context_window":1000000},
 {"id":"b-vllm","object":"model","max_model_len":131072},
 {"id":"c-router","object":"model","context_length":"262144"},
 {"id":"d-max","object":"model","max_context_length":200000},
 {"id":"e-input","object":"model","max_input_tokens":1048576},
 {"id":"f-info","object":"model","model_info":{"max_input_tokens":400000,"max_tokens":8192}},
 {"id":"g-limits","object":"model","limits":{"context_length":32768}},
 {"id":"h-none","object":"model"},
 {"id":"i-zero","object":"model","context_length":0},
 {"id":"j-words","object":"model","context_length":"lots"},
 {"id":"k-half","object":"model","context_window":1.5},
 {"id":"l-llama","object":"model","created":1766800000,"owned_by":"llamacpp","meta":{"vocab_type":2,"n_vocab":151936,"n_ctx":4096,"n_ctx_train":131072,"n_embd":2048,"n_params":1720574976,"size":1104814080}},
 {"id":"m-llama-asleep-zero","object":"model","owned_by":"llamacpp","meta":{"n_ctx":0,"n_ctx_train":131072}},
 {"id":"n-llama-trained-none","object":"model","owned_by":"llamacpp","meta":{"n_ctx_train":131072}},
 {"id":"o-meta-other-none","object":"model","meta":{"context_length":8192}}
]}`

var everyFormWants = map[string]int64{
	"a-1m": 1_000_000, "b-vllm": 131_072, "c-router": 262_144, "d-max": 200_000,
	"e-input": 1_048_576, "f-info": 400_000, "g-limits": 32_768, "l-llama": 4_096,
}

// sizeStand is an OpenAI-compatible endpoint (not ACTIVATE) whose /models
// is list, taking only key; asked counts its lists.
func sizeStand(t *testing.T, list, key string) (*httptest.Server, *int32) {
	t.Helper()
	var asked int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			atomic.AddInt32(&asked, 1)
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, list)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.Close)
	return s, &asked
}

// The Studio reads each model's size from its endpoint's list as it lists
// the assistant's models, by every name it is given under; a model that
// gives none (or zero, words, a fraction) has none. Its own list says each
// as context_window, and piko is given the same sizes without a request of
// its own to the endpoint. A list of models set by hand says nothing of
// sizes, so none is said to be known then.
func TestTheSizeOfEachModelIsReadFromItsEndpoint(t *testing.T) {
	m, srv, _, _ := newTestModule(t, nil)
	stand, asked := sizeStand(t, everyForm, "sk-gw-1234")
	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-gw-1234","baseUrl":"`+stand.URL+`/v1"}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if _, err := m.endpointWindowsForPiko(context.Background()); err == nil {
		t.Error("sizes said before the list was read")
	}
	listed := get(t, srv.URL+"/api/chat/models")
	lists := atomic.LoadInt32(asked)
	got, err := m.endpointWindowsForPiko(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(asked) != lists {
		t.Error("piko's sizes asked the endpoint again")
	}
	if len(got) != len(everyFormWants) {
		t.Errorf("read %v", got)
	}
	for id, n := range everyFormWants {
		if got[id] != n {
			t.Errorf("%s: %d, want %d", id, got[id], n)
		}
	}
	b, _ := json.Marshal(listed["models"])
	var models []map[string]any
	json.Unmarshal(b, &models)
	seen := 0
	for _, mo := range models {
		id, _ := mo["id"].(string)
		if want, ok := everyFormWants[id]; ok {
			seen++
			if mo["context_window"] != float64(want) {
				t.Errorf("listed %s: %v", id, mo["context_window"])
			}
		} else if strings.HasSuffix(id, "-none") || strings.HasSuffix(id, "-zero") || strings.HasSuffix(id, "-words") || strings.HasSuffix(id, "-half") {
			if _, has := mo["context_window"]; has {
				t.Errorf("listed %s with a size: %v", id, mo["context_window"])
			}
		}
	}
	if seen != len(everyFormWants) {
		t.Errorf("listed %d of them: %s", seen, b)
	}

	if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-gw-1234","baseUrl":"`+stand.URL+`/v1","endpoint":{"models":["a-1m"]}}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	get(t, srv.URL+"/api/chat/models?refresh=1")
	if got, err := m.endpointWindowsForPiko(context.Background()); err == nil {
		t.Errorf("by hand: %v", got)
	}
}

// The Studio's own engine: a model's window is the size its endpoint gives
// where the built-in guess by name would have taken another (a qwen model
// with a window of a million is not trimmed at 57,344); what the person set
// in chatModelWindows still goes first; and a model whose endpoint gives no
// size is as before, the built-in guess or none.
func TestTheEnginesWindowIsTheEndpointsBeforeAGuess(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	gw.models = `{"data":[{"id":"qwen-long-1m","context_length":1000000},{"id":"qwen-small"},{"id":"plain"},{"id":"plain-1m","max_model_len":1000000}]}`
	get(t, srv.URL+"/api/chat/models")
	for model, want := range map[string]int{"qwen-long-1m": 1_000_000, "qwen-small": 57_344, "plain": 0, "plain-1m": 1_000_000} {
		if got := m.windowFor("", model); got != want {
			t.Errorf("%s: %d, want %d", model, got, want)
		}
	}

	set, srv2, gw2, _ := newTestModule(t, map[string]string{"CHAT_MODEL_WINDOWS": `{"qwen":40000}`})
	gw2.models = gw.models
	get(t, srv2.URL+"/api/chat/models")
	for model, want := range map[string]int{"qwen-long-1m": 40_000, "qwen-small": 40_000, "plain": 0, "plain-1m": 1_000_000} {
		if got := set.windowFor("", model); got != want {
			t.Errorf("set by the person, %s: %d, want %d", model, got, want)
		}
	}
}

// On a Studio people sign in to, two people's endpoints serve one model id
// at two sizes: each person's turn takes their own endpoint's, never the
// size the other's listing read last; a listing that no longer gives a
// size takes only its own endpoint's away.
func TestTwoEndpointsServeOneModelAtTwoSizes(t *testing.T) {
	s := newKeysStudio(t)
	stand := func(key string, list *atomic.Value) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer "+key || !strings.HasSuffix(r.URL.Path, "/models") {
				http.Error(w, `{"error":{"message":"no"}}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, list.Load().(string))
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	var aliceList, bobList atomic.Value
	aliceList.Store(`{"data":[{"id":"gpt-oss-120b","context_length":131072}]}`)
	bobList.Store(`{"data":[{"id":"gpt-oss-120b","max_model_len":32768}]}`)
	aliceAt, bobAt := stand("sk-alice-1234", &aliceList), stand("sk-bob-5678", &bobList)
	cookies := map[string]string{}
	for user, at := range map[string]string{"alice": aliceAt.URL, "bob": bobAt.URL} {
		code, out, set := s.do(user, "POST", "/api/me/model-key", `{"key":"sk-`+user+`-`+map[string]string{"alice": "1234", "bob": "5678"}[user]+`","baseUrl":"`+at+`/v1"}`, "")
		if code != 200 {
			t.Fatalf("%s: %d %v", user, code, out)
		}
		cookies[user] = jar("", set)
	}
	list := func(user string) {
		t.Helper()
		if code, out, _ := s.do(user, "GET", "/api/chat/models?refresh=1", "", cookies[user]); code != 200 {
			t.Fatalf("%s lists: %d %v", user, code, out)
		}
	}
	// The window each person's turn takes: its endpoint is the turn's
	// (st.userBase, from m.cred).
	window := func(user string) int {
		return s.m.windowFor(s.m.cred(s.req(user, cookies[user])).Base(), "gpt-oss-120b")
	}
	list("alice")
	list("bob")
	if a, b := window("alice"), window("bob"); a != 131_072 || b != 32_768 {
		t.Errorf("alice %d, bob %d; want 131072 and 32768", a, b)
	}
	list("alice")
	if b := window("bob"); b != 32_768 {
		t.Errorf("bob after alice listed again: %d", b)
	}
	// Bob's endpoint stops giving a size: his turn goes back to the guess
	// by name; alice's keeps her endpoint's.
	bobList.Store(`{"data":[{"id":"gpt-oss-120b"}]}`)
	list("bob")
	if a, b := window("alice"), window("bob"); a != 131_072 || b != 65_536 {
		t.Errorf("alice %d, bob %d; want 131072 and the guess 65536", a, b)
	}
}

// End to end: the Studio's endpoint, a stand-in that gives its models'
// sizes in every form, handed to piko before the Studio gave sizes, then
// its list read: piko's entry gets each size where piko reads it
// (modelOverrides.<model>.contextWindow), and a model with none has none;
// handed over afresh, it has them at once. An endpoint that gives none
// leaves the entry as piko's add made it.
func TestPikoIsGivenTheSizesTheEndpointGives(t *testing.T) {
	for _, tc := range []struct {
		name, list string
		wants      map[string]int64
	}{
		{"every form", everyForm, everyFormWants},
		{"none", `{"data":[{"id":"a-1m"},{"id":"b"}]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("STUDIO_PIKO_SETUP", "on")
			t.Setenv("STUDIO_PIKO_TOKEN", "file")
			m, srv, _, _ := newTestModule(t, nil)
			pk := pikoinstall.Of(m.A)
			bin := t.TempDir()
			pw := filepath.Join(bin, "pw")
			// piko's add, as piko writes its list: the entry alone.
			os.WriteFile(pw, []byte(`#!/bin/sh
f="$XDG_CONFIG_HOME/pw/inference-servers.json"; mkdir -p "$(dirname "$f")"
[ "$3" = add ] || exit 0
for a; do last=$a; done
while [ $# -gt 0 ]; do case $1 in --url) url=$2; shift;; --api-key-file) file=$2; shift;; esac; shift; done
printf '{\n  "%s": {\n    "url": "%s",\n    "apiKeyFile": "%s"\n  }\n}\n' "$last" "$url" "$file" > "$f"
`), 0o755)
			pk.FindPW = func() string { return pw }
			pk.Home = home
			stand, _ := sizeStand(t, tc.list, "sk-gw-1234")
			// By name, as the gateway stand-in is at 127.0.0.1: a host of
			// its own, not ACTIVATE's.
			stand.URL = strings.Replace(stand.URL, "127.0.0.1", "localhost", 1)
			if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"sk-gw-1234","baseUrl":"`+stand.URL+`/v1"}`); code != 200 {
				t.Fatalf("%d %v", code, out)
			}
			// Handed over first, as before the Studio gave sizes: the
			// sizes come as the Studio next lists its models.
			name, err := pk.Hand(context.Background(), *m.studioEndpointForPiko(), "")
			if err != nil {
				t.Fatal(err)
			}
			get(t, srv.URL+"/api/chat/models")
			if tc.wants != nil {
				deadline := time.Now().Add(10 * time.Second)
				for time.Now().Before(deadline) {
					if b, _ := os.ReadFile(pk.ListFile()); strings.Contains(string(b), "contextWindow") {
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
			} else {
				time.Sleep(300 * time.Millisecond)
			}
			// And one handed over afresh has them at once.
			if err := pk.Remove(context.Background(), name); err != nil {
				t.Fatal(err)
			}
			if name, err = pk.Hand(context.Background(), *m.studioEndpointForPiko(), ""); err != nil {
				t.Fatal(err)
			}
			d, _ := os.ReadFile(pk.ListFile())
			var list map[string]struct {
				URL            string `json:"url"`
				ModelOverrides map[string]struct {
					ContextWindow *int64 `json:"contextWindow"`
				} `json:"modelOverrides"`
			}
			json.Unmarshal(d, &list)
			e := list[name]
			if e.URL != stand.URL+"/v1" || len(e.ModelOverrides) != len(tc.wants) {
				t.Errorf("entry: %s", d)
			}
			for id, n := range tc.wants {
				if o, ok := e.ModelOverrides[id]; !ok || o.ContextWindow == nil || *o.ContextWindow != n {
					t.Errorf("%s: %s", id, d)
				}
			}
			if strings.Contains(string(d), "sk-gw-1234") {
				t.Error("the key is in piko's list")
			}
		})
	}
}
