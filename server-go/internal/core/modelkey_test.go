package core

import (
	"bytes"
	"encoding/binary"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// ownersModels answers a library of one id for each owner, as My library is.
type ownersModels struct {
	kb.Resolver
	files map[string][]byte // by owner
}

func (s *ownersModels) Library(r *http.Request, id string) (kb.Library, error) {
	return kb.Library{ID: id, Label: "My library", IndexRoot: "remote:" + r.Header.Get("X-Owner") + ":" + id, Site: "box"}, nil
}
func (s *ownersModels) Download(r *http.Request, _ kb.Library, rel string) (string, []byte, error) {
	b, ok := s.files[r.Header.Get("X-Owner")]
	if !ok {
		return "", nil, apierr.New(404, "no such file")
	}
	return filepath.Base(rel), b, nil
}

func triangle(size float32) []byte {
	var b bytes.Buffer
	b.Write(make([]byte, 80))
	binary.Write(&b, binary.LittleEndian, uint32(1))
	b.Write(make([]byte, 12))
	for _, f := range []float32{0, 0, 0, size, 0, 0, 0, size, 0} {
		binary.Write(&b, binary.LittleEndian, math.Float32bits(f))
	}
	b.Write([]byte{0, 0})
	return b.Bytes()
}

// A 3D model's mesh is kept by library and owner.
func TestModelsAreKeptByLibraryAndOwner(t *testing.T) {
	e := newEnv(t, nil)
	kb.Register(e.mux, e.a)
	old := kb.LibraryResolver
	kb.LibraryResolver = &ownersModels{files: map[string][]byte{"aaaa": triangle(1), "bbbb": triangle(2)}}
	t.Cleanup(func() { kb.Default, kb.LibraryResolver = nil, old })
	for owner, size := range map[string]float32{"aaaa": 1, "bbbb": 2} {
		r := e.do("GET", "/api/kb/model?library=u-space-studio&path=part.stl", nil, "X-Owner", owner)
		if r.status != 200 {
			t.Fatalf("%s: %d %s", owner, r.status, r.raw)
		}
		n := binary.LittleEndian.Uint32(r.raw)
		// The mesh's fourth number is the triangle's size.
		if got := math.Float32frombits(binary.LittleEndian.Uint32(r.raw[4+n+12:])); got != size {
			t.Errorf("%s: a triangle of %v, want %v", owner, got, size)
		}
		if _, err := os.Stat(kb.Roots{IndexBase: e.ix}.ModelCachePath("u-space-studio@"+owner, "part.stl")); err != nil {
			t.Errorf("%s: %v", owner, err)
		}
	}
	// A file of the main library is shown as itself, whatever its folders
	// are called.
	past := time.Now().Add(-time.Hour)
	for _, rel := range []string{"libraries/u-space-studio@bbbb/part.stl", "part.stl"} {
		p := filepath.Join(e.a.Cfg.KBRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, triangle(3), 0o644)
		os.Chtimes(p, past, past)
		r := e.do("GET", "/api/kb/model?path="+rel, nil, "X-Owner", "aaaa")
		n := binary.LittleEndian.Uint32(r.raw)
		if got := math.Float32frombits(binary.LittleEndian.Uint32(r.raw[4+n+12:])); got != 3 {
			t.Errorf("%s: a triangle of %v, want its own", rel, got)
		}
	}
}
