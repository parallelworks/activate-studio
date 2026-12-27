package ragendpoint

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

func setup(t *testing.T, env map[string]string, settings string) (*http.ServeMux, *Endpoint, string) {
	return setupWith(t, env, settings, nil)
}

// setupWith is setup with more of the server's configuration (cfgEnv).
func setupWith(t *testing.T, env map[string]string, settings string, cfgEnv map[string]string) (*http.ServeMux, *Endpoint, string) {
	t.Helper()
	ix, kb := t.TempDir(), t.TempDir()
	if settings != "" {
		os.WriteFile(filepath.Join(ix, "settings.json"), []byte(settings), 0o644)
	}
	cfg, err := config.Load(func(k string) string {
		if v, ok := cfgEnv[k]; ok {
			return v
		}
		return map[string]string{"INDEX_BASE": ix, "KB_ROOT": kb, "PORT": "5999", "STUDIO_NODE": "off"}[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	p := platform.New(platform.Options{IndexBase: ix, KBRoot: kb, Home: t.TempDir(), LookupEnv: func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}})
	mux := http.NewServeMux()
	e := Register(mux, a, p)
	return mux, e, ix
}

func call(t *testing.T, mux *http.ServeMux, method, path string) *jsonv.Object {
	t.Helper()
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	v, err := jsonv.Decode(w.Body.Bytes())
	if err != nil || w.Code != 200 {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	return jsonv.Obj(v)
}

func TestRefusals(t *testing.T) {
	mux, _, _ := setup(t, map[string]string{"PW_API_KEY": "k"}, "")
	got := call(t, mux, "GET", "/api/rag/endpoint")
	if string(jsonv.MustMarshal(got)) != `{"state":"stopped","name":null,"url":null,"startedAt":null,"detail":null}` {
		t.Fatal(string(jsonv.MustMarshal(got)))
	}
	got = call(t, mux, "POST", "/api/rag/endpoint/start")
	if d, _ := got.Get("detail"); !strings.HasPrefix(d.(string), "No explicit platform target") {
		t.Fatal(d)
	}
	mux, _, _ = setup(t, map[string]string{"PW_API_KEY": "k", "PW_CONTEXT": "c"}, `{"ragProxyEnabled":false}`)
	if d, _ := call(t, mux, "POST", "/api/rag/endpoint/start").Get("detail"); !strings.HasPrefix(d.(string), "The /v1 surface is disabled") {
		t.Fatal(d)
	}
	mux, _, _ = setup(t, map[string]string{"PW_PLATFORM_HOST": "h", "PW_CLI": "/nonexistent-dir-x/pw", "PATH": ""}, "")
	if d, _ := call(t, mux, "POST", "/api/rag/endpoint/start").Get("detail"); !strings.HasPrefix(d.(string), "No deployment gateway credential") {
		t.Fatal(d)
	}
}

func TestNameFromAppName(t *testing.T) {
	_, e, _ := setup(t, nil, `{"appName":"My Fancy  Studio!"}`)
	if e.Name() != "my-fancy-studio-rag" {
		t.Fatal(e.Name())
	}
	_, e, _ = setup(t, nil, `{"ragEndpointName":"pinned"}`)
	if e.Name() != "pinned" {
		t.Fatal(e.Name())
	}
}

// The endpoint agent: a fake pw that records its arguments, prints the
// URL, and runs the command after --, as `pw endpoints run` does.
func TestStartRunsTheForwarderAndStop(t *testing.T) {
	dir := t.TempDir()
	args := filepath.Join(dir, "args")
	envf := filepath.Join(dir, "env")
	cli := filepath.Join(dir, "pw")
	os.WriteFile(cli, []byte("#!/bin/sh\necho \"$@\" > "+args+"\necho \"$STUDIO_TARGET_PORT $STUDIO_INJECT_KEY $PW_CONTEXT\" > "+envf+"\necho 'Endpoint ready at https://studio-rag.example.com.'\nexec sleep 30\n"), 0o755)
	mux, e, _ := setup(t, map[string]string{"PW_API_KEY": "deploykey", "PW_CONTEXT": "ctx1", "PW_CLI": cli}, "")
	e.Self = []string{"/bin/self", Subcommand}
	got := call(t, mux, "POST", "/api/rag/endpoint/start")
	// Start answers the state as it is then: running already where the
	// child said it was ready before the answer was read.
	if s, _ := got.Get("state"); s != "starting" && s != "running" {
		t.Fatal(string(jsonv.MustMarshal(got)))
	}
	deadline := time.Now().Add(5 * time.Second)
	for e.Status().State != "running" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	st := e.Status()
	if st.State != "running" || st.URL != "https://studio-rag.example.com" || st.Name != "studio-rag" {
		t.Fatalf("%+v", st)
	}
	b, _ := os.ReadFile(args)
	if strings.TrimSpace(string(b)) != "endpoints run --context ctx1 --openai --name studio-rag --subdomain studio-rag -o text -- /bin/self rag-forward" {
		t.Fatalf("%q", b)
	}
	b, _ = os.ReadFile(envf)
	if strings.TrimSpace(string(b)) != "5999 deploykey ctx1" {
		t.Fatalf("%q", b)
	}
	if s, _ := call(t, mux, "POST", "/api/rag/endpoint/stop").Get("state"); s != "stopped" {
		t.Fatal(s)
	}
	// As Node: the child's exit by its signal then reads as an error.
	deadline = time.Now().Add(5 * time.Second)
	for e.Status().State != "error" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if st := e.Status(); st.State != "error" || !strings.HasPrefix(st.Detail, "exited with code null: ") {
		t.Fatalf("%+v", st)
	}
}

func TestMissingCLI(t *testing.T) {
	mux, _, _ := setup(t, map[string]string{"PW_API_KEY": "k", "PW_CONTEXT": "c", "PW_CLI": filepath.Join(t.TempDir(), "pw")}, "")
	got := call(t, mux, "POST", "/api/rag/endpoint/start")
	if s, _ := got.Get("state"); s != "error" {
		t.Fatal(string(jsonv.MustMarshal(got)))
	}
	if d, _ := got.Get("detail"); !strings.Contains(d.(string), "The pw CLI is not available to this deployment (looked for") {
		t.Fatal(d)
	}
}

func TestForwarder(t *testing.T) {
	var seen *http.Request
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Clone(r.Context())
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(201)
		w.Write([]byte("data: " + string(body) + "\n\n"))
		w.(http.Flusher).Flush()
		w.Write([]byte("data: done\n\n"))
	}))
	defer studio.Close()
	port := studio.URL[strings.LastIndex(studio.URL, ":")+1:]
	fwd := httptest.NewServer(Forwarder(port, "inject"))
	defer fwd.Close()

	req, _ := http.NewRequest("POST", fwd.URL+"/v1/chat/completions?x=1", strings.NewReader("hello"))
	req.Host = "public.example"
	req.Header.Set("X-Forwarded-Host", "public.example")
	start := time.Now()
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 201 || string(body) != "data: hello\n\ndata: done\n\n" || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.StatusCode, string(body))
	}
	if time.Since(start) < 400*time.Millisecond {
		t.Fatal("the answer ends 400 ms after the Studio's, as the script's")
	}
	if seen.Header.Get("Authorization") != "Bearer inject" || seen.Header.Get("X-Studio-Injected-Key") != "1" || seen.Host != "127.0.0.1:"+port || seen.Header.Get("X-Forwarded-Host") != "" || seen.URL.RequestURI() != "/v1/chat/completions?x=1" {
		t.Fatal(seen.Header, seen.Host, seen.URL)
	}
	// A caller's own bearer goes through untouched.
	req, _ = http.NewRequest("GET", fwd.URL+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer mine")
	res, _ = http.DefaultClient.Do(req)
	res.Body.Close()
	if seen.Header.Get("Authorization") != "Bearer mine" || seen.Header.Get("X-Studio-Injected-Key") != "" {
		t.Fatal(seen.Header)
	}
	// The Studio not answering: an empty 502.
	studio.Close()
	res, err = http.Get(fwd.URL + "/v1/models")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != 502 || len(b) != 0 {
		t.Fatal(res.StatusCode, string(b))
	}
}

