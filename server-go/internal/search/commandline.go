package search

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

// commandLineMax is the most characters a program here can be started
// with, its name and arguments together: CreateProcess's limit on Windows,
// which starts gufi_query with its statements as arguments. 0 where there
// is no such limit for a walk (Linux and macOS take megabytes).
var commandLineMax = func() int {
	if runtime.GOOS == "windows" {
		return 32767
	}
	return 0
}()

// windowsLineLen is the length of the command line Go on Windows gives
// CreateProcess for argv: each argument quoted as syscall.EscapeArg quotes
// it, joined by spaces.
func windowsLineLen(argv []string) int {
	n := 0
	for i, a := range argv {
		if i > 0 {
			n++
		}
		n += len(escapeWindowsArg(a))
	}
	return n
}

func escapeWindowsArg(s string) string {
	if s == "" {
		return `""`
	}
	slash, space := strings.ContainsAny(s, `"\`), strings.ContainsAny(s, " \t")
	if !slash && !space {
		return s
	}
	if !slash {
		return `"` + s + `"`
	}
	var b strings.Builder
	if space {
		b.WriteByte('"')
	}
	n := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			n++
		case '"':
			b.WriteString(strings.Repeat(`\`, n+1))
			n = 0
		default:
			n = 0
		}
		b.WriteByte(s[i])
	}
	if space {
		b.WriteString(strings.Repeat(`\`, n) + `"`)
	}
	return b.String()
}

// errLineTooLong is a walk here that cannot be started: its command line
// is longer than this system takes, with its query vectors read from a
// file or with that file not made. why says which.
type errLineTooLong struct{ why string }

func (e *errLineTooLong) Error() string { return e.why }

// walkValuesDir is the folder, in the Studio's temporary place, that a
// walk too long for its command line reads its query vectors from: one for each
// data folder, so a sweep at start never reaches another Studio's.
func walkValuesDir(indexBase string) string {
	h := sha256.Sum256([]byte(indexBase))
	return filepath.Join(os.TempDir(), "studio-walk-"+hex.EncodeToString(h[:])[:12])
}

// walkValuesPrefix starts the name of each walk's file.
const walkValuesPrefix = "q-"

// SweepWalkValues removes the files a walk too long for its command line
// left in walkValuesDir when the server stopped before the walk ended.
// Only those files are removed, and only from a folder of its own.
func SweepWalkValues(indexBase string) {
	dir := walkValuesDir(indexBase)
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range ents {
		if strings.HasPrefix(ent.Name(), walkValuesPrefix) && !ent.IsDir() {
			os.Remove(filepath.Join(dir, ent.Name()))
		}
	}
}

// walkValuesDirFor is walkValuesDir; tests point it elsewhere.
var walkValuesDirFor = walkValuesDir

// argMax is the longest argument gufi_query here is sure to receive
// whole: a Windows program passes a program built under Cygwin, as GUFI
// is there, each argument only up to about 8 KB, so a longer one is cut
// (a 9,740 character -I was; 6,675 came through). 0 where there is no such
// limit.
var argMax = func() int {
	if runtime.GOOS == "windows" {
		return 8000
	}
	return 0
}()

// overLine says whether gufi_query started with argv here is over either
// limit: the whole command line or one argument.
func (e *Engine) overLine(argv []string) bool {
	if commandLineMax > 0 && windowsLineLen(append([]string{filepath.Join(e.GufiBin, gufi.ToolQuery)}, argv...)) > commandLineMax {
		return true
	}
	if argMax > 0 {
		for _, a := range argv {
			if len(escapeWindowsArg(a)) > argMax {
				return true
			}
		}
	}
	return false
}

