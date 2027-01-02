package posixaccess

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// ownClosed: the main library's index follows its folders' permissions,
// or whether it does is not known (internal/index sets it at each start
// and as the choice is saved).
var ownClosed atomic.Bool

// SetOwnClosed says whether the Studio's own files that name the main
// library's files or hold their text are its account's alone from now on.
func SetOwnClosed(on bool) { ownClosed.Store(on) }

// OwnClosed reports SetOwnClosed's last word.
func OwnClosed() bool { return ownClosed.Load() }

// OwnFile is the mode to make one of the Studio's own files with (true
// in OwnNames): mode, as without the setting; while OwnClosed, the
// owner's part of it alone. A file is made so, never opened first and
// closed after.
func OwnFile(mode fs.FileMode) fs.FileMode {
	if OwnClosed() {
		return mode & 0o700
	}
	return mode
}

// OwnDir is OwnFile for a folder.
func OwnDir(mode fs.FileMode) fs.FileMode { return OwnFile(mode) }

// OwnNames are the names the Studio keeps at the top of INDEX_BASE (and
// of STUDIO_INDEX_DIR and STUDIO_DATA_DIR, where they are set): true for
// those that can name the main library's files or hold their text, which
// with its folders' permissions on, or while that is not known, are the
// Studio account's alone; false for those that hold neither, and for other
// libraries' indexes and people's own folders, which stay as they are.
// INDEX_BASE itself stays as it is. A name the Studio places at the top
// of INDEX_BASE goes on this list (TestEveryNameOnTheList).
var OwnNames = map[string]bool{
	// The main library's sync state, and its seal.
	"sweep-state.json": true, "sweep-state-ctime.json": true, "sweep-state-ino.json": true,
	"index-depth.json": true, "sync-seal.json": true, "sync-next": true, "index-build.json": true,
	// What its index runs and syncs record.
	"denied.json": true, "index-runs.json": true, "history": true, "logs": true,
	"left-out-for-memory.txt": true,
	// Text and names drawn from its files.
	"extract": true, "embed-cache.db": true, "embed-cache.db-wal": true, "embed-cache.db-shm": true,
	"embed-cache.db-journal": true, "extdb": true, "renderings": true, "exports": true,
	"semantic-map": true, "semantic-map.old": true, "semantic-map-vectors.jsonl": true,
	"semantic-map-vectors.jsonl.json": true, "folders": true,
	// What people do with its files.
	"tags-overlay.json": true, "tags-overlay.json.bak": true, "saved-queries.json": true,
	"conversations.json": true, "made-documents.json": true, "held-tool-calls.json": true,
	"label-saves.json": true, "link-log": true, "shares.json": true,
	// The files whose remaining scanned pages people asked for (pagesrest).
	"pages-read.json": true,
	// Where copies into it are made until whole (internal/kb, copywhole.go).
	"copies": true,
	// Files of the Studio's it could not read, moved aside (internal/unread).
	"unread": true,
	// The setting itself.
	"index-access.json": true, "index-access-groups.json": true, "library-links.json": true,
	// What the start's pass need not look in again (internal/index, rollup.go).
	"rollup-seen": true,

	// Other libraries' indexes, and people's own folders: as they are.
	"gufi": false, "libraries": false, "users": false, "remote-previews": false, "uploads": false,
	// Holding no names or text of the library's files.
	".credentials-secret": false, ".soffice": false, ".studio-instance": false, "access.json": false,
	"agents-md": false, "branding": false, "chat-engine.json": false, "chat-write-places.json": false, "self-url": false,
	"delegation": false, "embed-wheels": false, "embed-window.json": false, "embed-endpoint.json": false,
	"extensions": false, "extractors.json": false, "fleet": false, "harness": false,
	"index-on-launch": false, "indexed-root": false, "indexing.json": false, "libraries.json": false,
	"library-caps.json": false, "library-names.json": false, "links.json": false, "memory-limit": false,
	"model-cache": false, "models": false, "no-token-cap.json": false, "pdf-pages": false,
	"pdf-preview": false, "people.json": false, "piko-install.json": false, "pw-cli.json": false, "pwcode": false,
	"computers.json": false, "pwcode-commands.json": false, "pwcode-models.json": false, "remote-direct.json": false,
	"remote-stats.json": false, "remotes": false, "runs.jsonl": false, "semantic-map.json": false,
	"service-credentials.json": false, "settings.json": false, "skip-dirs.txt": false,
	"skip-types.txt": false, "ssh": false, "stash": false, "state-format.json": false,
	"studio-tools-id": false, "studio-tools-machines.json": false, "studio.env": false, "tasks": false,
	"transfers": false, "updates": false, "user-credentials.json": false, "voice-run.json": false,
	"wasm-cache": false, "workflow.schema.json": false, "snapshots": false,
}

// OwnName is the name in OwnNames that name, at the top of INDEX_BASE, is
// or is written beside: itself, or a file written apart before it is put
// in place (name.*, .name.*). "" for none.
func OwnName(name string) string {
	if _, ok := OwnNames[name]; ok {
		return name
	}
	for n := range OwnNames {
		if strings.HasPrefix(name, n+".") || strings.HasPrefix(name, "."+n+".") {
			return n
		}
	}
	return ""
}

// CloseOwn closes what is at the top of each of dirs under a name true in
// OwnNames, or written beside one: a file to 600, a folder to 700, which
// keeps all in it out of other accounts' reach. Nothing else is changed.
func CloseOwn(dirs ...string) error {
	_, err := CloseOwnFrom(dirs...)
	return err
}

// CloseOwnFrom is CloseOwn, and answers each entry it closed with the mode
// it had, for ReopenOwn.
func CloseOwnFrom(dirs ...string) (map[string]fs.FileMode, error) {
	was := map[string]fs.FileMode{}
	var errs []error
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir == "" || seen[filepath.Clean(dir)] {
			continue
		}
		seen[filepath.Clean(dir)] = true
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			if !OwnNames[OwnName(e.Name())] {
				continue
			}
			p := filepath.Join(dir, e.Name())
			st, err := os.Lstat(p)
			if err != nil || st.Mode()&fs.ModeSymlink != 0 {
				continue
			}
			mode := fs.FileMode(0o600)
			if st.IsDir() {
				mode = 0o700
			}
			if st.Mode().Perm()&0o077 != 0 {
				if err := os.Chmod(p, st.Mode().Perm()&mode); err != nil {
					errs = append(errs, err)
				} else {
					was[p] = st.Mode().Perm()
				}
			}
		}
	}
	return was, errors.Join(errs...)
}

// ReopenOwn puts back the modes CloseOwnFrom answered, on the entries it
// left as it made them: where turning the setting on failed, the Studio's
// own files are as main makes them again.
func ReopenOwn(was map[string]fs.FileMode) error {
	var errs []error
	for p, mode := range was {
		st, err := os.Lstat(p)
		if err != nil || st.Mode()&fs.ModeSymlink != 0 {
			continue
		}
		closed := fs.FileMode(0o600)
		if st.IsDir() {
			closed = 0o700
		}
		if st.Mode().Perm() == mode&closed {
			if err := os.Chmod(p, mode); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// OwnEmpty makes file, where it is missing, empty and its owner's alone:
// for a database another process makes, which SQLite then opens as it is,
// giving its journals its mode.
func OwnEmpty(file string) error {
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return f.Close()
}
