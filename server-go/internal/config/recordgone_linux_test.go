package config

import (
	"os"
	"path/filepath"
	"testing"
)

// A record listed in the folder of records and gone by the time it is read,
// as another Studio of the same account removes its own when it turns the
// setting off, is no record: it is not taken for one that cannot be read,
// which would leave whether the setting is on not known.
func TestARecordGoneWhileTheRecordsAreReadIsNone(t *testing.T) {
	dir := t.TempDir()
	kb, base, records := filepath.Join(dir, "kb"), filepath.Join(dir, "ix"), filepath.Join(dir, "records")
	for _, d := range []string{kb, base} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteIndexRecord(records, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err != nil {
		t.Fatal(err)
	}
	// Listed, and not there to be read: a link to nothing stands for the
	// file another Studio removed between the listing and the read.
	if err := os.Symlink(filepath.Join(dir, "removed.json"), filepath.Join(records, "0123456789abcdef.json")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := ReadIndexRecord(records, kb, base); err != nil || !ok {
		t.Errorf("its own record beside one gone: found %v, %v", ok, err)
	}
	if err := RemoveIndexRecord(records, kb, base); err != nil {
		t.Errorf("its own record removed beside one gone: %v", err)
	}
}
