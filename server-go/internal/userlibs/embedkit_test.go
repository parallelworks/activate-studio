//go:build !windows

package userlibs

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// ortInWheels follows the pins: a Linux wheel of another version needs the
// digest of the library in it.
func TestShippedLibraryIsPinned(t *testing.T) {
	root, _ := filepath.Abs("../../..")
	m := moduleAt(t, root)
	pkg := jsonv.String(get(jsonv.Obj(get(m.pins(), "packages")), "onnxruntime"))
	wheels := jsonv.Obj(get(m.pins(), "wheels"))
	seen := map[string]bool{}
	for _, k := range wheels.Keys() {
		w := jsonv.Obj(get(jsonv.Obj(get(wheels, k)), "onnxruntime"))
		version := pkg
		if v, ok := isStr(get(w, "version")); ok && v != "" {
			version = v
		}
		for platform, prefix := range wheelPlatforms {
			if !strings.HasPrefix(platform, "linux-") || !strings.HasPrefix(k, prefix) {
				continue
			}
			seen[platform] = true
			if got := ortInWheels[platform].version; got != version {
				t.Errorf("%s pins onnxruntime %s, ortInWheels has %q for %s: put the version there, and the SHA-256 of the wheel's onnxruntime/capi/libonnxruntime.so.* (the same in each Python's wheel)", k, version, got, platform)
			}
		}
	}
	if len(seen) != 2 {
		t.Errorf("Linux platforms pinned: %v", seen)
	}
}

// kitProject is a project root whose pins are served by f, and a file that
// stands for the library the Studio came with.
func kitProject(t *testing.T, f *fixture) (*Module, string) {
	t.Helper()
	pins := standardPins(f, nil)
	wheels := pins["wheels"].(map[string]any)
	wheels["linux-aarch64-cp312"] = wheels[plat]
	m := moduleAt(t, project(t, pins))
	lib := filepath.Join(t.TempDir(), "lib", "libonnxruntime.so.1")
	write(t, lib, "the library the Studio came with")
	was := ortInWheels
	ortInWheels = map[string]struct{ version, sha256 string }{
		"linux-amd64": {"1", digest([]byte("the library the Studio came with"))},
		"linux-arm64": {"1", digest([]byte("the other machine's"))},
	}
	t.Cleanup(func() { ortInWheels = was })
	m.ortHere = func() (string, error) { return lib, nil }
	for name, body := range map[string][]byte{"model.onnx": blob("model", 5000), "tokenizer.json": blob("vocab", 200)} {
		write(t, filepath.Join(m.onnxDir(), name), string(body))
	}
	return m, lib
}

// A packaged Studio holds the whole kit for a system of its own platform:
// nothing is downloaded, so a network that lets nothing out does not hold a
// build up, and its library has search by meaning.
func TestTheKitIsWhatTheStudioCameWith(t *testing.T) {
	f := newFixture(t)
	m, lib := kitProject(t, f)
	files, err := m.embedKit(context.Background(), "linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, x := range files {
		got[x.Name] = x.Path
	}
	eq(t, got, map[string]string{"libonnxruntime.so": lib, "model.onnx": filepath.Join(m.onnxDir(), "model.onnx"), "tokenizer.json": filepath.Join(m.onnxDir(), "tokenizer.json")}, "the kit")
	eq(t, len(f.take()), 0, "downloads")

	// Another machine's library is not the one here: the wheel is fetched.
	m.embedKit(context.Background(), "linux-arm64")
	eq(t, f.take(), []string{"GET /w/onnxruntime-1-cp312.whl"}, "downloads for the other machine")

	// Nor is a library of another version or build.
	write(t, lib, "a library someone put there")
	os.Chtimes(lib, time.Now(), time.Now().Add(time.Hour))
	eq(t, m.shippedLibrary("linux-amd64"), "", "another library")
}

// A host that takes the connection and says nothing, as behind a firewall
// that drops what it does not allow, stops a download in seconds.
func TestADownloadGivesUpOnASilentHost(t *testing.T) {
	if fetchConnect > 30*time.Second {
		t.Errorf("a silent host holds a build for %s", fetchConnect)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	was := fetchClient
	fetchClient = newFetchClient(200 * time.Millisecond)
	defer func() { fetchClient = was }()
	for _, scheme := range []string{"http", "https"} {
		b, _ := json.Marshal(map[string]any{"url": scheme + "://" + ln.Addr().String() + "/x.whl", "sha256": strings.Repeat("0", 64)})
		v, _ := jsonv.Decode(b)
		start := time.Now()
		err := fetchPinned(context.Background(), jsonv.Obj(v), t.TempDir())
		d, ok := err.(*downloadError)
		if !ok {
			t.Fatalf("%s: %v", scheme, err)
		}
		eq(t, d.plain(), "the Studio could not download it from "+ln.Addr().String(), scheme)
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("%s: took %s", scheme, took)
		}
	}
}

// A library whose kit could not be had is ready with its text, and its card
// says why it has no search by meaning.
func TestALibraryWithoutTheKitSaysWhy(t *testing.T) {
	h, _ := buildHarness(t)
	h.m.offline = nil
	h.m.ortHere = func() (string, error) { return "", os.ErrNotExist }
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln.Close() // nothing answers there
	v, _ := jsonv.Decode([]byte(`{"packages": {"onnxruntime": "1"}, "wheels": {"linux-x86_64-cp312": {"onnxruntime": {"url": "http://` + ln.Addr().String() + `/ort.whl", "sha256": "00", "size": 1}},
		"linux-aarch64-cp312": {"onnxruntime": {"url": "http://` + ln.Addr().String() + `/ort.whl", "sha256": "00", "size": 1}}}, "model": {"id": "m", "files": {}}}`))
	h.m.pinned.once.Do(func() {})
	h.m.pinned.doc = jsonv.Obj(v)
	b := h.post("/api/user-libraries/ssh/build", map[string]any{"destination": "me@linux-box:2222", "sourceRoot": "~/project", "label": "Project", "depth": "meaning-documents"})
	if b.Status != 200 {
		t.Fatalf("%d %v", b.Status, b.Body)
	}
	l := h.waitFor(b.Body["id"].(string))
	eq(t, []any{l["state"], l["fullText"], l["vectors"]}, []any{"ready", true, false}, "the library")
	eq(t, l["gaps"], []string{"No search by meaning: the embedding model could not be installed: the Studio could not download it from " + ln.Addr().String()}, "its card")
}

// A sending that ends as it says it goes on leaves no mark that it does: the
// build there would wait ten minutes for a sender that has gone.
func TestASendingThatEndedLeavesNoMark(t *testing.T) {
	h := newHarness(t, nil)
	home := filepath.Join(h.dir, "home")
	os.MkdirAll(home, 0o755)
	h.homes["me@box"] = home
	was := sendTouch
	sendTouch = time.Millisecond
	defer func() { sendTouch = was }()
	mark := filepath.Join(home, ".activate-studio", "embed", "v.sending")
	for i := 0; i < 20; i++ {
		write(t, mark, "")
		h.m.send(context.Background(), "ssh://me@box", "", "embed/v", func(context.Context) ([]sendFile, error) {
			time.Sleep(time.Duration(20+i) * time.Millisecond)
			return nil, errors.New("no network")
		}, "the kit")
		// What was still on its way there when it ended has landed.
		if r, err := h.m.Pool.Run(context.Background(), "ssh://me@box", "", []string{"sh", "-c", "sleep 0.05"}, 10*time.Second); err != nil || r.Code != 0 {
			t.Fatal(err)
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatalf("try %d: the mark is there after the sending ended", i)
		}
	}
}
