package gufi

import (
	"reflect"
	"testing"
)

// The folders gufi_query says it did not read are read from its own lines
// about folders; a warning, or the SQL it prints with an error, is none of
// them whatever it says.
func TestUnreadOf(t *testing.T) {
	said := `Error: Could not open directory "/ix/src/shut": Permission denied (13)
Error: Could not open directory "/ix/src/shut": Permission denied (13)
Cannot attach database "/ix/src/b/db.db" as "tree": file is not a database
Error: database disk image is malformed: /ix/src/c/d/db.db: "SELECT 1;"
Warning: Could not copy external database data "x" using "y": no such table
Error: no such column: a: /ix/src/db.db: "SELECT a FROM entries WHERE name = 'Permission denied'
/ix/src/e: Permission denied
"
Cannot attach database "/ix/src/ext.db" as "extdb": file is not a database
`
	u := UnreadOf(said, true)
	if want := (Unread{Denied: []string{"/ix/src/shut"}, Damaged: []string{"/ix/src/b", "/ix/src/c/d"}, Cut: true}); !reflect.DeepEqual(u, want) {
		t.Errorf("%+v, want %+v", u, want)
	}
	if got := OtherLines("Error: Could not open directory \"/ix/src/shut\": Permission denied (13)\nWarning: x\n"); got != "Warning: x" {
		t.Errorf("other lines: %q", got)
	}
	if !UnreadOf("", false).None() || !UnreadOf("Warning: x", false).None() {
		t.Error("a warning names a folder")
	}
	if got := Under("~/ix/src", []string{"/home/me/ix/src", "/home/me/ix/src/a/b", "/else/a"}); !reflect.DeepEqual(got, []string{"", "a/b"}) {
		t.Errorf("under a root in ~: %q", got)
	}
	if got := Under("/ix/src", []string{"/ix/src2/a", "/ix/src/a/"}); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("under a root: %q", got)
	}
}
