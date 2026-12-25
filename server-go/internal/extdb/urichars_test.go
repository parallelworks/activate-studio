package extdb

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Folder names with the characters a file: URI gives a meaning (% ? #) are
// converted and searched like any other: the "?" once cut the path short and
// left "c%d/..." to be read as the query, "invalid URL escape".
func TestConvertTreeURICharacters(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{
		"a#b?c%d/heron.txt": "the heron colony nests by the river",
		"100%/kestrel.txt":  "the kestrel survey at the edge",
		"top.txt":           "quarterly zebrafinch figures",
	}
	src, tree := studioTree(t, bin, files, nil, map[string]int{"a#b?c%d/heron.txt": 3})
	lib := filepath.Join(t.TempDir(), "lib#1?x%y", ".extdb")
	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, GufiBin: bin, Vectors: true})
	if err != nil {
		t.Fatalf("%v (%+v)", err, rep)
	}
	if rep.Files != 3 || rep.Vectors != 1 || rep.Error != "" || rep.Left != 0 {
		t.Fatalf("report %+v", rep)
	}
	for _, dir := range []string{"a#b?c%d", "100%"} {
		if _, err := os.Stat(filepath.Join(tree, dir, "ext_ur.db")); err != nil {
			t.Errorf("no shard in %s: %v", dir, err)
		}
		if got := tablesOf(t, filepath.Join(tree, dir, "db.db")); len(got) != 0 {
			t.Errorf("%s/db.db keeps %v", dir, got)
		}
	}
	lim := searchLimits()
	for word, name := range map[string]string{"heron": "heron.txt", "kestrel": "kestrel.txt", "zebrafinch": "top.txt"} {
		if got := walk(t, bin, tree, word, lim, nil, "fts"); len(got) != 1 || !strings.HasPrefix(got[0], name+":") {
			t.Errorf("words %s: %v", word, got)
		}
	}
}

// The Studio's own writer, spread tree and shards at paths with % ? #.
func TestWritersURICharacters(t *testing.T) {
	top := filepath.Join(t.TempDir(), "a#b?c%d")
	k := Key{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}
	art := filepath.Join(top, ".extdb", "a.db")
	os.MkdirAll(filepath.Dir(art), 0o755)
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Put(File{Key: k, State: StateText, Reader: "text", Chunks: Split("alpha text", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(art); err != nil {
		t.Fatalf("artifact not at its path: %v", err)
	}
	s := Spread{Top: filepath.Join(top, "spread"), Prefix: Prefix, Fsid: "fs1"}
	if _, err := LoadSpread(s, art); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path(101)); err != nil {
		t.Fatalf("spread db not at its path: %v", err)
	}
	ix := filepath.Join(top, "idx", "100%")
	uid, gid := int64(os.Getuid()), int64(os.Getgid())
	fakeDir(t, ix, uid, gid, [][5]int64{{101, 10, uid, gid, 0o600}})
	sh, err := FillShards(s, ix, "fs1")
	if err != nil || sh.Files != 1 {
		t.Fatalf("%+v %v", sh, err)
	}
	if got := texts(t, filepath.Join(ix, "ext_ur.db")); got[101] != "alpha text" {
		t.Errorf("shard texts %v", got)
	}
}
