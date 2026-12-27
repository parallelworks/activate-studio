package kb

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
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

// removeName removes the copy's own name once it has its name; the tests
// make it fail.
var removeName = os.Remove

// takeName gives the whole copy at tmp its name dst, never over something
// made there meanwhile (a copy never replaces): a file is linked to the
// name, which fails where the name is taken; a folder or a link is renamed
// once the name is seen free (a rename onto a folder with anything in it
// fails, but onto a file or an empty folder would replace it). left: the
// copy has its name, and its own name could not be removed, which the
// next start does (the record stays).
func (f *Files) takeName(tmp, dst string) (left bool, err error) {
	taken := Error(409, "%s was made while it was copied", filepath.Base(dst))
	st, err := os.Lstat(tmp)
	if err != nil {
		return false, err
	}
	if st.Mode().IsRegular() {
		err = f.change(tmp, func(a string) error {
			return f.change(dst, func(b string) error { return os.Link(a, b) })
		})
		if errors.Is(err, fs.ErrExist) && sameFile(tmp, dst) {
			// Made by this link: NFS can answer "exists" to a link it made,
			// where its first answer was lost.
			err = nil
		}
		if errors.Is(err, fs.ErrExist) {
			return false, taken
		}
		if err == nil {
			// The copy is done: its own name left over is not its failure.
			return f.change(tmp, removeName) != nil, nil
		}
		// A disk with no links (FAT, some shares): renamed as a folder is.
	}
	if _, err := os.Lstat(dst); err == nil {
		return false, taken
	}
	return false, f.renameHere(tmp, dst)
}

// sameFile is whether a and b are one file.
func sameFile(a, b string) bool {
	sa, err := os.Lstat(a)
	if err != nil {
		return false
	}
	sb, err := os.Lstat(b)
	return err == nil && os.SameFile(sa, sb)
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
		// The library's folder too, which a start checks the copy is in.
		b, _ := json.Marshal(map[string]string{"path": tmp, "root": f.Roots.KBRoot})
		if os.MkdirAll(dir, 0o700) == nil && os.WriteFile(filepath.Join(dir, name+".json"), b, 0o600) == nil {
			record = filepath.Join(dir, name+".json")
		}
	}
	copying.Store(tmp, true)
	defer copying.Delete(tmp)
	err := copyTree(f.Roots.KBRoot, src, tmp)
	left := false
	if err == nil {
		beforeName(tmp)
		left, err = f.takeName(tmp, dst)
	}
	if err != nil {
		reach.Change(f.Roots.KBRoot, tmp, os.RemoveAll)
	}
	if left {
		slog.Warn("files: a copy has its name, and the name it was made under could not be removed; the next start removes it",
			"name", filepath.Base(tmp), "copy", filepath.Base(dst))
	} else if record != "" {
		os.Remove(record)
	}
	return asTheCopy(err, tmp, dst)
}

// asTheCopy is err with the name the copy was made under (tmp) written as
// the one it would have had (dst), so that a reason a person reads (a full
// disk, a folder that cannot be written) names their file, never the
// copy's own name.
func asTheCopy(err error, tmp, dst string) error {
	fix := func(p string) string {
		if p == tmp || strings.HasPrefix(p, tmp+string(filepath.Separator)) {
			return dst + strings.TrimPrefix(p, tmp)
		}
		return p
	}
	var pe *fs.PathError
	var le *os.LinkError
	switch {
	case errors.As(err, &pe):
		pe.Path = fix(pe.Path)
	case errors.As(err, &le):
		le.Old, le.New = fix(le.Old), fix(le.New)
	}
	return err
}

// LocalRoots are the folders of the libraries built here, which a copy
// may have been made in (LocalFiles); nil, and none.
var LocalRoots func() []string

// clearCopies removes the copies a stop cut off, as INDEX_BASE/copies
// keeps them: only a name of staging.Copy's, in the main library or in
// the folder of a library built here that its record names.
func (m *Module) clearCopies() {
	dir := filepath.Join(m.Roots.IndexBase, "copies")
	names, _ := os.ReadDir(dir)
	for _, e := range names {
		f := filepath.Join(dir, e.Name())
		var l struct {
			Path string `json:"path"`
			Root string `json:"root"`
		}
		raw, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(raw, &l) != nil || filepath.Base(l.Path)+".json" != e.Name() {
			continue
		}
		root := m.Roots.KBRoot
		if l.Root != "" && filepath.Clean(l.Root) != filepath.Clean(root) {
			known := false
			if LocalRoots != nil {
				for _, r := range LocalRoots() {
					known = known || filepath.Clean(r) == filepath.Clean(l.Root)
				}
			}
			if !known {
				if LocalRoots != nil {
					// A library gone since: its record goes, what it names stays.
					os.Remove(f)
				}
				continue
			}
			root = l.Root
		}
		rel, err := filepath.Rel(root, l.Path)
		if _, open := copying.Load(l.Path); open {
			continue
		}
		if err == nil && !strings.HasPrefix(rel, "..") && strings.HasPrefix(filepath.Base(l.Path), staging.Copy) {
			if err := reach.Change(root, l.Path, os.RemoveAll); err != nil && !os.IsNotExist(err) {
				m.A.Log.Warn("files: a copy a stop cut off could not be removed", "path", rel, "err", err.Error())
				continue
			}
			m.A.Log.Info("files: removed a copy a stop cut off", "path", rel)
		}
		os.Remove(f)
	}
}
