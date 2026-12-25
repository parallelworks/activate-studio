package kb

import (
	"net/http"
	"sort"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// LabelMap is a library's labels by path, folders and files apart, as one
// reading of its index gave them. While the shared library follows its
// folders' permissions, a person's map is read from the index as them
// (PersonLabelsOf), and their counts, their hits' labels and the folders a
// label condition takes come from it alone, never from what the Studio
// keeps: their account hands over only what it read itself.
type LabelMap = tagMaps

// PersonLabelsOf is the shared library's labels as the person in r reads
// them (lib is their reading of it), from the index as them; set by the
// search engine's owner.
var PersonLabelsOf func(r *http.Request, lib Library) (*LabelMap, error)

// NewLabelMap is the map of dirs' and files' labels, by path in the
// library ("" for its top folder).
func NewLabelMap(dirs, files map[string][]string) *LabelMap {
	m := &tagMaps{dirs: dirs, files: files, at: time.Now()}
	if m.dirs == nil {
		m.dirs = map[string][]string{}
	}
	if m.files == nil {
		m.files = map[string][]string{}
	}
	for p := range m.dirs {
		m.dirOrd = append(m.dirOrd, p)
	}
	for p := range m.files {
		m.fileOrd = append(m.fileOrd, p)
	}
	sort.Strings(m.dirOrd)
	sort.Strings(m.fileOrd)
	return m
}

// Dirs is m's labelled folders, by path.
func (m *tagMaps) Dirs() []gufi.LabelEntry {
	out := make([]gufi.LabelEntry, 0, len(m.dirOrd))
	for _, p := range m.dirOrd {
		out = append(out, gufi.LabelEntry{Rel: p, Tags: m.dirs[p]})
	}
	return out
}

// Files is m's labelled files, by path.
func (m *tagMaps) Files() []gufi.LabelEntry {
	out := make([]gufi.LabelEntry, 0, len(m.fileOrd))
	for _, p := range m.fileOrd {
		out = append(out, gufi.LabelEntry{Rel: p, Tags: m.files[p]})
	}
	return out
}

// LabelsOfValue is the labels a label attribute's value holds.
func LabelsOfValue(v string) []string { return splitTags(v) }

// Empty is whether m holds no label.
func (m *tagMaps) Empty() bool { return len(m.dirs) == 0 && len(m.files) == 0 }

// AnnotateHitsFrom is AnnotateHits with the labels of m: each hit's own
// and its folders'. A path m does not hold has none, whoever named it.
func AnnotateHitsFrom[T any](m *LabelMap, hits []T, path func(T) string, with func(T, []string) T, filter []string) []T {
	paths := make([]string, len(hits))
	for i, h := range hits {
		paths[i] = path(h)
	}
	return keepLabeled(hits, labelsOf(paths, m.file, m.dir), with, filter)
}
