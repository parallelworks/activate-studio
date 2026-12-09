package search

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Temporary measurement harness (not committed): CSV conversion vs a plain
// TSV merge of the same gufi_query output.

func benchRows(n int, dir string) []string {
	const pieces = 8
	out := make([]string, 0, pieces)
	for p := 0; p < pieces; p++ {
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("rows.tsv.%d", p)))
		if err != nil {
			panic(err)
		}
		w := bufio.NewWriterSize(f, 1<<20)
		for i := p; i < n; i += pieces {
			name := fmt.Sprintf("/home/greybackup/index/doc/dir%03d/file-%06d.txt", i%997, i)
			if i%23 == 0 {
				name = fmt.Sprintf("/home/greybackup/index/papers, code and data/dir%03d/file-%06d \"quoted\".txt", i%997, i)
			}
			fmt.Fprintf(w, "%s\t%d\t2026-11-18 20:22:%02d\n", name, 1000+i*37, i%60)
		}
		if err := w.Flush(); err != nil {
			panic(err)
		}
		f.Close()
		out = append(out, f.Name())
	}
	return out
}

func mergeText(dir, name string, srcs []string) (int64, error) {
	dst := filepath.Join(dir, name)
	f, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	for _, src := range srcs {
		in, err := os.Open(src)
		if err != nil {
			f.Close()
			return 0, err
		}
		if _, err := io.Copy(w, bufio.NewReaderSize(in, 1<<20)); err != nil {
			in.Close()
			f.Close()
			return 0, err
		}
		in.Close()
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	st, err := os.Stat(dst)
	if err != nil {
		return 0, err
	}
	os.Remove(dst)
	return st.Size(), nil
}

func BenchmarkCSVConversion(b *testing.B) {
	n := 200000
	src := b.TempDir()
	pieces := benchRows(n, src)
	out := b.TempDir()
	cols := []string{"path", "size", "modified"}
	b.ReportAllocs()
	b.ResetTimer()
	var bytes int64
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		files := benchRows(n, src)
		b.StartTimer()
		written, rows, err := writeCSV(out, "q.csv", files, cols)
		if err != nil {
			b.Fatal(err)
		}
		if rows != int64(n) {
			b.Fatalf("%d rows", rows)
		}
		for _, f := range written {
			st, _ := os.Stat(f)
			bytes = st.Size()
			os.Remove(f)
		}
	}
	b.ReportMetric(float64(bytes)/1e6, "out-MB")
	b.ReportMetric(float64(len(pieces)), "src-pieces")
}

func BenchmarkTSVMerge(b *testing.B) {
	n := 200000
	src := b.TempDir()
	benchRows(n, src)
	out := b.TempDir()
	b.ReportAllocs()
	b.ResetTimer()
	var bytes int64
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		files := benchRows(n, src)
		b.StartTimer()
		size, err := mergeText(out, "q.tsv", files)
		if err != nil {
			b.Fatal(err)
		}
		bytes = size
	}
	b.ReportMetric(float64(bytes)/1e6, "out-MB")
}

// One pass of each, for peak memory under /usr/bin/time -v.
func TestFormatMeasureOnce(t *testing.T) {
	if os.Getenv("FORMAT_MEASURE") == "" {
		t.Skip("set FORMAT_MEASURE=1")
	}
	n := 200000
	src := t.TempDir()
	benchRows(n, src)
	out := t.TempDir()
	switch os.Getenv("FORMAT_MEASURE") {
	case "csv":
		files := benchRows(n, src)
		written, rows, err := writeCSV(out, "q.csv", files, []string{"path", "size", "modified"})
		if err != nil || rows != int64(n) {
			t.Fatalf("%v %d", err, rows)
		}
		st, _ := os.Stat(written[0])
		t.Logf("CSV rows=%d bytes=%d", rows, st.Size())
	case "tsv":
		files := benchRows(n, src)
		size, err := mergeText(out, "q.tsv", files)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("TSV rows=%d bytes=%d", n, size)
	default:
		t.Skip("set FORMAT_MEASURE=csv or tsv")
	}
}
