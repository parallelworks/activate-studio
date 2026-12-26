package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// labelAsTheStudio labels the shared library's paths as the Studio's own
// labelling does (kb Tags.Apply): on each file, or in the overlay where it
// cannot be, and in the index's databases at once, withheld from those of
// folders more people read than the file, as the index's access build
// leaves them (index WithholdAttributes). The folders in shut are opened
// for it, in the files and in the index, and shut again after, with the
// setting as it was.
func labelAsTheStudio(t *testing.T, a *app.App, kbRoot, gufiIndex string, labels map[string][]string, shut map[string]os.FileMode) {
	t.Helper()
	for p := range shut {
		os.Chmod(filepath.Join(kbRoot, p), 0o755)
		os.Chmod(filepath.Join(gufiIndex, p), 0o755)
	}
	was := a.FolderState()
	a.SetFolderState(app.FoldersOff)
	for rel, tags := range labels {
		if _, err := kb.Default.Tags.Apply(t.Context(), []string{rel}, tags, nil); err != nil {
			t.Fatalf("label %s: %v", rel, err)
		}
	}
	a.SetFolderState(was)
	// As the access build leaves the index: a file's label only in a
	// database all who read it may read the file.
	if err := index.WithholdAttributes(&posixaccess.Mirror{Src: kbRoot}, gufiIndex, kbRoot); err != nil {
		t.Fatal(err)
	}
	for p, mode := range shut {
		os.Chmod(filepath.Join(kbRoot, p), mode)
		os.Chmod(filepath.Join(gufiIndex, p), mode)
	}
	kb.Default.Tags.Invalidate(t.Context())
}
