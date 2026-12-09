package search

import (
	"bytes"
	"context"
	"crypto/sha256"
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

func TestWriteCSVQuotesFieldsAndJoinsPieces(t *testing.T) {
	dir := t.TempDir()
	pieces := []string{filepath.Join(dir, "r.csv.0"), filepath.Join(dir, "r.csv.1")}
	os.WriteFile(pieces[0], []byte("a\t1\nsay \"hi\", then go\t-5\n"), 0o644)
	os.WriteFile(pieces[1], []byte("plain\t2\n"), 0o644)
	files, rows, err := writeCSV(dir, "r.csv", pieces, []string{"path", "size"})
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "r.csv")
	if !reflect.DeepEqual(files, []string{dst}) || rows != 3 {
		t.Fatalf("%q %d", files, rows)
	}
	b, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if want := "path,size\r\na,1\r\n\"say \"\"hi\"\", then go\",-5\r\nplain,2\r\n"; string(b) != want {
		t.Fatalf("the CSV: %q", b)
	}
	for _, p := range pieces {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was left behind", p)
		}
	}
}

func TestCSVHeaderNamesStarColumns(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "r.csv.0")
	// A narrow first row: the header must still name every cell of the
	// widest row, as the page does.
	os.WriteFile(src, []byte("a\nb\t2\t3\n"), 0o644)
	width, anyRows := widestRow([]string{src})
	if width != 3 || !anyRows {
		t.Fatalf("%d %v", width, anyRows)
	}
	cols := gufi.RawColumns("SELECT * FROM vrpentries", width, anyRows)
	if !reflect.DeepEqual(cols, []string{"col1", "col2", "col3"}) {
		t.Fatalf("%q", cols)
	}
	files, rows, err := writeCSV(dir, "r.csv", []string{src}, cols)
	if err != nil {
		t.Fatal(err)
	}
	if rows != 2 || !reflect.DeepEqual(files, []string{filepath.Join(dir, "r.csv")}) {
		t.Fatalf("%q %d", files, rows)
	}
	b, err := os.ReadFile(filepath.Join(dir, "r.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), "col1,col2,col3\r\na\r\nb,2,3\r\n"; got != want {
		t.Fatalf("the CSV: %q", got)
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

// A library on another computer exports every row too: its gufi_query prints
// the text an -o export would write, and the Studio writes that here. SQLite,
// which gufi_query writes where the index is, is refused.
func TestExportFromARemoteLibrary(t *testing.T) {
	const n = gufi.MaxRows + 120
	e, exports := exportRemoteEngine(t, n)
	single := libraries.ViewerOf("")
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`
	ctx, commands := gufitrace.Start(context.Background(), "query")
	res, err := e.Export(ctx, []byte(`{`+all+`,"library":"u-remote","name":"remote.tsv","format":"tsv"}`), single, "kb")
	cmds := commands()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "remote.tsv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) || res.Rows != n || res.Format != "tsv" || res.Library != "u-remote" {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(file)
	if got := int64(bytes.Count(b, []byte("\n"))); got != n {
		t.Fatalf("%d lines, not %d", got, n)
	}
	if len(cmds) != 1 || cmds[0].Site == "" || strings.Contains(cmds[0].Command, " -o ") || !strings.Contains(cmds[0].Command, `-d $'\t'`) {
		t.Fatalf("the trace: %+v", cmds)
	}
	if _, err := e.Export(context.Background(), []byte(`{`+all+`,"library":"u-remote","name":"remote.db","format":"sqlite"}`), single, "kb"); status(err) != 400 {
		t.Fatalf("SQLite from another computer: %v", err)
	}
	raw, err := e.Export(context.Background(), []byte(`{"sql":"SELECT name, size FROM vrpentries","library":"u-remote","name":"raw.tsv","format":"tsv"}`), single, "kb")
	if err != nil || raw.Rows != n || len(raw.Files) != 1 || raw.Files[0] != filepath.Join(exports, "raw.tsv") {
		t.Fatalf("SQL of your own from another computer: %+v %v", raw, err)
	}
}

// A host whose gufi_query prints rows and then dies mid-line keeps the rows,
// as a local export keeps what gufi_query wrote: its exit is the warning, not
// a 507 about a local volume that is not full.
func TestExportKeepsARemoteExportCutMidLine(t *testing.T) {
	e, exports := exportRemoteEngine(t, 5)
	// The host's gufi_query prints one row without its newline and fails.
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "gufi_query"), []byte("#!/bin/sh\nprintf 'a\\tb'\nexit 1\n"), 0o755); err != nil {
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
	res, err := e.Export(context.Background(), []byte(`{`+all+`,"library":"u-remote","name":"cut.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "cut.tsv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) {
		t.Fatalf("%+v", res)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "a\tb" {
		t.Fatalf("the rows: %q %v", b, err)
	}
	if !strings.Contains(res.Warning, "gufi_query") {
		t.Fatalf("the warning: %q", res.Warning)
	}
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
	tsv, err := e.Export(traced, []byte(`{`+all+`,"name":"all.tsv","format":"tsv"}`), single, "kb")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "all.tsv")
	staged := regexp.MustCompile(` -o ` + regexp.QuoteMeta(filepath.Join(exports, stagingDir, "export-")) + `[^/ ]+/all\.tsv ` + regexp.QuoteMeta(e.GufiIndex) + `$`)
	if cmds := commands(); len(cmds) != 1 || !strings.Contains(cmds[0].Command, `-d $'\t' -a 1`) || !staged.MatchString(cmds[0].Command) {
		t.Fatalf("the trace: %+v", cmds)
	}
	if tsv.Path != file || !reflect.DeepEqual(tsv.Files, []string{file}) || tsv.Rows != n || tsv.Format != "tsv" || tsv.Library != "kb" ||
		!reflect.DeepEqual(tsv.Columns, []string{"path", "bytes", "modified"}) || tsv.Warning != "" {
		t.Fatalf("%+v", tsv)
	}
	b, _ := os.ReadFile(file)
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if int64(len(b)) != tsv.Bytes || len(lines) != n {
		t.Fatalf("%d bytes (%d said), %d lines", len(b), tsv.Bytes, len(lines))
	}
	first := strings.Split(lines[0], "\t")
	last := strings.Split(lines[n-1], "\t")
	if len(first) != 3 || !strings.HasSuffix(first[0], fmt.Sprintf("/kb/d%d/f%05d.txt", (n-1)%10, n-1)) || first[1] != fmt.Sprint(n) || last[1] != "1" {
		t.Fatalf("the largest first: %q ... %q", first, last)
	}

	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.tsv","format":"tsv"}`), single, "kb"); status(err) != 409 {
		t.Fatalf("a second export of that name: %v", err)
	}
	if again, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.tsv","format":"tsv","overwrite":true}`), single, "kb"); err != nil || again.Rows != n {
		t.Fatalf("overwritten: %+v %v", again, err)
	}

	db, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.db","format":"sqlite"}`), single, "kb")
	if err != nil || db.Rows != n || db.Table != "results" || db.Path != filepath.Join(exports, "all.db") {
		t.Fatalf("%+v %v", db, err)
	}

	raw, err := e.Export(ctx, []byte(`{"sql":"SELECT name, size FROM vrpentries","name":"raw.tsv","format":"tsv"}`), single, "kb")
	if err != nil || raw.Rows != n || len(raw.Files) != 4 || raw.Files[0] != filepath.Join(exports, "raw.tsv.0") || !reflect.DeepEqual(raw.Columns, []string{"name", "size"}) {
		t.Fatalf("%+v %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(exports, "raw.tsv")); err == nil {
		t.Fatal("raw SQL wrote one file as well as one a thread")
	}
	// Either form of a name is taken, so one name never holds two exports.
	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"raw.tsv","format":"tsv"}`), single, "kb"); status(err) != 409 {
		t.Fatalf("a file where SQL of your own is, without overwrite: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT name FROM vrpentries","name":"all.tsv","format":"tsv"}`), single, "kb"); status(err) != 409 {
		t.Fatalf("SQL of your own where a file is, without overwrite: %v", err)
	}
	piece, _ := os.Stat(raw.Files[1])
	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"raw.tsv.1","format":"tsv","overwrite":true}`), single, "kb"); status(err) != 400 {
		t.Fatalf("a name a thread's file has: %v", err)
	}
	if after, err := os.Stat(raw.Files[1]); err != nil || after.Size() != piece.Size() || !after.ModTime().Equal(piece.ModTime()) {
		t.Fatalf("the refused name's file changed: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT nope FROM vrpentries","name":"raw.tsv","format":"tsv","overwrite":true}`), single, "kb"); status(err) != 400 {
		t.Fatalf("a replacement that fails: %v", err)
	}
	if kept := ExportFiles(filepath.Join(exports, "raw.tsv"), true); !reflect.DeepEqual(kept, raw.Files) || lineCount(t, kept) != n {
		t.Fatalf("a replacement that failed took the export it was to replace: %q", kept)
	}

	outside := filepath.Join(filepath.Dir(exports), "outside.txt")
	os.WriteFile(outside, []byte("not an export\n"), 0o644)
	os.Symlink(outside, filepath.Join(exports, "linked.tsv"))
	if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"linked.tsv","format":"tsv"}`), single, "kb"); status(err) != 409 {
		t.Fatalf("a link where the export goes: %v", err)
	}
	if over, err := e.Export(ctx, []byte(`{`+all+`,"name":"linked.tsv","format":"tsv","overwrite":true}`), single, "kb"); err != nil || over.Rows != n {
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
		if _, err := e.Export(ctx, []byte(`{`+all+`,"name":"folder.tsv","format":"tsv","overwrite":`+over+`}`), single, "kb"); status(err) != 409 {
			t.Fatalf("a folder where the export goes, overwrite %s: %v", over, err)
		}
	}
	if _, err := os.Stat(filepath.Join(exports, "folder.tsv", "kept")); err != nil {
		t.Fatal("an export took a folder of its name")
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT name FROM vrpentries","format":"sqlite"}`), single, "kb"); status(err) != 400 {
		t.Fatalf("raw SQL as SQLite: %v", err)
	}
	if _, err := e.Export(ctx, []byte(`{"sql":"SELECT nope FROM vrpentries","name":"bad.tsv","format":"tsv"}`), single, "kb"); status(err) != 400 {
		t.Fatalf("SQL that fails: %v", err)
	}
	if left := ExportFiles(filepath.Join(exports, "bad.tsv"), true); len(left) != 0 {
		t.Fatalf("a failed export left %q", left)
	}

	grouped, err := e.Export(ctx, []byte(`{"builder":{"source":"files","groupBy":"directory","sort":"files"},"name":"dirs.db","format":"sqlite"}`), single, "kb")
	if err != nil || grouped.Rows != 10 || !reflect.DeepEqual(grouped.Columns, []string{"directory", "files", "bytes"}) {
		t.Fatalf("totals by folder: %+v %v", grouped, err)
	}

	for _, body := range []string{`{"name":"../escape.tsv",` + all + `}`, `{"name":"a/b",` + all + `}`, `{` + all + `,"format":"parquet"}`, `{` + all + `,"library":"nope"}`, `{"name":5,` + all + `}`} {
		if _, err := e.Export(ctx, []byte(body), single, "kb"); err == nil || status(err) == 200 {
			t.Fatalf("%s: %v", body, err)
		}
	}
	ents, _ := os.ReadDir(exports)
	var names []string
	for _, x := range ents {
		names = append(names, x.Name())
	}
	if !reflect.DeepEqual(names, []string{".studio-staging", "all.db", "all.tsv", "dirs.db", "folder.tsv", "linked.tsv", "raw.tsv.0", "raw.tsv.1", "raw.tsv.2", "raw.tsv.3"}) {
		t.Fatalf("the export folder holds %q", names)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exports), "escape.tsv")); err == nil {
		t.Fatal("a name climbed out of the export folder")
	}
}

