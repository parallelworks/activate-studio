package main

// A payload tree with no run script: the Windows app, which has no bash to
// run studio-run.sh. The supervisor does what that script's serve() does for
// a Go-only tree (deploy/linux/studio-run.sh): the server's environment, the
// documents folder, and the embedding model where the index refers to it,
// and starts the tree's own Go server, with no Node behind it.
//
// A Windows tree (deploy/windows/build_app.sh):
//
//	ACTIVATE Studio.exe          this shell
//	manifest.json                "server": "go"
//	app\bin\studio-server.exe    with semantic-map.exe and the ONNX runtime DLLs
//	app\web\dist, app\occt, ...  as in the other apps' app/
//	gufi\bin, gufi\extras        GUFI built under Cygwin, with its DLLs
//	ocr\bin, ocr\share\tessdata  tesseract and its English model
//	models\minilm-l6             the embedding model

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// payload: the supervisor runs a tree that has no run script.
func (s *Supervisor) payload() bool { return s.Tree != "" && s.RunScript == "" }

// payloadServer: the tree's Go server and semantic map, the only server a
// tree without a run script has, so STUDIO_GO_SERVER does not apply.
func payloadServer(goos string, getenv func(string) string, tree string) (server, semanticMap string) {
	return serverPrograms(goos, getenv, filepath.Join(tree, "app", "bin"))
}

// payloadCommand is one start of the tree's Go server on port. The server is
// read from the tree at each start, as the run script reads it.
func (s *Supervisor) payloadCommand(port int, settings map[string]string) *exec.Cmd {
	server, semanticMap := payloadServer(runtime.GOOS, os.Getenv, s.Tree)
	if server == "" {
		// Started by this name, it fails with the path that is missing.
		server = filepath.Join(s.Tree, "app", "bin", "studio-server")
		if runtime.GOOS == "windows" {
			server += ".exe"
		}
	}
	env := payloadEnv(runtime.GOOS, os.Environ(), payloadStart{
		Tree: s.Tree, DataDir: s.DataDir, KBRoot: s.KBRoot, Port: port, Settings: settings, SemanticMap: semanticMap,
	})
	// The desktop's proxy, read at each start since a laptop changes
	// networks, unless the environment or studio.env names one
	// (systemproxy.go).
	if sp, ok := readSystemProxy(); ok {
		if pac := applySystemProxy(env, sp); pac != "" {
			s.note("%s", pacNote(pac))
		}
	}
	if kb, _ := env.get("KB_ROOT"); kb == s.KBRoot && kb != "" {
		// The default folder; on its first start the server writes a README
		// and a few starter folders into it.
		_ = os.MkdirAll(kb, 0o755)
	}
	index, _ := env.get("INDEX_BASE")
	if err := ensureModel(filepath.Join(s.Tree, "models", "minilm-l6"), filepath.Join(index, "models", "minilm-l6")); err != nil {
		s.note("the embedding model could not be put in %s: %v", index, err)
	}
	cmd := exec.Command(server)
	cmd.Dir = s.DataDir
	cmd.Env = env.list()
	return cmd
}