// lateEOF holds back the read that finds the end of a request's body, as
// when the forwarder's Transport is descheduled between the body's last
// bytes and that read.
type lateEOF struct {
	io.ReadCloser
	left int64
}

func (b *lateEOF) Read(p []byte) (int, error) {
	if b.left <= 0 {
		time.Sleep(30 * time.Millisecond)
	}
	n, err := b.ReadCloser.Read(p)
	b.left -= int64(n)
	return n, err
}

// The Studio answers a chat completion with its stream's headers as soon as
// it has the body. Go's HTTP/1 server closes a request's body once its
// handler writes the response header, unless the handler asked for full
// duplex; the forwarder's Transport reads the body once more after its last
// byte, finds it closed, and drops the connection to the Studio, so the
// answer ended before its first word.
func TestForwarderStreamAnsweredBeforeTheBodysEndIsWhole(t *testing.T) {
	studio := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(": open\n\n"))
		w.(http.Flusher).Flush()
		time.Sleep(60 * time.Millisecond)
		w.Write([]byte("data: done\n\n"))
	}))
	defer studio.Close()
	fw := Forwarder(studio.URL[strings.LastIndex(studio.URL, ":")+1:], "inject")
	fwd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = &lateEOF{ReadCloser: r.Body, left: r.ContentLength}
		fw.ServeHTTP(w, r)
	}))
	defer fwd.Close()
	body := strings.Repeat("x", 1024)
	for i := 0; i < 3; i++ {
		tr := &http.Transport{}
		res, err := (&http.Client{Transport: tr, Timeout: 5 * time.Second}).Post(fwd.URL+"/v1/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		tr.CloseIdleConnections()
		if err != nil || !strings.Contains(string(got), "data: done") {
			t.Fatalf("request %d: the stream was cut: %d %q, %v", i, res.StatusCode, got, err)
		}
	}
}

