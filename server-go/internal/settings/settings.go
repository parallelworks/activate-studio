// Package settings reads INDEX_BASE/settings.json as server/src/settings.ts
// does, so the Go server and the Node server behind it see the same
// settings: the file is read again whenever its size, modification time or
// inode changes (Node does the same since stage 1), a file that does not
// parse leaves the last good read in place, and writes go through a
// temporary file renamed over the old one.
//
// Effective is settings.ts's effectiveSettings: the saved values over the
// environment's defaults, field for field and in the same order, so the
// two serialize alike (golden_test.go compares them).
package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// Store is one settings file.
type Store struct {
	file   string
	env    func(string) string
	lookup func(string) (string, bool)
	// kbRoot is KB_ROOT, for the default library label.
	kbRoot string
	// authEnabled is whether people sign in (config.AuthEnabled).
	authEnabled bool

	mu    sync.Mutex
	stamp string
	saved map[string]json.RawMessage
	// obj is saved with the file's key order.
	obj *jsonobj.Object
	// guard keeps whether the file as it is now was read: nothing is
	// written over one that was not (internal/unread), not JSON included,
	// since a fresh file would open what an administrator closed.
	guard *unread.Guard
	// read: the file was read this run, so a later bad read keeps it.
	read bool
}

// Open is the settings of indexBase. lookup is os.LookupEnv in the server
// (nil), a map in tests.
func Open(indexBase, kbRoot string, authEnabled bool, lookup func(string) (string, bool)) *Store {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	env := func(k string) string { v, _ := lookup(k); return v }
	file := filepath.Join(indexBase, "settings.json")
	s := &Store{file: file, env: env, lookup: lookup, kbRoot: kbRoot, authEnabled: authEnabled}
	s.guard = &unread.Guard{IndexBase: indexBase, File: file, Refuse: true, Href: "#view=settings",
		Title: "The Studio's settings could not be read", Words: s.unreadWords, Again: func() { s.Saved() }}
	return s
}

// unreadWords is the notice of the settings file not read (unread.Guard's
// Words), as it is at the read that failed: called with mu. Where the
// settings were read since the start they stay in use, so nothing is off
// and the others are not told; where not, on a Studio people sign in to
// what an administrator may have turned off is off.
func (s *Store) unreadWords() (then, others string) {
	if s.read {
		return "The settings read before it went bad stay in use, so nothing is turned off; nothing in Settings is saved until it can be read.", ""
	}
	then = "It has not been read since the Studio started, so nothing in Settings is saved"
	if s.authEnabled {
		return then + ", and what an administrator may have turned off is off, until it can be read.",
			"The Studio's settings could not be read, so some features may be off until an administrator puts it right."
	}
	return then + " until it can be read.", ""
}

// SetLog is where the store says that its file could not be read.
func (s *Store) SetLog(log func(string)) { s.guard.Log = log }

// Unread is why the settings file is not read now, "" while it is: an
// administrator is told so in Settings.
func (s *Store) Unread() string {
	s.Saved()
	return s.guard.Why()
}

// Closed: the settings file was never read this run, so on a Studio people
// sign in to what an administrator may have closed is closed
// (closedWhileUnread).
func (s *Store) Closed() bool {
	s.Saved()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed()
}

// closed: the file was never read this run, so the settings are not known.
// Call with mu.
func (s *Store) closed() bool { return !s.read && s.guard.Bad() != nil }

// File is the settings file's path.
func (s *Store) File() string { return s.file }

func stampOf(file string) string {
	st, err := os.Stat(file)
	if err != nil {
		return "none"
	}
	return fmt.Sprintf("%d:%d:%d", st.Size(), st.ModTime().UnixNano(), inode(st))
}

