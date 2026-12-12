//go:build unix

package speakrail

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// TestFakeSpeakrail is not a test: it is the Speakrail the tests run, this
// test program started by the fake Python below. It says what Speakrail
// says as it starts, and answers where Speakrail would.
func TestFakeSpeakrail(t *testing.T) {
	home := os.Getenv("FAKE_SPEAKRAIL")
	if home == "" {
		t.Skip("run by the other tests")
	}
	for _, r := range []string{"asr/a", "tts/b", "llm/c"} {
		fmt.Printf("[%s] starting\n[%s] ready: 0.1 s\n", r, r)
	}
	if _, err := os.Stat(filepath.Join(home, "no-memory")); err == nil {
		fmt.Println("Error   Not enough memory: the stack peaks at 10.6 GB and 2.0 GB is free. Close other apps and try again.\nStopped because of the error above.")
		os.Exit(2)
	}
	l, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("UI_PORT"))
	if err != nil {
		fmt.Println("Error   " + err.Error())
		os.Exit(1)
	}
	os.MkdirAll(filepath.Join(home, "config"), 0o755)
	os.WriteFile(filepath.Join(home, "config", "api_token"), []byte("s3cret\n"), 0o600)
	env, _ := json.Marshal(os.Environ())
	os.WriteFile(filepath.Join(home, "env.json"), env, 0o600)
	fmt.Println("\nSpeakrail is ready: http://127.0.0.1")
	http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			w.WriteHeader(401)
			return
		}
		file := filepath.Join(home, "engines-state")
		if r.Method == "POST" && r.URL.Path == "/v1/control/load" {
			if _, err := os.Stat(filepath.Join(home, "no-memory")); err == nil {
				w.WriteHeader(409)
				fmt.Fprint(w, `{"error":{"code":"not_enough_memory","message":"Not enough memory to load."}}`)
				return
			}
			os.WriteFile(file, []byte("loading"), 0o600)
			time.AfterFunc(1500*time.Millisecond, func() { os.WriteFile(file, []byte("ready"), 0o600) })
			w.WriteHeader(202)
			return
		}
		state, err := os.ReadFile(file)
		if err != nil {
			state = []byte("ready")
		}
		fmt.Fprintf(w, `{"state":%q,"error":"the LLM ended"}`, state)
	}))
}

// installed is a Manager whose home holds the fake Speakrail, set up.
func installed(t *testing.T) (*Manager, string) {
	home := filepath.Join(t.TempDir(), "speakrail")
	self, _ := os.Executable()
	write(t, filepath.Join(home, "venv", "bin", "python"), "#!/bin/sh\nexport FAKE_SPEAKRAIL='"+home+"'\nexec '"+self+"' -test.run='^TestFakeSpeakrail$' -- \"$@\"\n", 0o755)
	write(t, filepath.Join(home, "app", "configs", "nvidia-e4b-12gb.toml"), "[engines]\nasr = \"asr/stub\"\nllm = \"llm/stub\"  # x\n", 0o644)
	write(t, filepath.Join(home, "app", "engines", "asr", "stub", "engine.toml"), "[ports]\nmain = 8765\nbackend = 8090\n[params]\nother = 1\n", 0o644)
	write(t, filepath.Join(home, "app", "engines", "llm", "stub", "engine.toml"), "[ports]\nmain = 8000\n", 0o644)
	m := New(Options{Home: home})
	m.sys = fakeSystem(nil, nil)
	if err := m.writeRecord(record{Pin: pin, Commit: Commit, Setup: "nvidia-e4b-12gb", Done: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })
	return m, home
}

