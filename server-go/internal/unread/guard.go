// Guard keeps a store from writing over a file the Studio did not read. A
// store that writes its file whole from what it read would otherwise
// replace a file it could not read (its mode, another owner, a disk error)
// or that is not JSON with an empty one, and lose all that was in it.
//
// The rule: a write never replaces a file whose content the Studio did not
// read, and it is logged.
//   - A read error: the write is refused, with a sentence that names the
//     file for an administrator, and the file is read again at the next try.
//   - Not JSON: the file is moved aside into Dir (Aside) and logged, and the
//     store goes on as with no file. A store whose fresh file would open
//     something, or hide what is open on disk, refuses the write instead
//     (Guard.Refuse).

package unread

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// Dir is the folder at the top of INDEX_BASE that files the Studio could
// not read are moved to, the Studio account's alone (0700, each file in it
// 0600 or narrower). It is on app/reach.go's stateNames and
// posixaccess.OwnNames, and it is not state an update's snapshot takes or
// a roll back removes (internal/state takes only the folders it names).
// The chats keep their own, conversations.json.unread, from before.
const Dir = "unread"

// Refusal is the sentence a write refused because the file was not read
// answers: the file by its name in INDEX_BASE, for an administrator, and
// why.
func Refusal(name, why string) string {
	where := name + " in the Studio's data folder"
	if filepath.IsAbs(name) {
		where = name
	}
	return "Nothing was saved: " + where + " could not be read (" + why + "), so it is not written over. An administrator can make it readable by the Studio's account, or repair it, and it is read again at the next try."
}

// ReadFile is how a Guard reads its file: os.ReadFile, which tests replace
// to fail one read (as one on a network file system can).
var ReadFile = os.ReadFile

// Guard keeps whether a store's file, as it is on disk now, was read.
type Guard struct {
	// IndexBase is where Dir is.
	IndexBase string
	File      string
	// Refuse: a file that is not JSON is not moved aside; writes are
	// refused while it is there, as for one that cannot be read.
	Refuse bool
	Log    func(string)
	// Title, Then and Others are the notice of the file not read on the
	// Notices page (Show): its line ("<name> could not be read" where
	// none), what holds until it is read, for administrators, and the one
	// sentence for the others ("" where only administrators are told).
	// Words, where set, gives Then and Others as they are at the read
	// that failed; it is called from the store's own read, with its lock.
	// Href is where the administrators' notice opens.
	Title, Then, Others, Href string
	Words                     func() (then, others string)
	// Again is the store's own read, for the Notices page to look at the
	// file again while it is held (Recheck); the Guard's Read where nil.
	Again func()

	mu   sync.Mutex
	bad  *apierr.Error
	why  string
	told string
}

func (g *Guard) log(msg string) {
	if g.Log != nil {
		g.Log(msg)
	} else if Log != nil {
		Log(msg)
	}
}

// Read reads the file: nil and no error where there is none, never nil
// for one that is there. Where it
// cannot be read the error is kept, and writes are refused until the store
// reads it and calls Good (after it parses) or NotJSON.
func (g *Guard) Read() ([]byte, error) {
	b, err := ReadFile(g.File)
	if errors.Is(err, fs.ErrNotExist) {
		g.Good()
		return nil, nil
	}
	if err != nil {
		g.unread(Why(err))
		return nil, g.Bad()
	}
	if b == nil {
		// An empty file is there: only one that is not is nil.
		b = []byte{}
	}
	return b, nil
}

// Why is a read's error in words, without the path it names.
func Why(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// NotJSON is what the store does with content Read gave that does not
// parse: the file is moved aside and nil is answered, for the store to go
// on as with no file; with Refuse, or where it cannot be moved, it is kept
// as not read and the refusal is answered.
func (g *Guard) NotJSON(err error) error {
	why := "not JSON (" + err.Error() + ")"
	if !g.Refuse {
		to, aerr := Aside(g.IndexBase, g.File)
		if aerr == nil {
			g.log(g.File + " could not be read: " + why + ". It is kept as " + to + ", and a new one is written")
			g.Good()
			return nil
		}
		why += ", and it could not be moved aside: " + aerr.Error()
	}
	g.unread(why)
	return g.Bad()
}

// Good records the file as read, or as not there.
func (g *Guard) Good() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bad != nil {
		g.log(g.File + " reads again")
		Show(g.File, nil)
	}
	g.bad, g.why, g.told = nil, "", ""
}

// name is the file's name in INDEX_BASE, else its own.
func (g *Guard) name() string {
	if rel, err := filepath.Rel(g.IndexBase, g.File); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return filepath.Base(g.File)
}

