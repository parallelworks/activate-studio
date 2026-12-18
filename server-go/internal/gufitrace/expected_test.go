package gufitrace

import "testing"

// A directory's external database in one schema fails the statements of
// the other: those warnings are expected, for either schema's tables.
func TestSplitStderrExternalSchemas(t *testing.T) {
	text := "Warning: Could not copy external database data \"/ix/a/ext_all.db\" using \"INSERT ...\": no such table: extdb.ext_bm25_by_file\n" +
		"Warning: Could not copy external database data \"/ix/b/old.db\" using \"INSERT ...\": no such table: extdb.ext_bm25\n" +
		"Warning: Could not copy external database data \"/ix/b/old.db\" using \"INSERT ...\": no such table: extdb.ext_vectors\n" +
		"Warning: Could not run \"/ix/c/db.db\" using \"INSERT ...\": no such table: studio_vectors\n" +
		"Warning: Could not copy external database data \"/ix/d/ext_ur.db\" using \"INSERT ...\": no such column: x.k\n" +
		"Warning: Could not copy external database data \"/ix/e/ext_ur.db\" using \"INSERT ...\": Dimension mismatch for query vector for the \"embedding\" column. Expected 1024 dimensions but received 4096.\n" +
		"Error: no such table: ext_bm25_extra\n"
	other, n, _ := SplitStderr(text)
	if n != 6 {
		t.Errorf("want 6 expected lines, got %d", n)
	}
	if other != "Error: no such table: ext_bm25_extra" {
		t.Errorf("want the other line kept, got %q", other)
	}
}