// TestNotRegisteredWhereSignInIs: where people sign in, /v1 answers only
// people of this Studio with their own key, and the platform calls a
// registered model with none, so the model is not registered there at all:
// Start, and the start at launch, run nothing and say why. A Studio of one
// registers it as before, its forwarder adding the deployment's key.
func TestNotRegisteredWhereSignInIs(t *testing.T) {
	for _, c := range []struct {
		name     string
		settings string
		cfg      map[string]string
		want     string
	}{
		{"required", `{"requirePersonalKey":true,"ragEndpointAutoStart":true}`, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"}, ""},
		{"not required", `{"ragEndpointAutoStart":true}`, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"}, ""},
		{"personal keys off", `{"requirePersonalKey":true,"ragEndpointAutoStart":true}`, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "DISABLE_PERSONAL_KEYS": "1"}, ""},
		{"sign-in off", `{"requirePersonalKey":true,"ragEndpointAutoStart":true}`, nil, "5999 deploykey ctx1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			envf := filepath.Join(dir, "env")
			cli := filepath.Join(dir, "pw")
			os.WriteFile(cli, []byte("#!/bin/sh\necho \"$STUDIO_TARGET_PORT $STUDIO_INJECT_KEY $PW_CONTEXT\" > "+envf+".new && mv "+envf+".new "+envf+"\nexec sleep 30\n"), 0o755)
			_, e, _ := setupWith(t, map[string]string{"PW_API_KEY": "deploykey", "PW_CONTEXT": "ctx1", "PW_CLI": cli}, c.settings, c.cfg)
			e.Self = []string{"/bin/self", Subcommand}
			if c.want == "" {
				if st := e.Status(); st.State != "stopped" || st.Detail != NotWhereSignIn {
					t.Fatalf("before: %+v", st)
				}
				var said []string
				e.MaybeAutoStart(func(s string) { said = append(said, s) })
				st := e.Start()
				time.Sleep(200 * time.Millisecond)
				if _, err := os.Stat(envf); err == nil || st.State != "error" || st.Detail != NotWhereSignIn || len(said) != 1 || !strings.Contains(said[0], NotWhereSignIn) {
					t.Fatalf("registered: %+v %v (%v)", st, said, err)
				}
				return
			}
			if st := e.Start(); st.State != "starting" {
				t.Fatalf("%+v", st)
			}
			t.Cleanup(func() { e.Stop() })
			var b []byte
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if b, _ = os.ReadFile(envf); len(b) > 0 {
					break
				}
			}
			if got := strings.TrimRight(string(b), "\n"); got != c.want {
				t.Fatalf("%q", got)
			}
		})
	}
}
