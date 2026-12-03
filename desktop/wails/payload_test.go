package main

// The Windows tree, which has no run script: finding its programs with their
// .exe, finding the tree from the shell's own path, the environment the
// supervisor gives its server in place of studio-run.sh, and the embedding
// model it copies into the index folder. Run on any system: the paths are
// made in a temporary folder, and the Windows rules are asked for by name.

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func put(t *testing.T, file, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

func envOf(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

func TestServerProgramsFindTheExe(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "studio-server.exe"), "")
	put(t, filepath.Join(dir, "semantic-map.exe"), "")
	s, m := serverPrograms("windows", envOf(nil), dir)
	if s != filepath.Join(dir, "studio-server.exe") || m != filepath.Join(dir, "semantic-map.exe") {
		t.Errorf("windows: %q %q", s, m)
	}
	// Elsewhere a program has no .exe to add.
	if s, m := serverPrograms("linux", envOf(nil), dir); s != "" || m != "" {
		t.Errorf("linux found %q %q in a folder of .exe files", s, m)
	}
	// A path named without the .exe, as on the other systems.
	named := envOf(map[string]string{"STUDIO_GO_SERVER_BIN": filepath.Join(dir, "studio-server")})
	if s, _ := serverPrograms("windows", named, dir); s != filepath.Join(dir, "studio-server.exe") {
		t.Errorf("STUDIO_GO_SERVER_BIN without .exe: %q", s)
	}
	// A folder is not a program.
	if err := os.Mkdir(filepath.Join(dir, "semantic-map"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := programFile("windows", filepath.Join(dir, "semantic-map")); got != filepath.Join(dir, "semantic-map.exe") {
		t.Errorf("programFile passed over the folder to %q", got)
	}
	if got := programFile("windows", filepath.Join(dir, "missing")); got != "" {
		t.Errorf("programFile of nothing: %q", got)
	}
}

func TestGoServerPathsOnWindows(t *testing.T) {
	// A checkout on Windows: server-go\bin holds studio-server.exe.
	checkout := t.TempDir()
	put(t, filepath.Join(checkout, "server-go", "bin", "studio-server.exe"), "")
	on := envOf(map[string]string{"STUDIO_GO_SERVER": "1"})
	if s, _ := goServerPathsFor("windows", on, "", checkout); s != filepath.Join(checkout, "server-go", "bin", "studio-server.exe") {
		t.Errorf("checkout: %q", s)
	}
	// A Go release's tree.
	tree := t.TempDir()
	put(t, filepath.Join(tree, "app", "bin", "studio-server.exe"), "")
	put(t, filepath.Join(tree, "manifest.json"), `{"server": "go"}`)
	if s, _ := goServerPathsFor("windows", envOf(nil), tree, filepath.Join(tree, "app")); s != filepath.Join(tree, "app", "bin", "studio-server.exe") {
		t.Errorf("tree: %q", s)
	}
	// A tree without a run script has only the Go server: the switch does
	// not turn it off.
	off := envOf(map[string]string{"STUDIO_GO_SERVER": "0"})
	if s, _ := payloadServer("windows", off, tree); s != filepath.Join(tree, "app", "bin", "studio-server.exe") {
		t.Errorf("payloadServer with STUDIO_GO_SERVER=0: %q", s)
	}
}

func TestTreeFor(t *testing.T) {
	win := t.TempDir()
	put(t, filepath.Join(win, "app", "bin", "studio-server.exe"), "")
	shell := filepath.Join(win, "ACTIVATE Studio.exe")
	if got := treeFor("windows", "", shell); got != win {
		t.Errorf("windows shell beside app: %q, want %q", got, win)
	}
	// The Linux layout: the shell in bin/, studio-run.sh above it.
	lin := t.TempDir()
	put(t, filepath.Join(lin, "studio-run.sh"), "")
	if got := treeFor("linux", "", filepath.Join(lin, "bin", "activate-studio-wk41")); got != lin {
		t.Errorf("linux: %q, want %q", got, lin)
	}
	// Each system's rule finds only its own tree.
	if got := treeFor("windows", "", filepath.Join(lin, "studio-run.sh")); got != "" {
		t.Errorf("windows took a tree with only studio-run.sh: %q", got)
	}
	if got := treeFor("linux", "", filepath.Join(win, "bin", "x")); got != "" {
		t.Errorf("linux took a tree without studio-run.sh: %q", got)
	}
	// STUDIO_TREE, when it is a tree, else nothing.
	if got := treeFor("windows", win, ""); got != win {
		t.Errorf("STUDIO_TREE: %q", got)
	}
	if got := treeFor("windows", lin, shell); got != "" {
		t.Errorf("STUDIO_TREE that is no Windows tree: %q", got)
	}
	if got := treeFor("windows", "", ""); got != "" {
		t.Errorf("no executable: %q", got)
	}
}

func envGet(t *testing.T, e *envList, k string) string {
	t.Helper()
	v, ok := e.get(k)
	if !ok {
		t.Errorf("%s is not set", k)
	}
	return v
}

func TestPayloadEnvOnWindows(t *testing.T) {
	tree, data := t.TempDir(), t.TempDir()
	put(t, filepath.Join(tree, "app", "bin", "onnxruntime.dll"), "")
	put(t, filepath.Join(tree, "app", "occt", "occt-import-js.wasm"), "")
	environ := []string{"=C:=C:\\Users\\me", "Path=C:\\Windows", "kb_root=C:\\old", "TEMP=C:\\Temp", "STUDIO_OCCT_WASM=C:\\mine.wasm"}
	e := payloadEnv("windows", environ, payloadStart{
		Tree: tree, DataDir: data, KBRoot: "C:\\Users\\me\\Documents\\ACTIVATE Studio", Port: 4181,
		Settings:    map[string]string{"KB_ROOT": "D:\\kb", "PORT": "4181", "OPENAI_API_KEY": "k", "INDEX_BASE": "E:\\index"},
		SemanticMap: filepath.Join(tree, "app", "bin", "semantic-map.exe"),
	})
	want := map[string]string{
		"KB_ROOT":                 "D:\\kb",
		"KB_STARTER_DIRS":         "",
		"INDEX_BASE":              "E:\\index",
		"PORT":                    "4181",
		"HOST":                    "127.0.0.1",
		"OPENAI_API_KEY":          "k",
		"NODE_ENV":                "production",
		"STUDIO_NODE":             "off",
		"STUDIO_RESTARTABLE":      "1",
		"STUDIO_DATA_DIR":         data,
		"STUDIO_CONFIG_FILE":      filepath.Join(data, "studio.env"),
		"STUDIO_PROJECT_ROOT":     filepath.Join(tree, "app"),
		"STUDIO_GUFI_PREFIX":      filepath.Join(tree, "gufi"),
		"STUDIO_ORT_LIB":          filepath.Join(tree, "app", "bin", "onnxruntime.dll"),
		"STUDIO_OCCT_WASM":        "C:\\mine.wasm",
		"STUDIO_SEMANTIC_MAP_BIN": filepath.Join(tree, "app", "bin", "semantic-map.exe"),
		"TESSDATA_PREFIX":         filepath.Join(tree, "ocr", "share", "tessdata"),
		"PATH":                    filepath.Join(tree, "ocr", "bin") + string(filepath.ListSeparator) + "C:\\Windows",
		"TEMP":                    "C:\\Temp",
	}
	for k, v := range want {
		if got := envGet(t, e, k); got != v {
			t.Errorf("%s=%q, want %q", k, got, v)
		}
	}
	list := e.list()
	// Windows' keys whatever their case: the inherited Path is the one PATH,
	// under that name (the server reads it so), and kb_root is KB_ROOT.
	if n := len(slices.DeleteFunc(slices.Clone(list), func(kv string) bool { return !strings.HasPrefix(strings.ToUpper(kv), "PATH=") })); n != 1 {
		t.Errorf("%d PATH entries in %q", n, list)
	}
	if !slices.Contains(list, "PATH="+want["PATH"]) {
		t.Errorf("no PATH= entry: %q", list)
	}
	if slices.Contains(list, "kb_root=C:\\old") {
		t.Error("the inherited kb_root survived")
	}
	if !slices.Contains(list, "=C:=C:\\Users\\me") {
		t.Error("the drive's working folder entry was dropped")
	}
}

func TestPayloadEnvDefaults(t *testing.T) {
	tree, data := t.TempDir(), t.TempDir()
	e := payloadEnv("windows", []string{"KB_ROOT=C:\\inherited"}, payloadStart{Tree: tree, DataDir: data, KBRoot: "C:\\Docs\\ACTIVATE Studio", Port: 4180})
	if got := envGet(t, e, "KB_ROOT"); got != "C:\\Docs\\ACTIVATE Studio" {
		t.Errorf("KB_ROOT %q: the default folder, not an inherited one", got)
	}
	if _, set := e.get("KB_STARTER_DIRS"); set {
		t.Error("KB_STARTER_DIRS set for the default folder, which gets the starter folders")
	}
	if got := envGet(t, e, "INDEX_BASE"); got != filepath.Join(data, "index") {
		t.Errorf("INDEX_BASE %q", got)
	}
	if got := envGet(t, e, "PATH"); got != filepath.Join(tree, "ocr", "bin") {
		t.Errorf("PATH %q", got)
	}
	// No ONNX runtime or STEP modules in the tree: nothing named.
	for _, k := range []string{"STUDIO_ORT_LIB", "STUDIO_OCCT_WASM", "STUDIO_SEMANTIC_MAP_BIN"} {
		if v, set := e.get(k); set {
			t.Errorf("%s=%q with nothing in the tree", k, v)
		}
	}
	// A setting's KB_STARTER_DIRS is kept.
	e = payloadEnv("windows", nil, payloadStart{Tree: tree, DataDir: data, Port: 4180,
		Settings: map[string]string{"KB_ROOT": "D:\\kb", "KB_STARTER_DIRS": "notes"}})
	if got := envGet(t, e, "KB_STARTER_DIRS"); got != "notes" {
		t.Errorf("KB_STARTER_DIRS %q", got)
	}
	// Elsewhere keys keep their case.
	e = newEnvList("linux", []string{"Path=/a", "PATH=/b"})
	e.set("PATH", "/c")
	if got := e.list(); !slices.Equal(got, []string{"Path=/a", "PATH=/c"}) {
		t.Errorf("linux env %q", got)
	}
}

func TestEnsureModel(t *testing.T) {
	src := filepath.Join(t.TempDir(), "minilm-l6")
	put(t, filepath.Join(src, "model.onnx"), "model v1")
	put(t, filepath.Join(src, "tokenizer.json"), "{}")
	index := t.TempDir()
	dst := filepath.Join(index, "models", "minilm-l6")
	if err := ensureModel(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "model.onnx")); string(b) != "model v1" {
		t.Fatalf("copied model holds %q", b)
	}
	// The same model: left as it is.
	put(t, filepath.Join(dst, "tokenizer.json"), "touched")
	if err := ensureModel(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "tokenizer.json")); string(b) != "touched" {
		t.Error("an unchanged model was copied again")
	}
	// A new model in the tree replaces the copy.
	put(t, filepath.Join(src, "model.onnx"), "model v2, longer")
	if err := ensureModel(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "model.onnx")); string(b) != "model v2, longer" {
		t.Errorf("after the tree's model changed the copy holds %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "tokenizer.json")); string(b) != "{}" {
		t.Errorf("tokenizer.json %q", b)
	}
	if _, err := os.Stat(dst + ".new"); !os.IsNotExist(err) {
		t.Error("the copy's temporary folder is left behind")
	}
	// A folder the shell did not make is the person's own.
	own := filepath.Join(t.TempDir(), "minilm-l6")
	put(t, filepath.Join(own, "model.onnx"), "mine")
	if err := ensureModel(src, own); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(own, "model.onnx")); string(b) != "mine" {
		t.Error("a model folder without the mark was replaced")
	}
	// No model in the tree: nothing to do.
	if err := ensureModel(filepath.Join(t.TempDir(), "none"), filepath.Join(t.TempDir(), "x")); err != nil {
		t.Errorf("no model: %v", err)
	}
}

func TestRotateLog(t *testing.T) {
	log := filepath.Join(t.TempDir(), "studio.log")
	put(t, log, strings.Repeat("x", 100))
	rotateLog(log, 1000)
	if _, err := os.Stat(log + ".1"); !os.IsNotExist(err) {
		t.Error("a small log was rotated")
	}
	rotateLog(log, 10)
	if b, _ := os.ReadFile(log + ".1"); len(b) != 100 {
		t.Error("a log past the limit was not kept as studio.log.1")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Error("the rotated log is still there")
	}
}

func TestExplorerSelect(t *testing.T) {
	got := explorerSelect(`C:\Users\me\Downloads\report 2.csv`)
	if got != `explorer.exe /select,"C:\Users\me\Downloads\report 2.csv"` {
		t.Errorf("explorerSelect: %s", got)
	}
}
