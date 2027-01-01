package gufi

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// largeEntries gives a folder of a GUFI index files whose inodes are
// small, 2^63-1, 2^63 and the two largest unsigned values, written into
// its entries directly (no file system here gives such inodes), each
// with mtime 100. With int64Entries the folder's entries table is made
// again with an INT64 inode, as an earlier GUFI made it, holding each
// inode as an integer (a large one as its signed pattern). It returns the
// files' names, in joinInodes' order.
func largeEntries(t *testing.T, dir string, int64Entries bool) []string {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "db.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if int64Entries {
		var ddl string
		if err := db.QueryRow("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'entries'").Scan(&ddl); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(ddl, "inode TEXT") {
			t.Fatalf("entries: %s", ddl)
		}
		// The views of db.db name entries; the table is made again under
		// its name without rewriting them.
		for _, s := range []string{"PRAGMA legacy_alter_table = ON", "ALTER TABLE entries RENAME TO entries_text",
			strings.Replace(ddl, "inode TEXT", "inode INT64", 1),
			"INSERT INTO entries SELECT * FROM entries_text", "DROP TABLE entries_text"} {
			if _, err := db.Exec(s); err != nil {
				t.Fatalf("%s: %v", s, err)
			}
		}
	}
	var names []string
	for i, n := range joinInodes {
		name := fmt.Sprintf("inode%d.txt", i)
		var ino any = strconv.FormatUint(n, 10)
		if int64Entries {
			ino = int64(n)
		}
		if _, err := db.Exec("INSERT INTO entries (name, type, inode, mode, nlink, uid, gid, size, mtime, atime, ctime) VALUES (?, 'f', ?, 33188, 1, 0, 0, 10, 100, 100, 100)", name, ino); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	var typ string
	db.QueryRow("SELECT typeof(inode) FROM entries WHERE name = 'inode4.txt'").Scan(&typ)
	if want := map[bool]string{true: "integer", false: "text"}[int64Entries]; typ != want {
		t.Fatalf("inode4.txt's inode is %s, want %s", typ, want)
	}
	return names
}

