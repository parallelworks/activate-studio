package search

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/gufitrace"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A text export is one file made of what gufi_query wrote: a header, then the
// rows of the files a thread in order, and the files it read are gone.
func TestFinishMakesOneFileOfTheThreadsFiles(t *testing.T) {
	dir := t.TempDir()
	pieces := []string{filepath.Join(dir, "r.tsv.0"), filepath.Join(dir, "r.tsv.1")}
	os.WriteFile(pieces[0], []byte("a\x1e1\n"), 0o644)
	os.WriteFile(pieces[1], []byte("b\x1e2\nsay \"hi\", then go\x1e-5\n"), 0o644)
	plan, err := gufi.RawPlan("SELECT name, size FROM vrpentries", "")
	if err != nil {
		t.Fatal(err)
	}
	res := &ExportResult{Format: gufi.ExportText}
	files, err := res.finish(&gufi.Planner{IndexRoot: dir}, plan, dir, "r.tsv", pieces)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "r.tsv")
	if !reflect.DeepEqual(files, []string{dst}) {
		t.Fatalf("%q", files)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if want := "name\tsize\na\t1\nb\t2\nsay \"hi\", then go\t-5\n"; string(b) != want {
		t.Fatalf("the file: %q", b)
	}
	if res.Rows != 3 || res.Bytes != int64(len(b)) || !reflect.DeepEqual(res.Columns, []string{"name", "size"}) {
		t.Fatalf("%+v", res)
	}
	if st, err := os.Stat(dst); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("the file's mode: %v %v", st, err)
	}
	for _, p := range pieces {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was left behind", p)
		}
	}
}

func TestExportPathStaysInTheExportFolder(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"big-files.tsv", "q1.db", "Q_2026.12.03", "a..b"} {
		p, err := ExportPath(dir, name)
		if err != nil || p != filepath.Join(dir, name) {
			t.Fatalf("%q: %q %v", name, p, err)
		}
	}
	for _, name := range []string{"", ".", "..", "../x", "a/b", "/etc/passwd", ".hidden", "-rf", "a b", "a\x00b", `a\b`, "é.tsv", strings.Repeat("x", 129)} {
		if p, err := ExportPath(dir, name); err == nil {
			t.Fatalf("%q passed as %q", name, p)
		} else if e := (*apierr.Error)(nil); !errors.As(err, &e) || e.Status != 400 {
			t.Fatalf("%q: %v", name, err)
		}
	}
}

func TestExportFilesAreTheFileOrItsThreadsFiles(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "q.tsv")
	if got := ExportFiles(p, false); got != nil {
		t.Fatalf("nothing written: %q", got)
	}
	for _, f := range []string{"q.tsv", "q.tsv.10", "q.tsv.2", "q.tsv.0", "q.tsv.01", "q.tsv.bak", "q.tsv.-1", "other.tsv.1"} {
		os.WriteFile(filepath.Join(dir, f), nil, 0o644)
	}
	if got := ExportFiles(p, false); !reflect.DeepEqual(got, []string{p}) {
		t.Fatalf("%q", got)
	}
	if got := ExportFiles(p, true); !reflect.DeepEqual(got, []string{p + ".0", p + ".2", p + ".10"}) {
		t.Fatalf("%q", got)
	}

	// A folder is never an export's file; another spelling is one only where
	// the volume takes it for the same name.
	os.Mkdir(filepath.Join(dir, "q.tsv.3"), 0o755)
	os.WriteFile(filepath.Join(dir, "Q.TSV.4"), nil, 0o644)
	want := []string{p + ".0", p + ".2", p + ".10"}
	if sameEntry(filepath.Join(dir, "Q.TSV.4"), p+".4") {
		want = []string{p + ".0", p + ".2", filepath.Join(dir, "Q.TSV.4"), p + ".10"}
	}
	if got := ExportFiles(p, true); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q, not %q", got, want)
	}
	if got := ExportFiles(filepath.Join(dir, "q.tsv.3"), false); got != nil {
		t.Fatalf("a folder: %q", got)
	}
}

// Without overwrite, an export never replaces a file of its name, even one
// made after the check before its run; with it, the files it replaces come
// back when one of its files fails to take its name.
func TestExportPublishNeverReplacesWhatItMayNot(t *testing.T) {
	dir := t.TempDir()
	staging := filepath.Join(dir, stagingDir, "export-1")
	os.MkdirAll(staging, 0o700)
	staged := filepath.Join(staging, "a.tsv")
	os.WriteFile(staged, []byte("new\n"), 0o644)
	final := filepath.Join(dir, "a.tsv")
	os.WriteFile(final, []byte("old\n"), 0o644)
	if _, _, err := publish([]string{staged}, staging, final, false, false); status(err) != 409 {
		t.Fatalf("a name taken in the meantime: %v", err)
	}
	if b, _ := os.ReadFile(final); string(b) != "old\n" {
		t.Fatalf("replaced without overwrite: %q", b)
	}

	pieces := []string{filepath.Join(staging, "r.tsv.0"), filepath.Join(staging, "r.tsv.1")}
	for i, f := range pieces {
		os.WriteFile(f, []byte(fmt.Sprintf("new %d\n", i)), 0o644)
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("r.tsv.%d", i)), []byte(fmt.Sprintf("old %d\n", i)), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "r.tsv.2"), []byte("old 2\n"), 0o644)
	saved := rename
	t.Cleanup(func() { rename = saved })
	rename = func(from, to string) error {
		if from == pieces[1] {
			return errors.New("injected")
		}
		return saved(from, to)
	}
	if _, keep, err := publish(pieces, staging, filepath.Join(dir, "r.tsv"), true, true); status(err) != 500 || keep {
		t.Fatalf("a piece that cannot take its name: keep %v, %v", keep, err)
	}
	for i := range 3 {
		if b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("r.tsv.%d", i))); string(b) != fmt.Sprintf("old %d\n", i) {
			t.Fatalf("r.tsv.%d after a failed replacement: %q", i, b)
		}
	}

	// When an old file cannot be put back either, it stays in staging, and
	// publish says so, so staging is kept.
	aside := filepath.Join(staging, replacedDir)
	os.RemoveAll(aside)
	os.WriteFile(pieces[0], []byte("new 0\n"), 0o644)
	rename = func(from, to string) error {
		if from == pieces[1] || from == filepath.Join(aside, "r.tsv.0") {
			return errors.New("injected")
		}
		return saved(from, to)
	}
	_, keep, err := publish(pieces, staging, filepath.Join(dir, "r.tsv"), true, true)
	if status(err) != 500 || !keep || !strings.Contains(err.Error(), aside) {
		t.Fatalf("an old file that cannot be put back: keep %v, %v", keep, err)
	}
	if b, _ := os.ReadFile(filepath.Join(aside, "r.tsv.0")); string(b) != "old 0\n" {
		t.Fatalf("the old file that could not be put back: %q", b)
	}
	for i := 1; i < 3; i++ {
		if b, _ := os.ReadFile(filepath.Join(dir, fmt.Sprintf("r.tsv.%d", i))); string(b) != fmt.Sprintf("old %d\n", i) {
			t.Fatalf("r.tsv.%d: %q", i, b)
		}
	}
	saved(filepath.Join(aside, "r.tsv.0"), filepath.Join(dir, "r.tsv.0"))

	rename = saved
	os.RemoveAll(aside)
	for i, f := range pieces {
		os.WriteFile(f, []byte(fmt.Sprintf("new %d\n", i)), 0o644)
	}
	got, keep, err := publish(pieces, staging, filepath.Join(dir, "r.tsv"), true, true)
	if err != nil || keep || len(got) != 2 {
		t.Fatalf("%q %v %v", got, keep, err)
	}
	if left := ExportFiles(filepath.Join(dir, "r.tsv"), true); !reflect.DeepEqual(left, got) {
		t.Fatalf("the replaced export's third piece stayed: %q", left)
	}
	if b, _ := os.ReadFile(got[1]); string(b) != "new 1\n" {
		t.Fatalf("%q", b)
	}
}

