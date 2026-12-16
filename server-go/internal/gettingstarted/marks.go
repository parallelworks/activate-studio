package gettingstarted

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// Marks keeps, for each person, when they first did what the Studio keeps
// no other record of: putting a file into a library from the browser.
// The file is INDEX_BASE/users/<owner hash>/getting-started.json, 0600,
// beside their libraries.
type Marks struct {
	IndexBase string
	mu        sync.Mutex
	Now       func() time.Time
}

type marks struct {
	AddedFile string `json:"addedFile,omitempty"`
}

func (m *Marks) file(owner string) string {
	return filepath.Join(m.IndexBase, "users", libraries.OwnerHash(owner), "getting-started.json")
}

func (m *Marks) read(owner string) marks {
	var out marks
	if m.IndexBase == "" || owner == "" {
		return out
	}
	if b, err := os.ReadFile(m.file(owner)); err == nil {
		json.Unmarshal(b, &out)
	}
	return out
}

// AddedFile is when owner first added a file, "" for never.
func (m *Marks) AddedFile(owner string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.read(owner).AddedFile
}

// MarkAdded records that owner added a file, the first time only.
func (m *Marks) MarkAdded(owner string) error {
	if m.IndexBase == "" || owner == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.read(owner)
	if cur.AddedFile != "" {
		return nil
	}
	now := time.Now
	if m.Now != nil {
		now = m.Now
	}
	cur.AddedFile = now().UTC().Format(time.RFC3339)
	f := m.file(owner)
	if err := libraries.PrivateDir(filepath.Join(m.IndexBase, "users")); err != nil {
		return err
	}
	if err := libraries.PrivateDir(filepath.Dir(f)); err != nil {
		return err
	}
	// Named as the libraries record names a person's folder.
	if _, err := os.Stat(filepath.Join(filepath.Dir(f), "owner")); err != nil {
		os.WriteFile(filepath.Join(filepath.Dir(f), "owner"), []byte(owner), 0o600)
	}
	b, _ := json.Marshal(cur)
	tmp := f + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, f)
}
