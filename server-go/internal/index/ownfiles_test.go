package index

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// ownAgents is an AGENTS.md the Studio keeps, after what a person wrote.
func ownAgents(before string) string {
	const body = "Use the quokkafish index first."
	return before + ownfile.Begin(body) + "\n\n" + body + "\n\n<!-- ACTIVATE Studio instructions studio_tools: end -->\n"
}

// gufiDir writes a folder's database as gufi_dir2index does, in the tables
// and columns this package reads.
func gufiDir(t *testing.T, dir string, files map[string][2]int64) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, "db.db"), ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// One transaction, so the folder's database is written to disk once.
	exec("BEGIN")
	exec("CREATE TABLE entries(name TEXT, type TEXT, inode TEXT, size INT64, mtime INT64)")
	exec("CREATE TABLE summary(name TEXT, isroot INT64, totfiles INT64, totsize INT64, minsize INT64, maxsize INT64, totzero INT64, totltk INT64, totmtk INT64, totltm INT64, totmtm INT64, totmtg INT64, totmtt INT64, minmtime INT64, maxmtime INT64, totmtime INT64)")
	exec("INSERT INTO summary (name, isroot) VALUES (?, 1), ('kept', 0)", filepath.Base(dir))
	for n, v := range files {
		exec("INSERT INTO entries VALUES (?, 'f', '1', ?, ?)", n, v[0], v[1])
	}
	exec(folderTotals)
	exec("COMMIT")
}

func totalsOf(t *testing.T, dir string) string {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(dir, "db.db"), ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var names sql.NullString
	var files, size, small, big, old, last int64
	if err := db.QueryRow("SELECT (SELECT group_concat(name) FROM (SELECT name FROM entries ORDER BY name)), totfiles, totsize, minsize, maxsize, minmtime, maxmtime FROM summary WHERE isroot = 1").
		Scan(&names, &files, &size, &small, &big, &old, &last); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(names.String, " ", files, " ", size, " ", small, " ", big, " ", old, " ", last)
}

// The Studio's own AGENTS.md leaves the index and its folder's totals, and
// one with a person's text in it stays.
func TestTheStudiosOwnAgentsFileIsLeftOutOfTheIndex(t *testing.T) {
	src, built := t.TempDir(), filepath.Join(t.TempDir(), "kb")
	write(t, filepath.Join(src, "AGENTS.md"), ownAgents(""))
	write(t, filepath.Join(src, "sub", "AGENTS.md"), ownAgents("Use tabs.\n\n"))
	write(t, filepath.Join(src, "only", "AGENTS.md"), ownAgents(""))
	write(t, filepath.Join(src, "mine", "AGENTS.md"), "# My rules\n")
	gufiDir(t, built, map[string][2]int64{"AGENTS.md": {2330, 900}, "a.md": {10, 100}, "b.md": {2000, 200}})
	gufiDir(t, filepath.Join(built, "sub"), map[string][2]int64{"AGENTS.md": {500, 300}})
	gufiDir(t, filepath.Join(built, "only"), map[string][2]int64{"AGENTS.md": {500, 300}})
	gufiDir(t, filepath.Join(built, "mine"), map[string][2]int64{"AGENTS.md": {11, 300}})
	LeaveOutOwn(built, src, func(s string) { t.Error(s) })
	for dir, want := range map[string]string{
		"":     "a.md,b.md 2 2010 10 2000 100 200",
		"sub":  "AGENTS.md 1 500 500 500 300 300",
		"mine": "AGENTS.md 1 11 11 11 300 300",
		// As gufi_dir2index writes a folder with nothing in it.
		"only": " 0 0 9223372036854775807 -9223372036854775808 9223372036854775807 -9223372036854775808",
	} {
		if got := totalsOf(t, filepath.Join(built, dir)); got != want {
			t.Errorf("%q: %s, want %s", dir, got, want)
		}
	}
}