// A staging folder the Studio did not make with only its own access is not
// used: one another account can enter could be swapped on the way.
func TestMakeStagingRefusesAFolderOtherAccountsCanEnter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are not the same on Windows")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, stagingDir)
	os.Mkdir(root, 0o700)
	os.Chmod(root, 0o755) // the umask may have made it stricter
	if _, _, err := makeStaging(dir); err == nil {
		t.Fatal("a staging folder other accounts can enter was used")
	}
	os.RemoveAll(root)
	staging, _, err := makeStaging(dir)
	if err != nil || !strings.HasPrefix(filepath.Base(staging), "export-") {
		t.Fatalf("%q %v", staging, err)
	}
	if st, err := os.Lstat(root); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("the staging folder it made: %v %v", st, err)
	}
}

// An overwrite replaces both forms a name can take: the file itself, and the
// files a thread of SQL of your own.
func TestExportOverwriteReplacesBothForms(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "r.tsv")
	staging := filepath.Join(dir, stagingDir, "export-1")
	os.MkdirAll(staging, 0o700)
	os.WriteFile(file, []byte("old file\n"), 0o644)
	os.WriteFile(filepath.Join(staging, "r.tsv.0"), []byte("new 0\n"), 0o644)
	got, keep, err := publish([]string{filepath.Join(staging, "r.tsv.0")}, staging, file, true, true)
	if err != nil || keep || !reflect.DeepEqual(got, []string{file + ".0"}) {
		t.Fatalf("a raw export over a file: %q %v %v", got, keep, err)
	}
	if _, err := os.Lstat(file); err == nil {
		t.Fatal("the file of the other form stayed")
	}
	staging = filepath.Join(dir, stagingDir, "export-2")
	os.MkdirAll(staging, 0o700)
	os.WriteFile(filepath.Join(staging, "r.tsv"), []byte("new file\n"), 0o644)
	got, keep, err = publish([]string{filepath.Join(staging, "r.tsv")}, staging, file, false, true)
	if err != nil || keep || !reflect.DeepEqual(got, []string{file}) {
		t.Fatalf("a file over a raw export: %q %v %v", got, keep, err)
	}
	if left := ExportFiles(file, true); len(left) != 0 {
		t.Fatalf("the files a thread of the replaced export stayed: %q", left)
	}
	if b, _ := os.ReadFile(file); string(b) != "new file\n" {
		t.Fatalf("%q", b)
	}
}

func TestExportDir(t *testing.T) {
	env := map[string]string{}
	e := &Engine{IndexBase: "/srv/index", Getenv: func(k string) string { return env[k] }}
	if got := e.ExportDir(); got != "/srv/index/exports" {
		t.Fatal(got)
	}
	env["STUDIO_DATA_DIR"] = "/data"
	if got := e.ExportDir(); got != "/data/exports" {
		t.Fatal(got)
	}
	env["STUDIO_EXPORT_DIR"] = "/mnt/hdfs/studio"
	if got := e.ExportDir(); got != "/mnt/hdfs/studio" {
		t.Fatal(got)
	}
}

// exportEngine is an engine over a main library of n files in ten folders,
// file i holding i+1 bytes, indexed by the GUFI in STUDIO_GUFI_BIN (default
// /opt/gufi/bin), with exports going to the folder it returns.
func exportEngine(t *testing.T, n int) (*Engine, string) {
	t.Helper()
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = realGufi
	}
	if _, err := os.Stat(filepath.Join(bin, "gufi_dir2index")); err != nil {
		t.Skip("GUFI not installed")
	}
	dir := t.TempDir()
	kb, ix := filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for i := range n {
		write(t, filepath.Join(kb, fmt.Sprintf("d%d", i%10), fmt.Sprintf("f%05d.txt", i)), i+1)
	}
	os.MkdirAll(filepath.Join(ix, "gufi"), 0o755)
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", kb, filepath.Join(ix, "gufi")).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	exports := filepath.Join(dir, "exports")
	env := map[string]string{"STUDIO_EXPORT_DIR": exports}
	getenv := func(k string) string { return env[k] }
	gufiIndex := filepath.Join(ix, "gufi", "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Threads: 4})
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: gufiIndex, GufiBin: bin, Getenv: getenv, Runner: local})
	// A library listing probes a tree it has not probed in the background, and
	// a probe counts the tree's tables in the background: either can outlive
	// the test, and gufi_query then makes a db.db in a folder TempDir removes.
	reg.Probe(context.Background(), gufiIndex)
	t.Cleanup(reg.CountedForTests)
	return &Engine{Reg: reg, GufiBin: bin, GufiIndex: gufiIndex, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local}, exports
}

// exportRemoteEngine is exportEngine's library as one on another computer: a
// user library whose index is a folder here, its gufi_query run through a
// pool that stands in for the host with a shell here.
func exportRemoteEngine(t *testing.T, n int) (*Engine, string) {
	t.Helper()
	e, exports := exportEngine(t, n)
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(ud, 0o755)
	os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644)
	def := map[string]any{"id": "u-remote", "label": "Remote", "site": "me@host", "resource": "pw://jdoe/cluster",
		"sourceDir": "~/kb", "sourceRoot": nil, "indexRoot": e.GufiIndex, "gufiBin": e.GufiBin, "state": "ready",
		"run": nil, "error": nil, "builtAt": nil, "directories": 10, "files": n, "scheduler": nil}
	b, _ := json.Marshal([]any{def})
	os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644)
	getenv := func(k string) string {
		switch k {
		case "STUDIO_REMOTE_THREADS":
			return "4"
		case "PW_API_KEY":
			return "deployment-key"
		case "STUDIO_EXPORT_DIR":
			return exports
		}
		return ""
	}
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: e.IndexBase, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Close)
	e.Pool, e.Remote = pool, &remote.Runners{Pool: pool}
	e.Keys = libraries.DeploymentKeys{Getenv: getenv}
	return e, exports
}

// A host whose login runs only gufi_query cannot write or keep a file, and
// the rows it prints would be held whole on this server, so neither full
// export runs there and the page is not offered one.
func TestNoFullExportOnAGufiQueryOnlyHost(t *testing.T) {
	e, _ := exportRemoteEngine(t, 10)
	single := libraries.ViewerOf("")
	body := []byte(`{"sql":"SELECT name FROM vrpentries","library":"u-remote","name":"x.tsv","format":"tsv"}`)
	libs, _, err := e.Reg.Scope(context.Background(), []string{"u-remote"}, single, "kb")
	if err != nil || len(libs) != 1 || !libs[0].Remote() {
		t.Fatalf("library: %+v %v", libs, err)
	}
	lib := libs[0]
	tg, err := e.Target(lib.IndexRoot)
	if err != nil || tg == nil {
		t.Fatalf("target: %v %v", tg, err)
	}
	if !e.FullExportThere(lib) {
		t.Fatal("a host with a shell offers no full export")
	}
	e.Pool.SetDirect(tg.Site, tg.Key, true)
	if e.FullExportThere(lib) {
		t.Fatal("a gufi_query-only host still offers full exports")
	}
	want := NoFullExportThere(tg.Site)
	if _, err := e.Export(context.Background(), body, single, "kb", ExportAccess{Admin: true}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("kept export: %v", err)
	}
	if _, err := e.ExportDownload(context.Background(), []byte(`{"sql":"SELECT name FROM vrpentries","library":"u-remote","name":"x.tsv","format":"tsv","destination":"download"}`), single, "kb", ExportAccess{Admin: true}); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("downloaded export: %v", err)
	}
}

