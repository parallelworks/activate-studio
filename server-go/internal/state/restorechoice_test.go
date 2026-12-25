package state

import (
	"os"
	"path/filepath"
	"testing"
)

// Putting a snapshot back keeps the index's setting as it is now, there or
// not: the index it names is not the snapshot's.
func TestRestoreKeepsTheIndexSetting(t *testing.T) {
	for _, now := range []string{"", `{"on":true,"root":"/b"}`} {
		base := t.TempDir()
		d := Dir{Base: base, Getenv: func(string) string { return "" }}
		choice := filepath.Join(base, "index-access.json")
		os.WriteFile(choice, []byte(`{"on":true,"root":"/a"}`), 0o600)
		os.WriteFile(filepath.Join(base, "settings.json"), []byte("{}\n"), 0o644)
		to := "v2"
		snap, err := d.TakeSnapshot(SnapshotOpts{From: "v1", To: &to, Reason: "update"})
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(choice)
		if now != "" {
			os.WriteFile(choice, []byte(now), 0o600)
		}
		if _, err := d.RestoreSnapshot(snap.ID, "v2"); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(choice)
		if now == "" && err == nil {
			t.Errorf("none now: the snapshot's came back: %s", b)
		}
		if now != "" && string(b) != now {
			t.Errorf("now %s: %s %v", now, b, err)
		}
	}
}