// vectorsFromFile is argv, gufi_query's arguments, with the query vectors
// its -I writes read from a file made for this walk alone in
// walkValuesDir: readable by the Studio's account only (on Windows, the
// account's own temporary folder). done removes the file once the walk
// has ended. The vectors are made from what a person asked, so the file
// is never kept, listed or logged. ok is false where the walk has no
// vector to move.
func (e *Engine) vectorsFromFile(argv []string) (out []string, done func(), ok bool, err error) {
	if _, _, _, ok := gufi.VectorsFromFile(argv, ""); !ok {
		return argv, func() {}, false, nil
	}
	path, done, err := e.walkValuesFile()
	if err != nil {
		return nil, nil, true, err
	}
	out, qv, qm, _ := gufi.VectorsFromFile(argv, sqlPlace(path))
	if err := writeVectorsDB(path, qv, qm); err != nil {
		done()
		return nil, nil, true, err
	}
	return out, done, true, nil
}

// walkValuesFile is an empty file for one walk's values in walkValuesDir,
// readable by the Studio's account only; done removes it.
func (e *Engine) walkValuesFile() (path string, done func(), err error) {
	dir := walkValuesDirFor(e.IndexBase)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", nil, err
	}
	if st, err := os.Lstat(dir); err != nil {
		return "", nil, err
	} else if !st.IsDir() || !stagingOwnerOnly(st) {
		return "", nil, fmt.Errorf("%s is not a folder only this account can enter", dir)
	}
	f, err := os.CreateTemp(dir, walkValuesPrefix+"*.db")
	if err != nil {
		return "", nil, err
	}
	path = f.Name()
	f.Close()
	var once sync.Once
	return path, func() { once.Do(func() { os.Remove(path) }) }, nil
}

// sqlPlace is path as -I names it in ATTACH '...': GUFI built under Cygwin
// takes C:/... as it takes C:\..., and a quote is written twice in the SQL.
func sqlPlace(path string) string {
	return strings.ReplaceAll(filepath.ToSlash(path), "'", "''")
}

// writeVectorsDB writes the walk's vectors file at path: tables qv
// (pat, qe) and qm (k, qe), as -I copies them.
func writeVectorsDB(path string, qv, qm []gufi.VectorRow) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=OFF; CREATE TABLE qv (pat TEXT, qe BLOB); CREATE TABLE qm (k TEXT, qe BLOB)"); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, t := range []struct {
		stmt string
		rows []gufi.VectorRow
	}{{"INSERT INTO qv VALUES (?, ?)", qv}, {"INSERT INTO qm VALUES (?, ?)", qm}} {
		for _, r := range t.rows {
			if _, err := tx.Exec(t.stmt, r.Key, r.Vec); err != nil {
				tx.Rollback()
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return db.Close()
}

// fitLine is argv for gufi_query here, made to fit this system's limits:
// as it is where it fits or there is no limit, else with its query
// vectors read from a file (vectorsFromFile), whose done must be called
// when the walk ends. A walk without vectors runs as it is. One with
// vectors that still does not fit, or whose file cannot be made, is
// errLineTooLong.
func (e *Engine) fitLine(argv []string) ([]string, func(), error) {
	if !e.overLine(argv) {
		return argv, func() {}, nil
	}
	out, done, ok, err := e.vectorsFromFile(argv)
	if err != nil {
		return nil, nil, &errLineTooLong{"the file its query vectors are read from could not be written: " + err.Error()}
	}
	if !ok {
		return argv, func() {}, nil
	}
	if e.overLine(out) {
		done()
		return nil, nil, &errLineTooLong{"it is too long for this computer to start gufi_query with, even with its query vectors read from a file"}
	}
	return out, done, nil
}

// meaningSink keeps why a walk here ran without its search by meaning.
type meaningSink struct {
	mu  sync.Mutex
	why string
}

type meaningSinkKey struct{}

func withMeaningSink(ctx context.Context) (context.Context, *meaningSink) {
	s := &meaningSink{}
	return context.WithValue(ctx, meaningSinkKey{}, s), s
}

func noteMeaningLeftOut(ctx context.Context, why string) {
	if s, ok := ctx.Value(meaningSinkKey{}).(*meaningSink); ok {
		s.mu.Lock()
		s.why = why
		s.mu.Unlock()
	}
}

// reason is what the library's omission says, "" when nothing was left out.
func (s *meaningSink) reason() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.why == "" {
		return ""
	}
	return "searched by names and words only; meaning was left out, as " + s.why
}
