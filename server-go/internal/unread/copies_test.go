package unread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// put writes b to rel in ix, its folders made.
func put(t *testing.T, ix, rel, b string) string {
	t.Helper()
	f := filepath.Join(ix, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(b), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// Each copy kept in the unread folder is an entry for administrators, read
// from the folder itself: which file it was, where the copy is, what is out
// of use since and how to bring it back. A person's own list also has its
// sentence for that person. A later copy is a new entry, and one goes when
// its copy is removed.
func TestCopiesKeptAreListed(t *testing.T) {
	ix := t.TempDir()
	old := LibraryName
	LibraryName = func(id string) string { return map[string]string{"lib-three": "Lib Three"}[id] }
	t.Cleanup(func() { LibraryName = old })
	const hash = "3cf105295f918eb8"
	kept := map[string]string{}
	for _, rel := range []string{"held-tool-calls.json", "users/" + hash + "/libraries.json", "libraries/lib-three/labels.json"} {
		f := put(t, ix, rel, "{x")
		to, err := Aside(ix, f)
		if err != nil {
			t.Fatal(err)
		}
		kept[rel] = to
		// The store writes a new one in its place.
		put(t, ix, rel, "[]")
	}
	got := map[string]Held{}
	for _, h := range Copies(ix) {
		got[h.rel] = h
	}
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	for rel, to := range kept {
		h := got[rel]
		if h.File != filepath.Join(ix, filepath.FromSlash(rel)) || h.At != to || h.Why == "" {
			t.Errorf("%s: %+v", rel, h)
		}
		for _, want := range []string{rel + " in the Studio's data folder", Dir + "/" + filepath.Base(to), "To bring it back, repair the copy, stop the Studio, put the copy in the file's place, and start the Studio again; what was saved since is only in the file there now."} {
			if !strings.Contains(h.Admin, want) {
				t.Errorf("%s: %q does not say %q", rel, h.Admin, want)
			}
		}
	}
	if h := got["held-tool-calls.json"]; h.Title != "held-tool-calls.json could not be read; a copy is kept" || !strings.Contains(h.Admin, "cannot be approved since") || h.Others != "" || h.For != "" {
		t.Errorf("held calls: %+v", h)
	}
	if h := got["users/"+hash+"/libraries.json"]; h.Others != OwnListSaid || h.For != hash || strings.Contains(h.Others, "libraries.json") || !strings.Contains(h.Admin, "own libraries") {
		t.Errorf("own list: %+v", h)
	}
	if h := got["libraries/lib-three/labels.json"]; h.Title != "Library Lib Three: labels.json could not be read; a copy is kept" {
		t.Errorf("labels: %+v", h)
	}

	// A later copy is another entry; one removed is gone.
	put(t, ix, "held-tool-calls.json", "{y")
	later, err := Aside(ix, filepath.Join(ix, "held-tool-calls.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ats []string
	for _, h := range Copies(ix) {
		if h.rel == "held-tool-calls.json" {
			ats = append(ats, h.At)
		}
	}
	if len(ats) != 2 || ats[0] == ats[1] {
		t.Errorf("later copy: %v", ats)
	}
	os.Remove(later)
	os.Remove(kept["libraries/lib-three/labels.json"])
	if n := len(Copies(ix)); n != 2 {
		t.Errorf("after removing two: %d", n)
	}
	// One whose file is not there now is named by the copy.
	os.Remove(filepath.Join(ix, "held-tool-calls.json"))
	for _, h := range Copies(ix) {
		if h.At == kept["held-tool-calls.json"] && h.File != filepath.Join(ix, "held-tool-calls.json") {
			t.Errorf("file gone: %+v", h)
		}
	}
}

// The notice of a file not read names a library's own file by the library,
// a person's notices file as their record of notices, and gives a person's
// own list its sentence for that person, without the file's name.
func TestHeldFilesAreNamed(t *testing.T) {
	ix := t.TempDir()
	old := LibraryName
	LibraryName = func(id string) string { return map[string]string{"lib-three": "Lib Three"}[id] }
	t.Cleanup(func() { LibraryName = old })
	const hash = "3cf105295f918eb8"
	files := map[string]string{}
	for _, rel := range []string{"libraries/lib-three/labels.json", "notices/3cf105295f918eb8f4dd96d1.json", "users/" + hash + "/buckets.json", "delegation/sessions.json"} {
		files[rel] = put(t, ix, rel, "{x")
		if _, err := Read(ix, files[rel], false, Object); err == nil {
			t.Fatalf("%s read", rel)
		}
		t.Cleanup(func() { Show(files[rel], nil) })
	}
	got := map[string]Held{}
	for _, h := range HeldFiles() {
		got[h.File] = h
	}
	if h := got[files["libraries/lib-three/labels.json"]]; h.Title != "Library Lib Three: labels.json could not be read" {
		t.Errorf("labels: %+v", h)
	}
	if h := got[files["notices/3cf105295f918eb8f4dd96d1.json"]]; h.Title != "One person's record of notices could not be read" || !strings.Contains(h.Admin, "notices/3cf105295f918eb8f4dd96d1.json, one person's record of notices, in the Studio's data folder") {
		t.Errorf("notices: %+v", h)
	}
	if h := got[files["users/"+hash+"/buckets.json"]]; h.Others != OwnListSaid || h.For != hash {
		t.Errorf("own list: %+v", h)
	}
	if h := got[files["delegation/sessions.json"]]; h.Title != "The record of delegations could not be read" || !strings.Contains(h.Admin, "delegation/sessions.json, the record of delegations, in the Studio's data folder") {
		t.Errorf("delegations: %+v", h)
	}
}

// A copy of a person's notices file says it is one person's record of
// notices.
func TestACopyOfANoticesFileSaysWhatItIs(t *testing.T) {
	ix := t.TempDir()
	f := put(t, ix, "notices/3cf105295f918eb8f4dd96d1.json", "{x")
	if _, err := Aside(ix, f); err != nil {
		t.Fatal(err)
	}
	put(t, ix, "notices/3cf105295f918eb8f4dd96d1.json", "{}")
	got := Copies(ix)
	if len(got) != 1 || got[0].Title != "One person's record of notices could not be read; a copy is kept" || !strings.Contains(got[0].Admin, ", one person's record of notices,") || got[0].Others != "" {
		t.Errorf("%+v", got)
	}
}

// A copy with nothing written after it (the write failed on a full disk,
// or the new file was removed) is still named by the file it was: the
// files of the shapes the Studio keeps by the name alone, their folder
// there or not; any other by the deepest folder there, with the rest as
// its name. Its text does not say a new one was written.
func TestACopyWithNothingWrittenAfterIsNamed(t *testing.T) {
	ix := t.TempDir()
	old := LibraryName
	LibraryName = func(id string) string {
		return map[string]string{"lib-three": "Lib Three", "lib-gone-two": "Lib Gone"}[id]
	}
	t.Cleanup(func() { LibraryName = old })
	const hash = "3cf105295f918eb8"
	rels := []string{
		"users/" + hash + "/libraries.json",
		"users/" + hash + "/buckets.json",
		"libraries/lib-three/labels.json",
		"libraries/lib-gone-two/labels.json",
		"notices/3cf105295f918eb8f4dd96d1.json",
		"transfers/active.json",
		"some-place/held-list.json",
	}
	for _, rel := range rels {
		if _, err := Aside(ix, put(t, ix, rel, "{x")); err != nil {
			t.Fatal(err)
		}
	}
	// Folders gone too, for some.
	for _, dir := range []string{"libraries/lib-gone-two", "notices", "transfers", "users/" + hash} {
		if err := os.RemoveAll(filepath.Join(ix, filepath.FromSlash(dir))); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]Held{}
	for _, h := range Copies(ix) {
		got[h.rel] = h
	}
	for _, rel := range rels {
		h, ok := got[rel]
		if !ok {
			t.Errorf("%s: not named: %v", rel, got)
			continue
		}
		if h.File != filepath.Join(ix, filepath.FromSlash(rel)) || strings.Contains(h.Admin, "a new one was written") || !strings.Contains(h.Admin, "no new one is there now") {
			t.Errorf("%s: %+v", rel, h)
		}
	}
	for _, rel := range []string{"users/" + hash + "/libraries.json", "users/" + hash + "/buckets.json"} {
		if h := got[rel]; h.Others != OwnListSaid || h.For != hash {
			t.Errorf("%s: bob is not told: %+v", rel, h)
		}
	}
	if h := got["libraries/lib-three/labels.json"]; !strings.HasPrefix(h.Title, "Library Lib Three: ") {
		t.Errorf("labels: %q", h.Title)
	}
	if h := got["libraries/lib-gone-two/labels.json"]; !strings.HasPrefix(h.Title, "Library Lib Gone: ") {
		t.Errorf("labels, the folder gone: %q", h.Title)
	}
}
