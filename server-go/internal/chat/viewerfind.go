package chat

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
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
var checkWait = 20 * time.Second

// settleWait is how much longer the other libraries have to answer once one
// has the file: a host that drops packets does not hold up a file another
// library shows at once, and a library that has not answered by then is not
// counted as having it.
var settleWait = 2500 * time.Millisecond

// viewerFound is where a file to show was found, or why it was not.
type viewerFound struct {
	lib     libraries.Library
	ok      bool
	answer  string   // the tool's reply when it was not found
	summary string   // and the row's summary
	several []string // the libraries that have it, when more than one does
	outside bool     // the chat's labels leave it out, or it is not there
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
			if why, ok := reachSaid(lib, err.Error()); ok {
				return false, errors.New(why)
			}
		}
		return listingHas(entries, err, name)
	case lib.Bucket != nil && lib.IndexRoot != "" && indexed(lib.IndexRoot):
		// A bucket library's listing is in its index here: the folder's
		// entries say whether the object is there, without reading it.
		dir, name := strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]
		entries, err := m.Corpus.Search.LocalTree(c, lib.IndexRoot, dir)
		return listingHas(entries, err, name)
	}
	// A bucket not listed yet, a library read through another host, or one
	// with no files here: its original as the tools open it.
	_, ou, err := m.openOriginal(c, lib, path.Join(parts...), ctx)
	if ou != nil {
		if why, ok := originalReachSaid(lib, ou); ok {
			return false, errors.New(why)
		}
		for _, a := range ou.Attempts {
			if !a.Missing {
				return false, errors.New(ou.Err.Message)
			}
		}
		return false, nil
	}
	return err == nil, nil
}

// viewerHas is libraryHas as the viewer in r may know it: while the shared
// library follows its folders' permissions, whether their own account may
// open rel there (kb.SharedHas), so a file they may not open answers as one
// that is not there; every other library, and the shared one with the
// setting off, as libraryHas.
func (m *Module) viewerHas(r *http.Request, lib libraries.Library, rel string, ctx ToolCtx) (bool, error) {
	if lib.Primary && m.foldersOn() {
		// The second line: a call the tool table let through wrongly is
		// refused here all the same.
		if err := m.mainGate(r); err != nil {
			return false, err
		}
		has, down := kb.SharedHas(r, lib.Label, rel)
		if down {
			return false, errors.New(lib.Label + " could not be read as you just now")
		}
		return has, nil
	}
	return m.libraryHas(r.Context(), lib, rel, ctx)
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
	rc := r.WithContext(c)
	if named != "" {
		lib, err := m.namedLibrary(named, ctx)
		if err != nil {
			return viewerFound{}, err
		}
		if why := m.labelRefusals(c, lib, []string{rel}, ctx)[rel]; why != "" {
			return notShown(rel, why), nil
		}
		has, err := m.viewerHas(rc, lib, rel, ctx)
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
	answered := make([]bool, len(libs))
	type reply struct {
		i   int
		has bool
		err error
	}
	answers := make(chan reply, len(libs))
	for i, l := range libs {
		go func(i int, l libraries.Library) {
			h, err := m.viewerHas(rc, l, rel, ctx)
			if h && m.labelRefusals(c, l, []string{rel}, ctx)[rel] != "" {
				h = false
			}
			answers <- reply{i, h, err}
		}(i, l)
	}
	// Every library answers, or the time runs out; once one has the file the
	// rest have settleWait more, and one that has not answered then is left
	// out: neither counted as having it nor as down.
	var settle <-chan time.Time
wait:
	for left := len(libs); left > 0; left-- {
		select {
		case a := <-answers:
			has[a.i], errs[a.i], answered[a.i] = a.has, a.err, true
			if a.has && settle == nil {
				t := time.NewTimer(settleWait)
				defer t.Stop()
				settle = t.C
			}
		case <-settle:
			break wait
		case <-c.Done():
			for i := range errs {
				if !answered[i] {
					errs[i] = errors.New("did not answer in time")
				}
			}
			break wait
		}
	}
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
	if len(ctx.LabelScope) > 0 && !m.personNamed(ctx, rel) {
		// One the labels leave out and one that is not there alike.
		return notShown(rel, outsideLabels(ctx, toRead)), nil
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

// notShown is the answer for a file the chat's labels leave out.
func notShown(rel, why string) viewerFound {
	return viewerFound{answer: rel + " was not shown: " + why, summary: "outside this chat's labels", outside: true}
}

// libraryQuery is what an address of a file in lib adds to name it: nothing
// for the main library, whose addresses stay as they were.
func libraryQuery(lib libraries.Library, key string) string {
	if lib.ID == "" || lib.ID == libraries.PrimaryID {
		return ""
	}
	return "&" + key + "=" + encodeURIComponent(lib.ID)
}

// indexed says whether a library's index has been made: a bucket not listed
// yet has none, and its objects are looked for directly.
func indexed(indexRoot string) bool {
	st, err := os.Stat(filepath.Join(indexRoot, "db.db"))
	return err == nil && !st.IsDir()
}

// listingHas reads a folder's listing for name. A folder the listing does
// not have (404) is a file that is not there, not a library that is down.
func listingHas(entries []kb.Entry, err error, name string) (bool, error) {
	if err != nil {
		var ae *apierr.Error
		if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
			return false, nil
		}
		return false, err
	}
	for _, e := range entries {
		if e.Name == name {
			return true, nil
		}
	}
	return false, nil
}