// A CSV export is gufi_query's text rows converted into one file with a
// header, past the 2,000-row cap, and SQL of your own's files a thread become
// one file too.
func TestExportWritesCSV(t *testing.T) {
	const n = gufi.MaxRows + 150
	e, exports := exportEngine(t, n)
	single := libraries.ViewerOf("")
	ctx := context.Background()
	all := `"builder":{"source":"files","filters":[{"field":"size","op":"gt","value":"0"}],"groupBy":"none","sort":"size","dir":"desc","limit":50}`

	res, err := e.Export(ctx, []byte(`{`+all+`,"name":"all.csv"}`), single, "kb")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(exports, "all.csv")
	if res.Path != file || !reflect.DeepEqual(res.Files, []string{file}) || res.Rows != n || res.Format != "csv" || res.Library != "kb" ||
		!reflect.DeepEqual(res.Columns, []string{"path", "bytes", "modified"}) {
		t.Fatalf("%+v", res)
	}
	b, _ := os.ReadFile(file)
	if !bytes.HasPrefix(b, []byte("path,bytes,modified\r\n")) {
		t.Fatalf("the header: %q", b[:min(len(b), 40)])
	}
	if got := int64(bytes.Count(b, []byte("\r\n"))); got != n+1 {
		t.Fatalf("%d lines, not %d", got, n+1)
	}

	raw, err := e.Export(ctx, []byte(`{"sql":"SELECT name, size FROM vrpentries","name":"raw.csv"}`), single, "kb")
	if err != nil || raw.Rows != n || !reflect.DeepEqual(raw.Files, []string{filepath.Join(exports, "raw.csv")}) ||
		!reflect.DeepEqual(raw.Columns, []string{"name", "size"}) {
		t.Fatalf("SQL of your own: %+v %v", raw, err)
	}
	rb, _ := os.ReadFile(filepath.Join(exports, "raw.csv"))
	if !bytes.HasPrefix(rb, []byte("name,size\r\n")) || int64(bytes.Count(rb, []byte("\r\n"))) != n+1 {
		t.Fatalf("SQL of your own as CSV: %q", rb[:min(len(rb), 40)])
	}
	if left := ExportFiles(filepath.Join(exports, "raw.csv"), true); len(left) != 0 {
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
	res, err := e.Export(context.Background(), []byte(`{"builder":{"source":"files"},"name":"shared.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb")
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
func TestExportWarnsOfAFolderItCouldNotRead(t *testing.T) {
	const n = 200
	e, _ := exportEngine(t, n)
	if err := os.WriteFile(filepath.Join(e.GufiIndex, "d3", "db.db"), bytes.Repeat([]byte("x"), 4096), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.Export(context.Background(), []byte(`{"builder":{"source":"files","groupBy":"none","sort":"size"},"name":"most.tsv","format":"tsv"}`), libraries.ViewerOf(""), "kb")
	if err != nil {
		t.Fatal(err)
	}
	if res.Rows != n-n/10 || !strings.HasPrefix(res.Warning, "gufi_query ") || len(res.Warning) <= len("gufi_query ") {
		t.Fatalf("%d of %d rows, warning %q", res.Rows, n, res.Warning)
	}
	t.Logf("warning: %s", res.Warning)
}

// An export a full volume may have cut short is refused, and the export it
// was to replace stays; a staging folder a stopped server left is swept,
// and nothing else is.
func TestExportRefusesWhatAFullVolumeCut(t *testing.T) {
	const n = 50
	e, exports := exportEngine(t, n)
	ctx, single := context.Background(), libraries.ViewerOf("")
	body := `{"builder":{"source":"files","groupBy":"none","sort":"size"},"name":"x.tsv","format":"tsv","overwrite":true}`
	first, err := e.Export(ctx, []byte(body), single, "kb")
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
	if _, err := e.Export(ctx, []byte(body), single, "kb"); status(err) != 507 {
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
