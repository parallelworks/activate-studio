package gufi

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Passages are worked out in a folder for the files that may
// still be in the answer (trimNow), and the answer is the one of a walk
// that works them out for every file it finds. 60 files in six folders all
// hold the words; the answer has room for four by words and four by
// meaning.
func TestPassagesAreWorkedOutForFilesThatMayBeInTheAnswer(t *testing.T) {
	bin := gufiBin(t)
	base := t.TempDir()
	src := filepath.Join(base, "kb")
	for d := range 6 {
		dir := filepath.Join(src, fmt.Sprintf("d%d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := range 10 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("log-%d-%d.txt", d, f)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	ix := filepath.Join(base, "ix")
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), src, ix).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	root := filepath.Join(ix, "kb")
	local := NewLocal(bin)
	ctx := context.Background()
	for d := range 6 {
		db := filepath.Join(root, fmt.Sprintf("d%d", d), "db.db")
		res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{"-d", "x", db, "SELECT inode, mtime, name FROM entries WHERE type = 'f' ORDER BY name;"}})
		if err != nil {
			t.Fatal(err)
		}
		sql := []string{
			"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, " +
				"chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, " +
				"video_start_sec UNINDEXED, video_end_sec UNINDEXED, content);",
			"CREATE VIRTUAL TABLE ext_vectors USING vec0(inode INTEGER, mtime INTEGER, +asset_id TEXT, +embedding_id INTEGER, +chunk_id INTEGER, vector_model_name TEXT, " +
				"vector_native_dimensions INTEGER, +chunk_content TEXT, embedding FLOAT32[4096] distance_metric=L2);",
		}
		files := ParseRows(string(res.Stdout), 3)
		if len(files) != 10 {
			t.Fatalf("%s has %d files", db, len(files))
		}
		for n, f := range files {
			// Some hold "kiln" often and "drum" beside it, some once, far apart.
			at := 0
			for c := range 3 {
				text := fmt.Sprintf("Part %d of the log of day %d.", c, n)
				if c == n%3 {
					text += strings.Repeat(" The kiln was hot.", 1+(d*7+n*3)%5)
				}
				if (n+d)%4 == 0 || c != n%3 {
					text += " Each drum was full."
				}
				sql = append(sql,
					fmt.Sprintf("INSERT INTO ext_bm25 VALUES (%s, %s, '', 'u', 'a-%s', %d, %d, %d, 0, 0, NULL, NULL, NULL, %s);", f[0], f[1], f[2], c, at, at+len(text), q(text)),
					fmt.Sprintf("INSERT INTO ext_vectors (inode, mtime, asset_id, embedding_id, chunk_id, vector_model_name, vector_native_dimensions, chunk_content, embedding) VALUES (%s, %s, 'a-%s', %d, %d, 'endpoint-model', 1024, %s, X'%s');", f[0], f[1], f[2], c, c, q(text),
						angleHex(4096, 0.02*float64((d*31+n*17+c*5)%60))))
				at += len(text) + 1
			}
		}
		if res, err := local.Exec(ctx, Command{Tool: ToolSQLite3, Args: []string{filepath.Join(filepath.Dir(db), "ext_all.db")}, Stdin: []byte(strings.Join(sql, "\n") + "\n")}); err != nil || res.Stderr != "" || strings.Contains(string(res.Stdout), "Error") {
			t.Fatalf("writing the external database: %v %s %s", err, res.Stderr, res.Stdout)
		}
	}
	ext := `\.db$`
	vecs := []QueryVector{{Pattern: "endpoint-model", Hex: floatsHex(1024), K: 4}}
	lim := WalkLimits{Names: 4, Paths: 4, Words: 4, WordsPerDir: 8, Vectors: 4, VectorsPerDir: 4, Passages: 3, PassageFiles: 8, External: &ext, CommonOnly: true, DirectEntries: true}
	run := func(stages []string) string {
		t.Helper()
		out, err := local.Exec(ctx, Command{Tool: ToolQuery, Args: append(append([]string{"-n", "1", "-d", Delim, "--no-print-sql-on-err"}, stages...), root)})
		if err != nil || strings.TrimSpace(out.Stderr) != "" {
			t.Fatalf("%v %s", err, out.Stderr)
		}
		return string(out.Stdout)
	}
	for _, query := range []string{"kiln drum", "kiln", "kiln -budget"} {
		stages := OnePassStages(query, lim, []string{root}, vecs, nil)
		every := make([]string, len(stages))
		asked := func(st []string) int {
			st = append([]string(nil), st...)
			for i := range st {
				if i > 0 && st[i-1] == "-G" {
					st[i] = "SELECT count(DISTINCT p) FROM agg WHERE k = 'w';"
				}
			}
			n, err := strconv.Atoi(strings.Trim(withoutGateLines(run(st)), Delim+"\n "))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		for i, s := range stages {
			every[i] = strings.ReplaceAll(s, trimNow, "")
		}
		// A mark ('u') of a file no longer found by words changes nothing
		// (FuseRows counts its words rank), so it is not compared.
		rows := func(out string) []string {
			words := map[string]bool{}
			all := WalkRows(out, []string{root}, []string{root})
			for _, r := range all {
				if r.Kind == KindFTS {
					words[r.Path] = true
				}
			}
			var s []string
			for _, r := range all {
				if r.Kind != KindMeaningUnknown || words[r.Path] {
					s = append(s, fmt.Sprintf("%+v", r))
				}
			}
			return s
		}
		got, want := rows(run(stages)), rows(run(every))
		if len(want) < 30 || strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%q: %d rows, want the %d of a walk that looks at every file\n got %.1500s\nwant %.1500s", query, len(got), len(want), strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		few, all := asked(stages), asked(every)
		if all < 25 || few > all*2/3 {
			t.Errorf("%q: passages of %d files, of %d when none is left out", query, few, all)
		}
		t.Logf("%q: passages of %d files, %d when none is left out", query, few, all)
	}
}
