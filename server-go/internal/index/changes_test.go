package index

import (
	"os"
	"strings"
	"testing"
	"time"
)

// History keeps each change made in the Studio with who made it, and a
// comparison of two snapshots lists those made between them.
func TestHistoryKeepsWhoChangedWhat(t *testing.T) {
	h := &History{dir: t.TempDir()}
	base := time.Unix(1_800_000_000, 0)
	h.RecordChange(base.Add(-time.Second), "ada", "upload", "early.txt", "")
	h.RecordChange(base.Add(2*time.Second), "eve", "delete", "a.zip", "")
	h.RecordChange(base.Add(3*time.Second), "ada", "rename", "x.md", "y.md")
	h.RecordChange(base.Add(20*time.Second), "bob", "edit", "late.md", "")
	got := h.changesBetween(base.Unix(), base.Unix()+10, 500)
	if len(got) != 2 || got[0].Account != "eve" || got[0].Action != "delete" || got[0].Path != "a.zip" || got[1].To != "y.md" {
		t.Fatalf("between: %+v", got)
	}
	if got := h.changesBetween(base.Unix(), base.Unix()+30, 1); len(got) != 1 || got[0].Account != "bob" {
		t.Fatalf("the last one: %+v", got)
	}
	// Grown past its size, the record keeps its newer half.
	for i := 0; i < changesMax/60; i++ {
		h.RecordChange(base.Add(time.Minute), "cy", "edit", strings.Repeat("p", 20), "")
	}
	st, err := os.Stat(h.changesFile())
	if err != nil || st.Size() > changesMax {
		t.Fatalf("not trimmed: %v %v", st.Size(), err)
	}
	if got := h.changesBetween(base.Unix()+30, base.Unix()+100, 500); len(got) != 500 {
		t.Fatalf("after trimming: %d", len(got))
	}
}
