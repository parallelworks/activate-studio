package chat

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// folderTexts is the files one call reads, by the folder of an index they
// are in: the first of a folder whose text is asked for asks for all of
// them, with one query (search.IndexedTexts), and the others wait for it.
// What decides whether a file is read at all comes before add.
type folderTexts map[indexFolder]*folderText

type indexFolder struct{ root, dir string }

type folderText struct {
	names []string
	once  sync.Once
	texts map[string]search.IndexedText
}

func (f folderTexts) add(lib libraries.Library, rel string) {
	parts := pathParts(rel)
	if len(parts) == 0 || contains(parts, "..") {
		return
	}
	last := len(parts) - 1
	k := indexFolder{lib.IndexRoot, strings.Join(parts[:last], "/")}
	if f[k] == nil {
		f[k] = &folderText{}
	}
	if !slices.Contains(f[k].names, parts[last]) {
		f[k].names = append(f[k].names, parts[last])
	}
}

type folderTextsKey struct{}

// in is c, whose indexedText reads f's files together.
func (f folderTexts) in(c context.Context) context.Context {
	return context.WithValue(c, folderTextsKey{}, f)
}

// indexedText is search.IndexedTextState, with the other files of the
// folder that c reads (folderTexts).
func (m *Module) indexedText(c context.Context, root, dir, name string) search.IndexedText {
	f, _ := c.Value(folderTextsKey{}).(folderTexts)
	if t := f[indexFolder{root, dir}]; t != nil && len(t.names) > 1 && slices.Contains(t.names, name) {
		t.once.Do(func() { t.texts = m.Corpus.Search.IndexedTexts(c, root, dir, t.names) })
		return t.texts[name]
	}
	return m.Corpus.Search.IndexedTextState(c, root, dir, name)
}