// So it is under an index path with a character a file: URI gives a
// meaning. what? cannot exist on Windows, and 100%20 starts a valid
// escape, which the bug decodes.
func TestTheStudiosOwnAgentsFileIsLeftOutUnderAnyIndexPath(t *testing.T) {
	names := []string{"C#", "100%", "100%20"}
	if runtime.GOOS != "windows" {
		names = append(names, "what?")
	}
	for _, name := range names {
		src, built := t.TempDir(), filepath.Join(t.TempDir(), name, "kb")
		write(t, filepath.Join(src, "AGENTS.md"), ownAgents(""))
		gufiDir(t, built, map[string][2]int64{"AGENTS.md": {2330, 900}, "a.md": {10, 100}})
		LeaveOutOwn(built, src, func(s string) { t.Errorf("%s: %s", name, s) })
		if got, want := totalsOf(t, built), "a.md 1 10 10 10 100 100"; got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// Its words are not searched.
func TestTheStudiosOwnAgentsFileHasNoWords(t *testing.T) {
	src, built := t.TempDir(), filepath.Join(t.TempDir(), "kb")
	write(t, filepath.Join(src, "AGENTS.md"), ownAgents(""))
	write(t, filepath.Join(src, "a.md"), "a wombatfish\n")
	write(t, filepath.Join(src, "sub", "AGENTS.md"), ownAgents("Use tabs.\n\n"))
	gufiDir(t, built, map[string][2]int64{})
	gufiDir(t, filepath.Join(built, "sub"), map[string][2]int64{})
	if _, err := WriteWords(context.Background(), WordsOptions{KBRoot: src, Index: built, Cache: t.TempDir(), Jobs: 1}); err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]string{"": "a.md", "sub": "AGENTS.md"} {
		var got []string
		for _, r := range words(t, filepath.Join(built, dir, "db.db")) {
			got = append(got, r[1])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: words of %q, want %q", dir, got, want)
		}
	}
}

// A whole build with GUFI leaves it out, and a sync once a person has
// written in it puts it back.
func TestABuildLeavesOutTheStudiosOwnAgentsFile(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.kb, "AGENTS.md"), ownAgents(""))
	write(t, filepath.Join(f.kb, "beta", "AGENTS.md"), ownAgents("Use tabs.\n\n"))
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("%s: %v", j.State, j.Error)
	}
	names := func(rel string) string {
		return strings.Split(totalsOf(t, filepath.Join(f.ix.P.GufiIndex, rel)), " ")[0]
	}
	if got := names(""); got != "README.md" {
		t.Errorf("the top: %s", got)
	}
	if got := names("beta"); got != "AGENTS.md,note.md" {
		t.Errorf("beta: %s", got)
	}
	write(t, filepath.Join(f.kb, "AGENTS.md"), ownAgents("Use tabs.\n\n"))
	if _, err := f.ix.IndexRootDb(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := names(""); got != "AGENTS.md,README.md" {
		t.Errorf("the top, written in: %s", got)
	}
}

// An editor's lock file, LibreOffice's and Office's, leaves the index and
// its folder's totals; a name that only looks like one in part stays.
func TestEditorsLockFilesAreLeftOutOfTheIndex(t *testing.T) {
	src, built := t.TempDir(), filepath.Join(t.TempDir(), "kb")
	gufiDir(t, built, map[string][2]int64{".~lock.q.csv#": {88, 900}, "q.csv": {4100, 100}, "lock.md": {10, 200}})
	gufiDir(t, filepath.Join(built, "docs"), map[string][2]int64{"~$report.docx": {162, 950}, "report.docx": {9000, 300}, "a~$b.md": {5, 310}})
	gufiDir(t, filepath.Join(built, "only"), map[string][2]int64{".~lock.x.odt#": {90, 300}})
	LeaveOutOwn(built, src, func(s string) { t.Error(s) })
	for dir, want := range map[string]string{
		"":     "lock.md,q.csv 2 4110 10 4100 100 200",
		"docs": "a~$b.md,report.docx 2 9005 5 9000 300 310",
		"only": " 0 0 9223372036854775807 -9223372036854775808 9223372036854775807 -9223372036854775808",
	} {
		if got := totalsOf(t, filepath.Join(built, dir)); got != want {
			t.Errorf("%q: %s, want %s", dir, got, want)
		}
	}
}

// A folder whose database has no entries table, such as the one the text
// pass of the helper on another computer keeps, has no lock file to take
// out: it is only read, with no warning. One that cannot be read at all
// is warned of once.
func TestALockPassOnlyReadsADatabaseWithoutEntries(t *testing.T) {
	src, built := t.TempDir(), t.TempDir()
	other := filepath.Join(built, "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteuri.File(filepath.Join(other, "db.db"), ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE pages (name TEXT)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, err := os.ReadFile(filepath.Join(other, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(built, "broken", "db.db"), "not a database")
	var warned []string
	LeaveOutOwnProgress(built, src, func(s string) { warned = append(warned, s) }, nil)
	if len(warned) != 1 || !strings.Contains(warned[0], filepath.Join(built, "broken")) {
		t.Errorf("warnings %q, want one, for the broken database", warned)
	}
	if after, err := os.ReadFile(filepath.Join(other, "db.db")); err != nil || string(after) != string(before) {
		t.Errorf("the database without entries changed (%v)", err)
	}
}

// A whole build with GUFI leaves out a lock file LibreOffice holds while a
// document is open, and so does a sync of its folder.
func TestABuildLeavesOutEditorsLockFiles(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.kb, ".~lock.README.md#"), ",someone,host,30.12.2026 03:00,someone;\n")
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("%s: %v", j.State, j.Error)
	}
	names := func(rel string) string {
		return strings.Split(totalsOf(t, filepath.Join(f.ix.P.GufiIndex, rel)), " ")[0]
	}
	if got := names(""); got != "README.md" {
		t.Errorf("the top: %s", got)
	}
	write(t, filepath.Join(f.kb, "~$README.docx"), "someone")
	if _, err := f.ix.IndexRootDb(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := names(""); got != "README.md" {
		t.Errorf("the top, after a sync: %s", got)
	}
}

