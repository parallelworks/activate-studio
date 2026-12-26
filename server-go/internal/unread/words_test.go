package unread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A person's own list, not read or kept as a copy, has a line for that
// person without the file's name, as its sentence has none.
func TestAPersonsOwnEntryHasNoFileNameInItsTitle(t *testing.T) {
	ix := t.TempDir()
	const hash = "3cf105295f918eb8"
	for _, rel := range []string{"users/" + hash + "/libraries.json", "users/" + hash + "/buckets.json"} {
		f := put(t, ix, rel, "{x")
		if _, err := Read(ix, f, false, Object); err == nil {
			t.Fatalf("%s read", rel)
		}
		t.Cleanup(func() { Show(f, nil) })
		var h Held
		for _, x := range HeldFiles() {
			if x.File == f {
				h = x
			}
		}
		if h.OthersTitle != OwnListTitle || strings.Contains(h.OthersTitle, ".json") {
			t.Errorf("%s not read: %+v", rel, h)
		}
		if _, err := Aside(ix, f); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range Copies(ix) {
		if h.OthersTitle != OwnListTitle || h.Others != OwnListSaid {
			t.Errorf("%s copied: %+v", h.rel, h)
		}
	}
}

// For administrators, an entry gives the full path of the file and of its
// copy. With a new file there, the text says putting the copy back drops
// what was saved since; with none, it does not speak of a file there now.
// A person's own list says whose it is, from their folder's owner file.
func TestACopysEntryGivesPathsAndSaysWhatPuttingItBackDoes(t *testing.T) {
	ix := t.TempDir()
	const hash = "3cf105295f918eb8"
	put(t, ix, "users/"+hash+"/owner", "user:ada")
	rels := []string{"held-tool-calls.json", "users/" + hash + "/libraries.json", "users/" + hash + "/buckets.json"}
	kept := map[string]string{}
	for _, rel := range rels {
		to, err := Aside(ix, put(t, ix, rel, "{x"))
		if err != nil {
			t.Fatal(err)
		}
		kept[rel] = to
		put(t, ix, rel, "[]")
	}
	got := map[string]Held{}
	for _, h := range Copies(ix) {
		got[h.rel] = h
	}
	for _, rel := range rels {
		h := got[rel]
		file := filepath.Join(ix, filepath.FromSlash(rel))
		if !strings.HasPrefix(h.Admin, file) || !strings.Contains(h.Admin, kept[rel]) || !strings.Contains(h.Admin, "put it back as "+file) {
			t.Errorf("%s: no full paths: %q", rel, h.Admin)
		}
		if strings.Contains(h.Admin, "data folder") || !strings.Contains(h.Admin, "drops what was saved since") {
			t.Errorf("%s: %q", rel, h.Admin)
		}
	}
	// The owner file holds the person's id as the sign-in gives it
	// ("user:<name>"); the name is shown without it.
	if a := got["users/"+hash+"/libraries.json"].Admin; !strings.Contains(a, ", ada's list of libraries") || strings.Contains(a, "user:") {
		t.Errorf("whose list: %q", a)
	}
	if a := got["users/"+hash+"/buckets.json"].Admin; !strings.Contains(a, "ada's list of bucket libraries") {
		t.Errorf("whose buckets: %q", a)
	}

	// None there now: nothing about a file there now.
	for _, rel := range rels {
		os.Remove(filepath.Join(ix, filepath.FromSlash(rel)))
	}
	for _, h := range Copies(ix) {
		if !strings.Contains(h.Admin, "no new one is there now") || strings.Count(h.Admin, "there now") != 1 || strings.Contains(h.Admin, "drops") {
			t.Errorf("%s, none there: %q", h.rel, h.Admin)
		}
	}
}

// An owner file that does not read, or is not a name, names no one.
func TestAnOwnerThatDoesNotReadNamesNoOne(t *testing.T) {
	ix := t.TempDir()
	const hash = "3cf105295f918eb8"
	rel := "users/" + hash + "/libraries.json"
	if _, err := Aside(ix, put(t, ix, rel, "{x")); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"", "user:", "user:ada\nbob", strings.Repeat("a", 300)} {
		os.Remove(filepath.Join(ix, "users", hash, "owner"))
		if owner != "" {
			put(t, ix, "users/"+hash+"/owner", owner)
		}
		for _, h := range Copies(ix) {
			if strings.Contains(h.Admin, "'s list") {
				t.Errorf("owner %q: %q", owner, h.Admin)
			}
		}
	}
}

// The entry of a file not read gives its full path, and where it would be
// kept, as a copy's does.
func TestAFileNotReadGivesItsPath(t *testing.T) {
	ix := t.TempDir()
	const hash = "3cf105295f918eb8"
	put(t, ix, "users/"+hash+"/owner", "user:ada")
	for _, rel := range []string{"delegation/sessions.json", "users/" + hash + "/libraries.json"} {
		f := put(t, ix, rel, "{x")
		if _, err := Read(ix, f, false, Object); err == nil {
			t.Fatalf("%s read", rel)
		}
		t.Cleanup(func() { Show(f, nil) })
		var h Held
		for _, x := range HeldFiles() {
			if x.File == f {
				h = x
			}
		}
		if !strings.HasPrefix(h.Admin, f) || strings.Contains(h.Admin, "data folder") || !strings.Contains(h.Admin, filepath.Join(ix, Dir)) {
			t.Errorf("%s: %q", rel, h.Admin)
		}
	}
	g := &Guard{IndexBase: ix, File: filepath.Join(ix, "settings.json")}
	if a := g.held("permission denied").Admin; !strings.HasPrefix(a, g.File+" could not be read") || strings.Contains(a, "data folder") {
		t.Errorf("guard: %q", a)
	}
}

// The words keep an entry short: with the Studio's data in a folder of a
// usual length, the longest is no longer than the longest before (581
// characters, a person's own list, its paths in the data folder).
func TestACopysEntryIsNoLongerThanBefore(t *testing.T) {
	ix := t.TempDir()
	const usual = "/home/ada/.activate-studio"
	const hash = "3cf105295f918eb8"
	put(t, ix, "users/"+hash+"/owner", "user:ada.lovelace")
	for _, rel := range []string{"held-tool-calls.json", "users/" + hash + "/libraries.json", "users/" + hash + "/buckets.json", "libraries/lib-three/labels.json",
		"notices/3cf105295f918eb8f4dd96d1.json", "delegation/sessions.json", "transfers/active.json", "library-names.json"} {
		if _, err := Aside(ix, put(t, ix, rel, "{x")); err != nil {
			t.Fatal(err)
		}
		put(t, ix, rel, "[]")
	}
	for _, h := range Copies(ix) {
		if a := strings.ReplaceAll(h.Admin, ix, usual); len(a) > 581 {
			t.Errorf("%d characters: %q", len(a), a)
		}
	}
}
