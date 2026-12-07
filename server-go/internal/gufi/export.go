package gufi

import (
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// The formats an export is written in: gufi_query's own output file (-o),
// lines of tab-separated cells, or its output database (-O).
const (
	ExportText   = "tsv"
	ExportSQLite = "sqlite"
)

// ExportTable is the table of an SQLite export that holds its rows.
const ExportTable = "results"

// ExportArgs are gufi_query's arguments ahead of the index path that write
// the plan's rows to file instead of printing them, for a plan made with
// Planner.Export. Text holds what -G would print, tab-separated and
// unescaped, so a tab or line break in a value splits its row: one file,
// as -K/-J/-G aggregate the threads' rows into one result, except for raw
// SQL, which has no aggregation and so writes a file a thread (file.0,
// file.1 and on). SQLite makes the aggregation table TEMP, so it stays out
// of file, and has -G fill ExportTable in file with the rows it would
// print; -G may not print there, since gufi_query has no output buffer for
// it with -O.
func (p Plan) ExportArgs(format, file string) ([]string, error) {
	switch format {
	case ExportText:
		return append(p.args("\t", p.Stages.K, p.Stages.G), "-o", file), nil
	case ExportSQLite:
		if p.Raw {
			return nil, apierr.New(400, "SQL of your own exports as text (format tsv): SQLite needs the columns before the query runs")
		}
		k, ok := strings.CutPrefix(p.Stages.K, "CREATE TABLE ")
		if !ok {
			return nil, apierr.New(400, "this query cannot be exported as SQLite")
		}
		cols := make([]string, len(p.Columns))
		for i, c := range p.Columns {
			cols[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
		}
		g := "CREATE TABLE " + ExportTable + " (" + strings.Join(cols, ", ") + "); INSERT INTO " + ExportTable + " " + p.Stages.G
		return append(p.args(Delim, "CREATE TEMP TABLE "+k, g), "-O", file), nil
	}
	return nil, apierr.New(400, `format is "%s" or "%s", not "%s"`, ExportText, ExportSQLite, format)
}

// ExportPrintArgs are gufi_query's arguments ahead of the index path that
// print the rows ExportArgs would write to file, for an export of a library
// on another computer, where the file is not this computer's. Text only:
// SQLite needs -O, which writes a database on the host that has the index.
func (p Plan) ExportPrintArgs() []string {
	return p.args("\t", p.Stages.K, p.Stages.G)
}
