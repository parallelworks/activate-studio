package maps_test

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

func float32Bytes(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

// A library here whose vectors are in its external databases alone (GUFI's
// ext_vectors, no gvec in any db.db): its map is made from what
// gufi_query reads there, every file placed, and a file's nearest files
// come from there too.
func TestLocalMapFromTheVectorsInItsShards(t *testing.T) {
	w := newWorld(t)
	kb := filepath.Join(w.dir, "kb")
	text := map[string]string{}
	for i := 0; i < 4; i++ {
		for _, folder := range []string{"birds", "rocks"} {
			name := fmt.Sprintf("%c%d.md", folder[0], i)
			text[name] = fmt.Sprintf("notes %d on %s", i, folder)
			write(t, filepath.Join(kb, folder, name), text[name])
		}
	}
	w.index(kb, filepath.Join(w.dir, "ix", "gufi"))
	tree := filepath.Join(w.dir, "ix", "gufi", "kb")
	art := filepath.Join(w.dir, "ext-text.db")
	a, err := extdb.Create(art)
	if err != nil {
		t.Fatal(err)
	}
	err = extdb.WalkIndex(tree, func(dir string, files []extdb.IndexEntry) error {
		for i, f := range files {
			axis := 0
			if strings.HasPrefix(f.Name, "r") {
				axis = 10
			}
			v := extdb.Vector{ChunkID: 0, ModelName: extdb.DefaultModelName, Dims: 384, Embedding: float32Bytes(unit384(axis, axis+1, 0.05*float64(i))), Content: text[f.Name]}
			if err := a.Put(extdb.File{Key: extdb.Key{Inode: f.Inode, Mtime: f.Mtime, ExtraInfo: "test"}, Size: f.Size, State: extdb.StateText, Reader: "text",
				Chunks: extdb.Split(text[f.Name], extdb.ChunkChars), Vectors: []extdb.Vector{v}}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil || a.Close() != nil {
		t.Fatalf("artifact: %v", err)
	}
	spread := extdb.Spread{Top: filepath.Join(w.dir, "spread"), Prefix: extdb.Prefix, Fsid: "test"}
	if _, err := extdb.LoadSpreadSince(spread, art, 0); err != nil {
		t.Fatal(err)
	}
	sh, err := extdb.FillShardsWith(spread, tree, "test", extdb.ShardOptions{GufiSqlite3: filepath.Join(w.gufi, "gufi_sqlite3")})
	if err != nil || sh.Files != 8 || sh.Vectors != 2 {
		t.Fatalf("shards: %+v %v", sh, err)
	}
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			if own, _ := extdb.StudioTables(p); len(own) > 0 {
				t.Fatalf("%s holds %v", p, own)
			}
		}
		return nil
	})
	w.m.Reg.SetKnownForTests(tree, libraries.Caps{Index: true, FullText: true, ExtText: true, ExtVectors: true, ExtTextOnly: true, ExtVectorsOnly: true}, true)

	if s, b := w.call("POST", "/api/kb/semantic-map/refresh", nil); s != 200 {
		t.Fatalf("refresh: %d %v", s, b)
	}
	var o map[string]any
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if o = w.get("/api/kb/semantic-map"); o["building"] != true && o["available"] == true {
			break
		}
	}
	if o["available"] != true || o["files"] != float64(8) {
		t.Fatalf("map: %v", o)
	}
	n := w.get("/api/kb/semantic-map/neighbors?file=birds/b0.md&k=3")
	got := []string{}
	for _, x := range n["neighbors"].([]any) {
		p, _ := x.(map[string]any)["p"].(string)
		got = append(got, p)
	}
	if len(got) != 3 {
		t.Fatalf("neighbors: %v", n)
	}
	for _, p := range got {
		if !strings.HasPrefix(p, "birds/") || p == "birds/b0.md" {
			t.Fatalf("neighbors of birds/b0.md: %v", got)
		}
	}
}
