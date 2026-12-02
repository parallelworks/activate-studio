package gufitrace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type logged struct {
	Source  string  `json:"source"`
	Command string  `json:"command"`
	Stderr  *string `json:"stderr"`
}

func withLog(t *testing.T, on *bool) func() []logged {
	t.Helper()
	data := t.TempDir()
	prev := Default
	Default = NewLog(data, t.TempDir(), func() bool { return *on })
	t.Cleanup(func() { Default = prev })
	if want := filepath.Join(data, "logs", "gufi-commands.log"); Default.File != want {
		t.Fatalf("the log is %s, want %s beside the index log", Default.File, want)
	}
	return func() []logged {
		b, _ := os.ReadFile(Default.File)
		var out []logged
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			var e logged
			if json.Unmarshal([]byte(l), &e) == nil {
				out = append(out, e)
			}
		}
		return out
	}
}

func TestSplitStderrKeepsWhatIsNotExpected(t *testing.T) {
	other, n, example := SplitStderr(strings.Join([]string{
		"Error: no such table: words: /ix/a/db.db",
		`Error: no such table: gvec: /ix/b/db.db: "SELECT 1 FROM gvec;"`,
		"Error: no such table: ext_bm25_by_file: /ix/c/db.db",
		"Error: no such table: vrpentries: /ix/d/db.db",
		"Error: no such column: zzz: /ix/e/db.db",
		"",
	}, "\n"))
	if n != 3 || example != "Error: no such table: words: /ix/a/db.db" {
		t.Errorf("expected %d, example %q", n, example)
	}
	// A missing index table is not expected.
	if other != "Error: no such table: vrpentries: /ix/d/db.db\nError: no such column: zzz: /ix/e/db.db" {
		t.Errorf("other %q", other)
	}
}

func TestANoteRecordsHowTheCommandEnded(t *testing.T) {
	on := true
	log := withLog(t, &on)
	zero := 0
	t0 := time.Now().Add(-25 * time.Millisecond)
	stderr, none := "Error: no such table: words: /ix/a/db.db\nError: something else\n", ""
	ctx, commands := Start(context.Background(), "query")
	Note(ctx, []string{"gufi_query", "-E", "SELECT 1;", "/ix"}, Run{Start: t0, Code: &zero, Stderr: &stderr})
	Note(ctx, []string{"gufi_query", "/ix"}, Run{Start: t0, Signal: "SIGKILL", Stderr: &none})
	Note(ctx, []string{"gufi_query", "/ix"}, Run{Start: t0, Error: "the ssh session ended (255)", SiteName: "cluster-a"})
	// A check is logged but not shown.
	Note(ctx, []string{"gufi_query", "--version"}, Run{Start: t0, Code: &zero, Stderr: &none, Hide: true})

	cs := commands()
	if len(cs) != 3 {
		t.Fatalf("%d commands: %+v", len(cs), cs)
	}
	ok, killed, lost := cs[0], cs[1], cs[2]
	if ok.Command != "gufi_query -E 'SELECT 1;' /ix" || ok.Exit == nil || *ok.Exit != 0 || ok.At != t0.UTC().Format("2006-01-02T15:04:05.000Z") || ok.MS == nil || *ok.MS < 25 {
		t.Errorf("ok %+v", ok)
	}
	if ok.Stderr == nil || *ok.Stderr != "Error: something else" || ok.Expected != 1 {
		t.Errorf("ok's error output %v, expected %d", ok.Stderr, ok.Expected)
	}
	if killed.Exit != nil || killed.Failed != "ended by SIGKILL" {
		t.Errorf("killed %+v", killed)
	}
	if lost.Failed != "the ssh session ended (255)" || lost.Stderr != nil || lost.Site != "cluster-a" {
		t.Errorf("lost %+v", lost)
	}

	l := log()
	if len(l) != 4 {
		t.Fatalf("%d logged", len(l))
	}
	for _, e := range l {
		if e.Source != "query" {
			t.Errorf("logged under %q: the check is logged under its request", e.Source)
		}
	}
	if l[3].Command != "gufi_query --version" || l[2].Stderr != nil {
		t.Errorf("logged %+v", l)
	}
}

func TestTheLogNamesTheSourceOutsideARequest(t *testing.T) {
	on := true
	log := withLog(t, &on)
	zero := 0
	run := Run{Start: time.Now(), Code: &zero}
	Note(Source(context.Background(), "stats"), []string{"gufi_query", "/a"}, run)
	labels := run
	labels.Source = "labels"
	Note(context.Background(), []string{"gufi_query", "/b"}, labels)
	Note(context.Background(), []string{"gufi_query", "/c"}, run)
	// A trace already running keeps its own source, and nothing outside one is collected.
	ctx, commands := Start(context.Background(), "tool")
	Note(Source(ctx, "stats"), []string{"gufi_query", "/d"}, run)
	var got []string
	for _, e := range log() {
		got = append(got, e.Source+" "+e.Command)
	}
	if want := []string{"stats gufi_query /a", "labels gufi_query /b", "other gufi_query /c", "tool gufi_query /d"}; !slices.Equal(got, want) {
		t.Errorf("logged %q", got)
	}
	if cs := commands(); len(cs) != 1 || cs[0].Command != "gufi_query /d" {
		t.Errorf("collected %+v", cs)
	}

	// With the log off nothing is written, and turning it on writes again.
	on = false
	Note(context.Background(), []string{"gufi_query", "/off"}, run)
	on = true
	Note(context.Background(), []string{"gufi_query", "/on"}, run)
	l := log()
	if l[len(l)-1].Command != "gufi_query /on" || slices.ContainsFunc(l, func(e logged) bool { return e.Command == "gufi_query /off" }) {
		t.Errorf("logged %+v", l)
	}
}
