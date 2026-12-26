package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// session is one OIDC sign-in, kept on the server; the browser holds only
// a random session ID, and the store is keyed by its SHA-256.
type session struct {
	User            *User  `json:"user"`
	IDToken         string `json:"idToken"`
	AccessToken     string `json:"accessToken"`
	AccessExpiresAt int64  `json:"accessExpiresAt"` // ms
	RefreshToken    string `json:"refreshToken,omitempty"`
	ExpiresAt       int64  `json:"expiresAt"` // ms
}

// SessionStore holds sign-ins in memory and, with a directory, in an
// AES-256-GCM encrypted file there (oidc-sessions.enc), so a restart keeps
// them. The key is a random 32 bytes in .oidc-session-key beside it, mode
// 0600, made on first use and never logged. Without a directory sessions
// last as long as the process.
type SessionStore struct {
	file, keyFile string

	// Unread is why the session key could not be read, "" where it was:
	// the sessions then last as long as the process.
	Unread string

	mu       sync.Mutex
	sessions map[string]*session
	key      []byte
	now      func() time.Time
}

// NewSessionStore opens the store in dir ("" for memory only) and reads
// the sessions saved there. A key or a sessions file that cannot be read
// is never written over: the store keeps sign-ins in memory only (Unread
// says why). A sessions file that does not open (another key, damage)
// starts the store empty.
func NewSessionStore(dir string) (*SessionStore, error) {
	s := &SessionStore{sessions: map[string]*session{}, now: time.Now}
	if dir == "" {
		return s, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s.file = filepath.Join(dir, "oidc-sessions.enc")
	s.keyFile = filepath.Join(dir, ".oidc-session-key")
	key, err := loadKey(s.keyFile)
	var notKey *keyUnread
	if errors.As(err, &notKey) {
		// A key that cannot be read, or is not one, is never replaced:
		// the sessions last as long as the process, and people sign in
		// again after a restart until it can be read.
		s.Unread = s.keyFile + " could not be read: " + notKey.why + ". It is not replaced; sign-ins last until the Studio restarts"
		held(s.keyFile, notKey.why, "It is not replaced, since the saved sign-ins are sealed with it")
		s.file, s.keyFile = "", ""
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	s.key = key
	b, err := os.ReadFile(s.file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		// Sessions that cannot be read are not written over either: they
		// last as long as the process, as for a key not read. One that
		// reads but does not open with the key (damage, another key)
		// starts the store empty and is written over, since sign-ins are
		// all it held and people sign in again.
		s.Unread = s.file + " could not be read: " + unread.Why(err) + ". It is not written over; sign-ins last until the Studio restarts"
		held(s.file, unread.Why(err), "It is not written over")
		s.file, s.keyFile = "", ""
		return s, nil
	}
	if err == nil {
		if plain, err := open(key, b); err == nil {
			var m map[string]*session
			if json.Unmarshal(plain, &m) == nil && m != nil {
				s.sessions = m
			}
		}
	}
	s.prune()
	return s, nil
}

// held puts a sign-in file the store could not read at the start on the
// Notices page for administrators: the store keeps sign-ins in memory
// until the Studio restarts, so it stays listed until then.
func held(file, why, kept string) {
	name := filepath.Base(file)
	unread.Show(file, []unread.Held{{File: file, Why: why, Title: name + " could not be read",
		Admin: name + " in the Studio's data folder could not be read (" + why + "). " + kept + ": until the Studio restarts with it readable, sign-ins are kept only in memory, so people sign in again after each restart. Make it readable by the Studio's account, or repair it, then restart the Studio."}})
}

// keyUnread is a session key there that could not be read, or is not one.
type keyUnread struct{ why string }

func (e *keyUnread) Error() string { return e.why }

func loadKey(file string) ([]byte, error) {
	b, err := os.ReadFile(file)
	switch {
	case err == nil && len(b) == 32:
		// A key left readable by others is narrowed back to the owner.
		if st, err := os.Stat(file); err == nil && st.Mode().Perm()&0o077 != 0 {
			os.Chmod(file, 0o600)
		}
		return b, nil
	case err == nil && len(b) > 0:
		return nil, &keyUnread{why: fmt.Sprintf("it holds %d bytes, not a key of 32", len(b))}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return nil, &keyUnread{why: unread.Why(err)}
	}
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, key, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, file); err != nil {
		return nil, err
	}
	return key, nil
}

func seal(key, plain []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return append([]byte("v1"), gcm.Seal(nonce, nonce, plain, []byte("oidc-sessions"))...), nil
}

func open(key, b []byte) ([]byte, error) {
	if len(b) < 2 || string(b[:2]) != "v1" {
		return nil, errors.New("not a session file")
	}
	b = b[2:]
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(b) < gcm.NonceSize() {
		return nil, errors.New("short session file")
	}
	return gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], []byte("oidc-sessions"))
}

// saveLocked writes the sessions; s.mu is held.
func (s *SessionStore) saveLocked() {
	if s.file == "" {
		return
	}
	plain, err := json.Marshal(s.sessions)
	if err != nil {
		return
	}
	b, err := seal(s.key, plain)
	if err != nil {
		return
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file, os.Getpid())
	if os.WriteFile(tmp, b, 0o600) == nil {
		if os.Rename(tmp, s.file) != nil {
			os.Remove(tmp)
		}
	}
}

func (s *SessionStore) get(key string) (*session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.sessions[key]
	if !ok {
		return nil, false
	}
	c := *v
	return &c, true
}

func (s *SessionStore) put(key string, v *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := *v
	s.sessions[key] = &c
	s.saveLocked()
}

func (s *SessionStore) remove(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[key]; ok {
		delete(s.sessions, key)
		s.saveLocked()
	}
}

// prune drops sessions past their end.
func (s *SessionStore) prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UnixMilli()
	n := len(s.sessions)
	for k, v := range s.sessions {
		if v == nil || v.ExpiresAt < now {
			delete(s.sessions, k)
		}
	}
	if len(s.sessions) != n {
		s.saveLocked()
	}
}

// Count is how many sessions are held (for tests and diagnostics).
func (s *SessionStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}
