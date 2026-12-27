package chat

import (
	"maps"
	"strings"
	"testing"
)

// A copy or move between libraries that one Read only library stops is
// refused naming that library: for a copy, the one it would write in (a
// copy out of a Read only library is allowed); for a move, whichever side
// stops it, or both. Nothing changes anywhere.
func TestAReadOnlyRefusalNamesTheLibraryThatStopsIt(t *testing.T) {
	b := newROBed(t)
	rwTop, ro2Top := tree(t, b.rw), tree(t, b.ro2)
	calls := []struct{ name, tool, args, says, not string }{
		{"copy from one Read only library into another", "copy_kb_files", `{"paths":["ext-ro/sub/b.md"],"dest":"old-ro/set001"}`, "old-ro is read only here.", "ext-ro is read only"},
		{"copy from a Read only library by name into another", "copy_kb_files", `{"library":"ext-ro","paths":["sub/b.md"],"dest":"old-ro/set001"}`, "old-ro is read only here.", "ext-ro is read only"},
		{"copy from a Read only library into a Read and write one", "copy_kb_files", `{"paths":["ext-ro/sub/b.md"],"dest":"ext-rw/set001"}`, "use transfer_files", "read only"},
		{"copy from a Read and write library into a Read only one", "copy_kb_files", `{"paths":["ext-rw/c.md"],"dest":"old-ro/set001"}`, "old-ro is read only here.", "transfer_files"},
		{"move from a Read only library into a Read and write one", "move_kb_files", `{"paths":["ext-ro/sub/b.md"],"dest":"ext-rw/set001"}`, "ext-ro is read only here.", "ext-rw"},
		{"move from a Read and write library into a Read only one", "move_kb_files", `{"paths":["ext-rw/c.md"],"dest":"old-ro/set001"}`, "old-ro is read only here.", "ext-rw is"},
		{"move from one Read only library into another", "move_kb_files", `{"paths":["ext-ro/sub/b.md"],"dest":"old-ro/set001"}`, "old-ro is read only here.", ""},
	}
	for _, c := range calls {
		out := b.call(t, c.tool, c.args)
		if !strings.Contains(out.Result, c.says) || c.not != "" && strings.Contains(out.Result, c.not) {
			t.Errorf("%s: %+v", c.name, out)
		}
		if c.name == "move from one Read only library into another" && !strings.Contains(out.Result, "ext-ro is read only here.") {
			t.Errorf("%s names one of the two: %+v", c.name, out)
		}
		b.unchanged(t, c.name)
		if !maps.Equal(tree(t, b.rw), rwTop) || !maps.Equal(tree(t, b.ro2), ro2Top) {
			t.Errorf("%s: a library changed", c.name)
		}
	}
}
