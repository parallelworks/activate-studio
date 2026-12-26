package conversations

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A write never replaces a chats file whose content the Studio did not
// read: one it cannot read (its mode, another owner, a disk error, a
// folder in its place) or that is not JSON. Before the first write over
// it, it is moved into the folder beside it (unreadDir), under a name of
// its own, the Studio account's alone; where it cannot be moved, nothing
// is written and the chats of the run stay in memory. A file set aside is
// tried again on later loads, by a later start too, and once it reads its
// chats are put with those in memory, by id, written, and the file set
// aside is removed.

// unreadDir is the folder beside conversations.json that the files the
// Studio could not read are moved to. It is in the index folder, closed
// as the chats file is (app/reach.go's stateNames; posixaccess.OwnName
// takes it for the chats file's own), and it is not state an update's
// snapshot takes or a roll back removes (docs/UPDATES.md).
const unreadDir = "conversations.json.unread"

// unreadFile is a chats file the Studio could not read.
type unreadFile struct {
	// path is where it is: the chats file until it is set aside.
	path string
	why  string
	// stamp is its stamp when it was not JSON: it is not read again until
	// it changes. "" for one that could not be read at all.
	stamp string
	// heldBack: it could not be moved aside, which is said once.
	heldBack bool
}

// unreadAt is the unread file at path, or nil. Call with mu.
func (s *Store) unreadAt(path string) *unreadFile {
	for _, u := range s.unread {
		if u.path == path {
			return u
		}
	}
	return nil
}

func (s *Store) log(msg string) {
	if s.hooks.Log != nil {
		s.hooks.Log(msg)
	}
}

// whyUnread is a read's failure in words: the error, or "not JSON".
func whyUnread(readErr, jsonErr error) string {
	if readErr != nil {
		// Without the path, which the log line and the notice name
		// themselves.
		return unread.Why(readErr)
	}
	return "not JSON (" + jsonErr.Error() + ")"
}

// unreadHere keeps that the chats file could not be read, and says so once
// for each reason. Call with mu.
func (s *Store) unreadHere(why, stamp string) {
	u := s.unreadAt(s.file)
	if u == nil {
		u = &unreadFile{path: s.file}
		s.unread = append(s.unread, u)
	}
	if u.why != why {
		s.log("the chats file " + s.file + " could not be read: " + why + ". It is not written over: it is moved to " + filepath.Join(filepath.Dir(s.file), unreadDir) + " before the first write, and read again once it can be")
	}
	u.why, u.stamp = why, stamp
}

// lookAside takes the files an earlier start set aside, once a run, to be
// tried again. Call with mu.
func (s *Store) lookAside() {
	if s.lookedAside {
		return
	}
	s.lookedAside = true
	found, _ := filepath.Glob(filepath.Join(filepath.Dir(s.file), unreadDir, "conversations.json.*"))
	for _, f := range found {
		if !strings.HasSuffix(f, ".tmp") && s.unreadAt(f) == nil {
			s.unread = append(s.unread, &unreadFile{path: f})
		}
	}
}

// readAside tries each file set aside again; one that reads has its chats
// put with those in memory, which are written, and is then removed. Call
// with mu, after the chats file is read.
func (s *Store) readAside() {
	for _, u := range slices.Clone(s.unread) {
		if u.path == s.file {
			continue
		}
		st := stampOf(u.path)
		if st == "" {
			s.log("the chats file set aside at " + u.path + " is gone; its chats were not read")
			s.dropUnread(u)
			continue
		}
		if u.stamp != "" && u.stamp == st {
			continue
		}
		b, err := os.ReadFile(u.path)
		var all []*Conversation
		var jerr error
		if err == nil {
			jerr = json.Unmarshal(b, &all)
		}
		if err != nil || jerr != nil {
			why := whyUnread(err, jerr)
			if u.why != why {
				s.log("the chats file set aside at " + u.path + " still cannot be read: " + why + ". Once it can, its chats are back")
			}
			u.why, u.stamp = why, ""
			if err == nil {
				u.stamp = st
			}
			continue
		}
		s.restoreKept(all)
		chats, msgs := s.takeBack(all)
		w := s.writes
		s.persist()
		if s.writes == w {
			// Not written: kept, and taken again from memory.
			continue
		}
		if c, m := s.missing(all); c+m > 0 {
			// Kept, and not read again until it changes.
			u.why, u.stamp = "not all of it is in the chats file", st
			s.log(fmt.Sprintf("the chats file set aside at %s reads now: %d chats and %d messages of it are back, but %d chats and %d messages of it are not in the chats file, so it is kept", u.path, chats, msgs, c, m))
			continue
		}
		s.dropUnread(u)
		if err := os.Remove(u.path); err != nil {
			s.log("the chats of " + u.path + " are back in the chats file, but it could not be removed: " + err.Error())
			continue
		}
		s.log(fmt.Sprintf("the chats file set aside at %s reads now: %d chats and %d messages of it are back, and it is removed", u.path, chats, msgs))
	}
}