// note adds a line of the shell's own to the server's log.
func (s *Supervisor) note(format string, args ...any) {
	f, err := os.OpenFile(s.logFile(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s shell: %s\n", time.Now().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// payloadStart is what one start of a tree's server is given.
type payloadStart struct {
	Tree, DataDir string
	KBRoot        string // the documents folder when studio.env names none
	Port          int
	Settings      map[string]string // studio.env
	SemanticMap   string            // the semantic map program, or ""
}

// payloadEnv is the server's environment, as studio-run.sh's serve() makes it
// for a tree without Node or Python: defaults that studio.env may change,
// then studio.env, then what is not a setting (loopback only, the restart and
// settings file contract, the data folder), the tree's tesseract first on
// PATH, and the tree's ONNX runtime, STEP preview modules and semantic map
// unless studio.env names others.
func payloadEnv(goos string, environ []string, p payloadStart) *envList {
	e := newEnvList(goos, environ)
	e.unset("KB_ROOT")
	e.set("INDEX_BASE", filepath.Join(p.DataDir, "index"))
	e.set("STUDIO_GUFI_PREFIX", filepath.Join(p.Tree, "gufi"))
	e.set("NODE_ENV", "production")
	keys := make([]string, 0, len(p.Settings))
	for k := range p.Settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		e.set(k, p.Settings[k])
	}
	if kb, _ := e.get("KB_ROOT"); kb != "" {
		// A folder the person chose holds their own material: no starter
		// folders are written into it.
		if _, set := e.get("KB_STARTER_DIRS"); !set {
			e.set("KB_STARTER_DIRS", "")
		}
	} else {
		e.set("KB_ROOT", p.KBRoot)
	}
	// The shell waits for the server on the port it chose, which is
	// studio.env's when that names a usable one (choosePort).
	e.set("PORT", strconv.Itoa(p.Port))
	e.set("HOST", "127.0.0.1")
	e.set("STUDIO_CONFIG_FILE", filepath.Join(p.DataDir, "studio.env"))
	e.set("STUDIO_RESTARTABLE", "1")
	e.set("STUDIO_DATA_DIR", p.DataDir)
	// Named PATH whatever Windows called it (Path, mostly): the server puts
	// GUFI's bin first on the PATH it gives GUFI's programs by reading its
	// environment under that name (internal/gufi EnvFor), and a Path beside
	// it would win.
	ocr := filepath.Join(p.Tree, "ocr", "bin")
	path, _ := e.get("PATH")
	e.unset("PATH")
	if path != "" {
		e.set("PATH", ocr+string(filepath.ListSeparator)+path)
	} else {
		e.set("PATH", ocr)
	}
	e.setDefault("TESSDATA_PREFIX", filepath.Join(p.Tree, "ocr", "share", "tessdata"))
	// Named, so that a copy elsewhere on the system is never loaded.
	if ort := filepath.Join(p.Tree, "app", "bin", "onnxruntime.dll"); isFile(ort) {
		e.setDefault("STUDIO_ORT_LIB", ort)
	}
	if occt := filepath.Join(p.Tree, "app", "occt", "occt-import-js.wasm"); isFile(occt) {
		e.setDefault("STUDIO_OCCT_WASM", occt)
	}
	e.set("STUDIO_PROJECT_ROOT", filepath.Join(p.Tree, "app"))
	// The tree this server runs from: the updater replaces it beside itself
	// and has the window reopened into the new copy.
	e.set("STUDIO_PAYLOAD_ROOT", p.Tree)
	if p.SemanticMap != "" {
		e.setDefault("STUDIO_SEMANTIC_MAP_BIN", p.SemanticMap)
	}
	e.set("STUDIO_NODE", "off")
	return e
}

// envList is an environment, KEY=value in order. On Windows its keys match
// whatever their case, as Windows' own do: the inherited Path is PATH, and
// setting PATH changes it rather than adding a second one that a child would
// see only one of.
type envList struct {
	fold bool
	kv   []string
}

func newEnvList(goos string, environ []string) *envList {
	return &envList{fold: goos == "windows", kv: slices.Clone(environ)}
}

func (e *envList) is(kv, key string) bool {
	k, _, ok := strings.Cut(kv, "=")
	if !ok {
		return false
	}
	if e.fold {
		return strings.EqualFold(k, key)
	}
	return k == key
}

func (e *envList) get(key string) (string, bool) {
	for _, kv := range e.kv {
		if e.is(kv, key) {
			_, v, _ := strings.Cut(kv, "=")
			return v, true
		}
	}
	return "", false
}

// set gives key the value v, in the place and spelling it had, or at the end.
func (e *envList) set(key, v string) {
	at := -1
	out := e.kv[:0]
	for _, kv := range e.kv {
		if e.is(kv, key) {
			if at >= 0 {
				continue
			}
			at = len(out)
			k, _, _ := strings.Cut(kv, "=")
			kv = k + "=" + v
		}
		out = append(out, kv)
	}
	e.kv = out
	if at < 0 {
		e.kv = append(e.kv, key+"="+v)
	}
}

func (e *envList) setDefault(key, v string) {
	if _, ok := e.get(key); !ok {
		e.set(key, v)
	}
}

func (e *envList) unset(key string) {
	e.kv = slices.DeleteFunc(e.kv, func(kv string) bool { return e.is(kv, key) })
}

func (e *envList) list() []string { return slices.Clone(e.kv) }

// modelMark, in a copy of the model the shell made, names what it was copied
// from.
const modelMark = ".from-app"

// ensureModel puts the tree's embedding model at dst, where the server looks
// for it (INDEX_BASE/models/minilm-l6). studio-run.sh links it there; on
// Windows a link needs Developer Mode or an administrator, so it is copied
// (23 MB), once, and again when the tree's model changes. A folder at dst
// without the mark is the person's own and is left as it is. Nothing to do
// when the tree has no model.
func ensureModel(src, dst string) error {
	want, err := dirStamp(src)
	if err != nil {
		return nil
	}
	if _, err := os.Lstat(dst); err == nil {
		have, err := os.ReadFile(filepath.Join(dst, modelMark))
		if err != nil || string(have) == want {
			return nil
		}
	}
	tmp := dst + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := copyDir(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, modelMark), []byte(want), 0o644); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	if err := os.RemoveAll(dst); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// dirStamp names a folder's files by path, size and time, one a line.
func dirStamp(dir string) (string, error) {
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		lines = append(lines, fmt.Sprintf("%s %d %d", filepath.ToSlash(rel), info.Size(), info.ModTime().Unix()))
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(lines) == 0 {
		return "", os.ErrNotExist
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n") + "\n", nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		return copyFile(p, to)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// rotateLog keeps one previous log, as the run script does: a log past max
// bytes becomes file.1.
func rotateLog(file string, max int64) {
	if st, err := os.Stat(file); err == nil && st.Size() > max {
		_ = os.Rename(file, file+".1")
	}
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
