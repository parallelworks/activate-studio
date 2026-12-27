package reopenplace

import (
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOnlyAPlaceThePageGivesIsKept(t *testing.T) {
	for _, p := range []string{
		"#chat=0b8f3c2e-5d1a-4c3e-9f00-1234567890ab",
		"#open=file:notes%2Fq4.md&lib=u-ada",
		"#open=file:notes.txt",
		"#view=library",
		"#view=library?lib=main&path=docs%2F",
	} {
		if !(Place{Place: p, By: "ada"}).Valid() {
			t.Errorf("%q refused", p)
		}
	}
	for _, p := range []string{
		"", "chat=abc", "#chat=", "#chat=a b", "#chat=<script>", "#view=settings:accounts", "#view=chat",
		"#open=file:a\"b", "#open=file:a b", "#open=file:a\nb", "javascript:alert(1)", "#chat=" + strings.Repeat("a", 129),
		"#open=" + strings.Repeat("a", 2100),
	} {
		if (Place{Place: p}).Valid() {
			t.Errorf("%q kept", p)
		}
	}
	if (Place{Place: "#chat=abc", By: "a b"}).Valid() || (Place{Place: "#chat=abc", By: strings.Repeat("a", 129)}).Valid() {
		t.Error("a person no page could name was kept")
	}
}

func TestAKeptPlaceIsTheOwnersAloneAndTakenOnce(t *testing.T) {
	dir := t.TempDir()
	p := Place{Place: "#open=file:notes%2Fq4.md&lib=u-ada", By: "u-ada"}
	if !Keep(dir, p) {
		t.Fatal("not kept")
	}
	st, err := os.Stat(path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	// Nothing left beside it from the write.
	if es, _ := os.ReadDir(filepath.Dir(path(dir))); len(es) != 1 {
		t.Errorf("updates holds %d files", len(es))
	}
	if got := Take(dir); got != p {
		t.Errorf("took %+v", got)
	}
	if _, err := os.Stat(path(dir)); !os.IsNotExist(err) {
		t.Error("still there after it was taken")
	}
	if got := Take(dir); got != (Place{}) {
		t.Errorf("taken twice: %+v", got)
	}
}

func TestAPlaceNotValidIsNeitherKeptNorUsed(t *testing.T) {
	dir := t.TempDir()
	if Keep(dir, Place{Place: "#view=settings:accounts"}) || Keep(dir, Place{}) {
		t.Fatal("kept")
	}
	if _, err := os.Stat(path(dir)); !os.IsNotExist(err) {
		t.Fatal("written")
	}
	// One found there all the same (written by hand, or cut short) is
	// removed and not used.
	for _, body := range []string{`{"place":"#view=settings:accounts"}`, `{"place":"#chat=ab`, strings.Repeat("x", 20000)} {
		os.MkdirAll(filepath.Dir(path(dir)), 0o755)
		os.WriteFile(path(dir), []byte(body), 0o600)
		if got := Take(dir); got != (Place{}) {
			t.Errorf("used %q: %+v", body, got)
		}
		if _, err := os.Stat(path(dir)); !os.IsNotExist(err) {
			t.Errorf("left %q", body)
		}
	}
}

func TestDropRemovesAKeptPlace(t *testing.T) {
	dir := t.TempDir()
	Keep(dir, Place{Place: "#chat=abc"})
	Drop(dir)
	if got := Take(dir); got != (Place{}) {
		t.Errorf("took %+v after Drop", got)
	}
}

func TestTheHashCarriesThePlaceAndThePerson(t *testing.T) {
	if (Place{}).Hash() != "" {
		t.Error("a hash for no place")
	}
	h := Place{Place: "#open=file:a%2Fb.md&lib=u-ada", By: "ada@example.org"}.Hash()
	q, err := url.ParseQuery(strings.TrimPrefix(h, "#"))
	if err != nil || !strings.HasPrefix(h, "#reopen=") || q.Get("reopen") != "#open=file:a%2Fb.md&lib=u-ada" || q.Get("by") != "ada@example.org" {
		t.Errorf("hash %q, read %v %v", h, q, err)
	}
}

// The page writes names with encodeURIComponent, which leaves ! * ' ( ) as
// they are: such a file open in the viewer is kept and carried whole.
func TestANameWithMarksTheViewerLeavesIsKept(t *testing.T) {
	for _, place := range []string{
		"#open=file:report%20(1).pdf&lib=u-ada",
		"#open=file:it's.md",
		"#open=file:notes/draft!*.md",
		"#view=library?path=report%20(1).pdf",
		"#view=library?path=it's.md",
	} {
		p := Place{Place: place, By: "ada@example.org"}
		if !p.Valid() {
			t.Errorf("%q refused", place)
			continue
		}
		q, err := url.ParseQuery(strings.TrimPrefix(p.Hash(), "#"))
		if err != nil || q.Get("reopen") != place || q.Get("by") != "ada@example.org" {
			t.Errorf("%q carried as %q (%v)", place, p.Hash(), err)
		}
	}
}

// A place left by an update whose helper never opened the app is not used
// at a start days later; one from a swap that took its longest is.
func TestAnOldPlaceIsRemovedUnused(t *testing.T) {
	p := Place{Place: "#chat=abc", By: "ada"}
	for _, c := range []struct {
		age  time.Duration
		used bool
	}{
		{10 * time.Minute, true},
		{maxAge + time.Minute, false},
		{3 * 24 * time.Hour, false},
	} {
		dir := t.TempDir()
		if !Keep(dir, p) {
			t.Fatal("not kept")
		}
		at := time.Now().Add(-c.age)
		if err := os.Chtimes(path(dir), at, at); err != nil {
			t.Fatal(err)
		}
		if got := Take(dir); (got == p) != c.used || (!c.used && got != Place{}) {
			t.Errorf("%v old: took %+v", c.age, got)
		}
		if _, err := os.Stat(path(dir)); !os.IsNotExist(err) {
			t.Errorf("%v old: still there", c.age)
		}
	}
}

// The window holds where the page is, as it last said, in memory: a place
// the page could not have given, or none, clears it.
func TestHeldIsThePagesLastPlace(t *testing.T) {
	var h Held
	if h.Get() != nil {
		t.Fatal("a new Held holds a place")
	}
	a := Place{Place: "#chat=abc", By: "ada"}
	if !h.Set(a) || *h.Get() != a {
		t.Fatalf("held %+v", h.Get())
	}
	b := Place{Place: "#view=library", By: "ada"}
	h.Set(b)
	if *h.Get() != b {
		t.Errorf("held %+v after a move", h.Get())
	}
	for _, p := range []Place{{}, {Place: "", By: "ada"}, {Place: "#view=settings:accounts", By: "ada"}, {Place: "#chat=abc", By: "a b"}} {
		h.Set(a)
		if h.Set(p) || h.Get() != nil {
			t.Errorf("%+v left %+v held", p, h.Get())
		}
	}
}

// As the window quits for a Windows update: the place held is kept for the
// window the helper opens, with the note that a window was open; with none
// held, an older place goes, and the note is still left.
func TestBeforeSwapLeavesThePlaceAndTheNote(t *testing.T) {
	note := func(dir string) string { return filepath.Join(dir, "updates", "open-window") }
	dir := t.TempDir()
	p := Place{Place: "#open=file:notes%2Fq4.md", By: "ada"}
	BeforeSwap(dir, &p)
	if _, err := os.Stat(note(dir)); err != nil {
		t.Fatalf("no note: %v", err)
	}
	st, err := os.Stat(path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	if got := Take(dir); got != p {
		t.Errorf("took %+v", got)
	}

	dir = t.TempDir()
	Keep(dir, Place{Place: "#chat=old", By: "ada"})
	BeforeSwap(dir, nil)
	if _, err := os.Stat(path(dir)); !os.IsNotExist(err) {
		t.Error("an older place stays with none held")
	}
	if _, err := os.Stat(note(dir)); err != nil {
		t.Errorf("no note with no place: %v", err)
	}
}
