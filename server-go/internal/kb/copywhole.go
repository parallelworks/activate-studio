package kb

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// A copy is made under a name of its own in the folder it goes to
// (staging.Copy, which nothing lists or indexes) and renamed to its name
// once whole, so a copy cut off (the Studio's stop, a full disk) never
// leaves half of it under the name. Where it is made is kept in
// INDEX_BASE/copies until then, and a start removes what one left
// (clearCopies).

// beforeName runs as a whole copy is about to take its name; the tests
// hold a copy there.
var beforeName = func(tmp string) {}

// copying holds the names copies are being made under in this Studio, which
// clearCopies leaves alone.
var copying sync.Map

// takeName gives the whole copy at tmp its name dst, never over something
// made there meanwhile (a copy never replaces): a file is linked to the
// name, which fails where the name is taken; a folder or a link is renamed
// once the name is seen free (a rename onto a folder with anything in it
// fails, but onto a file or an empty folder would replace it).
func (f *Files) takeName(tmp, dst string) error {
	taken := Error(409, "%s was made while it was copied", filepath.Base(dst))
	st, err := os.Lstat(tmp)
	if err != nil {
		return err
	}
	if st.Mode().IsRegular() {
		err = f.change(tmp, func(a string) error {
			return f.change(dst, func(b string) error { return os.Link(a, b) })
		})
		if errors.Is(err, fs.ErrExist) {
			return taken
		}
		if err == nil {
			return f.change(tmp, os.Remove)
		}
		// A disk with no links (FAT, some shares): renamed as a folder is.
	}
	if _, err := os.Lstat(dst); err == nil {
		return taken
	}
	return f.rename(tmp, dst)
}

// copyWhole copies src to dst through a name of its own beside dst.
func (f *Files) copyWhole(src, dst string) error {
	id := make([]byte, 6)
	rand.Read(id)
	name := staging.Copy + hex.EncodeToString(id)
	tmp := filepath.Join(filepath.Dir(dst), name)
	record := ""
	if f.Roots.IndexBase != "" {
		dir := filepath.Join(f.Roots.IndexBase, "copies")
		b, _ := json.Marshal(map[string]string{"path": tmp})
		if os.MkdirAll(dir, 0o700) == nil && os.WriteFile(filepath.Join(dir, name+".json"), b, 0o600) == nil {
			record = filepath.Join(dir, name+".json")
		}
	}
	copying.Store(tmp, true)
	defer copying.Delete(tmp)
	err := copyTree(f.Roots.KBRoot, src, tmp)
	if err == nil {
		beforeName(tmp)
		err = f.takeName(tmp, dst)
	}
	if err != nil {
		reach.Change(f.Roots.KBRoot, tmp, os.RemoveAll)
	}
	if record != "" {
		os.Remove(record)
	}
	return err
}

// clearCopies removes the copies a stop cut off, as INDEX_BASE/copies
// keeps them: only a name of staging.Copy's in the main library.
func (m *Module) clearCopies() {
	dir := filepath.Join(m.Roots.IndexBase, "copies")
	names, _ := os.ReadDir(dir)
	for _, e := range names {
		f := filepath.Join(dir, e.Name())
		var l struct {
			Path string `json:"path"`
		}
		raw, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(raw, &l) != nil || filepath.Base(l.Path)+".json" != e.Name() {
			continue
		}
		rel, err := filepath.Rel(m.Roots.KBRoot, l.Path)
		if _, open := copying.Load(l.Path); open {
			continue
		}
		if err == nil && !strings.HasPrefix(rel, "..") && strings.HasPrefix(filepath.Base(l.Path), staging.Copy) {
			if err := reach.Change(m.Roots.KBRoot, l.Path, os.RemoveAll); err != nil && !os.IsNotExist(err) {
				m.A.Log.Warn("files: a copy a stop cut off could not be removed", "path", rel, "err", err.Error())
				continue
			}
			m.A.Log.Info("files: removed a copy a stop cut off", "path", rel)
		}
		os.Remove(f)
	}
}