// Why is why the file is not read, "" while it is.
func (g *Guard) Why() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.why
}

func (g *Guard) unread(why string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.bad, g.why = apierr.New(http.StatusConflict, "%s", Refusal(g.name(), why)), why
	Show(g.File, []Held{g.held(why)})
	if g.told != why {
		g.told = why
		g.log(g.File + " could not be read: " + why + ". Nothing is written over it until it can be read")
	}
}

// held is the notice of the file not read for why. Call with mu.
func (g *Guard) held(why string) Held {
	title := g.Title
	if title == "" {
		title = g.name() + " could not be read"
	}
	then, others := g.Then, g.Others
	if g.Words != nil {
		then, others = g.Words()
	}
	admin := g.name() + " in the Studio's data folder could not be read (" + why + "). "
	if then != "" {
		admin += then + " "
	}
	admin += "Make it readable by the Studio's account, or repair it; it is read again at the next try."
	again := g.Again
	if again == nil {
		again = func() { g.Read() }
	}
	return Held{File: g.File, Why: why, Title: title, Admin: admin, Others: others, Href: g.Href, Again: again}
}

// Bad is the refusal while the file is not read, else nil.
func (g *Guard) Bad() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.bad == nil {
		return nil
	}
	return g.bad
}

// Aside moves file into Dir under INDEX_BASE, named for where it was and
// when, never over an earlier one, the Studio account's alone, and answers
// where it went.
func Aside(indexBase, file string) (string, error) {
	dir := filepath.Join(indexBase, Dir)
	err := os.Mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		st, e := os.Lstat(dir)
		switch {
		case e != nil:
			return "", e
		case !st.IsDir():
			return "", fmt.Errorf("%s is not a folder", dir)
		}
		err = nil
		if st.Mode().Perm()&0o077 != 0 {
			err = os.Chmod(dir, 0o700)
		}
	}
	if err != nil {
		return "", err
	}
	name := filepath.Base(file)
	if rel, e := filepath.Rel(indexBase, file); e == nil && !strings.HasPrefix(rel, "..") {
		name = strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
	}
	at := time.Now().UTC().Format("2006-01-02T15-04-05.000Z")
	to := filepath.Join(dir, name+"."+at)
	for n := 1; ; n++ {
		if _, e := os.Lstat(to); errors.Is(e, fs.ErrNotExist) {
			break
		}
		to = filepath.Join(dir, fmt.Sprintf("%s.%s-%d", name, at, n))
	}
	if err := os.Rename(file, to); err != nil {
		return "", err
	}
	// The owner's part as it was, none for others.
	if st, e := os.Lstat(to); e == nil {
		if mode := st.Mode().Perm(); mode&0o077 != 0 {
			os.Chmod(to, mode&0o700)
		}
	}
	return to, nil
}

// Log is where Read says what it found, and Guard where its own Log is
// nil: the server's log (internal/app sets it).
var Log func(string)

// told is what Read last said of each file, so each fault is said once.
var told sync.Map

func say(file, why string) {
	if prev, ok := told.Load(file); ok && prev == why {
		return
	}
	told.Store(file, why)
	if Log != nil {
		Log(file + " could not be read: " + why)
	}
}

// Read is file's content for a store that writes the file whole from what
// it read: nil where there is none, or where it is empty (which holds
// nothing to keep) unless the store refuses. It never moves the file: a
// read that only lists answers none (or what the store read before) and
// leaves the file as it is, for a person who may be repairing it.
//   - It cannot be read: the refusal (409), said once in the log; the file
//     is read again at the next try.
//   - kind says it is not what the store writes there (not JSON, say): a
//     NotKind, said once in the log. A change about to write over it calls
//     MakeWay first, which moves it aside, or ForChange does both.
func Read(indexBase, file string, refuse bool, kind func([]byte) bool) ([]byte, error) {
	b, err := ReadFile(file)
	var ue *Error
	if errors.As(Of(file, b, err, kind), &ue) && !ue.Content {
		say(file, ue.Why+". Nothing is written over it until it can be read")
		hold(indexBase, file, ue.Why, "Nothing is written over it until it can be read. Make it readable by the Studio's account; it is read again at the next try.", refuse, kind)
		return nil, refusal(indexBase, file, ue.Why)
	}
	empty := len(bytes.TrimSpace(b)) == 0
	if b == nil || (empty && !refuse) {
		readsAgain(file)
		return nil, nil
	}
	if ue == nil && !empty {
		readsAgain(file)
		return b, nil
	}
	why := "it is empty"
	if ue != nil {
		why = ue.Why
	}
	if refuse {
		say(file, why+". Nothing is written over it until it can be read")
		hold(indexBase, file, why, "Nothing is written over it until it can be read. Repair it; it is read again at the next try.", refuse, kind)
		return nil, refusal(indexBase, file, why)
	}
	say(file, why+". It is left as it is, and kept aside when something is saved")
	hold(indexBase, file, why, "It is left as it is, and counts as empty, until something is saved to it: then it is kept in the "+Dir+" folder of the Studio's data folder and a new one is written. Repair it before then to keep what is in it.", refuse, kind)
	return nil, &NotKind{refusal(indexBase, file, why).(*apierr.Error)}
}