func TestServiceStartsWhenAskedAndStops(t *testing.T) {
	t.Setenv("PW_API_KEY", "pwt_secret")
	m, home := installed(t)
	if st := m.State(t.Context(), false); st.State != Stopped || st.Installed.Update {
		t.Fatalf("at first: %+v", st)
	}
	var said []string
	url, tok, err := m.Ready(t.Context(), func(s string) { said = append(said, s) })
	if err != nil || tok != "s3cret" || !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("%q %q %v", url, tok, err)
	}
	if len(said) == 0 {
		t.Error("says nothing while it starts")
	}
	if st := m.State(t.Context(), false); st.State != Ready {
		t.Errorf("running: %+v", st)
	}
	var env []string
	b, _ := os.ReadFile(filepath.Join(home, "env.json"))
	json.Unmarshal(b, &env)
	if strings.Contains(string(b), "pwt_secret") || !slices.Contains(env, "SPEAKRAIL_HOME="+home) || !slices.Contains(env, "UI_HOST=127.0.0.1") || !slices.Contains(env, "IDLE_OFFLOAD_MIN=30") {
		t.Errorf("its environment: %s", b)
	}
	again, _, err := m.Ready(t.Context(), func(string) {})
	if err != nil || again != url {
		t.Errorf("asked again: %q %v, want the one that runs", again, err)
	}
	write(t, filepath.Join(home, "engines-state"), "stopped", 0o644)
	if st := m.State(t.Context(), false); st.State != Asleep {
		t.Errorf("unloaded: %+v", st)
	}
	// A conversation loads them first.
	write(t, filepath.Join(home, "no-memory"), "", 0o644)
	if _, _, err := m.Ready(t.Context(), func(string) {}); err == nil || err.Error() != "Not enough memory to load." {
		t.Errorf("no room to load: %v", err)
	}
	os.Remove(filepath.Join(home, "no-memory"))
	said = nil
	if next, _, err := m.Ready(t.Context(), func(s string) { said = append(said, s) }); err != nil || next != url || !slices.Contains(said, "Loading the voice models") {
		t.Errorf("woken: %q %v %q", next, err, said)
	}
	if st := m.State(t.Context(), false); st.State != Ready {
		t.Errorf("woken: %+v", st)
	}
	// Engines that failed come back with a new start.
	write(t, filepath.Join(home, "engines-state"), "failed", 0o644)
	if st := m.State(t.Context(), false); st.State != Failed || st.Detail != "the LLM ended" {
		t.Errorf("failed: %+v", st)
	}
	if next, _, err := m.Ready(t.Context(), func(string) {}); err != nil || next == url {
		t.Errorf("after its engines failed: %q %v, want a new one", next, err)
	}
	if err := m.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := m.State(t.Context(), false); st.State != Stopped || st.Detail != "" {
		t.Errorf("stopped: %+v", st)
	}
	if _, err := http.Get(url); err == nil {
		t.Error("it still answers")
	}
}

func TestServiceThatCannotStartSaysWhy(t *testing.T) {
	m, home := installed(t)
	write(t, filepath.Join(home, "no-memory"), "", 0o644)
	_, _, err := m.Ready(t.Context(), func(string) {})
	if err == nil || !strings.HasPrefix(err.Error(), "Not enough memory: the stack peaks at 10.6 GB") {
		t.Fatalf("%v", err)
	}
	if st := m.State(t.Context(), false); st.State != Failed || st.Detail != err.Error() {
		t.Errorf("%+v", st)
	}
}

func TestServiceLeavesAnotherSpeakrailAlone(t *testing.T) {
	m, home := installed(t)
	var removed atomic.Bool
	sys := fakeSystem(map[string]string{"docker ps": "speakrail-llm\n", "docker inspect": "/home/ann/sr/models\n"}, nil)
	run := sys.Run
	sys.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		if name == "docker" && args[0] == "rm" {
			removed.Store(true)
		}
		return run(ctx, name, args...)
	}
	m.sys = sys
	_, _, err := m.Ready(t.Context(), func(string) {})
	if err == nil || !strings.Contains(err.Error(), "one at a time") {
		t.Errorf("%v", err)
	}
	m.Sweep(t.Context())
	if removed.Load() || exists(filepath.Join(home, "env.json")) {
		t.Error("it started over another Speakrail, or removed its containers")
	}
}

