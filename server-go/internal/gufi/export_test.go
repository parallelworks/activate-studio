package gufi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"

	_ "modernc.org/sqlite"
)

// exportCommand is an export's gufi_query command line, as the trace shows it.
func exportCommand(p *Planner, plan Plan, format, file string) (string, error) {
	args, err := p.ExportArgs(plan, format, file)
	if err != nil {
		return "", err
	}
	scope, err := ScopePath(p.IndexRoot, plan.Subtree)
	if err != nil {
		return "", err
	}
	argv := append(append([]string{"/golden/gufi/bin/gufi_query"}, args...), scope)
	for i, a := range argv {
		argv[i] = ShellQuote(a)
	}
	return strings.Join(argv, " "), nil
}

// The export plans of testdata/cases.json's queries, in both formats, are
// held in testdata/export.golden.json; STUDIO_GOLDEN_WRITE=1 writes it.
func TestGoldenExportPlans(t *testing.T) {
	c := load[cases](t, "testdata/cases.json")
	got := map[string][]any{}
	for _, format := range []string{ExportText, ExportSQLite} {
		for _, body := range c.Plans {
			p := &Planner{IndexRoot: "/golden/ix/gufi/kb", Now: func() int64 { return c.Now }, Export: true}
			plan, err := p.PlanFor(body)
			var v any
			if err == nil {
				var cmd string
				cmd, err = exportCommand(p, plan, format, "/golden/exports/q."+format)
				v = map[string]any{"stages": plan.List(), "command": cmd}
			}
			got[format] = append(got[format], map[string]any{"body": json.RawMessage(body), "outcome": outcome(v, err)})
		}
	}
	if os.Getenv("STUDIO_GOLDEN_WRITE") == "1" {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		enc.SetIndent("", " ")
		enc.Encode(got)
		os.WriteFile("testdata/export.golden.json", b.Bytes(), 0o644)
	}
	want := load[map[string][]json.RawMessage](t, "testdata/export.golden.json")
	for format, list := range got {
		if len(want[format]) != len(list) {
			t.Fatalf("%s: %d cases, golden has %d", format, len(list), len(want[format]))
		}
		for i, v := range list {
			same(t, fmt.Sprintf("%s export %s", format, c.Plans[i]), v, want[format][i])
		}
	}
}

var limitN = regexp.MustCompile(`LIMIT \d+(\.\d+)?`)

// An export plan is the query's plan without its limit; the query's own
// plan keeps gufi.MaxRows.
func TestExportPlansAreTheQueryWithoutItsLimit(t *testing.T) {
	c := load[cases](t, "testdata/cases.json")
	for _, body := range c.Plans {
		now := func() int64 { return c.Now }
		q, qerr := (&Planner{IndexRoot: "/ix/kb", Now: now}).PlanFor(body)
		x, xerr := (&Planner{IndexRoot: "/ix/kb", Now: now, Export: true}).PlanFor(body)
		if (qerr == nil) != (xerr == nil) {
			t.Fatalf("%s: query %v, export %v", body, qerr, xerr)
		}
		if qerr != nil {
			continue
		}
		if q.Raw {
			// SQL of your own keeps its text as written, limit or not.
			continue
		}
		if strings.Contains(q.Stages.E+q.Stages.G, "LIMIT -1") {
			t.Fatalf("%s: the query has no limit: %+v", body, q.Stages)
		}
		q.Stages.E = limitN.ReplaceAllString(q.Stages.E, "LIMIT -1")
		q.Stages.G = limitN.ReplaceAllString(q.Stages.G, "LIMIT -1")
		// How a canned answer is kept names its limit too.
		q.Kept, x.Kept = nil, nil
		if !reflect.DeepEqual(q, x) {
			t.Fatalf("%s\n query:  %+v\n export: %+v", body, q, x)
		}
	}
}

func TestExportArgsRefusals(t *testing.T) {
	p := &Planner{IndexRoot: "/ix/kb", Export: true}
	raw, _ := RawPlan("SELECT name FROM vrpentries", "")
	if _, err := p.ExportArgs(raw, ExportSQLite, "/x/q.db"); err == nil || !strings.Contains(err.Error(), "as text") {
		t.Fatalf("raw SQL as SQLite: %v", err)
	}
	if _, err := p.ExportArgs(raw, "csv", "/x/q.csv"); err == nil {
		t.Fatal("an unknown format passed")
	}
	if args, err := p.ExportArgs(raw, ExportText, "/x/q.tsv"); err != nil || !reflect.DeepEqual(args, []string{"-n", "8", "-d", Delim, "-E", "SELECT name FROM vrpentries;", "-o", "/x/q.tsv"}) {
		t.Fatalf("%q %v", args, err)
	}
}

