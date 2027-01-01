package extdb

import (
	"context"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// Inodes at the edges: small, 2^63-1, 2^63, the two largest unsigned.
var edgeInodes = []uint64{0, 7, 123456789, 9223372036854775807, 9223372036854775808, 18446744073709551614, 18446744073709551615}

// The spread tree db of an inode is the one GUFI's own
// gufi_spread_shard_path.sh names from its unsigned decimal text.
func TestSpreadPathIsGufis(t *testing.T) {
	s := Spread{Top: "/top", Prefix: Prefix, Fsid: "fs1"}
	want := map[uint64]string{
		0:                    "/top/ext/fs1/00/00/00.db",
		7:                    "/top/ext/fs1/07/00/00.db",
		123456789:            "/top/ext/fs1/89/67/45.db",
		9223372036854775807:  "/top/ext/fs1/07/58/77.db",
		9223372036854775808:  "/top/ext/fs1/08/58/77.db",
		18446744073709551615: "/top/ext/fs1/15/16/55.db",
	}
	for n, w := range want {
		if got := s.Path(n); got != w {
			t.Errorf("Path(%d) = %s, want %s", n, got, w)
		}
	}
	script := ""
	for _, dir := range []string{os.Getenv("STUDIO_GUFI_BIN"), os.Getenv("STUDIO_GUFI_SRC") + "/scripts/spread_tree"} {
		if p := filepath.Join(dir, "gufi_spread_shard_path.sh"); dir != "" && executable(p) {
			script = p
		}
	}
	if script == "" {
		t.Skip("no gufi_spread_shard_path.sh (STUDIO_GUFI_BIN or STUDIO_GUFI_SRC)")
	}
	for _, n := range edgeInodes {
		out, err := exec.Command("bash", script, "/top", Prefix, "fs1", "/a/path", InodeArg(n), "100").Output()
		if err != nil {
			t.Fatal(err)
		}
		if got, w := s.Path(n), strings.TrimSpace(string(out)); got != w {
			t.Errorf("inode %d: Path %s, GUFI's script %s", n, got, w)
		}
	}
}

// integerInodes makes a db the Studio wrote what it wrote before inodes
// were text: ext_assets and studio_extract_files with INTEGER inodes, and
// ext_bm25's inodes integers.
func integerInodes(t *testing.T, file string) {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var views []string
	rows, _ := db.Query("SELECT name FROM sqlite_master WHERE type = 'view'")
	for rows.Next() {
		var v string
		rows.Scan(&v)
		views = append(views, v)
	}
	rows.Close()
	var stmts []string
	for _, v := range views {
		stmts = append(stmts, "DROP VIEW "+v)
	}
	stmts = append(stmts, "ALTER TABLE ext_assets RENAME TO a_old",
		strings.Replace(assetsText, "%s (inode TEXT", "ext_assets (inode INTEGER", 1),
		"INSERT INTO ext_assets SELECT * FROM a_old", "DROP TABLE a_old",
		"UPDATE ext_bm25 SET inode = CAST(inode AS INTEGER)")
	var files int
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'studio_extract_files'").Scan(&files)
	if files > 0 {
		stmts = append(stmts, "ALTER TABLE studio_extract_files RENAME TO f_old",
			strings.Replace(filesText, "%s (inode TEXT", "studio_extract_files (inode INTEGER", 1),
			"INSERT INTO studio_extract_files SELECT * FROM f_old", "DROP TABLE f_old")
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func colType(t *testing.T, file, table string) string {
	t.Helper()
	db, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	return inodeType(db, table)
}

// An artifact written with INTEGER inodes (an earlier Studio, or an
// earlier index-extract) moves to text inodes when it is opened to be
// written: every row is kept, as text, states read the same, a file read
// before is not read again, and a file whose inode is above 2^63-1 is put
// exactly. A record whose inode SQLite made floating point is dropped.
func TestArtifactMovesToTextInodes(t *testing.T) {
	small := Key{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}
	art := artifactWith(t, map[Key]string{small: "alpha text", {Inode: 102, Mtime: 20, ExtraInfo: "fs1"}: "beta text"})
	integerInodes(t, art)
	db, _ := sql.Open("sqlite", art)
	// An inode above 2^63-1 put into the INTEGER column: SQLite keeps a
	// floating-point number, which names no file.
	db.Exec("INSERT INTO ext_assets VALUES ('18446744073709551615', 30, 'fs1', 'lost', 'lost', 'file', '[]', NULL, NULL, NULL, 'text')")
	db.Exec("INSERT INTO ext_bm25 (inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1.8446744073709552e19, 30, 'fs1', 'lost', 'lost', 0, 'lost text')")
	db.Close()
	if colType(t, art, "ext_assets") != "INTEGER" {
		t.Fatal("not INTEGER")
	}

	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range []string{"ext_assets", "studio_extract_files"} {
		if got := inodeType(a.db, tb); got != "TEXT" {
			t.Errorf("%s.inode is %s", tb, got)
		}
	}
	var assets, ntext, chunks, lost int
	a.db.QueryRow("SELECT count(*), count(*) FILTER (WHERE typeof(inode) = 'text') FROM ext_assets").Scan(&assets, &ntext)
	a.db.QueryRow("SELECT count(*), count(*) FILTER (WHERE asset_id = 'lost') FROM ext_bm25").Scan(&chunks, &lost)
	if assets != 2 || ntext != 2 || lost != 0 || chunks != 2 {
		t.Errorf("assets %d (%d text), chunks %d (%d of the lost file)", assets, ntext, chunks, lost)
	}
	var views int
	a.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'view'").Scan(&views)
	if views != 4 {
		t.Errorf("%d views, want the schema's 4", views)
	}
	st, err := a.States()
	if err != nil || st[small] != StateText || len(st) != 2 {
		t.Errorf("states %v %v", st, err)
	}
	big := Key{Inode: 18446744073709551615, Mtime: 30, ExtraInfo: "fs1"}
	if err := a.Put(File{Key: big, State: StateText, Reader: "text", Chunks: Split("samba share text", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	if st, _ := a.States(); st[big] != StateText || len(st) != 3 {
		t.Errorf("states after the large inode: %v", st)
	}
	var ino string
	a.db.QueryRow("SELECT inode FROM ext_bm25 WHERE asset_id = ?", big.FileUUID()).Scan(&ino)
	if ino != "18446744073709551615" {
		t.Errorf("the large inode's chunk keeps %q", ino)
	}
	a.Close()

	// A spread tree db written with INTEGER inodes moves too when it is
	// written, and its shards hold every file.
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	old := artifactWith(t, map[Key]string{small: "alpha text"})
	if _, err := LoadSpread(s, old); err != nil {
		t.Fatal(err)
	}
	integerInodes(t, s.Path(101))
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	for _, n := range []uint64{101, 18446744073709551615} {
		if got := colType(t, s.Path(n), "ext_assets"); got != "TEXT" {
			t.Errorf("spread db of %d: inode %s", n, got)
		}
	}
	ix := t.TempDir()
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o600}, {102, 20, uid, gid, 0o600}})
	execIn(t, ix, "INSERT INTO entries VALUES ('smb.txt', 'f', '18446744073709551615', 384, 0, 0, 30, 10)")
	execIn(t, ix, fmt.Sprintf("UPDATE entries SET uid = %d, gid = %d WHERE name = 'smb.txt'", uid, gid))
	sh, err := FillShards(s, ix, "fs1")
	if err != nil || sh.Files != 3 {
		t.Fatalf("%+v %v", sh, err)
	}
	if got := texts(t, filepath.Join(ix, "ext_ur.db")); len(got) != 3 {
		t.Errorf("shard texts %v", got)
	}
}

// A db of the Studio's earlier format (LegacyPrefix) written with INTEGER
// inodes, its ext_bm25_v joining with CAST(... AS INT64), takes text
// inodes and the view that joins them, and the view finds its rows.
func TestLegacyViewMovesToTextInodes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "legacy.db")
	a, err := CreateAs(p, LegacyPrefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Put(File{Key: Key{Inode: 5, Mtime: 1}, State: StateText, Reader: "text", Chunks: Split("legacy words", 100)}); err != nil {
		t.Fatal(err)
	}
	a.Close()
	integerInodes(t, p)
	db, _ := sql.Open("sqlite", p)
	if _, err := db.Exec("CREATE VIEW ext_bm25_v as select e.inode,e.content,bm25(ext_bm25) as rank FROM ext_bm25 e JOIN ext_assets a ON e.asset_id=a.asset_id AND cast(e.inode as INT64)=a.inode"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	a, err = CreateAs(p, LegacyPrefix)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var sqlText string
	a.db.QueryRow("SELECT sql FROM sqlite_master WHERE name = 'ext_bm25_v'").Scan(&sqlText)
	if strings.Contains(sqlText, "cast(e.inode as INT64)") || !strings.Contains(sqlText, "printf('%u', a.inode)") {
		t.Errorf("ext_bm25_v: %s", sqlText)
	}
	var n int
	if err := a.db.QueryRow("SELECT count(*) FROM ext_bm25_v WHERE content LIKE '%legacy%'").Scan(&n); err != nil || n != 1 {
		t.Errorf("ext_bm25_v found %d %v", n, err)
	}
}

// A library index with files whose inodes are at and above 2^63 (a Samba
// share on macOS) moves into GUFI's format in place (ConvertTree, as
// studio-remote extdb runs it on another system) with every file: its
// shards hold each inode exactly, as text, with its vectors; the Studio's
// search finds each by its words and by meaning; and GUFI's own
// --external-copy, joining vrpentries.inode == ext.inode as GUFI's tests
// do, reads the text the Studio wrote.
func TestConvertTreeLargeInodes(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{
		"heron.txt": "the heron colony nests by the river",
		"smb.txt":   "quarterly zebrafinch figures on the share",
		"edge.txt":  "the kestrel survey at the edge",
	}
	src, tree := studioTree(t, bin, files, nil, map[string]int{"heron.txt": 3, "smb.txt": 5})
	set := map[string]string{"smb.txt": "18446744073709551615", "edge.txt": "9223372036854775808"}
	for name, ino := range set {
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), filepath.Join(tree, "db.db"),
			"UPDATE entries SET inode = '"+ino+"' WHERE name = '"+name+"'; UPDATE words SET tinode = '"+ino+"' WHERE fname = '"+name+"'; UPDATE gchunks SET tinode = '"+ino+"' WHERE fname = '"+name+"';").CombinedOutput()
		if err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%v %s", err, out)
		}
	}
	lib := filepath.Join(t.TempDir(), ".extdb")
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true})
	if err != nil {
		t.Fatalf("%v (%+v)", err, rep)
	}
	if rep.Files != 3 || rep.Vectors != 1 || rep.Chunks != 2 || rep.Error != "" || rep.Left != 0 {
		t.Fatalf("report %+v", rep)
	}
	if got := tablesOf(t, filepath.Join(tree, "db.db")); len(got) != 0 {
		t.Errorf("db.db keeps %v", got)
	}
	shard := filepath.Join(tree, "ext_ur.db")
	q := func(stmt string) string {
		out, err := exec.Command(filepath.Join(bin, "gufi_sqlite3"), "-d", "|", shard, stmt).CombinedOutput()
		if err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("%s: %v %s", stmt, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := q("SELECT group_concat(inode || ':' || typeof(inode), ' ') FROM (SELECT inode FROM ext_assets ORDER BY inode);"); !strings.Contains(got, "18446744073709551615:text") || !strings.Contains(got, "9223372036854775808:text") {
		t.Errorf("ext_assets inodes %s", got)
	}
	if got := q("SELECT DISTINCT typeof(inode) FROM ext_bm25;"); got != "text" {
		t.Errorf("ext_bm25 inodes are %s", got)
	}
	if got := q("SELECT group_concat(DISTINCT inode) FROM ext_vectors WHERE vector_native_dimensions = 384 AND inode = '18446744073709551615';"); got != "18446744073709551615" {
		t.Errorf("ext_vectors keeps %q for the large inode", got)
	}

	lim := searchLimits()
	for word, name := range map[string]string{"zebrafinch": "smb.txt", "kestrel": "edge.txt", "heron": "heron.txt"} {
		if got := walk(t, bin, tree, word, lim, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], name+":") {
			t.Errorf("words %s: %v", word, got)
		}
	}
	qv := []gufi.QueryVector{{Pattern: "%all-MiniLM-L6-v2", Hex: strings.ToUpper(hex.EncodeToString(vecOf(5)))}}
	if got := walk(t, bin, tree, "nothing-by-name", lim, qv, "vector"); len(got) == 0 || !strings.HasPrefix(got[0], "smb.txt:") {
		t.Errorf("meaning: %v", got)
	}

	// GUFI's own reading: a table of TEXT inodes, joined to vrpentries
	// with ==, as test/regression/external_copy and spread_tree do.
	out, err := exec.Command(filepath.Join(bin, "gufi_query"), "-n", "1", "-d", "|",
		"-I", "CREATE TABLE ext (inode TEXT, data TEXT);",
		"--external-copy", shardsPattern, "INSERT INTO ext SELECT inode, content FROM extdb.ext_bm25;",
		"-E", "SELECT name, data FROM vrpentries JOIN ext ON vrpentries.inode == ext.inode; DELETE FROM ext;", tree).CombinedOutput()
	if err != nil {
		t.Fatalf("gufi_query: %v %s", err, out)
	}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		got = append(got, strings.SplitN(l, "|", 2)[0])
	}
	sort.Strings(got)
	if strings.Join(got, " ") != "edge.txt heron.txt smb.txt" {
		t.Errorf("GUFI's --external-copy read %q", out)
	}
}
