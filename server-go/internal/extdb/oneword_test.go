package extdb

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// A search of one word gives the files holding it before those found by
// meaning alone. The kiln folder's seven long logs hold "kiln" past the
// passages whose meaning the index holds, far by meaning; a short note
// holds it and is near; twelve short notes and a note on the furnace,
// nearest of all, do not hold it. A folder gives the meaning side its
// ten nearest passages, so before, those notes took the ten ranks by
// meaning and came between the logs. Now the eight files with the word
// come first, and the notes found by meaning follow them, the furnace
// note first. "the kiln" is the same search. In both formats, here and
// over ssh, with one passage and with five.
func TestASearchOfOneWordGivesTheFilesHoldingItFirst(t *testing.T) {
	bin := convertBin(t)
	furnace := "Furnace lining: the hot face bricks of the furnace crack when it is fired too fast; let it cool slowly."
	fs := append(kilnFiles(), kilnFile{"furnace-note.md", furnace, []string{furnace}, 2})
	for _, c := range kilnEngines(t, bin, fs) {
		t.Run(c.name, func(t *testing.T) {
			for _, q := range []string{"kiln", "the kiln"} {
				for _, passages := range []int{1, 5} {
					got := namesOf(c.e.SearchScope(context.Background(), c.libs, q, 10, search.ScopeOpts{Semantic: true, Passages: passages, DeadlineMs: -1}))
					if len(got) != 10 {
						t.Errorf("%q passages %d: %v", q, passages, got)
						continue
					}
					for _, n := range got[:8] {
						if !strings.HasPrefix(n, "long-") && n != "kiln-note.md" {
							t.Errorf("%q passages %d: %s among the files with the word: %v", q, passages, n, got)
						}
					}
					if got[8] != "furnace-note.md" || !strings.HasPrefix(got[9], "short-") {
						t.Errorf("%q passages %d: the files found by meaning are not next: %v", q, passages, got)
					}
				}
			}
		})
	}
}

// In GUFI's common tables ext_bm25 has a row for each chunk of a file. A
// folder gave its ten best rows by words: three long logs that hold the
// word in every paragraph filled them, so the nine short notes holding it
// once were not found by words at all. Now the ten best are ten files.
func TestGUFIsTablesGiveAFoldersBestFilesByWords(t *testing.T) {
	bin := convertBin(t)
	var fs []kilnFile
	for _, n := range []string{"amber", "basil", "cedar"} {
		var ps []string
		for i := 1; i <= 20; i++ {
			ps = append(ps, "The kiln was fired again. "+kilnParagraph(n, i))
		}
		text := strings.Join(ps, "\n\n")
		fs = append(fs, kilnFile{"long-" + n + ".md", text, []string{text[:1000]}, 80})
	}
	for i := 1; i <= 9; i++ {
		text := fmt.Sprintf("Note %d. ", i) + kilnParagraph("note", i) + " The kiln shed was locked at dusk."
		fs = append(fs, kilnFile{fmt.Sprintf("note-%d.md", i), text, []string{text}, 40})
	}
	_, tree := kilnTree(t, bin, fs, true)
	files := map[string]bool{}
	for _, r := range walk(t, bin, tree, "kiln", searchLimits(), nil, "fts") {
		files[r[:strings.Index(r, ":")]] = true
	}
	if len(files) != 10 {
		t.Errorf("files found by words: %d, %v", len(files), files)
	}
}