// Saved is the file's contents as saved, each value as written. The map
// is the store's own: callers must not change it.
func (s *Store) Saved() map[string]json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	stamp := stampOf(s.file)
	// One not read is read again each time: a mode put right does not
	// change the stamp.
	if s.saved != nil && stamp == s.stamp && s.guard.Bad() == nil {
		return s.saved
	}
	b, err := s.guard.Read()
	if err == nil && b != nil && !s.authEnabled && len(bytes.TrimSpace(b)) == 0 {
		// Empty, as a power cut can leave it: on a Studio of one there is
		// nothing in it to keep, so it counts as none. With sign-in it
		// stays not read, since it may have closed something.
		b = nil
		s.guard.Good()
	}
	if err == nil && b == nil {
		// None: what was read before is gone, so a file put back later
		// that cannot be read has no last good read to keep.
		s.read = false
	}
	var m map[string]json.RawMessage
	var o *jsonobj.Object
	if err == nil && b != nil {
		err = json.Unmarshal(b, &m)
		if err == nil {
			o, err = jsonobj.Parse(b)
		}
		if err == nil && m == nil {
			err = fmt.Errorf("null")
		}
		if err != nil {
			err = s.guard.NotJSON(err)
		} else {
			s.guard.Good()
			s.read = true
		}
	}
	if err != nil {
		// Unreadable, or not JSON: the last good read stays, else nothing.
		if s.saved != nil && s.read {
			return s.saved
		}
		m, o = map[string]json.RawMessage{}, jsonobj.New()
	} else if m == nil {
		// None: a fresh Studio.
		m, o = map[string]json.RawMessage{}, jsonobj.New()
	}
	s.saved, s.obj, s.stamp = m, o, stamp
	return m
}

// SavedObject is the saved settings in the file's key order, a copy the
// caller may change, as Effective reads them: where the file is not read,
// the last good read or none. A change starts from ForChange.
func (s *Store) SavedObject() *jsonobj.Object {
	s.Saved()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.obj == nil {
		return jsonobj.New()
	}
	return s.obj.Clone()
}

// ForChange is the saved settings to make a change from, a copy the caller
// may change and hand to WriteObject, from a good read only: where the
// file is not read now it is the refusal, never an empty object or one
// read before that a change would write over the file.
func (s *Store) ForChange() (*jsonobj.Object, error) {
	s.Saved()
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.guard.Bad(); err != nil {
		return nil, err
	}
	if s.obj == nil {
		return jsonobj.New(), nil
	}
	return s.obj.Clone(), nil
}

// WriteObject writes the settings whole, as writeSettingsFile does:
// JSON.stringify(next, null, 1), to a temporary file renamed over the old.
func (s *Store) WriteObject(next *jsonobj.Object) error {
	// Never over a file the Studio did not read.
	s.Saved()
	if err := s.guard.Bad(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	b, err := next.Indent(" ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.file); err != nil {
		os.Remove(tmp)
		return err
	}
	m := map[string]json.RawMessage{}
	for _, k := range next.Keys() {
		m[k] = next.Get(k)
	}
	s.mu.Lock()
	s.saved, s.obj, s.stamp, s.read = m, next.Clone(), stampOf(s.file), true
	s.mu.Unlock()
	return nil
}

// Update saves patch over the saved settings, keeping the rest and the
// file's key order (settings.ts updateSettings). A nil value removes the
// key, as undefined does in JSON.
func (s *Store) Update(patch map[string]any) error {
	next, err := s.ForChange()
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(patch))
	for k := range patch {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := next.SetValue(k, patch[k]); err != nil {
			return err
		}
	}
	return s.WriteObject(next)
}

// field decodes one saved value into v. A value of another type than the
// field's counts as unset (Node would pass it through as it is).
func field[T any](m map[string]json.RawMessage, k string) *T {
	raw, ok := m[k]
	if !ok || string(raw) == "null" {
		return nil
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	return &v
}

// Number is a JavaScript number: NaN and the infinities serialize as null,
// as JSON.stringify writes them.
type Number float64

func (n Number) MarshalJSON() ([]byte, error) {
	f := float64(n)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return []byte("null"), nil
	}
	return json.Marshal(f)
}

// JSNumber is JavaScript's Number(s) for a string.
func JSNumber(s string) float64 {
	t := strings.TrimSpace(s)
	if t == "" {
		return 0
	}
	switch t {
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(t) > 2 && t[0] == '0' && (t[1] == 'x' || t[1] == 'X' || t[1] == 'o' || t[1] == 'O' || t[1] == 'b' || t[1] == 'B') {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[t[1]]
		if v, err := strconv.ParseUint(t[2:], base, 64); err == nil {
			return float64(v)
		}
		return math.NaN()
	}
	low := strings.ToLower(t)
	if strings.Contains(low, "inf") || strings.Contains(low, "nan") || strings.HasPrefix(low, "0x") || strings.Contains(t, "_") {
		return math.NaN()
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil {
		return math.NaN()
	}
	return v
}

// truthy is JavaScript's truthiness of a number (`x || d`).
func truthy(f float64) bool { return f != 0 && !math.IsNaN(f) }
