package chat

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// show_in_viewer finds a file the way read_kb_file names one: the library
// named in the call or at the front of the path. Where none is named it
// looks in each of the chat's libraries the viewer may read (all of them
// when the person chose none), and uses the one that has the path. Where
// several have it, it says which and asks for one: read_kb_file would read
// the main library without a word, and a picture of the wrong file would
// look like the right one.

// checkWait is how long a library on another host has to say whether it
// has a file.
const checkWait = 20 * time.Second

// viewerFound is where a file to show was found, or why it was not.
type viewerFound struct {
	lib     libraries.Library
	ok      bool
	answer  string   // the tool's reply when it was not found
	summary string   // and the row's summary
	several []string // the libraries that have it, when more than one does
}

// libraryHas says whether lib has rel (a file or a folder). An error is a
// library that could not say: a host that is down, a path the viewer may
// not read.
func (m *Module) libraryHas(c context.Context, lib libraries.Library, rel string, ctx ToolCtx) (bool, error) {
	parts := pathParts(rel)
	if len(parts) == 0 || contains(parts, "..") {
		return false, nil
	}
	switch {
	case lib.Site == "" && lib.SourceRoot != "" && lib.Bucket == nil:
		abs, err := kb.Resolve(rel, lib.SourceRoot)
		if err != nil {
			if reach.Refused(err) {
				return false, err
			}
			return false, nil
		}
		_, err = os.Stat(abs)
		return err == nil, nil
	case lib.Site != "" && lib.Bucket == nil && lib.ReadThrough == nil:
		dir, name := strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]
		entries, err := m.Corpus.Search.RemoteTree(c, lib.IndexRoot, dir)
		if err != nil {
			return false, err
		}
		for _, e := range entries {
			if e.Name == name {
				return true, nil
			}
		}
		return false, nil
	}
	// A bucket, a library read through another host, or one with no files
	// here: its original as the tools open it.
	_, ou, err := m.openOriginal(c, lib, path.Join(parts...), ctx)
	if ou != nil {
		for _, a := range ou.Attempts {
			if !a.Missing {
				return false, errors.New(ou.Err.Message)
			}
		}
		return false, nil
	}
	return err == nil, nil
}

// viewerLibraries is the libraries a file with no library named is looked
// for in: the chat's, as this viewer has them.
func (m *Module) viewerLibraries(ctx ToolCtx) []libraries.Library {
	var out []libraries.Library
	for _, l := range m.Corpus.Reg.List(m.primaryLabel(), viewerOfCtx(ctx)) {
		if inScope(l.ID, ctx.Library) {
			out = append(out, l)
		}
	}
	return out
}

// findForViewer is the library a file to show is in.
func (m *Module) findForViewer(r *http.Request, rel, named string, ctx ToolCtx) (viewerFound, error) {
	c, cancel := context.WithTimeout(r.Context(), checkWait)
	defer cancel()
	if named != "" {
		lib, err := m.namedLibrary(named, ctx)
		if err != nil {
			return viewerFound{}, err
		}
		has, err := m.libraryHas(c, lib, rel, ctx)
		switch {
		case err != nil:
			return viewerFound{answer: "Could not check " + rel + " in " + lib.Label + ": " + strings.TrimRight(err.Error(), ". ") + ". Say that it cannot be shown now; do not show it.", summary: "could not be checked"}, nil
		case !has:
			return viewerFound{answer: "Not found in " + lib.Label + ": " + rel, summary: "not found"}, nil
		}
		return viewerFound{lib: lib, ok: true}, nil
	}
	libs := m.viewerLibraries(ctx)
	has := make([]bool, len(libs))
	errs := make([]error, len(libs))
	var wg sync.WaitGroup
	for i, l := range libs {
		wg.Add(1)
		go func(i int, l libraries.Library) {
			defer wg.Done()
			has[i], errs[i] = m.libraryHas(c, l, rel, ctx)
		}(i, l)
	}
	wg.Wait()
	var in []libraries.Library
	var down []string
	for i, l := range libs {
		if has[i] {
			in = append(in, l)
		} else if errs[i] != nil {
			down = append(down, l.Label+" ("+errs[i].Error()+")")
		}
	}
	switch {
	case len(in) == 1:
		return viewerFound{lib: in[0], ok: true}, nil
	case len(in) > 1:
		names := make([]string, len(in))
		for i, l := range in {
			names[i] = l.Label + " (library " + l.ID + ")"
		}
		return viewerFound{several: names, summary: "in " + itoaInt(len(in)) + " libraries, nothing shown",
			answer: rel + " is in more than one of this chat's libraries: " + strings.Join(names, ", ") + ". Nothing was shown. Call show_in_viewer again with library set to the one meant; if it is not clear which, ask the user."}, nil
	}
	answer := "Not found in the knowledge base: " + rel
	if len(libs) > 1 {
		labels := make([]string, len(libs))
		for i, l := range libs {
			labels[i] = l.Label
		}
		answer = "Not found in this chat's libraries (" + strings.Join(labels, ", ") + "): " + rel
	}
	if len(down) > 0 {
		answer += ". Could not be checked: " + strings.Join(down, "; ") + "."
	}
	return viewerFound{answer: answer, summary: "not found"}, nil
}

// libraryQuery is what an address of a file in lib adds to name it: nothing
// for the main library, whose addresses stay as they were.
func libraryQuery(lib libraries.Library, key string) string {
	if lib.ID == "" || lib.ID == libraries.PrimaryID {
		return ""
	}
	return "&" + key + "=" + encodeURIComponent(lib.ID)
}