// The export of each plan on the fixture index holds the rows the query
// gives, all of them (its limit does not apply): as text, the lines TextExport
// reads, a file a thread for raw SQL; as SQLite, the results table.
func TestExportOnFixture(t *testing.T) {
	bin := gufiBin(t)
	base := t.TempDir()
	root := buildFixture(t, bin, base)
	runner := NewRunner(NewLocal(bin), nil, RunnerOptions{Concurrency: 2, Threads: 2})
	ctx := context.Background()
	out := filepath.Join(base, "exports")
	os.MkdirAll(out, 0o755)
	strip := func(rows [][]string, p *Planner) [][]string {
		for _, r := range rows {
			for i := range r {
				r[i] = p.StripIndexPrefix(r[i])
			}
		}
		return rows
	}
	for i, body := range []string{
		`{"canned":"largest","n":2000}`,
		`{"canned":"by_extension","n":2000}`,
		`{"canned":"big_directories","n":2000}`,
		`{"canned":"oldest","n":2000,"subtree":"reports"}`,
		`{"builder":{"source":"files","filters":[{"field":"text","op":"match","value":"budget"}],"groupBy":"none","sort":"name","dir":"asc","limit":2000}}`,
		`{"builder":{"source":"files","filters":[{"field":"extension","op":"eq","value":"md"}],"groupBy":"directory","sort":"bytes","limit":2000}}`,
		`{"sql":"SELECT name, size FROM vrpentries"}`,
	} {
		p := &Planner{IndexRoot: root}
		plan, err := p.PlanFor([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		want, err := p.Query(ctx, runner, plan)
		if err != nil || len(want.Rows) == 0 {
			t.Fatalf("%s: query %v %+v", body, err, want)
		}
		x := &Planner{IndexRoot: root, Export: true}
		xplan, _ := x.PlanFor([]byte(body))
		for _, format := range []string{ExportText, ExportSQLite} {
			if plan.Raw && format == ExportSQLite {
				continue
			}
			file := filepath.Join(out, fmt.Sprintf("q%d.%s", i, format))
			args, err := x.ExportArgs(xplan, format, file)
			if err != nil {
				t.Fatal(err)
			}
			scope, _ := ScopePath(root, xplan.Subtree)
			res, err := runner.Run(ctx, Command{Tool: ToolQuery, Args: append(args, scope)})
			if err != nil || res.ExitCode != 0 || len(res.Stdout) != 0 {
				t.Fatalf("%s %s: %v exit %d stdout %q stderr %s", body, format, err, res.ExitCode, res.Stdout, res.Stderr)
			}
			var got [][]string
			if format == ExportSQLite {
				got = tableRows(t, file)
			} else {
				files := []string{file}
				if plan.Raw {
					files = []string{file + ".0", file + ".1"}
					if _, err := os.Stat(file); err == nil {
						t.Fatalf("%s: raw SQL wrote %s as well as a file a thread", body, file)
					}
				}
				for _, f := range files {
					b, err := os.ReadFile(f)
					if err != nil {
						t.Fatal(err)
					}
					for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
						if l != "" {
							got = append(got, strings.Split(l, Delim))
						}
					}
				}
			}
			if format == ExportText {
				// The SQLite's paths are the library's as gufi_query wrote it.
				got = strip(got, p)
			}
			if plan.Raw {
				sortRows(got)
				sortRows(want.Rows)
			}
			if !reflect.DeepEqual(got, want.Rows) {
				t.Errorf("%s %s:\n export %q\n query  %q", body, format, got, want.Rows)
			}
		}
	}
	// A limit is the page's: the export has every row.
	x := &Planner{IndexRoot: root, Export: true}
	plan, _ := x.PlanFor([]byte(`{"canned":"largest","n":3}`))
	file := filepath.Join(out, "all.tsv")
	args, _ := x.ExportArgs(plan, ExportText, file)
	if res, err := runner.Run(ctx, Command{Tool: ToolQuery, Args: append(args, root)}); err != nil || res.ExitCode != 0 {
		t.Fatalf("%v %s", err, res.Stderr)
	}
	if b, _ := os.ReadFile(file); strings.Count(string(b), "\n") != 8 {
		t.Fatalf("an export of the largest 3 of 8 files has %d lines:\n%s", strings.Count(string(b), "\n"), b)
	}
}

// tableRows are an SQLite export's rows in the order -G wrote them.
func tableRows(t *testing.T, file string) [][]string {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(file, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n, _ := tableCount(db); n != 1 {
		t.Fatalf("%s holds %d tables, not the results table alone", file, n)
	}
	rows, err := db.Query("SELECT * FROM " + ExportTable + " ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out [][]string
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		r := make([]string, len(vals))
		for i, v := range vals {
			switch x := v.(type) {
			case nil:
			case int64:
				r[i] = strconv.FormatInt(x, 10)
			case float64:
				r[i] = num(x)
			case []byte:
				r[i] = string(x)
			case string:
				r[i] = x
			default:
				t.Fatalf("%T in %s", v, file)
			}
		}
		out = append(out, r)
	}
	return out
}

func tableCount(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table'").Scan(&n)
	return n, err
}

// TextExport writes what gufi_query wrote as the page's Export writes its
// rows: a header, the library's paths, and no tab or line break in a cell.
func TestTextExport(t *testing.T) {
	p := &Planner{IndexRoot: "/ix/kb", Export: true}
	files, err := p.PlanFor([]byte(`{"canned":"largest"}`))
	if err != nil {
		t.Fatal(err)
	}
	raw := func(sql string) Plan {
		plan, err := RawPlan(sql, "")
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	for _, c := range []struct {
		name string
		plan Plan
		srcs []string
		want string
		rows int64
	}{
		{"paths", files, []string{"/ix/kb/a/b.txt\x1e12\x1e2026-01-02 03:04:05\n/ix/kbx/c\x1e1\x1e\n"},
			"path\tbytes\tmodified\na/b.txt\t12\t2026-01-02 03:04:05\n/ix/kbx/c\t1\t\n", 2},
		{"a tab, a carriage return and line breaks in a name", files, []string{"/ix/kb/a\tb\t\tc\rd\x1e1\x1ex\n/ix/kb/e\n\nf\ng\x1e2\x1ey\n/ix/kb/h\x1e3\x1ez\n"},
			"path\tbytes\tmodified\na b c d\t1\tx\ne f g\t2\ty\nh\t3\tz\n", 3},
		{"what reads as a formula stays as it is", files, []string{"/ix/kb/=1+1\x1e1\x1ex\n"}, "path\tbytes\tmodified\n=1+1\t1\tx\n", 1},
		{"a row cut short", files, []string{"/ix/kb/a\x1e1\x1ex\n/ix/kb/b\x1e2"}, "path\tbytes\tmodified\na\t1\tx\nb\t2\n", 2},
		{"no rows", files, []string{""}, "path\tbytes\tmodified\n", 0},
		{"SQL of your own, a file a thread", raw("SELECT name AS file, size FROM vrpentries"), []string{"a\x1e1\n", "", "b\x1e2\n"}, "file\tsize\na\t1\nb\t2\n", 2},
		{"SQL of your own with *", raw("SELECT * FROM vrpentries"), []string{"a\x1e1\n", "/ix/kb/b\x1e2\x1e3\n"}, "col1\tcol2\tcol3\na\t1\nb\t2\t3\n", 2},
		{"SQL of your own with no rows", raw("SELECT name, size FROM vrpentries"), []string{""}, "name\tsize\n", 0},
	} {
		var srcs []string
		for i, text := range c.srcs {
			src := filepath.Join(t.TempDir(), fmt.Sprintf("q.tsv.%d", i))
			if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			srcs = append(srcs, src)
		}
		var b strings.Builder
		cols, rows, err := p.TextExport(c.plan, srcs, &b)
		if err != nil || b.String() != c.want || rows != c.rows || strings.Join(cols, "\t") != strings.SplitN(c.want, "\n", 2)[0] {
			t.Errorf("%s: %q, %d rows, columns %q, %v\n want %q, %d rows", c.name, b.String(), rows, cols, err, c.want, c.rows)
		}
	}
}
