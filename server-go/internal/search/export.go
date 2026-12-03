package search

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"

	_ "modernc.org/sqlite"
)

// ExportTimeout bounds an export's gufi_query run, which reads the whole
// library where a query stops at gufi.MaxRows.
const ExportTimeout = 30 * time.Minute

// ExportResult is what an export wrote.
type ExportResult struct {
	Library string `json:"library"`
	Format  string `json:"format"`
	// Path is the export's file. A text export of SQL of your own is a file a
	// thread, Path with .0, .1 and on after it, which Files lists.
	Path  string   `json:"path"`
	Files []string `json:"files"`
	// Table holds the rows of an SQLite export.
	Table   string   `json:"table,omitempty"`
	Columns []string `json:"columns,omitempty"`
	// Rows is the rows written: the table's count, or a text export's lines.
	Rows      int64 `json:"rows"`
	Bytes     int64 `json:"bytes"`
	ElapsedMS int64 `json:"elapsedMs"`
	// Warning is gufi_query's last error line when it failed in some
	// directory and still wrote the rest.
	Warning string               `json:"warning,omitempty"`
	Omitted []libraries.Omission `json:"omitted,omitempty"`
}

// ExportDir is the folder exports are written in: STUDIO_EXPORT_DIR (a
// mount, for one), else exports beside the logs, in STUDIO_DATA_DIR or
// INDEX_BASE.
func (e *Engine) ExportDir() string {
	dir := e.env("STUDIO_EXPORT_DIR")
	if dir == "" {
		base := e.env("STUDIO_DATA_DIR")
		if base == "" {
			base = e.IndexBase
		}
		dir = filepath.Join(base, "exports")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

var exportName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

var threadSuffix = regexp.MustCompile(`\.[0-9]+$`)

// ExportPath is the path of the export named name in dir. A name is a file
// name, never a path, so nothing is written outside dir.
func ExportPath(dir, name string) (string, error) {
	if !exportName.MatchString(name) {
		return "", apierr.New(400, `name is a file name of up to 128 letters, digits, ".", "-" and "_", starting with a letter or digit, not "%s"`, name)
	}
	return filepath.Join(dir, name), nil
}

// ExportFiles are the files an export at path wrote, or would write: path,
// or for raw SQL as text its files a thread (path.0, path.1, ...), in order.
func ExportFiles(path string, raw bool) []string {
	if !raw {
		if _, err := os.Lstat(path); err != nil {
			return nil
		}
		return []string{path}
	}
	ents, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil
	}
	base := filepath.Base(path) + "."
	type piece struct {
		n    int
		path string
	}
	var pieces []piece
	for _, ent := range ents {
		suffix, ok := strings.CutPrefix(ent.Name(), base)
		if !ok {
			continue
		}
		if n, err := strconv.Atoi(suffix); err == nil && n >= 0 && strconv.Itoa(n) == suffix {
			pieces = append(pieces, piece{n, filepath.Join(filepath.Dir(path), ent.Name())})
		}
	}
	sort.Slice(pieces, func(a, b int) bool { return pieces[a].n < pieces[b].n })
	out := make([]string, len(pieces))
	for i, p := range pieces {
		out[i] = p.path
	}
	return out
}

func removeAll(files []string) {
	for _, f := range files {
		os.Remove(f)
	}
}

// exporting holds the files of the exports running, so two of one name do
// not write it at once.
var exporting sync.Map

type exportOptions struct {
	Name      string `json:"name"`
	Format    string `json:"format"`
	Overwrite bool   `json:"overwrite"`
}

// Export is POST /api/query/export: the query of body (as POST /api/query
// takes it) on one library on this computer, every row it matches written
// by gufi_query to a file in ExportDir, in body's format (tsv, the default,
// or sqlite) under body's name (query-<time>.tsv or .db by default). A file
// of that name is refused unless body says overwrite.
func (e *Engine) Export(ctx context.Context, body []byte, viewer libraries.Viewer, label string) (*ExportResult, error) {
	var o exportOptions
	if err := json.Unmarshal(body, &o); err != nil {
		return nil, &apierr.Validation{Message: "name and format are strings, and overwrite is true or false"}
	}
	if o.Format == "" {
		o.Format = gufi.ExportText
	}
	if o.Format != gufi.ExportText && o.Format != gufi.ExportSQLite {
		return nil, apierr.New(400, `format is "%s" or "%s", not "%s"`, gufi.ExportText, gufi.ExportSQLite, o.Format)
	}
	if o.Name == "" {
		ext := ".tsv"
		if o.Format == gufi.ExportSQLite {
			ext = ".db"
		}
		o.Name = "query-" + time.Now().Format("20060102-150405") + ext
	}
	dir := e.ExportDir()
	file, err := ExportPath(dir, o.Name)
	if err != nil {
		return nil, err
	}
	// Raw SQL's files a thread are name.0, name.1 and on: a name shaped so
	// would be taken for one of another export's.
	if threadSuffix.MatchString(o.Name) {
		return nil, apierr.New(400, `name ends in "." and a number, as the files a thread of an export of SQL of your own do: "%s"`, o.Name)
	}
	libs, _, err := e.Reg.Scope(libraryParam(body), viewer, label)
	if err != nil {
		return nil, err
	}
	if len(libs) != 1 {
		return nil, apierr.New(400, "an export reads one library: name it with library")
	}
	l := libs[0]
	if l.Remote() {
		return nil, apierr.New(400, "%s is on another computer; an export reads a library indexed on this one", l.Label)
	}
	if !e.GufiInstalled() {
		return nil, apierr.New(503, "GUFI is not installed here")
	}
	p, err := e.planner(ctx, l, labelFilter(body))
	if err != nil {
		return nil, err
	}
	p.Export = true
	plan, err := p.PlanFor(body)
	if err != nil {
		return nil, err
	}
	res := &ExportResult{Library: l.ID, Format: o.Format, Columns: plan.Columns}
	if plan.Raw {
		res.Columns = gufi.SelectColumnNames(plan.Stages.E)
	}
	if gap := e.queryGap(l, plan); gap != nil {
		if !gap.Partial {
			return nil, apierr.New(409, "%s cannot be queried: %s", gap.Label, gap.Reason)
		}
		res.Omitted = []libraries.Omission{*gap}
	}
	scope, err := gufi.ScopePath(l.IndexRoot, plan.Subtree)
	if err != nil {
		return nil, err
	}
	if _, err := plan.ExportArgs(o.Format, file); err != nil {
		return nil, err
	}
	if _, busy := exporting.LoadOrStore(file, true); busy {
		return nil, apierr.New(409, "an export named %s is being written", o.Name)
	}
	defer exporting.Delete(file)
	pieces := plan.Raw && o.Format == gufi.ExportText
	if old := ExportFiles(file, pieces); len(old) > 0 {
		if !o.Overwrite {
			return nil, apierr.New(409, "an export named %s is in %s already: give another name, or overwrite it with overwrite: true", o.Name, dir)
		}
		removeAll(old)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, apierr.New(500, "the export folder cannot be made: %v", err)
	}
	t0 := time.Now()
	run, err := e.exportRun(ctx, plan, o.Format, file, scope)
	written := ExportFiles(file, pieces)
	if err == nil && len(written) == 0 {
		err = apierr.New(500, "gufi_query wrote no export: %s", orExit(run))
	}
	if err == nil {
		err = res.count(written, o.Format)
	}
	if err == nil && plan.Raw && res.Rows == 0 {
		err = gufi.RawError("", run.Stderr)
	}
	if err != nil {
		removeAll(written)
		if errors.Is(err, gufi.ErrTimeout) {
			return nil, apierr.New(504, "the export was stopped after %s: narrow it with conditions or a folder", ExportTimeout)
		}
		return nil, err
	}
	res.Path, res.Files, res.ElapsedMS = file, written, time.Since(t0).Milliseconds()
	if o.Format == gufi.ExportSQLite {
		res.Table = gufi.ExportTable
	}
	// gufi_query exits 0 after a folder it could not read, with only its
	// error line to say the export lacks that folder's rows.
	if run.ExitCode != 0 || run.Signal != "" || strings.TrimSpace(run.Stderr) != "" {
		res.Warning = "gufi_query " + orExit(run)
	}
	return res, nil
}

// exportRun runs plan's export, again without its --internal-copy stages on
// a GUFI that lacks the option, as RunPlan does.
func (e *Engine) exportRun(ctx context.Context, plan gufi.Plan, format, file, scope string) (gufi.Result, error) {
	for {
		args, err := plan.ExportArgs(format, file)
		if err != nil {
			return gufi.Result{}, err
		}
		res, err := e.runTraced(ctx, append(args, scope), ExportTimeout)
		if len(plan.Stages.C) > 0 && (unknownOptionRe.MatchString(res.Stderr) || (err != nil && unknownOptionRe.MatchString(err.Error()))) {
			removeAll(ExportFiles(file, plan.Raw && format == gufi.ExportText))
			plan.Stages.C = nil
			continue
		}
		return res, err
	}
}

func orExit(r gufi.Result) string {
	why := lastLine(r.Stderr)
	switch {
	case why != "":
	case r.Signal != "":
		why = r.Signal
	default:
		why = "exit " + strconv.Itoa(r.ExitCode)
	}
	return why
}

// count sets the export's size and its rows: the table's count, or a text
// export's lines.
func (r *ExportResult) count(files []string, format string) error {
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			return err
		}
		r.Bytes += st.Size()
	}
	if format == gufi.ExportSQLite {
		db, err := sql.Open("sqlite", sqliteuri.File(files[0], "mode=ro"))
		if err != nil {
			return err
		}
		defer db.Close()
		if err := db.QueryRow("SELECT count(*) FROM " + gufi.ExportTable).Scan(&r.Rows); err != nil {
			return apierr.New(500, "the export has no %s table: %v", gufi.ExportTable, err)
		}
		return nil
	}
	for _, f := range files {
		n, err := lines(f)
		if err != nil {
			return err
		}
		r.Rows += n
	}
	return nil
}

func lines(file string) (int64, error) {
	f, err := os.Open(file)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var n int64
	buf := make([]byte, 1<<20)
	for {
		k, err := f.Read(buf)
		n += int64(bytes.Count(buf[:k], []byte{'\n'}))
		if err == io.EOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}