// The walk that leaves the Studio's own files out says how far it has got
// over the folders of the tree, which on a slow file system is slow.
func TestLeaveOutOwnProgressCountsFolders(t *testing.T) {
	src, built := t.TempDir(), filepath.Join(t.TempDir(), "kb")
	write(t, filepath.Join(src, "a.md"), "a wombatfish\n")
	for _, d := range []string{"", "one", "two"} {
		gufiDir(t, filepath.Join(built, d), map[string][2]int64{"a.md": {1, 1}})
	}
	var done, total int
	LeaveOutOwnProgress(built, src, func(s string) { t.Error(s) }, func(d, all int) { done, total = d, all })
	if total != 3 || done != 3 {
		t.Fatalf("progress %d of %d, want 3 of 3", done, total)
	}
}

// Over many folders checked side by side, each Studio file goes and each
// person's stays, a folder without a database is passed over, one whose
// database cannot be written warns, the count ends at the folders, and
// warn and progress are never called at once.
func TestLeaveOutOwnChecksManyFoldersAtOnce(t *testing.T) {
	t.Parallel()
	src, built := t.TempDir(), filepath.Join(t.TempDir(), "kb")
	gufiDir(t, built, map[string][2]int64{})
	const n = 300
	var want []string
	for i := range n {
		d := fmt.Sprintf("d%03d", i)
		switch i % 5 {
		case 0, 1:
			write(t, filepath.Join(src, d, "AGENTS.md"), ownAgents(""))
			gufiDir(t, filepath.Join(built, d), map[string][2]int64{"AGENTS.md": {500, 300}, "a.md": {10, 100}})
		case 2:
			write(t, filepath.Join(src, d, "AGENTS.md"), "# My rules\n")
			gufiDir(t, filepath.Join(built, d), map[string][2]int64{"AGENTS.md": {11, 300}, "a.md": {10, 100}})
		case 3:
			write(t, filepath.Join(src, d, "AGENTS.md"), ownAgents(""))
			if err := os.MkdirAll(filepath.Join(built, d), 0o755); err != nil {
				t.Fatal(err)
			}
		case 4:
			write(t, filepath.Join(src, d, "AGENTS.md"), ownAgents(""))
			write(t, filepath.Join(built, d, "db.db"), "not a database")
			want = append(want, filepath.Join(src, d, "AGENTS.md")+" could not be left out of the index")
		}
	}
	var inside atomic.Bool
	alone := func() func() {
		if inside.Swap(true) {
			t.Error("warn or progress called while another call runs")
		}
		time.Sleep(time.Millisecond)
		return func() { inside.Store(false) }
	}
	var warned []string
	done, total := -1, -1
	LeaveOutOwnProgress(built, src, func(s string) {
		defer alone()()
		warned = append(warned, s)
	}, func(d, all int) {
		defer alone()()
		if d < done {
			t.Errorf("progress went back from %d to %d", done, d)
		}
		done, total = d, all
	})
	if done != n+1 || total != n+1 {
		t.Errorf("progress %d of %d, want %d of %d", done, total, n+1, n+1)
	}
	if len(warned) != len(want) {
		t.Errorf("%d warnings, want %d", len(warned), len(want))
	}
	for _, w := range want {
		found := false
		for _, s := range warned {
			found = found || strings.HasPrefix(s, w+": ")
		}
		if !found {
			t.Errorf("no warning %q", w)
		}
	}
	for i := range n {
		d := fmt.Sprintf("d%03d", i)
		var wantTotals string
		switch i % 5 {
		case 0, 1:
			wantTotals = "a.md 1 10 10 10 100 100"
		case 2:
			wantTotals = "AGENTS.md,a.md 2 21 10 11 100 300"
		default:
			continue
		}
		if got := totalsOf(t, filepath.Join(built, d)); got != wantTotals {
			t.Errorf("%s: %s, want %s", d, got, wantTotals)
		}
	}
	for i := 3; i < n; i += 5 {
		if _, err := os.Stat(filepath.Join(built, fmt.Sprintf("d%03d", i), "db.db")); err == nil {
			t.Errorf("d%03d: a database was made", i)
		}
	}
}
