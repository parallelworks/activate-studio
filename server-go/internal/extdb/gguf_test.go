package extdb

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// tinyGGUF writes a GGUF file with a bert architecture, the metadata given
// (uint32 values), and one f32 tensor of 8 values, the way llama.cpp's
// converter lays one out: header, metadata, tensor infos, padding to 32,
// tensor data. It returns the file and the tensor's bytes.
func tinyGGUF(t *testing.T, meta map[string]uint32) (string, []byte) {
	t.Helper()
	le := binary.LittleEndian
	str := func(b []byte, s string) []byte { return append(le.AppendUint64(b, uint64(len(s))), s...) }
	var b []byte
	b = append(b, "GGUF"...)
	b = le.AppendUint32(b, 3)
	b = le.AppendUint64(b, 1)                   // tensors
	b = le.AppendUint64(b, uint64(2+len(meta))) // metadata pairs
	b = str(b, "general.architecture")
	b = le.AppendUint32(b, 8)
	b = str(b, "bert")
	b = str(b, "general.name")
	b = le.AppendUint32(b, 8)
	b = str(b, "tiny")
	for k, v := range meta {
		b = str(b, k)
		b = le.AppendUint32(b, 4)
		b = le.AppendUint32(b, v)
	}
	b = str(b, "token_embd.weight")
	b = le.AppendUint32(b, 1) // dimensions
	b = le.AppendUint64(b, 8)
	b = le.AppendUint32(b, 0) // f32
	b = le.AppendUint64(b, 0) // offset in the data
	for len(b)%32 != 0 {
		b = append(b, 0)
	}
	var data []byte
	for i := range 8 {
		data = le.AppendUint32(data, math.Float32bits(float32(i)+0.5))
	}
	p := filepath.Join(t.TempDir(), "tiny.gguf")
	if err := os.WriteFile(p, append(b, data...), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, data
}

// sqlite-lembed takes the first token's state from a GGUF that declares
// no pooling, so the embedder loads a copy that declares the pooling asked
// for (mean by default), with the tensor data unchanged.
func TestEmbedderDeclaresItsPooling(t *testing.T) {
	src, data := tinyGGUF(t, map[string]uint32{"bert.context_length": 512})
	if _, declared, err := GGUFPooling(src); err != nil || declared {
		t.Fatalf("source: declared %v, %v", declared, err)
	}
	e := Embedder{GufiSqlite3: "gufi_sqlite3", Model: src, ModelName: DefaultModelName, Dims: 384}
	if err := e.check(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	got, err := e.pooledModel(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got == src {
		t.Fatal("the model that declares no pooling was loaded as it is")
	}
	pooling, declared, err := GGUFPooling(got)
	if err != nil || !declared || pooling != PoolingMean {
		t.Fatalf("copy: pooling %d, declared %v, %v", pooling, declared, err)
	}
	h, err := readGGUFHeader(got)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(got)
	if h.dataOffset%32 != 0 || !bytes.Equal(b[h.dataOffset:], data) {
		t.Errorf("tensor data at %d: %x, want %x", h.dataOffset, b[h.dataOffset:], data)
	}
	if h.arch != "bert" || h.kvs != 4 || h.tensors != 1 {
		t.Errorf("copy header: %+v", h)
	}

	// cls asks for a copy declaring cls.
	e.Pooling = "cls"
	if got, err := e.pooledModel(t.TempDir()); err != nil {
		t.Fatal(err)
	} else if p, _, _ := GGUFPooling(got); p != PoolingCLS {
		t.Errorf("cls copy declares %d", p)
	}

	// A model that declares a pooling is loaded as it is when it is the
	// one asked for, and refused when it is not.
	mean, _ := tinyGGUF(t, map[string]uint32{"bert.pooling_type": PoolingMean})
	e = Embedder{GufiSqlite3: "gufi_sqlite3", Model: mean, ModelName: DefaultModelName, Dims: 384}
	if got, err := e.pooledModel(t.TempDir()); err != nil || got != mean {
		t.Errorf("declared mean: %s %v", got, err)
	}
	e.Pooling = "cls"
	if _, err := e.pooledModel(t.TempDir()); err == nil || !strings.Contains(err.Error(), "not cls") {
		t.Errorf("declared mean, asked cls: %v", err)
	}
	e.Pooling = "max"
	if err := e.check(); err == nil {
		t.Error("pooling max accepted")
	}
	if err := WriteGGUFWithPooling(mean, filepath.Join(t.TempDir(), "x.gguf"), PoolingMean); err == nil {
		t.Error("a second pooling_type was written")
	}
	if _, _, err := GGUFPooling(filepath.Join(dir, "missing.gguf")); err == nil {
		t.Error("a missing file read")
	}
	notGGUF := filepath.Join(t.TempDir(), "n.gguf")
	os.WriteFile(notGGUF, []byte("not a model"), 0o644)
	if _, _, err := GGUFPooling(notGGUF); err == nil {
		t.Error("a file that is not GGUF read")
	}
}

// The vectors index-extract vectors writes for all-MiniLM-L6-v2 agree with
// the Studio's ONNX embedder, which embeds search queries: with the GGUF as
// distributed (no pooling declared) they were the first token's state, at
// a cosine of 0.3 to 0.65 to the ONNX vector of the same text. The ONNX
// model is int8, so they agree to about 0.985, not exactly. Needs
// EMBED_MODEL_DIR (and STUDIO_ORT_LIB where ONNX Runtime is not in its
// default place) besides gufi_sqlite3 with sqlite-lembed and the GGUF.
func TestEmbedArtifactMatchesTheStudiosEmbedder(t *testing.T) {
	bin, model := gufiSqlite3(t)
	dir := os.Getenv("EMBED_MODEL_DIR")
	if dir == "" {
		t.Skip("EMBED_MODEL_DIR not set")
	}
	onnx, err := embed.New(dir, embed.Options{Threads: 1})
	if err != nil {
		t.Skipf("ONNX embedder: %v", err)
	}
	defer onnx.Close()
	texts := map[Key]string{
		{Inode: 1, Mtime: 1, ExtraInfo: "fs1"}: "Quarterly budget report for the platform team.",
		{Inode: 2, Mtime: 1, ExtraInfo: "fs1"}: "Wind tunnel runs with the narwhal rig at 3.5 m/s.",
		{Inode: 3, Mtime: 1, ExtraInfo: "fs1"}: "error: no such table: words",
		{Inode: 4, Mtime: 1, ExtraInfo: "fs1"}: "Meeting notes: onboard new users.",
	}
	art := artifactWith(t, texts)
	e := Embedder{GufiSqlite3: bin, Model: model, ModelName: DefaultModelName, Dims: 384}
	if st, err := e.EmbedArtifact(context.Background(), art); err != nil || st.Chunks != len(texts) {
		t.Fatalf("%+v %v", st, err)
	}
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	rows, err := a.db.Query("SELECT x.inode, v.embedding, json_extract(x.indexing_provenance, '$.semantic.pooling') FROM studio_vectors v JOIN ext_assets x ON x.asset_id = v.asset_id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var inode uint64
		var v []byte
		var pooling string
		if err := rows.Scan(&inode, &v, &pooling); err != nil {
			t.Fatal(err)
		}
		text := texts[Key{Inode: inode, Mtime: 1, ExtraInfo: "fs1"}]
		want, err := onnx.Embed([]string{text})
		if err != nil {
			t.Fatal(err)
		}
		g, o := embed.Floats(v), embed.Floats(want[0])
		var dot float64
		for k := range o {
			dot += float64(g[k]) * float64(o[k])
		}
		t.Logf("%.4f %q", dot, text)
		if dot < 0.98 {
			t.Errorf("cosine %.4f to the ONNX vector of %q", dot, text)
		}
		if pooling != "mean" {
			t.Errorf("provenance pooling %q", pooling)
		}
		n++
	}
	if n != len(texts) {
		t.Errorf("%d vectors", n)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(art), ".pooled-model-*")); len(left) > 0 {
		t.Errorf("pooled copy left: %v", left)
	}
}
