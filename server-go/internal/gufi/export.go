package gufi

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// The formats an export is written in: tab-separated text, made from
// gufi_query's output file (-o), or its output database (-O).
const (
	ExportText   = "tsv"
	ExportSQLite = "sqlite"
)

// ExportTable is the table of an SQLite export that holds its rows.
const ExportTable = "results"

// ExportArgs are gufi_query's arguments ahead of the index path that write
// plan's rows to file instead of printing them, for a plan this planner made
// with Export. Text holds what the query would print, cells apart by Delim
// as the page reads them, for TextExport (or its like on the library's host)
// to make the tab-separated file of: one file, as -K/-J/-G aggregate the
// threads' rows into one result, except for raw SQL, which has no
// aggregation and so writes a file a thread (file.0, file.1 and on). SQLite
// makes the aggregation table TEMP, so it stays out of file, and has -G fill
// ExportTable in file with the rows it would print, their paths made the
// library's as the page shows them (its top folder by p.Top); -G may not print there, since gufi_query
// has no output buffer for it with -O.
func (p *Planner) ExportArgs(plan Plan, format, file string) ([]string, error) {
	switch format {
	case ExportText:
		return append(plan.Args(), "-o", file), nil
	case ExportSQLite:
		if plan.Raw {
			return nil, apierr.New(400, "SQL of your own exports as text (format tsv): SQLite needs the columns before the query runs")
		}
		k, ok := strings.CutPrefix(plan.Stages.K, "CREATE TABLE ")
		if !ok {
			return nil, apierr.New(400, "this query cannot be exported as SQLite")
		}
		cols := make([]string, len(plan.Columns))
		for i, c := range plan.Columns {
			cols[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
		}
		g := "CREATE TABLE " + ExportTable + " (" + strings.Join(cols, ", ") + "); INSERT INTO " + ExportTable + " " + plan.Stages.G
		if plan.Columns[0] == "path" || plan.Columns[0] == "directory" {
			root := p.rootPrefix()
			n := utf8.RuneCountInString(root)
			g += fmt.Sprintf(" UPDATE %s SET %s = substr(%s, %d) WHERE substr(%s, 1, %d) = '%s';", ExportTable, cols[0], cols[0], n+1, cols[0], n, esc(root))
			if p.Top != "" && plan.NamesFolders() {
				g += fmt.Sprintf(" UPDATE %s SET %s = '%s' WHERE %s IN ('', '%s');", ExportTable, cols[0], esc(p.Top), cols[0], esc(p.RootPath()))
			}
		}
		return append(plan.args("CREATE TEMP TABLE "+k, g), "-O", file), nil
	}
	return nil, apierr.New(400, `format is "%s" or "%s", not "%s"`, ExportText, ExportSQLite, format)
}

// TextExport writes the rows of srcs, the text files gufi_query wrote for
// plan (one, or a file a thread for raw SQL, in order), to w as the Query
// page's Export writes the rows it shows (web/src/tableExport.ts, toTsv): a
// header row, then a line a row of tab-separated cells, each path the
// library's, and each run of tabs and line breaks in a cell one space. It
// answers the columns the header names and the rows after it.
//
// A name holding a line break has its row on more than one of gufi_query's
// lines. The builder's and the canned queries' rows have a known width and
// no line break in their last cell, so such a row is put back together; raw
// SQL's rows are a line each, as the page reads them.
func (p *Planner) TextExport(plan Plan, srcs []string, w io.Writer) ([]string, int64, error) {
	cols, width := plan.Columns, len(plan.Columns)
	if plan.Raw {
		widest, lines := 1, false
		if err := eachLine(srcs, func(l string) error {
			lines = true
			widest = max(widest, strings.Count(l, Delim)+1)
			return nil
		}); err != nil {
			return nil, 0, err
		}
		cols, width = RawColumns(plan.Stages.E, widest, lines), 1
	}
	var rows int64
	put := func(cells []string) error {
		_, err := io.WriteString(w, TextLine(cells)+"\n")
		return err
	}
	if err := put(cols); err != nil {
		return nil, 0, err
	}
	row := func(l string) error {
		rows++
		cells := strings.Split(l, Delim)
		for i := range cells {
			cells[i] = p.StripIndexPrefix(cells[i])
		}
		if p.Top != "" && plan.NamesFolders() && p.IsTop(cells[0]) {
			cells[0] = p.Top
		}
		return put(cells)
	}
	part := ""
	if err := eachLine(srcs, func(l string) error {
		if part != "" {
			l = part + "\n" + l
		}
		if strings.Count(l, Delim)+1 < width {
			part = l
			return nil
		}
		part = ""
		return row(l)
	}); err != nil {
		return nil, 0, err
	}
	// What a gufi_query that was stopped left of its last row.
	if part != "" {
		if err := row(part); err != nil {
			return nil, 0, err
		}
	}
	return cols, rows, nil
}

var cellBreaks = regexp.MustCompile(`[\t\r\n]+`)

// TextLine is a line of a text export, without its newline: the cells apart
// by tabs, each run of tabs and line breaks in one a space.
func TextLine(cells []string) string {
	l := strings.Join(cells, "\t")
	if strings.Count(l, "\t") == len(cells)-1 && !strings.ContainsAny(l, "\r\n") {
		return l
	}
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = cellBreaks.ReplaceAllString(c, " ")
	}
	return strings.Join(out, "\t")
}

// eachLine gives each the lines of srcs that are not empty, in order.
func eachLine(srcs []string, each func(l string) error) error {
	for _, src := range srcs {
		f, err := os.Open(src)
		if err != nil {
			return err
		}
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			l, rerr := r.ReadString('\n')
			if l = strings.TrimSuffix(l, "\n"); l != "" {
				if err := each(l); err != nil {
					f.Close()
					return err
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				f.Close()
				return rerr
			}
		}
		f.Close()
	}
	return nil
}
