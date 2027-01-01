package notices

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Limits of what is kept of one person.
const (
	keepDismissed = 90 * 24 * time.Hour
	maxDismissed  = 1000
)

// seenReply is the last reply of a chat its person has seen.
type seenReply struct {
	ID string `json:"id"`
	At string `json:"at"`
}

// record is what is kept of one person. Baseline is when their notices
// began: a reply or an ended session from before it is not news.
type record struct {
	Baseline  string               `json:"baseline"`
	Seen      map[string]seenReply `json:"seen,omitempty"`
	Dismissed map[string]string    `json:"dismissed,omitempty"`
	// First is when an item with no time of its own was first listed.
	First map[string]string `json:"first,omitempty"`
	// Looked is when the person last had each chat in front, as the page
	// says it (look): a reply kept from a session's history after its turn
	// ended is news only where it came after that.
	Looked map[string]string `json:"looked,omitempty"`

	changed bool
	// fault: the file was there but not JSON (unread.Read), so it is
	// kept aside before the next write a person's change makes.
	fault error
}

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// unread: c has a reply its person has not seen. A reply kept from its
// session's history after its turn ended (Recovered), which may be an old
// one the person saw in piko's own view, is news only where they looked at
// the chat before it came, and not since.
func (r *record) unread(c chat.ChatState) bool {
	if c.Reply.ID == "" || !after(c.Reply.At, r.Baseline) {
		return false
	}
	if c.Reply.Recovered {
		if at := r.Looked[c.ID]; at == "" || !after(c.Reply.At, at) {
			return false
		}
	}
	s, ok := r.Seen[c.ID]
	return !ok || (s.ID != c.Reply.ID && after(c.Reply.At, s.At))
}

// see records that the last reply of c was seen.
func (r *record) see(c chat.ChatState) {
	if c.Reply.ID == "" || r.Seen[c.ID].ID == c.Reply.ID {
		return
	}
	if r.Seen == nil {
		r.Seen = map[string]seenReply{}
	}
	r.Seen[c.ID] = seenReply{c.Reply.ID, c.Reply.At}
	r.changed = true
}

// lookAgain is how soon a look at a chat is noted again: the page says
// the chat in front with each of its reads.
const lookAgain = time.Minute

// look notes that the person had chat id in front at now.
func (r *record) look(id string, now time.Time) {
	if at := parse(r.Looked[id]); !at.IsZero() && now.Sub(at) < lookAgain && !at.After(now) {
		return
	}
	if r.Looked == nil {
		r.Looked = map[string]string{}
	}
	r.Looked[id], r.changed = iso(now), true
}

// keepLooked forgets the looks at chats no longer listed (listed, the
// person's chats now; none read keeps them all).
func (r *record) keepLooked(chats []chat.ChatState) {
	if len(chats) == 0 {
		return
	}
	listed := map[string]bool{}
	for _, c := range chats {
		listed[c.ID] = true
	}
	for id := range r.Looked {
		if !listed[id] {
			delete(r.Looked, id)
			r.changed = true
		}
	}
}

func (r *record) dismiss(id string, now time.Time) {
	if r.Dismissed == nil {
		r.Dismissed = map[string]string{}
	}
	r.Dismissed[id] = iso(now)
	r.changed = true
	for k, at := range r.Dismissed {
		// A share is there until it is taken back, so it stays dismissed.
		if now.Sub(parse(at)) > keepDismissed && !strings.HasPrefix(k, "share:") {
			delete(r.Dismissed, k)
		}
	}
	for len(r.Dismissed) > maxDismissed {
		oldest := ""
		for k, at := range r.Dismissed {
			if oldest == "" || at < r.Dismissed[oldest] {
				oldest = k
			}
		}
		delete(r.Dismissed, oldest)
	}
}

func (r *record) first(id string, now time.Time) string {
	if at := r.First[id]; at != "" {
		return at
	}
	if r.First == nil {
		r.First = map[string]string{}
	}
	r.First[id] = iso(now)
	r.changed = true
	return r.First[id]
}

// keepUnread forgets the dismissal of a file not read once it is no longer
// listed (listed, the ones listed now): put right and gone bad again, it
// is told again. The other dismissals keep their rule (dismiss).
func (r *record) keepUnread(listed map[string]bool) {
	for k := range r.Dismissed {
		if strings.HasPrefix(k, "unread:") && !listed[k] {
			delete(r.Dismissed, k)
			r.changed = true
		}
	}
}

// keepFirst forgets the times of the items no longer listed.
func (r *record) keepFirst(listed map[string]bool) {
	for id := range r.First {
		if !listed[id] {
			delete(r.First, id)
			r.changed = true
		}
	}
}

// store keeps each person's record in its own file, read once.
type store struct {
	dir string
	mu  sync.Mutex
	rec map[string]*record
}

func (s *store) file(owner string) string {
	h := sha256.Sum256([]byte(owner))
	return filepath.Join(s.dir, hex.EncodeToString(h[:12])+".json")
}

// with runs fn on owner's record, and writes it when fn changed it. The
// first call for a person sets their baseline. dismiss: a dismissal, the
// one change a person asks for; seen marks come with the page's reads.
//
// A record there that cannot be read, or is not JSON, is not written over
// and not moved by a read or a seen: one begun in memory stands for it,
// and the file is read again at each call. Once it reads, it takes the
// place of the one in memory, with what was seen meanwhile put into it.
// A dismissal is refused while the file cannot be read; one not JSON is
// kept aside (unread.MakeWay) before a dismissal is written.
func (s *store) with(owner string, now time.Time, dismiss bool, fn func(r *record)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rec == nil {
		s.rec = map[string]*record{}
	}
	file := s.file(owner)
	r := s.rec[owner]
	if r == nil || r.fault != nil {
		b, err := unread.Read(filepath.Dir(s.dir), file, false, isRecord)
		switch {
		case err == nil:
			read := &record{}
			if b != nil {
				_ = json.Unmarshal(b, read)
			}
			if r != nil {
				read.takeSeen(r)
			}
			r = read
		case r == nil:
			r = &record{fault: err}
		default:
			r.fault = err
		}
		s.rec[owner] = r
	}
	if dismiss && unread.Refuses(r.fault) {
		return r.fault
	}
	if parse(r.Baseline).IsZero() {
		r.Baseline, r.changed = iso(now), true
	}
	fn(r)
	if !r.changed || (r.fault != nil && !dismiss) {
		return nil
	}
	if err := unread.MakeWay(filepath.Dir(s.dir), file, isRecord, r.fault); err != nil {
		return err
	}
	r.fault = nil
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, ".notices-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), s.file(owner))
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	r.changed = false
	return nil
}

// takeSeen puts into r what was seen in mem, a record begun in memory
// while the file did not read, and the first times it listed.
func (r *record) takeSeen(mem *record) {
	for id, seen := range mem.Seen {
		if r.Seen == nil {
			r.Seen = map[string]seenReply{}
		}
		if r.Seen[id] != seen {
			r.Seen[id], r.changed = seen, true
		}
	}
	for id, at := range mem.Looked {
		if at > r.Looked[id] {
			if r.Looked == nil {
				r.Looked = map[string]string{}
			}
			r.Looked[id], r.changed = at, true
		}
	}
	for id, at := range mem.First {
		if _, ok := r.First[id]; !ok {
			if r.First == nil {
				r.First = map[string]string{}
			}
			r.First[id], r.changed = at, true
		}
	}
}

// isRecord is whether b is a person's record.
func isRecord(b []byte) bool {
	var r record
	return json.Unmarshal(b, &r) == nil
}
