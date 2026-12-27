// Package appstore says where a write on this computer would reach an
// app's own store: on a Mac, ~/Library, where Mail, Messages, Outlook and
// the rest keep their data in files they alone may change. A library over
// such a folder is read only, and in a library that holds one (the home
// folder), a write there is refused, as is a rename, move or delete of a
// folder that holds one.
//
// ~/Library/CloudStorage (Google Drive, OneDrive, Dropbox and others) and
// ~/Library/Mobile Documents (iCloud Drive) are folders people keep their
// own files in, so they are written as any other; only their own roots,
// each account's folder, are not renamed, moved or deleted.
//
// Paths are compared as the file system has them: links followed (a Mac's
// /var is /private/var), and on a Mac or Windows without regard to case.
package appstore

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// GOOS and Home are the platform and the account's home folder; the tests
// set them.
var (
	GOOS = runtime.GOOS
	Home = func() string { h, _ := os.UserHomeDir(); return h }
)

// The reasons: in a store, holding one, and a cloud drive's own folder.
const storeWhy = "This is in ~/Library, where Mail, Messages, Outlook and other apps keep their own data, so Studio does not change it."

const holdsWhy = "This folder holds ~/Library, where Mail, Messages, Outlook and other apps keep their own data, so Studio does not rename, move or delete it."

const rootWhy = "This is a folder a cloud drive keeps in step, so Studio does not rename, move or delete it. Change what is in it instead."

type rules struct {
	lib  string // ~/Library, its real path
	open []string
	fold bool
}

func current() (rules, bool) {
	if GOOS != "darwin" {
		return rules{}, false
	}
	h := Home()
	if h == "" {
		return rules{}, false
	}
	lib := Real(filepath.Join(h, "Library"))
	return rules{lib: lib, open: []string{filepath.Join(lib, "CloudStorage"), filepath.Join(lib, "Mobile Documents")}, fold: true}, true
}

// Real is p with every link in the part of it that exists followed, and
// the rest as it is.
func Real(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for q := p; ; {
		if r, err := filepath.EvalSymlinks(q); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(q)
		if parent == q {
			return p
		}
		rest = filepath.Join(filepath.Base(q), rest)
		q = parent
	}
}

func (r rules) under(p, dir string) bool {
	if r.fold {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	sep := string(filepath.Separator)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, sep)+sep)
}

func (r rules) inStore(real string) bool {
	if !r.under(real, r.lib) {
		return false
	}
	for _, o := range r.open {
		if r.under(real, o) {
			return false
		}
	}
	return true
}

// Store is why a write at p, or a library over the folder p, is refused:
// p is in an app's own store. "" where it is not.
func Store(p string) string {
	r, on := current()
	if !on || p == "" {
		return ""
	}
	if r.inStore(Real(p)) {
		return storeWhy
	}
	return ""
}

// Keep is why p may not be renamed, moved or deleted: it is in a store,
// holds one, or is a cloud drive's folder or the root of an account in it.
// "" where none holds.
func Keep(p string) string {
	r, on := current()
	if !on || p == "" {
		return ""
	}
	real := Real(p)
	switch {
	case r.inStore(real):
		return storeWhy
	case r.under(r.lib, real):
		return holdsWhy
	}
	for _, o := range r.open {
		if r.under(real, o) && (r.under(o, real) || r.under(filepath.Dir(real), o) && r.under(o, filepath.Dir(real))) {
			return rootWhy
		}
	}
	return ""
}
