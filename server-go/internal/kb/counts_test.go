package kb

import (
	"reflect"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
)

func TestCorpusFromFoldersMatchesTheWalk(t *testing.T) {
	bin, root := labeledIndex(t)
	tags, runner := labelTags(t, root, gufi.NewLocal(bin))
	m := &Module{Roots: Roots{GufiBin: bin, GufiIndex: root}, Tags: tags}
	walk, err := m.corpusWalk(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if walk.Files != 3 || walk.Dirs != 3 || len(walk.ByExt) != 1 {
		t.Fatalf("the walk counted %+v", walk)
	}
	before := runner.Stats().Runs
	got, err := m.corpusStats(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if n := runner.Stats().Runs - before; n != 0 {
		t.Errorf("%d walks, want 0 (read folder by folder)", n)
	}
	if !reflect.DeepEqual(got, walk) {
		t.Errorf("by folder %+v, by walk %+v", got, walk)
	}
}