func TestVoiceTurnedOffStopsIt(t *testing.T) {
	m, _ := installed(t)
	var off atomic.Bool
	m.opts.Wanted = func() bool { return !off.Load() }
	if _, _, err := m.Ready(t.Context(), func(string) {}); err != nil {
		t.Fatal(err)
	}
	off.Store(true)
	for i := 0; m.State(t.Context(), false).State != Stopped; i++ {
		if i > 100 {
			t.Fatal("it still runs")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// fakeTools puts git, docker and uv that do nothing but tell first on the
// PATH, and a Python whose installer downloads files, into home.
func fakeTools(t *testing.T, home string, files []modelFile) (log string) {
	bin := t.TempDir()
	log = filepath.Join(bin, "log")
	tell := "#!/bin/sh\necho \"$(basename \"$0\") $*\" >> '" + log + "'\n"
	write(t, filepath.Join(bin, "git"), tell+"case \"$*\" in *cat-file*) exit 1;; esac\n", 0o755)
	write(t, filepath.Join(bin, "docker"), tell+"case \"$*\" in *gcc*) touch '"+home+"/shim/loopback_listen.so';; esac\n", 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	write(t, filepath.Join(home, "bin", "uv"), tell, 0o755)
	write(t, filepath.Join(home, "bin", "uv.version"), uvVersion, 0o644)
	state, _ := json.Marshal(map[string]any{"current": map[string]any{"files": files}})
	write(t, filepath.Join(bin, "state.json"), string(state), 0o644)
	self, _ := os.Executable()
	write(t, filepath.Join(home, "venv", "bin", "python"), tell+`case "$*" in
*" install "*)
  mkdir -p '`+home+`/models/a'; printf hello > '`+home+`/models/a/b'
  cp '`+bin+`/state.json' '`+home+`/state.json';;
*) export FAKE_SPEAKRAIL='`+home+`'; exec '`+self+`' -test.run='^TestFakeSpeakrail$' -- "$@";;
esac
`, 0o755)
	// What the fake git would have fetched.
	write(t, filepath.Join(home, "app", "configs", "nvidia-e4b-12gb.toml"), "[engines]\nllm = \"llm/vllm-docker\"\ntts = \"tts/pocket-docker\"\n", 0o644)
	write(t, filepath.Join(home, "app", "engines", "llm", "vllm-docker", "engine.toml"), vllmTOML, 0o644)
	write(t, filepath.Join(home, "app", "engines", "tts", "pocket-docker", "engine.toml"), "[ports]\nmain = 8091\n[params]\nimage = \"speakrail/audiocpp-server:0.2.0\"\n", 0o644)
	return log
}

const vllmTOML = `[ports]
main = 8000

[params]
image = "speakrail/vllm-openai:0.26.0-ple"

[[process]]
name = "server"
image = "${image}"
mounts = ["${models}:/models:ro"]
docker_args = ["--ipc=host"]
env = { HF_HUB_OFFLINE = "1" }
`

// helloModels is the pinned models, as one small file.
func helloModels(t *testing.T) []modelFile {
	old := models
	t.Cleanup(func() { models = old })
	f := []modelFile{{Dest: "a/b", Repo: "r", Revision: "1", Path: "b", Size: 5, Git: blob([]byte("hello"))}}
	models = func() map[string][]modelFile { return map[string][]modelFile{"nvidia-e4b-12gb": f} }
	return f
}

func waitJob(t *testing.T, m *Manager) State {
	t.Helper()
	for range 300 {
		if st := m.State(t.Context(), false); st.State != Installing {
			return st
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the setup does not end")
	return State{}
}

func TestSetup(t *testing.T) {
	files := helloModels(t)
	home := filepath.Join(t.TempDir(), "speakrail")
	log := fakeTools(t, home, files)
	var on []bool
	m := New(Options{Home: home, Installed: func(b bool) error { on = append(on, b); return nil }})
	smi := map[string]string{"nvidia-smi": "NVIDIA X, 12288, 12000\n", "docker info": `{"nvidia":{}}`}
	m.sys = fakeSystem(smi, map[string]string{"docker image inspect -f {{.Id}} " + audioImage: "No such image"})
	t.Cleanup(func() { m.Stop(context.Background()) })
	if st := m.State(t.Context(), false); st.State != NotSet || st.Fit.Options[0].ID != "nvidia-e4b-12gb" || !st.Fit.Options[0].Images {
		t.Fatalf("%+v", st)
	}
	if err := m.Setup(t.Context(), "nvidia-12b-24gb-highctx"); err == nil {
		t.Error("takes a setup that does not fit")
	}
	if m.Here() {
		t.Error("says it is here before it is set up")
	}
	if err := m.Setup(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
	if !m.Busy() || !m.Here() {
		t.Error("a setup is not seen")
	}
	if err := m.Setup(t.Context(), ""); err == nil {
		t.Error("sets up twice at once")
	}
	st := waitJob(t, m)
	if st.State != Ready || st.Installed.Setup != "nvidia-e4b-12gb" || st.Installed.Update {
		t.Fatalf("%+v", st)
	}
	if !slices.Equal(on, []bool{true}) {
		t.Errorf("voice was turned on %v", on)
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{"fetch -q --depth 1 " + sourceURL + " " + Commit, "apply ", "uv python install --no-bin 3.12", "docker pull " + audioImage,
		"python -m speakrail install --yes --no-modify-path --config nvidia-e4b-12gb", "run --config nvidia-e4b-12gb --param llm/vllm-docker:port_main="} {
		if !strings.Contains(string(b), want) {
			t.Errorf("did not run %q:\n%s", want, b)
		}
	}
	if strings.Contains(string(b), "pull "+vllmImage) {
		t.Error("downloads an image that is here")
	}
	if e, _ := os.ReadFile(filepath.Join(home, "engines", "llm", "vllm-docker", "engine.toml")); !strings.Contains(string(e), vllmImage) || !strings.Contains(string(e), home+"/shim:/shim:ro") {
		t.Errorf("the engine: %s", e)
	}

	// Another release of the Studio offers its own.
	rec := *m.record()
	rec.Pin = "older"
	m.writeRecord(rec)
	if st := m.State(t.Context(), false); !st.Installed.Update {
		t.Error("an update is not offered")
	}

	if err := m.Remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if exists(home) || !slices.Equal(on, []bool{true, false}) || m.Here() || !slices.Equal(rec.Pulled, []string{audioImage}) {
		t.Errorf("after removing: home %v, voice %v, pulled %v", exists(home), on, rec.Pulled)
	}
	if err := m.Remove(t.Context()); err == nil {
		t.Error("removes nothing")
	}
}

func TestSetupRefusesOtherModelFiles(t *testing.T) {
	files := helloModels(t)
	for name, change := range map[string]func(*modelFile){
		"another revision": func(f *modelFile) { f.Revision = "2" },
		"another size":     func(f *modelFile) { f.Size = 6 },
		"not downloaded":   func(f *modelFile) { f.Dest = "c" },
	} {
		got := slices.Clone(files)
		change(&got[0])
		home := filepath.Join(t.TempDir(), "speakrail")
		fakeTools(t, home, got)
		m := New(Options{Home: home})
		m.sys = fakeSystem(map[string]string{"nvidia-smi": "NVIDIA X, 12288, 12000\n", "docker info": `{"nvidia":{}}`}, nil)
		if err := m.Setup(t.Context(), ""); err != nil {
			t.Fatal(err)
		}
		if st := waitJob(t, m); st.State != Unfinished || !strings.Contains(st.Detail, "not the one this Studio expects: a/b") || m.Here() {
			t.Errorf("%s: %+v", name, st)
		}
	}
}

func TestSetupWhereItIsNotOffered(t *testing.T) {
	m := New(Options{Home: t.TempDir(), Elsewhere: "Not here."})
	if err := m.Setup(t.Context(), ""); err == nil || err.Error() != "Not here." {
		t.Error(err)
	}
	if st := m.State(t.Context(), false); st.Elsewhere != "Not here." || st.Fit != nil {
		t.Errorf("%+v", st)
	}
}

func TestEngineTOML(t *testing.T) {
	got, err := engineTOML("llm/vllm-docker", vllmTOML, "/h/shim")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`image = "` + vllmImage + `"`, `image = "${image}"`, `mounts = ["${models}:/models:ro", "/h/shim:/shim:ro"]`,
		`env = { HF_HUB_OFFLINE = "1", VLLM_HOST_IP = "127.0.0.1",`, `LD_PRELOAD = "/shim/loopback_listen.so" }`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in\n%s", want, got)
		}
	}
	for _, bad := range []string{strings.Replace(vllmTOML, "0.26.0-ple", "0.27", 1), strings.Replace(vllmTOML, "env =", "environment =", 1), ""} {
		if _, err := engineTOML("llm/vllm-docker", bad, "/h/shim"); err == nil {
			t.Errorf("takes an engine it does not know:\n%s", bad)
		}
	}
}

func TestUnpackUV(t *testing.T) {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	w := tar.NewWriter(z)
	w.WriteHeader(&tar.Header{Name: "uv-x/uv", Size: 3, Mode: 0o755, Typeflag: tar.TypeReg})
	w.Write([]byte("uv!"))
	w.Close()
	z.Close()
	sum := sha256.Sum256(buf.Bytes())
	if b, err := unpackUV(buf.Bytes(), hex.EncodeToString(sum[:])); err != nil || string(b) != "uv!" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := unpackUV(buf.Bytes(), strings.Repeat("0", 64)); err == nil {
		t.Error("takes an archive of another checksum")
	}
}

func TestReason(t *testing.T) {
	for _, c := range []struct{ out, want string }{
		{"a\nError   Not enough memory.\n        Close apps.\nStopped because of the error above.", "Not enough memory. Close apps."},
		{"Error   x\nRun the installer again to carry on from here.", "x"},
		{"working\nfatal: no route to host\n\n", "fatal: no route to host"},
		{"", ""},
	} {
		if got := reason(strings.Split(c.out, "\n")); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
}

func TestHome(t *testing.T) {
	t.Setenv("HOME", "/Users/ann")
	if got := Home("/data/studio"); got != "/data/studio/speakrail" {
		t.Error(got)
	}
	if got := Home("/Users/ann/Library/Application Support/Studio"); got != "/Users/ann/.activate-studio/speakrail" {
		t.Error(got)
	}
}