// takeBack puts the chats read with those in memory, by id, and answers
// how many chats and messages it put back. Call with mu.
//
//   - A chat only one side has is kept.
//   - A chat of that id in memory of another owner (on either side none
//     counts as an owner of its own, sign-in on or off) is never put with
//     it: the one read keeps its id, and the one in memory keeps its words
//     under an id of its own.
//   - The same chat begun anew in memory (a page open on it sent on while
//     the file was not read), or the same chat in two files set aside, is
//     put together (together).
//   - The same chat begun at the same time, and not begun anew in this run
//     while a file was not read, is the one in memory, whole: the file went
//     bad while the Studio ran.
func (s *Store) takeBack(read []*Conversation) (chats, messages int) {
	var back []*Conversation
	for _, r := range read {
		if r == nil {
			continue
		}
		m := s.findIn(r.ID)
		switch {
		case m == nil:
		case ownerOf(m) != ownerOf(r):
			was := m.ID
			m.ID = UUID()
			delete(s.anew, was)
			s.log("a chat made while the chats file was not read had the id of another person's chat in it, " + was + ": it is kept as " + m.ID)
		case m.CreatedAt == r.CreatedAt && !s.anew[m.ID]:
			continue
		default:
			messages += together(m, r)
			continue
		}
		back = append(back, r)
		chats++
		messages += len(r.Messages)
	}
	s.all = append(back, s.all...)
	return chats, messages
}

// begunAnew keeps that the chat of id, given by a page, was made while a
// chats file was not read. Call with mu.
func (s *Store) begunAnew(id string) {
	if len(s.unread) == 0 {
		return
	}
	if s.anew == nil {
		s.anew = map[string]bool{}
	}
	s.anew[id] = true
}

// findIn is the chat of id in memory, without a load. Call with mu.
func (s *Store) findIn(id string) *Conversation {
	for _, c := range s.all {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// together puts the chat read, r, into the same chat in memory, m, begun
// at another time: the messages of the one begun first, then the other's
// whose id is not among them, each with its own parent, in the order they
// were written where each has its time; the earlier beginning (the folder
// permissions judge a chat by it, chat/leftout.go) and the later change;
// the title, the links, the engine and the other keys from memory where it
// has them, else from the one read. The number of messages put back.
func together(m, r *Conversation) int {
	first, then := r, m
	if began(m.CreatedAt).Before(began(r.CreatedAt)) {
		first, then = m, r
	}
	had := len(m.Messages)
	msgs := slices.Clone(first.Messages)
	ids := map[string]bool{}
	for _, x := range msgs {
		ids[x.ID] = true
	}
	for _, x := range then.Messages {
		if !ids[x.ID] {
			ids[x.ID] = true
			msgs = append(msgs, x)
		}
	}
	if !slices.ContainsFunc(msgs, func(x Message) bool { return began(x.Timestamp).IsZero() }) {
		slices.SortStableFunc(msgs, func(a, b Message) int { return began(a.Timestamp).Compare(began(b.Timestamp)) })
	}
	m.Messages = msgs
	m.CreatedAt = first.CreatedAt
	if began(r.UpdatedAt).After(began(m.UpdatedAt)) {
		m.UpdatedAt = r.UpdatedAt
	}
	if m.Title == nil {
		m.Title = r.Title
	}
	if m.ActiveBranchID == nil {
		m.ActiveBranchID = r.ActiveBranchID
	}
	if m.PWCode == nil {
		m.PWCode = r.PWCode
	}
	if m.Harness == nil {
		m.Harness = r.Harness
	}
	if m.Engine == "" {
		m.Engine = r.Engine
	}
	if m.SessionName == nil {
		m.SessionName = r.SessionName
	}
	if len(m.Extra.order) == 0 {
		m.Extra = r.Extra
	}
	return len(msgs) - had
}

// began is a stored time; zero where it is none.
func began(at string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}
	}
	return t
}

// missing is how many of the chats read, and of their messages, the chats
// in memory do not hold: a file with any is not removed.
func (s *Store) missing(read []*Conversation) (chats, messages int) {
	for _, r := range read {
		if r == nil {
			continue
		}
		m := s.findIn(r.ID)
		if m == nil || ownerOf(m) != ownerOf(r) {
			chats++
			messages += len(r.Messages)
			continue
		}
		for _, x := range r.Messages {
			if !slices.ContainsFunc(m.Messages, func(y Message) bool { return y.ID == x.ID }) {
				messages++
			}
		}
	}
	return chats, messages
}

func (s *Store) dropUnread(u *unreadFile) {
	s.unread = slices.DeleteFunc(s.unread, func(x *unreadFile) bool { return x == u })
}

