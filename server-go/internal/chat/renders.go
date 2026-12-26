package chat

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Documents made from a file in the library. A report is written once as
// Markdown and made into a PDF or a Word file from it; an edit to the
// Markdown makes those again, so a correction is a small call and not the
// whole report sent a second time. This is the record of which file each
// document was made from, kept beside the index, with the sum of the
// document as it was made: a document someone has since replaced or
// changed is left alone.

type madeFrom struct {
	Source string `json:"source"`
	Sum    string `json:"sum"`
}

type renderStore struct {
	file string
	mu   sync.Mutex
	recs map[string]madeFrom
	read bool
	// kept: the file's last read. One that cannot be read is read again at
	// the next look, and not written over; what is made meanwhile is kept
	// in memory and joins it once it reads (unread.Kept).
	kept unread.Kept
}

func newRenderStore(indexBase string) *renderStore {
	return &renderStore{file: filepath.Join(indexBase, "made-documents.json")}
}

func sumOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// load reads the record once. The caller holds mu.
func (s *renderStore) load() {
	if !s.read {
		s.read = true
		s.recs = map[string]madeFrom{}
		s.kept.IndexBase, s.kept.File, s.kept.Kind = filepath.Dir(s.file), s.file, rendersKind
		s.take(s.kept.Load())
		return
	}
	// One not read is looked at again; once it reads, what was made
	// meanwhile is written into it.
	if b, ok := s.kept.Again(); ok {
		s.take(b)
		if s.kept.Owed() {
			s.persist()
		}
	}
}

// take takes into memory the records of a file read, for the documents
// memory has none for. A record whose document changed since says nothing
// (its sum differs), so one dropped meanwhile coming back is harmless.
func (s *renderStore) take(b []byte) {
	var recs map[string]madeFrom
	_ = json.Unmarshal(b, &recs)
	// Records of a space by its library's id alone, as earlier versions
	// kept them, say nothing of whose they are. Without one a document is
	// left as it is.
	maps.DeleteFunc(recs, func(out string, r madeFrom) bool {
		return strings.HasPrefix(out, "space:") || strings.HasPrefix(r.Source, "space:")
	})
	for out, r := range recs {
		if _, ok := s.recs[out]; !ok {
			s.recs[out] = r
		}
	}
}

// rendersKind is what made-documents.json holds.
func rendersKind(b []byte) bool {
	var v map[string]madeFrom
	return json.Unmarshal(b, &v) == nil
}

// persist writes the record whole, through a file beside it. The caller
// holds mu.
func (s *renderStore) persist() {
	was, err := s.kept.Before()
	if err != nil {
		return
	}
	s.take(was)
	b, err := json.MarshalIndent(s.recs, "", " ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return
	}
	tmp := s.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.file)
	}
}

// set records that out was made from source, as data.
func (s *renderStore) set(out, source string, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.recs[out] = madeFrom{Source: source, Sum: sumOf(data)}
	s.persist()
}

// drop forgets out: it was written some other way, or is gone.
func (s *renderStore) drop(out string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if _, ok := s.recs[out]; ok {
		delete(s.recs, out)
		s.persist()
	}
}

// get is what out was made from.
func (s *renderStore) get(out string) (madeFrom, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	r, ok := s.recs[out]
	return r, ok
}

// from lists the documents made from source, by name.
func (s *renderStore) from(source string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	var out []string
	for o, r := range s.recs {
		if r.Source == source {
			out = append(out, o)
		}
	}
	sort.Strings(out)
	return out
}