// NotKind is a file Read found that is not what the store writes there.
type NotKind struct{ err *apierr.Error }

func (e *NotKind) Error() string { return e.err.Error() }
func (e *NotKind) Unwrap() error { return e.err }

// Refuses: err from Read refuses a change, as one that cannot be read
// does; a NotKind does not (the change makes way for itself, MakeWay).
func Refuses(err error) bool {
	var nk *NotKind
	return err != nil && !errors.As(err, &nk)
}

// ForChange is Read for a change that writes the file next, under the
// store's lock: a file not of its kind is moved aside (MakeWay) and nil
// answered, for the change to start from none.
func ForChange(indexBase, file string, kind func([]byte) bool) ([]byte, error) {
	b, err := Read(indexBase, file, false, kind)
	var nk *NotKind
	if errors.As(err, &nk) {
		if err = MakeWay(indexBase, file, kind, err); err == nil {
			return nil, nil
		}
	}
	return b, err
}

// MakeWay is what a store whose last read of file found fault does right
// before it writes: the file is looked at once more. Not there, or empty,
// the write goes on (nil). Not of its kind, it is moved aside into Dir,
// said in the log, and the write goes on. Readable now, or still not, the
// refusal: the change was made without what is in it, so it is made again
// at the next try. A nil fault is nil.
func MakeWay(indexBase, file string, kind func([]byte) bool, fault error) error {
	if fault == nil {
		return nil
	}
	b, err := ReadFile(file)
	var ue *Error
	if errors.As(Of(file, b, err, kind), &ue) && !ue.Content {
		return refusal(indexBase, file, ue.Why)
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil
	}
	if ue == nil {
		readsAgain(file)
		return apierr.New(http.StatusConflict, "%s", ReadAgain(name(indexBase, file)))
	}
	to, aerr := Aside(indexBase, file)
	if aerr != nil {
		return refusal(indexBase, file, ue.Why+", and it could not be moved aside: "+aerr.Error())
	}
	told.Delete(file)
	Show(file, nil)
	if Log != nil {
		Log(file + " could not be read: " + ue.Why + ". It is kept as " + to + ", and a new one is written")
	}
	return nil
}

// ReadAgain is the refusal of a change made while the file could not be
// read, once it can: the change was made without what is in it.
func ReadAgain(name string) string {
	return "Nothing was saved: " + name + " reads again, and the change was made without what is in it. It is read again at the next try, so make the change again."
}

func readsAgain(file string) {
	if _, was := told.LoadAndDelete(file); was {
		Show(file, nil)
		if Log != nil {
			Log(file + " reads again")
		}
	}
}

// hold puts file, which Read could not read for why, on the Notices page
// for administrators (Show): its name, why, and then, what holds until it
// reads and what to do. It is looked at again with the same read.
func hold(indexBase, file, why, then string, refuse bool, kind func([]byte) bool) {
	n := name(indexBase, file)
	where := n
	if !filepath.IsAbs(n) {
		where += what(n) + " in the Studio's data folder"
	}
	hash, said := whose(n)
	Show(file, []Held{{File: file, Why: why, Title: titleOf(n), Admin: where + " could not be read (" + why + "). " + then,
		Again: func() { Read(indexBase, file, refuse, kind) }, Others: said, For: hash, rel: n}})
}

// refusal names file in INDEX_BASE where it is there, else by its path.
func refusal(indexBase, file, why string) error {
	return apierr.New(http.StatusConflict, "%s", Refusal(name(indexBase, file), why))
}

// name is file by its name in INDEX_BASE where it is there, else its path.
func name(indexBase, file string) string {
	if rel, err := filepath.Rel(indexBase, file); indexBase != "" && err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return file
}

// Array is whether b is a JSON array (or null), for Read.
func Array(b []byte) bool {
	var v []json.RawMessage
	return json.Unmarshal(b, &v) == nil
}

// Object is whether b is a JSON object (or null), for Read.
func Object(b []byte) bool {
	var v map[string]json.RawMessage
	return json.Unmarshal(b, &v) == nil
}