// setAside moves the chats file, which could not be read, into unreadDir
// under a name no earlier one has, the Studio account's alone. false, and
// said, where it cannot. Call with mu and writeMu.
func (s *Store) setAside(u *unreadFile) bool {
	dir := filepath.Join(filepath.Dir(s.file), unreadDir)
	err := os.Mkdir(dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		if st, e := os.Lstat(dir); e != nil || !st.IsDir() {
			err = fmt.Errorf("%s is not a folder", dir)
		} else {
			err = nil
			if st.Mode().Perm()&0o077 != 0 {
				err = os.Chmod(dir, 0o700)
			}
		}
	}
	to := ""
	if err == nil {
		at := s.now().UTC().Format("2006-01-02T15-04-05.000Z")
		to = filepath.Join(dir, "conversations.json."+at)
		for n := 1; ; n++ {
			if _, e := os.Lstat(to); errors.Is(e, fs.ErrNotExist) {
				break
			}
			to = filepath.Join(dir, fmt.Sprintf("conversations.json.%s-%d", at, n))
		}
		err = os.Rename(s.file, to)
	}
	if err != nil {
		if !u.heldBack {
			s.log("the chats file " + s.file + " could not be read (" + u.why + ") and could not be moved aside: " + err.Error() + ". Nothing is written over it: the chats of this run are kept in memory only, and are lost at a restart until it can be read or moved")
		}
		u.heldBack = true
		s.tell()
		return false
	}
	// The owner's part as it was (a file made unreadable stays so until a
	// person puts it right), none for others.
	if st, e := os.Lstat(to); e == nil {
		if mode := st.Mode().Perm(); mode&0o077 != 0 {
			os.Chmod(to, mode&0o700)
		}
	}
	u.path, u.heldBack = to, false
	s.tell()
	s.log("the chats file " + s.file + " could not be read (" + u.why + "): it is kept as " + to + ", and the chats are written to a new file. Once it can be read, its chats are back")
	return true
}

// keptNotRead is the kept file's entries of chats not in memory, while a
// chats file is not read: they are its chats' and stay. Call with mu and
// writeMu.
func (s *Store) keptNotRead(kept map[string]keptEndpoint) {
	if len(s.unread) == 0 {
		return
	}
	var was map[string]keptEndpoint
	if json.Unmarshal(s.keptWritten, &was) != nil {
		return
	}
	in := map[string]bool{}
	for _, c := range s.all {
		in[c.ID] = true
	}
	for id, e := range was {
		if !in[id] {
			kept[id] = e
		}
	}
}

// chatsTitle is the notice's line for a chats file not read.
const chatsTitle = "The chats from before could not be read"

// chatsOthers is the notice for the people who do not administer the
// Studio: one sentence, without the path.
const chatsOthers = "Chats from before could not be read; they come back by themselves once an administrator puts it right."

// tell puts the chats files not read on the Notices page, for
// administrators with the file, why and what to do, and for the others in
// one sentence (unread.Show); none once all are read. Call with mu.
func (s *Store) tell() {
	if len(s.unread) == 0 && !s.shown {
		return
	}
	var list []unread.Held
	for _, u := range s.unread {
		// One that reads, kept since not all of it is in memory or in the
		// chats file, and one not tried yet, are not shown as not read.
		if u.why == "" || strings.HasPrefix(u.why, "not all of it") {
			continue
		}
		list = append(list, unread.Held{File: s.file, At: u.path, Why: u.why, Title: chatsTitle, Admin: s.heldText(u), Others: chatsOthers, Again: s.lookAgain})
	}
	unread.Show(s.file, list)
	s.shown = len(list) > 0
}

// heldText is the administrators' notice of u: the file, why, where it is
// kept, and what to do.
func (s *Store) heldText(u *unreadFile) string {
	name := filepath.Base(s.file)
	fix := "Make it readable by the Studio's account"
	if strings.HasPrefix(u.why, "not JSON") {
		fix = "Repair it as JSON"
	}
	switch {
	case u.heldBack:
		return name + " in the Studio's data folder could not be read (" + u.why + ") and could not be moved aside, so the chats begun since are kept only until the Studio stops. " + fix + ", and its chats come back by themselves."
	case u.path == s.file:
		return name + " in the Studio's data folder could not be read (" + u.why + "). It is not written over: before the next chat is saved it is moved into " + unreadDir + " beside it. " + fix + ", and its chats come back by themselves."
	}
	kept := unreadDir + "/" + filepath.Base(u.path)
	return name + " in the Studio's data folder could not be read (" + u.why + "). It is kept as " + kept + " in the same folder, and new chats are saved as usual. " + fix + " there, and its chats come back by themselves."
}

// lookAgain reads the chats files not read again, for the Notices page
// (unread.Recheck).
func (s *Store) lookAgain() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
}

// AllRead says whether every chats file the Studio has is read: none is
// shown as not read (tell), so a chat not in memory is not there.
func (s *Store) AllRead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for _, u := range s.unread {
		if u.why != "" && !strings.HasPrefix(u.why, "not all of it") {
			return false
		}
	}
	return true
}

// InMemoryOnly says whether the chats written now are kept only until the
// Studio stops: the chats file could not be read and could not be moved
// aside, so nothing is written over it (setAside).
func (s *Store) InMemoryOnly() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.unreadAt(s.file)
	return u != nil && u.heldBack
}