// extShard writes ext_ur.db beside a folder's db.db in GUFI's common
// schema, with each inode's record and chunk: TEXT inodes as the Studio
// writes them now, or INTEGER ones as it wrote them before (an inode
// above 2^63-1 as its signed pattern, as a site that stored the bits
// would have). Each file's chunk says "marker" and its own word.
func extShard(t *testing.T, dir string, text bool) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "ext_ur.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	decl := map[bool]string{true: "TEXT", false: "INTEGER"}[text]
	for _, s := range []string{
		"CREATE TABLE ext_assets (inode " + decl + " NOT NULL, mtime INTEGER NOT NULL, extra_info TEXT, outer_file_uuid TEXT NOT NULL, asset_id TEXT PRIMARY KEY, component_type TEXT NOT NULL, member_path_json TEXT NOT NULL, file_metadata TEXT, indexing_provenance TEXT, mimetype TEXT, asset_route TEXT)",
		"CREATE VIRTUAL TABLE ext_bm25 USING fts5(inode UNINDEXED, mtime UNINDEXED, extra_info UNINDEXED, outer_file_uuid UNINDEXED, asset_id UNINDEXED, chunk_sequence UNINDEXED, start_position UNINDEXED, end_position UNINDEXED, page_start UNINDEXED, page_end UNINDEXED, audio_start_sec UNINDEXED, video_start_sec UNINDEXED, video_end_sec UNINDEXED, content)",
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	for i, n := range joinInodes {
		var ino any = strconv.FormatUint(n, 10)
		if !text {
			ino = int64(n)
		}
		id := fmt.Sprintf("a%d", i)
		if _, err := db.Exec("INSERT INTO ext_assets VALUES (?, 100, 'fs', ?, ?, 'file', '[]', NULL, NULL, 'text/plain', 'text')", ino, id, id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO ext_bm25 (inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, start_position, end_position, content) VALUES (?, 100, 'fs', ?, ?, 0, 0, 20, ?)",
			ino, id, id, fmt.Sprintf("marker word%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	// A record of an older version of the first file: never matched.
	if _, err := db.Exec("INSERT INTO ext_bm25 (inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (?, 99, 'fs', 'old', 'old', 0, 'marker stale')", strconv.FormatUint(joinInodes[0], 10)); err != nil {
		t.Fatal(err)
	}
}

// TestInodeJoinsWithGufiQuery runs the search walk's reading of GUFI's
// common schema, and the Query page's text condition, with the GUFI on
// this host (STUDIO_GUFI_BIN; run it with GUFI main's build too) over an
// index whose entries keep inodes as text or as INT64, beside a shard
// whose inodes are TEXT or INTEGER: every file is found by its own text,
// small inodes and those at and above 2^63 alike, and no other.
func TestInodeJoinsWithGufiQuery(t *testing.T) {
	bin := gufiBin(t)
	local := NewLocal(bin)
	ctx := context.Background()
	for _, int64Entries := range []bool{false, true} {
		for _, text := range []bool{true, false} {
			name := map[bool]string{false: "entries TEXT", true: "entries INT64"}[int64Entries] + "/" + map[bool]string{true: "ext TEXT", false: "ext INTEGER"}[text]
			t.Run(name, func(t *testing.T) {
				root := buildFixture(t, bin, t.TempDir())
				dir := filepath.Join(root, "notes")
				names := largeEntries(t, dir, int64Entries)
				extShard(t, dir, text)
				ext := `^ext_ur\.db$`

				// Search by text: every file by "marker", each by its word.
				lim := WalkLimits{Names: 0, Paths: 0, Words: 60, WordsPerDir: 20, External: &ext}
				run := func(q string) []string {
					t.Helper()
					args := append(append([]string{"-n", "2", "-d", Delim, "--no-print-sql-on-err"}, OnePassStages(q, lim, []string{root}, nil, nil)...), root)
					out, err := local.Exec(ctx, Command{Tool: ToolQuery, Args: args})
					if err != nil {
						t.Fatalf("%v %s", err, out.Stderr)
					}
					var got []string
					for _, r := range WalkRows(string(out.Stdout), []string{root}, []string{root}) {
						if r.Kind == KindFTS && strings.HasPrefix(r.Name, "inode") {
							got = append(got, r.Name)
						}
					}
					sort.Strings(got)
					return got
				}
				if got := run("marker"); strings.Join(got, " ") != strings.Join(names, " ") {
					t.Errorf("marker found %v, want %v", got, names)
				}
				for i, n := range names {
					if got := run(fmt.Sprintf("word%d", i)); len(got) != 1 || got[0] != n {
						t.Errorf("word%d (inode %d) found %v, want %s", i, joinInodes[i], got, n)
					}
				}

				// The Query page's text condition (Builder, ExtText).
				p := &Planner{IndexRoot: root, ExtText: true, External: ext}
				pl, err := p.Builder(BuilderPayload{Source: "files", Filters: []byte(`[{"field":"text","op":"match","value":"marker"}]`), GroupBy: "none", Sort: "name", Dir: "asc", Limit: 50})
				if err != nil {
					t.Fatal(err)
				}
				out, err := local.Exec(ctx, Command{Tool: ToolQuery, Args: append(pl.Args(), root)})
				if err != nil {
					t.Fatalf("%v %s", err, out.Stderr)
				}
				var found []string
				for _, l := range strings.Split(string(out.Stdout), "\n") {
					if i := strings.Index(l, "inode"); i >= 0 {
						found = append(found, strings.SplitN(l[i:], Delim, 2)[0])
					}
				}
				sort.Strings(found)
				if strings.Join(found, " ") != strings.Join(names, " ") {
					t.Errorf("the Query page found %v, want %v\n%s", found, names, out.Stdout)
				}
			})
		}
	}
}