// A library on another computer exports every row where it lives: its
// gufi_query -o writes the file in the exports folder beside the index on
// that host, and nothing comes back here. SQLite is written there too.
func TestExportFromARemoteLibrary(t *testing.T) {
	const n = gufi.MaxRows + 120
	e, _ := exportRemoteEngine(t, n)
	single := libraries.ViewerOf("")
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	hostDir := remoteExportDir(e.GufiIndex)
	ctx, commands := gufitrace.Start(context.Background(), "query")
	res, err := e.Export(ctx, []byte(`{`+all+`,"library":"u-remote","name":"remote.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true})
	cmds := commands()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(hostDir, "remote.tsv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) || res.Rows != n || res.Format != "tsv" || res.Library != "u-remote" || !res.Remote {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(file)
	if got := int64(bytes.Count(b, []byte("\n"))); got != n+1 {
		t.Fatalf("%d lines, not a header and %d", got, n)
	}
	wrote := false
	for _, c := range cmds {
		if c.Site != "" && strings.Contains(c.Command, " -o ") {
			wrote = true
		}
	}
	if !wrote {
		t.Fatalf("no gufi_query -o on the host: %+v", cmds)
	}
	db, err := e.Export(context.Background(), []byte(`{`+all+`,"library":"u-remote","name":"remote.db","format":"sqlite"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || db.Rows != n || db.Path != filepath.Join(hostDir, "remote.db") {
		t.Fatalf("SQLite on another computer: %+v %v", db, err)
	}
	raw, err := e.Export(context.Background(), []byte(`{"sql":"SELECT name, size FROM vrpentries","library":"u-remote","name":"raw.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || raw.Rows != n || len(raw.Files) != 1 || raw.Files[0] != filepath.Join(hostDir, "raw.tsv") {
		t.Fatalf("SQL of your own from another computer: %+v %v", raw, err)
	}
}

// A file beside an export's name that is not one of its threads (a `.bak`,
// say) neither takes the name nor goes with an overwrite: the host matches
// the numbered files the local export does, never another suffix.
func TestRemoteExportIgnoresAFileThatIsNoThread(t *testing.T) {
	fake := t.TempDir()
	fakeQuery := `#!/bin/sh
out=
prev=
for a in "$@"; do
  [ "$prev" = "-o" ] && out=$a
  prev=$a
done
printf 'a\0361\n' > "$out.2"
printf 'b\0362\n' > "$out.10"
exit 0
`
	if err := os.WriteFile(filepath.Join(fake, "gufi_query"), []byte(fakeQuery), 0o755); err != nil {
		t.Fatal(err)
	}
	e := remoteOnlyEngine(t, fake)
	body := func(overwrite string) []byte {
		return []byte(`{"sql":"SELECT name, size FROM vrpentries","library":"u-remote","name":"kept.tsv","format":"tsv"` + overwrite + `}`)
	}
	// The folder the host exports into, from an export of its own.
	first, err := e.Export(context.Background(), body(""), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	hostDir := filepath.Dir(first.Path)
	if err := os.Remove(first.Path); err != nil {
		t.Fatal(err)
	}
	beside := []string{"kept.tsv.bak", "kept.tsv.01", "kept.tsv.00"}
	for _, name := range beside {
		if err := os.WriteFile(filepath.Join(hostDir, name), []byte("another file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Export(context.Background(), body(""), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true}); err != nil {
		t.Fatalf("a file named beside it took the name: %v", err)
	}
	if _, err := e.Export(context.Background(), body(`,"overwrite":true`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true}); err != nil {
		t.Fatal(err)
	}
	for _, name := range beside {
		if b, err := os.ReadFile(filepath.Join(hostDir, name)); err != nil || string(b) != "another file\n" {
			t.Fatalf("the file beside it, %s: %q %v", name, b, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(hostDir, "kept.tsv")); err != nil || string(b) != "name\tsize\na\t1\nb\t2\n" {
		t.Fatalf("the export: %q %v", b, err)
	}
}

// A host whose gufi_query prints rows and then dies mid-line keeps the rows,
// as a local export keeps what gufi_query wrote: its exit is the warning, not
// a 507 about a local volume that is not full.
func TestExportKeepsARemoteExportCutMidLine(t *testing.T) {
	e, _ := exportRemoteEngine(t, 5)
	// The host's gufi_query writes one row without its newline and fails.
	fake := t.TempDir()
	fakeQuery := `#!/bin/sh
out=
prev=
for a in "$@"; do
  [ "$prev" = "-o" ] && out=$a
  prev=$a
done
printf 'a\036b' > "$out"
exit 1
`
	if err := os.WriteFile(filepath.Join(fake, "gufi_query"), []byte(fakeQuery), 0o755); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte("single"))
	defs := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16], "libraries.json")
	b, err := os.ReadFile(defs)
	if err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 1 {
		t.Fatalf("the library: %v %v", err, list)
	}
	list[0]["gufiBin"] = fake
	if b, err = json.Marshal(list); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defs, b, 0o644); err != nil {
		t.Fatal(err)
	}
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	res, err := e.Export(context.Background(), []byte(`{`+all+`,"library":"u-remote","name":"cut.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(remoteExportDir(e.GufiIndex), "cut.tsv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) {
		t.Fatalf("%+v", res)
	}
	// The cut last line is completed, as a local export's is.
	if b, err := os.ReadFile(file); err != nil || string(b) != "path\tbytes\tmodified\na\tb\n" {
		t.Fatalf("the rows: %q %v", b, err)
	}
	if !strings.Contains(res.Warning, "gufi_query") {
		t.Fatalf("the warning: %q", res.Warning)
	}
}

// SQL of your own downloaded from a library on another computer: the host's
// gufi_query writes a file a thread, the host joins them into one, and that
// one file comes back whole.
func TestExportDownloadOfRawSQLFromARemoteLibrary(t *testing.T) {
	fake := t.TempDir()
	fakeQuery := `#!/bin/sh
out=
prev=
for a in "$@"; do
  [ "$prev" = "-o" ] && out=$a
  prev=$a
done
# The second thread's file comes first in a plain listing: the join must
# order the pieces by their number, not by the name.
printf 'a\0361\n' > "$out.2"
printf 'b\0362\n' > "$out.10"
exit 0
`
	if err := os.WriteFile(filepath.Join(fake, "gufi_query"), []byte(fakeQuery), 0o755); err != nil {
		t.Fatal(err)
	}
	e := remoteOnlyEngine(t, fake)
	res, err := e.ExportDownload(context.Background(), []byte(`{"sql":"SELECT name, size FROM vrpentries","library":"u-remote","name":"raw-dl.tsv","format":"tsv","destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Cleanup()
	if res.Rows != 2 || res.Remote {
		t.Fatalf("%+v", res)
	}
	got, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "name\tsize\na\t1\nb\t2\n" {
		t.Fatalf("the rows: %q", got)
	}
}

// remoteOnlyEngine is one library on another computer, its gufi_query the
// gufiBin given, run through a pool that stands in for the host with a shell
// here: no GUFI is needed on this computer.
func remoteOnlyEngine(t *testing.T, gufiBin string) *Engine {
	t.Helper()
	dir := t.TempDir()
	bin, kb, ix := filepath.Join(dir, "bin"), filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for _, d := range []string{bin, kb, filepath.Join(ix, "gufi")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(k string) string {
		switch k {
		case "STUDIO_REMOTE_THREADS":
			return "2"
		case "PW_API_KEY":
			return "deployment-key"
		}
		return ""
	}
	idx := filepath.Join(ix, "gufi", "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Threads: 1})
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: idx, GufiBin: bin, Getenv: getenv, Runner: local})
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(ix, "users", hex.EncodeToString(h[:])[:16])
	if err := os.MkdirAll(ud, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644); err != nil {
		t.Fatal(err)
	}
	def := map[string]any{"id": "u-remote", "label": "Remote", "site": "me@host", "resource": "pw://jdoe/cluster",
		"sourceDir": "~/kb", "sourceRoot": nil, "indexRoot": filepath.Join(dir, "remote-index"), "gufiBin": gufiBin, "state": "ready",
		"run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 2, "scheduler": nil}
	b, _ := json.Marshal([]any{def})
	if err := os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	pool := remote.New(remote.Options{Getenv: getenv, IndexBase: ix, Spawn: func(site, key, command string) *exec.Cmd {
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(pool.Close)
	return &Engine{Reg: reg, GufiBin: bin, GufiIndex: idx, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local,
		Pool: pool, Remote: &remote.Runners{Pool: pool}, Keys: libraries.DeploymentKeys{Getenv: getenv}}
}

// A query answers gufi.MaxRows rows; its export writes every row, as text
// or SQLite, with its count, into the export folder alone.
func TestExportWritesEveryRow(t *testing.T) {
	const n = gufi.MaxRows + 150
	e, exports := exportEngine(t, n)
	single := libraries.ViewerOf("")
	ctx := context.Background()
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`

	q, err := e.QueryScope(ctx, []byte(`{"sql":"SELECT name, size FROM vrpentries"}`), single, "kb")
	if err != nil || len(q.Rows) != gufi.MaxRows || !q.Truncated {
		t.Fatalf("the query: %d rows, truncated %v, %v", len(q.Rows), q.Truncated, err)
	}

	traced, commands := gufitrace.Start(ctx, "query")
	tsv, err := e.Export(traced, []byte(`{`+all+`,"name":"all.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "all.tsv")
	staged := regexp.MustCompile(` -o ` + regexp.QuoteMeta(filepath.Join(exports, stagingDir, "export-")) + `[^/ ]+/all\.tsv ` + regexp.QuoteMeta(e.GufiIndex) + `$`)
	if cmds := commands(); len(cmds) != 1 || !strings.Contains(cmds[0].Command, `-d $'\x1e' -a 1`) || !staged.MatchString(cmds[0].Command) {
		t.Fatalf("the trace: %+v", cmds)
	}
	if tsv.Path != file || !reflect.DeepEqual(tsv.Files, []string{file}) || tsv.Rows != n || tsv.Format != "tsv" || tsv.Library != "kb" ||
		!reflect.DeepEqual(tsv.Columns, []string{"path", "bytes", "modified"}) || tsv.Warning != "" {
		t.Fatalf("%+v", tsv)
	}
	b, _ := os.ReadFile(file)
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if int64(len(b)) != tsv.Bytes || len(lines) != n+1 || lines[0] != "path\tbytes\tmodified" {
		t.Fatalf("%d bytes (%d said), %d lines", len(b), tsv.Bytes, len(lines))
	}
	first := strings.Split(lines[1], "\t")
	last := strings.Split(lines[n], "\t")
	if len(first) != 3 || first[0] != fmt.Sprintf("d%d/f%05d.txt", (n-1)%10, n-1) || first[1] != fmt.Sprint(n) || last[1] != "1" {
		t.Fatalf("the largest first: %q ... %q", first, last)
	}

	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 409 {
		t.Fatalf("a second export of that name: %v", err)
	}
	if again, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.tsv","format":"tsv","overwrite":true}`), single, "kb", ExportAccess{Admin: true}); err != nil || again.Rows != n {
		t.Fatalf("overwritten: %+v %v", again, err)
	}

	db, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.db","format":"sqlite"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || db.Rows != n || db.Table != "results" || db.Path != filepath.Join(exports, "all.db") {
		t.Fatalf("%+v %v", db, err)
	}

	raw, err := e.Export(ctx, []byte(`{"sql":"SELECT name, size FROM vrpentries","name":"raw.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || raw.Rows != n || !reflect.DeepEqual(raw.Files, []string{filepath.Join(exports, "raw.tsv")}) || !reflect.DeepEqual(raw.Columns, []string{"name", "size"}) {
		t.Fatalf("%+v %v", raw, err)
	}
	if b, _ := os.ReadFile(filepath.Join(exports, "raw.tsv")); int64(bytes.Count(b, []byte("\n"))) != n+1 {
		t.Fatalf("SQL of your own wrote %d lines, not a header and %d", bytes.Count(b, []byte("\n")), n)
	}
	if left := ExportFiles(filepath.Join(exports, "raw.tsv"), true); len(left) != 0 {
		t.Fatalf("SQL of your own left files a thread: %q", left)
	}
	// A name a thread's file would take is refused, as before: it would be
	// read as a piece of an export of SQL of your own.
	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"raw.tsv.1","format":"tsv"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 400 {
		t.Fatalf("a name a thread's file would take: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT name FROM vrpentries","name":"all.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 409 {
		t.Fatalf("SQL of your own where a file is, without overwrite: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT nope FROM vrpentries","name":"raw.tsv","format":"tsv","overwrite":true}`), single, "kb", ExportAccess{Admin: true}); status(err) != 400 {
		t.Fatalf("a replacement that fails: %v", err)
	}
	if kept := ExportFiles(filepath.Join(exports, "raw.tsv"), false); !reflect.DeepEqual(kept, raw.Files) || lineCount(t, kept) != n+1 {
		t.Fatalf("a replacement that failed took the export it was to replace: %q", kept)
	}

	outside := filepath.Join(filepath.Dir(exports), "outside.txt")
	os.WriteFile(outside, []byte("not an export\n"), 0o644)
	os.Symlink(outside, filepath.Join(exports, "linked.tsv"))
	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"linked.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 409 {
		t.Fatalf("a link where the export goes: %v", err)
	}
	if over, err := e.Export(ctx, []byte(`{`+all+`,"name":"linked.tsv","format":"tsv","overwrite":true}`), single, "kb", ExportAccess{Admin: true}); err != nil || over.Rows != n {
		t.Fatalf("over a link: %+v %v", over, err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "not an export\n" {
		t.Fatalf("the export wrote through a link: %q", b)
	}
	if st, err := os.Lstat(filepath.Join(exports, "linked.tsv")); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("linked.tsv is not the export's own file: %v", err)
	}
	os.MkdirAll(filepath.Join(exports, "folder.tsv", "kept"), 0o755)
	for _, over := range []string{"false", "true"} {
		if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"folder.tsv","format":"tsv","overwrite":`+over+`}`), single, "kb", ExportAccess{Admin: true}); status(err) != 409 {
			t.Fatalf("a folder where the export goes, overwrite %s: %v", over, err)
		}
	}
	if _, err := os.Stat(filepath.Join(exports, "folder.tsv", "kept")); err != nil {
		t.Fatal("an export took a folder of its name")
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT name FROM vrpentries","format":"sqlite"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 400 {
		t.Fatalf("raw SQL as SQLite: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT nope FROM vrpentries","name":"bad.tsv","format":"tsv"}`), single, "kb", ExportAccess{Admin: true}); status(err) != 400 {
		t.Fatalf("SQL that fails: %v", err)
	}
	if left := ExportFiles(filepath.Join(exports, "bad.tsv"), true); len(left) != 0 {
		t.Fatalf("a failed export left %q", left)
	}

	grouped, err := e.Export(ctx, []byte(`{"builder":{"source":"files","groupBy":"directory","sort":"files"},"name":"dirs.db","format":"sqlite"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || grouped.Rows != 10 || !reflect.DeepEqual(grouped.Columns, []string{"directory", "files", "bytes"}) {
		t.Fatalf("totals by folder: %+v %v", grouped, err)
	}

	for _, body := range []string{`{"name":"../escape.tsv",` + all + `}`, `{"name":"a/b",` + all + `}`, `{` + all + `,"format":"parquet"}`, `{` + all + `,"library":"nope"}`, `{"name":5,` + all + `}`} {
		if _, err := e.Export(ctx, []byte(body), single, "kb", ExportAccess{Admin: true}); err == nil || status(err) == 200 {
			t.Fatalf("%s: %v", body, err)
		}
	}
	ents, _ := os.ReadDir(exports)
	var names []string
	for _, x := range ents {
		names = append(names, x.Name())
	}
	if !reflect.DeepEqual(names, []string{".studio-staging", "all.db", "all.tsv", "dirs.db", "folder.tsv", "linked.tsv", "raw.tsv"}) {
		t.Fatalf("the export folder holds %q", names)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exports), "escape.tsv")); err == nil {
		t.Fatal("a name climbed out of the export folder")
	}
}

// The default is TSV: a header, one file for SQL of your own too, every row
// past the 2,000-row cap.
func TestExportDefaultsToTSVAndOneFile(t *testing.T) {
	const n = gufi.MaxRows + 150
	e, exports := exportEngine(t, n)
	single := libraries.ViewerOf("")
	ctx := context.Background()
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`

	res, err := e.Export(ctx, []byte(`{`+all+`,"name":"all-default.tsv"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "all-default.tsv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) || res.Rows != n || res.Format != "tsv" || res.Library != "kb" ||
		!reflect.DeepEqual(res.Columns, []string{"path", "bytes", "modified"}) {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(file)
	if !bytes.HasPrefix(b, []byte("path\tbytes\tmodified\n")) {
		t.Fatalf("no header row: %q", b[:min(len(b), 40)])
	}
	if got := int64(bytes.Count(b, []byte("\n"))); got != n+1 {
		t.Fatalf("%d lines, not a header and %d", got, n)
	}

	raw, err := e.Export(ctx, []byte(`{"sql":"SELECT name, size FROM vrpentries","name":"raw-default.tsv"}`), single, "kb", ExportAccess{Admin: true})
	if err != nil || raw.Rows != n || !reflect.DeepEqual(raw.Files, []string{filepath.Join(exports, "raw-default.tsv")}) ||
		!reflect.DeepEqual(raw.Columns, []string{"name", "size"}) {
		t.Fatalf("SQL of your own: %+v %v", raw, err)
	}
	if left := ExportFiles(filepath.Join(exports, "raw-default.tsv"), true); len(left) != 0 {
		t.Fatalf("SQL of your own left files a thread: %q", left)
	}
}

// An export folder other accounts can write in is exported to with a warning
// naming it: the export is not limited, and its files are still this
// account's own.
func TestExportWarnsOfAWritableExportFolder(t *testing.T) {
	const n = 40
	e, exports := exportEngine(t, n)
	os.MkdirAll(exports, 0o777)
	os.Chmod(exports, 0o777)
	res, err := e.Export(context.Background(), []byte(`{"builder":{"source":"files"},"name":"shared.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != n || !strings.Contains(res.FolderWarning, exports) {
		t.Fatalf("%d rows, warning %q", res.Rows, res.FolderWarning)
	}
	if st, err := os.Lstat(res.Path); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("the export's file: %v %v", st, err)
	}
}

// A folder gufi_query cannot read leaves its rows out of an export, which
// says so, and the other folders' rows are written.
func TestExportNamesAFolderItCouldNotRead(t *testing.T) {
	const n = 200
	e, _ := exportEngine(t, n)
	if err := os.WriteFile(filepath.Join(e.GufiIndex, "d3", "db.db"), bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.Export(context.Background(), []byte(`{"builder":{"source":"files","groupBy":"none","sort":"size"},"name":"most.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != n-n/10 || res.Warning != "" || len(res.Omitted) != 1 || !res.Omitted[0].Partial || res.Omitted[0].Reason != "the database of a folder of its index is damaged: d3; the rest was searched" {
		t.Fatalf("%d of %d rows, warning %q, %+v", res.Rows, n, res.Warning, res.Omitted)
	}
}

// An export a full volume may have cut short is refused, and the export it
// was to replace stays; a staging folder a stopped server left is swept,
// and nothing else is.
func TestExportRefusesWhatAFullVolumeCut(t *testing.T) {
	const n = 50
	e, exports := exportEngine(t, n)
	ctx, single := context.Background(), libraries.ViewerOf("")
	body := `{"builder":{"source":"files","groupBy":"none","sort":"size"},"name":"x.tsv","format":"tsv","overwrite":true}`
	first, err := e.Export(ctx, []byte(body), single, "kb", ExportAccess{Admin: true})
	if err != nil || first.Rows != n {
		t.Fatalf("%+v %v", first, err)
	}
	before, _ := os.ReadFile(first.Path)

	stale, fresh := filepath.Join(exports, stagingDir, "export-stale"), filepath.Join(exports, stagingDir, "export-fresh")
	backup := filepath.Join(exports, stagingDir, "export-backup")
	archive := filepath.Join(exports, ".export-archive")
	os.Mkdir(stale, 0o700)
	os.Mkdir(fresh, 0o700)
	os.MkdirAll(filepath.Join(backup, replacedDir), 0o700)
	os.WriteFile(filepath.Join(backup, replacedDir, "y.tsv"), []byte("/ix/y\t1\n"), 0o644)
	os.MkdirAll(filepath.Join(archive, "2025"), 0o755)
	unlisted := filepath.Join(exports, stagingDir, "export-unlisted")
	os.MkdirAll(filepath.Join(unlisted, replacedDir), 0o700)
	os.WriteFile(filepath.Join(unlisted, replacedDir, "z.tsv"), []byte("/ix/z\t1\n"), 0o644)
	old := time.Now().Add(-48 * time.Hour)
	for _, p := range []string{stale, backup, archive, unlisted} {
		os.Chtimes(p, old, old)
	}

	saved, savedRead := freeBytes, readDir
	t.Cleanup(func() { freeBytes, readDir = saved, savedRead })
	freeBytes = func(string) (int64, bool) { return 0, true }
	readDir = func(p string) ([]os.DirEntry, error) {
		if p == filepath.Join(unlisted, replacedDir) {
			return nil, &fs.PathError{Op: "readdirent", Path: p, Err: syscall.EIO}
		}
		return os.ReadDir(p)
	}
	if _, err := e.Export(ctx, []byte(body), single, "kb", ExportAccess{Admin: true}); status(err) != 507 {
		t.Fatalf("on a full volume: %v", err)
	}
	if after, _ := os.ReadFile(first.Path); !bytes.Equal(after, before) {
		t.Fatal("the export to be replaced changed")
	}
	if _, err := os.Stat(stale); err == nil {
		t.Fatal("a day-old staging folder stayed")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("a staging folder in use was swept")
	}
	if _, err := os.Stat(filepath.Join(archive, "2025")); err != nil {
		t.Fatal("a folder of someone else's was swept")
	}
	if _, err := os.Stat(filepath.Join(backup, replacedDir, "y.tsv")); err != nil {
		t.Fatal("an old export's files that were never put back were swept")
	}
	if _, err := os.Stat(filepath.Join(unlisted, replacedDir, "z.tsv")); err != nil {
		t.Fatal("old files that could not be listed were swept")
	}
	ents, _ := os.ReadDir(filepath.Join(exports, stagingDir))
	if len(ents) != 3 {
		t.Fatalf("staging holds %d entries, not the fresh one and the two backups", len(ents))
	}
}

func TestExportCutShortTextLacksItsLastNewline(t *testing.T) {
	dir := t.TempDir()
	whole, cut, empty := filepath.Join(dir, "a.0"), filepath.Join(dir, "a.1"), filepath.Join(dir, "a.2")
	os.WriteFile(whole, []byte("/ix/a\t1\n/ix/b\t2\n"), 0o644)
	os.WriteFile(cut, []byte("/ix/a\t1\n/ix/b"), 0o644)
	os.WriteFile(empty, nil, 0o644)
	if err := cutShort(dir, []string{whole, empty}, gufi.ExportText); err != nil {
		t.Fatal(err)
	}
	if err := cutShort(dir, []string{whole, cut}, gufi.ExportText); status(err) != 507 {
		t.Fatalf("a line cut off: %v", err)
	}
	if err := cutShort(dir, []string{cut}, gufi.ExportSQLite); err != nil {
		t.Fatalf("an SQLite file is not lines: %v", err)
	}
}

func lineCount(t *testing.T, files []string) int {
	t.Helper()
	lines := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lines += bytes.Count(b, []byte("\n"))
	}
	return lines
}

func status(err error) int {
	var e *apierr.Error
	var v *apierr.Validation
	switch {
	case err == nil:
		return 200
	case errors.As(err, &e):
		return e.Status
	case errors.As(err, &v):
		return 400
	}
	return 500
}

// A full export where people sign in is its administrators' and each
// library's owner's, or everyone where the Studio's setting says so.
func TestExportPermission(t *testing.T) {
	e, _ := exportEngine(t, 20)
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	body := func(name string) []byte { return []byte(`{` + all + `,"name":"` + name + `","format":"tsv"}`) }
	ctx := context.Background()
	stranger := libraries.ViewerOf("bob")
	if _, err := e.Export(ctx, body("perm.tsv"), stranger, "kb", ExportAccess{}); status(err) != 403 {
		t.Fatalf("a stranger got %v, not a 403", err)
	}
	if _, err := e.Export(ctx, body("perm.tsv"), stranger, "kb", ExportAccess{Everyone: true}); err != nil {
		t.Fatalf("everyone: %v", err)
	}
	if _, err := e.Export(ctx, body("perm-admin.tsv"), stranger, "kb", ExportAccess{Admin: true}); err != nil {
		t.Fatalf("an administrator: %v", err)
	}
}

// personalKeys is each person's own platform key, as a Studio where people
// sign in keeps them.
type personalKeys map[string]string

func (k personalKeys) KeyOf(owner string) string { return k[owner] }

// A library's owner runs a full export of it where people sign in.
func TestExportOwnedLibrary(t *testing.T) {
	e, _ := exportRemoteEngine(t, 20)
	h := sha256.Sum256([]byte("bob"))
	bd := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	os.MkdirAll(bd, 0o755)
	os.WriteFile(filepath.Join(bd, "owner"), []byte("bob"), 0o644)
	def := map[string]any{"id": "u-bob", "label": "Bob's", "site": "me@host", "resource": "pw://jdoe/cluster",
		"sourceDir": "~/kb", "sourceRoot": nil, "indexRoot": e.GufiIndex, "gufiBin": e.GufiBin, "state": "ready",
		"run": nil, "error": nil, "builtAt": nil, "directories": 10, "files": 20, "scheduler": nil}
	b, _ := json.Marshal([]any{def})
	os.WriteFile(filepath.Join(bd, "libraries.json"), b, 0o644)
	// A signed-in owner's library on a cluster is read with their own key.
	e.Keys = personalKeys{"bob": "bob-key"}
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	res, err := e.Export(context.Background(), []byte(`{`+all+`,"library":"u-bob","name":"mine.tsv","format":"tsv"}`), libraries.ViewerOf("bob"), "kb", ExportAccess{})
	if err != nil {
		t.Fatalf("the library's owner: %v", err)
	}
	if !res.Remote || res.Rows != 20 {
		t.Fatalf("%+v", res)
	}
}

// A downloaded export comes to the caller whole, and the server keeps
// nothing: no file in the export folder, and the temporary file goes on
// Cleanup.
func TestExportDownloadKeepsNothing(t *testing.T) {
	e, exports := exportEngine(t, 30)
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	res, err := e.ExportDownload(context.Background(), []byte(`{`+all+`,"name":"dl.tsv","format":"tsv","destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != 30 || res.Format != "tsv" || res.Remote {
		t.Fatalf("%+v", res)
	}
	if strings.HasPrefix(res.File, exports) {
		t.Fatalf("the file is in the export folder: %s", res.File)
	}
	b, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if got := int64(bytes.Count(b, []byte("\n"))); got != 31 {
		t.Fatalf("%d lines, not a header and 30", got)
	}
	res.Cleanup()
	if _, err := os.Stat(res.File); err == nil {
		t.Fatalf("the file outlived Cleanup: %s", res.File)
	}
	if ents, err := os.ReadDir(exports); err == nil && len(ents) != 0 {
		t.Fatalf("the export folder holds %d entries", len(ents))
	}
}

// A download asked of the kept export, and a kept export asked of the
// download, are refused with their own 400 before the library or GUFI is
// read: the two paths are told apart, and neither reaches the other's code.
func TestExportDestinationsAreEachOthersRefusal(t *testing.T) {
	e := noGufiEngine(t)
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	_, err := e.Export(context.Background(), []byte(`{`+all+`,"destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err == nil || !strings.Contains(err.Error(), `destination is "server" here`) {
		t.Fatalf("Export of a download: %v", err)
	}
	_, err = e.ExportDownload(context.Background(), []byte(`{`+all+`,"destination":"server"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err == nil || !strings.Contains(err.Error(), `destination is "download" here`) {
		t.Fatalf("ExportDownload of a kept export: %v", err)
	}
	// Its own destination, and no GUFI here: past both refusals, to the check.
	if _, err := e.ExportDownload(context.Background(), []byte(`{`+all+`,"destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true}); err == nil || !strings.Contains(err.Error(), "GUFI is not installed here") {
		t.Fatalf("ExportDownload of a download: %v", err)
	}
}

// A full export of a library someone owns is theirs where people sign in,
// even though others' exports are the Studio's administrators' alone: the
// owner passes ExportPermit, another person is refused before anything runs.
func TestExportPermitIsTheLibrariesOwners(t *testing.T) {
	e := noGufiEngine(t)
	h := sha256.Sum256([]byte("single"))
	ud := filepath.Join(e.IndexBase, "users", hex.EncodeToString(h[:])[:16])
	if err := os.MkdirAll(ud, 0o755); err != nil {
		t.Fatal(err)
	}
	def := map[string]any{"id": "u-mine", "label": "Mine", "site": "me@host", "resource": "pw://jdoe/cluster",
		"sourceDir": "~/kb", "sourceRoot": nil, "indexRoot": e.GufiIndex, "gufiBin": e.GufiBin, "state": "ready",
		"run": nil, "error": nil, "builtAt": nil, "directories": 1, "files": 1, "scheduler": nil}
	b, _ := json.Marshal([]any{def})
	if err := os.WriteFile(filepath.Join(ud, "owner"), []byte("single"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ud, "libraries.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"library":"u-mine","name":"mine.tsv"}`)
	if err := e.ExportPermit(context.Background(), body, libraries.ViewerOf(""), "kb", ExportAccess{}); err != nil {
		t.Fatalf("its owner: %v", err)
	}
	// Another person neither owns it nor can see it: refused either way.
	if err := e.ExportPermit(context.Background(), body, libraries.ViewerOf("eve"), "kb", ExportAccess{}); err == nil {
		t.Fatal("another person was allowed")
	}
	if err := e.ExportPermit(context.Background(), body, libraries.ViewerOf("eve"), "kb", ExportAccess{Admin: true}); err != nil {
		t.Fatalf("an administrator: %v", err)
	}
	if err := e.ExportPermit(context.Background(), body, libraries.ViewerOf("eve"), "kb", ExportAccess{Everyone: true}); err != nil {
		t.Fatalf("everyone by setting: %v", err)
	}
}

// The folder check a kept export runs on the library's host is POSIX sh and
// answers the folder it resolves, on the GNU stat of a Linux host and the BSD
// stat of a Mac alike: a root-owned /Users or /home is trusted, as here.
func TestRemoteFolderCheckRuns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "exports")
	out, err := exec.Command("sh", "-c", remoteFolderCheck(dir)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "dir:"+real {
		t.Fatalf("%q, not %q", got, "dir:"+real)
	}
}

// noGufiEngine is an Engine over an empty GUFI folder: enough to say what is
// refused before GUFI is run.
func noGufiEngine(t *testing.T) *Engine {
	t.Helper()
	dir := t.TempDir()
	bin, kb, ix := filepath.Join(dir, "bin"), filepath.Join(dir, "kb"), filepath.Join(dir, "ix")
	for _, d := range []string{bin, kb, filepath.Join(ix, "gufi")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	getenv := func(string) string { return "" }
	idx := filepath.Join(ix, "gufi", "kb")
	local := gufi.NewRunner(gufi.NewLocal(bin), nil, gufi.RunnerOptions{Threads: 1})
	reg := libraries.New(libraries.Options{KBRoot: kb, IndexBase: ix, GufiIndex: idx, GufiBin: bin, Getenv: getenv, Runner: local})
	return &Engine{Reg: reg, GufiBin: bin, GufiIndex: idx, KBRoot: kb, IndexBase: ix, Getenv: getenv, Local: local}
}

// A library on another computer downloads too: the export is written on
// that host and sent back whole.
func TestExportDownloadFromARemoteLibrary(t *testing.T) {
	e, _ := exportRemoteEngine(t, 25)
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	res, err := e.ExportDownload(context.Background(), []byte(`{`+all+`,"library":"u-remote","name":"dl.tsv","format":"tsv","destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	defer res.Cleanup()
	if res.Rows != 25 || res.Remote {
		t.Fatalf("%+v", res)
	}
	b, err := os.ReadFile(res.File)
	if err != nil {
		t.Fatal(err)
	}
	if got := int64(bytes.Count(b, []byte("\n"))); got != 26 {
		t.Fatalf("%d lines, not a header and 25", got)
	}
	// SQL of your own too: its threads are joined on the host, and the one
	// file comes back whole.
	raw, err := e.ExportDownload(context.Background(), []byte(`{"sql":"SELECT name, size FROM vrpentries","library":"u-remote","name":"raw-dl.tsv","format":"tsv","destination":"download"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Cleanup()
	if raw.Rows != 25 || raw.Remote {
		t.Fatalf("raw: %+v", raw)
	}
	b, err = os.ReadFile(raw.File)
	if err != nil {
		t.Fatal(err)
	}
	if got := int64(bytes.Count(b, []byte("\n"))); got != 26 {
		t.Fatalf("raw: %d lines, not a header and 25", got)
	}
}

// awkwardNames are file names a line of tab-separated text can break on, or
// that a script on a library's host could misread.
var awkwardNames = []string{
	"tab\there.txt", "two\t\ttabs.txt", "return\rhere.txt", "=1+1.txt", "-dash.txt", "@at.txt", `back\slash\t.txt`,
	"it's \"quoted\".txt", "100%done #1?.txt", "café.txt", "not-utf8-\xff\xfe.txt", " spaces .txt", "$HOME `x`.txt",
}

// The full export of a query is the file the page's own Export makes of the
// same rows (web/src/tableExport.ts, toTsv), kept on the server or
// downloaded, for a library here and for one on another computer, whichever
// awk that computer has.
func TestFullExportIsThePagesExport(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("a name that is not UTF-8")
	}
	e, _ := exportRemoteEngine(t, 12)
	odd := filepath.Join(e.KBRoot, "odd\tfolder")
	write(t, filepath.Join(e.KBRoot, "at-the-top.txt"), 77)
	for i, name := range awkwardNames {
		write(t, filepath.Join(odd, name), 100+i)
	}
	tree := filepath.Dir(e.GufiIndex)
	os.RemoveAll(e.GufiIndex)
	if out, err := exec.Command(filepath.Join(e.GufiBin, "gufi_dir2index"), "-x", e.KBRoot, tree).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	ctx, single, admin := context.Background(), libraries.ViewerOf(""), ExportAccess{Admin: true}
	breaks := regexp.MustCompile(`[\t\r\n]+`)
	toTsv := func(q *QueryResult) string {
		var b strings.Builder
		for _, r := range append([][]string{q.Columns}, q.Rows...) {
			for i, c := range r {
				if i > 0 {
					b.WriteByte('\t')
				}
				b.WriteString(breaks.ReplaceAllString(c, " "))
			}
			b.WriteByte('\n')
		}
		return b.String()
	}
	queries := map[string]string{
		"files":         `"builder":{"source":"files","groupBy":"none","sort":"size","dir":"desc","limit":2000}`,
		"in a folder":   `"builder":{"source":"files","groupBy":"none","sort":"size","dir":"desc","limit":2000,"subtree":"d3"}`,
		"folders":       `"builder":{"source":"files","groupBy":"directory","sort":"bytes","dir":"desc","limit":2000}`,
		"directories":   `"builder":{"source":"directories","groupBy":"none","sort":"bytes","dir":"desc","limit":2000}`,
		"none match":    `"builder":{"source":"files","filters":[{"field":"name","op":"eq","value":"nothing"}],"groupBy":"none","sort":"size","limit":2000}`,
		"canned":        `"canned":"by_extension","n":2000`,
		"your own":      `"sql":"SELECT rpath(sname, sroll)||'/'||name AS file, size FROM vrpentries WHERE size >= 100"`,
		"your own by *": `"sql":"SELECT * FROM (SELECT name, size FROM vrpentries WHERE size >= 100)"`,
		"your own none": `"sql":"SELECT name, size FROM vrpentries WHERE size < 0"`,
	}
	sorted := func(s string) string {
		l := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		sort.Strings(l[1:])
		return strings.Join(l, "\n")
	}
	check := func(t *testing.T, library string) {
		t.Helper()
		for name, q := range queries {
			page, err := e.QueryScope(ctx, []byte(`{`+q+`,"library":"`+library+`"}`), single, "kb")
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			want := toTsv(page)
			kept, err := e.Export(ctx, []byte(`{`+q+`,"library":"`+library+`","name":"k.tsv","overwrite":true}`), single, "kb", admin)
			if err != nil {
				t.Fatalf("%s, kept: %v", name, err)
			}
			sent, err := e.ExportDownload(ctx, []byte(`{`+q+`,"library":"`+library+`","name":"s.tsv","destination":"download"}`), single, "kb", admin)
			if err != nil {
				t.Fatalf("%s, downloaded: %v", name, err)
			}
			defer sent.Cleanup()
			for how, x := range map[string]*ExportResult{"kept": kept, "downloaded": sent.ExportResult} {
				b, err := os.ReadFile(x.Path)
				if err != nil {
					t.Fatal(err)
				}
				got := string(b)
				if strings.HasPrefix(name, "your own") {
					// Its rows come in no order of their own.
					got, want = sorted(got), sorted(want)
				}
				if got != want {
					t.Errorf("%s of %s, %s:\n%q\n the page's:\n%q", name, library, how, got, want)
				}
				if x.Rows != int64(len(page.Rows)) || x.Bytes != int64(len(b)) || !reflect.DeepEqual(x.Columns, page.Columns) {
					t.Errorf("%s of %s, %s: %d rows, %d bytes, columns %q, not %d, %d, %q", name, library, how, x.Rows, x.Bytes, x.Columns, len(page.Rows), len(b), page.Columns)
				}
			}
		}
	}
	t.Run("here", func(t *testing.T) { check(t, "kb") })
	for _, awk := range []string{"awk", "gawk", "mawk", "original-awk", "busybox"} {
		t.Run("on another computer with "+awk, func(t *testing.T) {
			bin, err := exec.LookPath(awk)
			if err != nil {
				t.Skip("not here")
			}
			if awk != "awk" {
				dir := t.TempDir()
				if err := os.Symlink(bin, filepath.Join(dir, "awk")); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
			}
			check(t, "u-remote")
		})
	}
	// SQLite keeps each cell as it is, its paths the library's too.
	for _, library := range []string{"kb", "u-remote"} {
		page, err := e.QueryScope(ctx, []byte(`{`+queries["folders"]+`,"library":"`+library+`"}`), single, "kb")
		if err != nil || len(page.TopRows) != 1 {
			t.Fatalf("%s: tops %v %v", library, page, err)
		}
		dirs, err := e.Export(ctx, []byte(`{`+queries["folders"]+`,"library":"`+library+`","name":"dirs.db","format":"sqlite"}`), single, "kb", admin)
		if err != nil {
			t.Fatal(err)
		}
		ddb, err := sql.Open("sqlite", dirs.Path)
		if err != nil {
			t.Fatal(err)
		}
		var top string
		if err := ddb.QueryRow(`SELECT directory FROM results WHERE bytes = 77`).Scan(&top); err != nil || top != page.Rows[page.TopRows[0]][0] {
			t.Errorf("SQLite of %s: its top is %q, not %q: %v", library, top, page.Rows[page.TopRows[0]][0], err)
		}
		ddb.Close()
		os.Remove(dirs.Path)
		res, err := e.Export(ctx, []byte(`{`+queries["files"]+`,"library":"`+library+`","name":"k.db","format":"sqlite"}`), single, "kb", admin)
		if err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", res.Path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var path string
		if err := db.QueryRow(`SELECT path FROM results WHERE bytes = 100`).Scan(&path); err != nil || path != "odd\tfolder/"+awkwardNames[0] {
			t.Errorf("SQLite of %s: %q %v", library, path, err)
		}
	}
}

// A line break in a file's name is a space in its row, as a tab is: the row
// stays one line and names the file, here and on another computer.
func TestFullExportOfANameWithLineBreaks(t *testing.T) {
	e, _ := exportRemoteEngine(t, 3)
	write(t, filepath.Join(e.KBRoot, "d1", "first\n\nsecond\nthird.txt"), 500)
	tree := filepath.Dir(e.GufiIndex)
	os.RemoveAll(e.GufiIndex)
	if out, err := exec.Command(filepath.Join(e.GufiBin, "gufi_dir2index"), "-x", e.KBRoot, tree).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	for _, library := range []string{"kb", "u-remote"} {
		res, err := e.Export(context.Background(), []byte(`{"canned":"largest","library":"`+library+`","name":"k.tsv"}`), libraries.ViewerOf(""), "kb", ExportAccess{Admin: true})
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(res.Path)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(b), "\n")
		if res.Rows != 4 || len(lines) != 6 || !strings.HasPrefix(lines[1], "d1/first second third.txt\t500\t") {
			t.Errorf("%s: %d rows\n%s", library, res.Rows, b)
		}
	}
}

// A library that holds a folder of its own name has two rows a query by
// folder tells apart: in the answer, in a text export and in SQLite, for a
// library here and for one on another computer.
func TestALibraryHoldingAFolderOfItsOwnName(t *testing.T) {
	e, _ := exportRemoteEngine(t, 3)
	for name, size := range map[string]int{"top.txt": 77, "Solver/in.txt": 88, "Remote/in.txt": 99} {
		write(t, filepath.Join(e.KBRoot, name), size)
	}
	os.RemoveAll(e.GufiIndex)
	if out, err := exec.Command(filepath.Join(e.GufiBin, "gufi_dir2index"), "-x", e.KBRoot, filepath.Dir(e.GufiIndex)).CombinedOutput(); err != nil {
		t.Fatalf("%s %v", out, err)
	}
	ctx, single, admin := context.Background(), libraries.ViewerOf(""), ExportAccess{Admin: true}
	const q = `"builder":{"source":"files","groupBy":"directory","sort":"bytes","dir":"desc","limit":50}`
	for library, want := range map[string]map[string]string{
		"kb":       {"Solver (top folder)": "77", "Solver": "88"},
		"u-remote": {"Remote (top folder)": "77", "Remote": "99"},
	} {
		check := func(what string, got map[string]string) {
			t.Helper()
			for name, bytes := range want {
				if got[name] != bytes {
					t.Errorf("%s, %s: %q has %q bytes, not %s, in %v", library, what, name, got[name], bytes, got)
				}
			}
		}
		page, err := e.QueryScope(ctx, []byte(`{`+q+`,"library":"`+library+`"}`), single, "Solver")
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, r := range page.Rows {
			got[r[0]] = r[2]
		}
		check("the answer", got)

		text, err := e.Export(ctx, []byte(`{`+q+`,"library":"`+library+`","name":"own-`+library+`.tsv"}`), single, "Solver", admin)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(text.Path)
		if err != nil {
			t.Fatal(err)
		}
		got = map[string]string{}
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			c := strings.Split(l, "\t")
			got[c[0]] = c[2]
		}
		check("a text export", got)

		db3, err := e.Export(ctx, []byte(`{`+q+`,"library":"`+library+`","name":"own-`+library+`.db","format":"sqlite"}`), single, "Solver", admin)
		if err != nil {
			t.Fatal(err)
		}
		if (library == "u-remote") != (text.Remote && db3.Remote) {
			t.Errorf("%s: remote %v %v", library, text.Remote, db3.Remote)
		}
		db, err := sql.Open("sqlite", db3.Path)
		if err != nil {
			t.Fatal(err)
		}
		got = map[string]string{}
		for name := range want {
			var bytes string
			if err := db.QueryRow(`SELECT bytes FROM results WHERE directory = ?`, name).Scan(&bytes); err != nil {
				t.Errorf("%s, SQLite, %q: %v", library, name, err)
			}
			got[name] = bytes
		}
		db.Close()
		check("SQLite", got)
	}
}
