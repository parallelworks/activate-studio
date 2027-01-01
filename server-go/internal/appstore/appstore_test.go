package appstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mac makes a home folder as a Mac has it, reached through a link the way
// /var is a link to /private/var there, and turns the rules on.
func mac(t *testing.T) (link, real string) {
	t.Helper()
	base := t.TempDir()
	real = filepath.Join(base, "private", "home")
	for _, d := range []string{"Library/Mail", "Library/CloudStorage/Drive-me/docs", "Library/Mobile Documents/com~apple~CloudDocs", "notes"} {
		if err := os.MkdirAll(filepath.Join(real, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link = filepath.Join(base, "home")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	was, wasHome := GOOS, Home
	GOOS, Home = "darwin", func() string { return link }
	t.Cleanup(func() { GOOS, Home = was, wasHome })
	return link, real
}

func TestStores(t *testing.T) {
	link, real := mac(t)
	for _, h := range []string{link, real} {
		for p, want := range map[string]string{
			"Library":               storeWhy,
			"Library/Mail":          storeWhy,
			"library/mail/new.emlx": storeWhy, // the disk ignores case
			"LIBRARY/Containers/x":  storeWhy,
			"Library/CloudStorage":  "",
			"Library/CloudStorage/Drive-me/docs/a.md":           "",
			"library/cloudstorage/Drive-me/b.md":                "",
			"Library/Mobile Documents/com~apple~CloudDocs/c.md": "",
			"notes":      "",
			"notes/a.md": "",
			"":           "",
		} {
			if got := Store(filepath.Join(h, p)); got != want {
				t.Errorf("Store(%s/%s) = %q, want %q", filepath.Base(h), p, got, want)
			}
		}
		if got := Store(h); got != "" {
			t.Errorf("the home folder is a store: %q", got)
		}
	}
}

func TestKeep(t *testing.T) {
	link, real := mac(t)
	for _, h := range []string{link, real} {
		for p, want := range map[string]string{
			"":                              holdsWhy,
			"Library":                       storeWhy,
			"Library/Mail":                  storeWhy,
			"Library/CloudStorage":          rootWhy,
			"Library/CloudStorage/Drive-me": rootWhy,
			"library/cloudstorage/drive-me": rootWhy,
			"Library/Mobile Documents":      rootWhy,
			"Library/Mobile Documents/com~apple~CloudDocs": rootWhy,
			"Library/CloudStorage/Drive-me/docs":           "",
			"Library/CloudStorage/Drive-me/docs/a.md":      "",
			"notes": "",
		} {
			if got := Keep(filepath.Join(h, p)); got != want {
				t.Errorf("Keep(%s/%s) = %q, want %q", filepath.Base(h), p, got, want)
			}
		}
	}
	if got := Keep(filepath.Dir(real)); got != holdsWhy {
		t.Errorf("a folder holding the home folder: %q", got)
	}
}

// Off a Mac nothing is a store.
func TestOnlyOnAMac(t *testing.T) {
	link, _ := mac(t)
	GOOS = "linux"
	if Store(filepath.Join(link, "Library/Mail")) != "" || Keep(link) != "" {
		t.Fatal("a store off a Mac")
	}
}

func TestReal(t *testing.T) {
	link, real := mac(t)
	if got := Real(filepath.Join(link, "notes", "not", "yet")); got != filepath.Join(real, "notes", "not", "yet") {
		t.Fatalf("Real: %s", got)
	}
	if got := Real("/no/such/place"); !strings.HasSuffix(got, "/no/such/place") {
		t.Fatalf("Real of nothing: %s", got)
	}
}

// A Mac reaches its own folders also under /System/Volumes/Data, which no
// link says: the same folder, so the same rule.
func TestTheDataVolume(t *testing.T) {
	was, wasHome := GOOS, Home
	GOOS, Home = "darwin", func() string { return "/Users/someone" }
	defer func() { GOOS, Home = was, wasHome }()
	for _, p := range []string{"/System/Volumes/Data/Users/someone/Library/Mail", "/system/volumes/data/users/someone/library/mail"} {
		if got := Store(p); got != storeWhy {
			t.Errorf("Store(%s) = %q", p, got)
		}
	}
	if got := Keep("/System/Volumes/Data/Users/someone"); got != holdsWhy {
		t.Errorf("Keep of the home folder there: %q", got)
	}
	if got := Store("/System/Volumes/Data/Users/someone/Library/CloudStorage/Drive-me/a.md"); got != "" {
		t.Errorf("a cloud drive there: %q", got)
	}
}

// On Windows the account's AppData is the store, all of it.
func TestAppData(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "AppData", "Local", "Microsoft", "Outlook"), 0o755)
	was, wasHome := GOOS, Home
	GOOS, Home = "windows", func() string { return home }
	defer func() { GOOS, Home = was, wasHome }()
	for p, want := range map[string]string{
		"AppData/Local/Microsoft/Outlook/a.pst": winStoreWhy,
		"appdata/roaming/x":                     winStoreWhy,
		"AppData":                               winStoreWhy,
		"Documents/a.md":                        "",
	} {
		if got := Store(filepath.Join(home, p)); got != want {
			t.Errorf("Store(%s) = %q, want %q", p, got, want)
		}
	}
	if got := Keep(home); got != winHoldsWhy {
		t.Errorf("Keep of the home folder: %q", got)
	}
	if got := Keep(filepath.Join(home, "Documents")); got != "" {
		t.Errorf("Keep of Documents: %q", got)
	}
}

// A link is kept by where it is, not where it leads: a link to ~/Library
// is renamed or deleted as any link, and a link in it is in the store.
func TestKeepLink(t *testing.T) {
	link, real := mac(t)
	to := filepath.Join(link, "notes", "to-library")
	if err := os.Symlink(filepath.Join(real, "Library"), to); err != nil {
		t.Fatal(err)
	}
	in := filepath.Join(real, "Library", "Mail", "to-notes")
	if err := os.Symlink(filepath.Join(real, "notes"), in); err != nil {
		t.Fatal(err)
	}
	if got := Keep(to); got != storeWhy {
		t.Fatalf("Keep of what the link leads to: %q", got)
	}
	if got := KeepLink(to); got != "" {
		t.Fatalf("KeepLink of a link to ~/Library: %q", got)
	}
	if got := KeepLink(in); got != storeWhy {
		t.Fatalf("KeepLink of a link in ~/Library: %q", got)
	}
	if got := Given(to); got != filepath.Join(real, "notes", "to-library") {
		t.Fatalf("Given: %q", got)
	}
}
