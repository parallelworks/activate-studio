package libraries

import (
	"os"
	"path/filepath"
	"testing"
)

func TestShownLabelFollowsTheMode(t *testing.T) {
	own := UserDef{Label: SpaceLabel, SourceDir: "~/studio", Space: &SpaceInfo{}}
	if got := own.ShownLabel(true); got != SpaceLabel {
		t.Fatalf("with sign-in: %q", got)
	}
	if got := own.ShownLabel(false); got != "studio" {
		t.Fatalf("without sign-in: %q", got)
	}
	named := UserDef{Label: "Lab notes", SourceDir: "~/studio", Space: &SpaceInfo{}}
	if got := named.ShownLabel(false); got != "Lab notes" {
		t.Fatalf("a name given: %q", got)
	}
	shared := UserDef{Label: SpaceLabel, SourceDir: "/proj/x", Space: &SpaceInfo{}, Shared: &SharedInfo{}}
	if got := shared.ShownLabel(false); got != SpaceLabel {
		t.Fatalf("shared: %q", got)
	}
	// Without sign-in My library is the main library: any library of one's
	// own given that name, not only a space, is shown by its folder.
	built := UserDef{Label: SpaceLabel, SourceDir: "~/runs/campaign"}
	if got := built.ShownLabel(false); got != "campaign" {
		t.Fatalf("a built library named My library: %q", got)
	}
	if got := built.ShownLabel(true); got != SpaceLabel {
		t.Fatalf("with sign-in it keeps its name: %q", got)
	}
	for in, want := range map[string]string{"~": "Home folder", "/": "Home folder", "~/a/b/": "b", "/data/runs": "runs"} {
		if got := FolderLabel(in); got != want {
			t.Errorf("FolderLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

// What an earlier version kept of a folder above a library's that another
// account could change goes: the warning, and the advice to use home.
func TestTheFolderAboveIsNoLongerWarnedOf(t *testing.T) {
	s := func(v string) *string { return &v }
	str := func(p *string) any {
		if p == nil {
			return nil
		}
		return *p
	}
	for _, c := range []struct {
		loose, readOnly, before *string
		wantLoose, wantRO       any
	}{
		{loose: s("/shared can be written by every account, so another account could move or replace a folder under it."), wantLoose: nil},
		{loose: s("Every account there can write in /shared/a (mode 777). /shared can be written by every account, so another account could move or replace a folder under it."),
			wantLoose: "Every account there can write in /shared/a (mode 777)."},
		{loose: s("Every account there can write in /shared/a (mode 777)."), wantLoose: "Every account there can write in /shared/a (mode 777)."},
		{loose: s("/shared can be written by every account, so another account could move or replace a folder under it."),
			readOnly:  s("/shared can be written by every account, so another account could move or replace a folder under it, so it is read only here: another account could send what the Studio writes there elsewhere. The Studio's write helper is not built for Plan9. To avoid that, use a folder under your home folder."),
			wantLoose: nil, wantRO: "The Library does not write in it here: /shared can be written by every account, so another account could put a folder in its place. The Studio's write helper is not built for Plan9."},
		{before: s("/shared can be written by every account, so another account could move or replace a folder under it, so it is read only here: x"), wantLoose: nil},
		{readOnly: s("Every account there can write in /x (mode 777), so it is read only here: y. To keep it to yourself, run chmod go-w on it."),
			wantRO: "Every account there can write in /x (mode 777), so it is read only here: y. To keep it to yourself, run chmod go-w on it."},
	} {
		d := UserDef{Loose: c.loose, ReadOnly: c.readOnly, Before: c.before}
		d.migrate()
		if str(d.Loose) != c.wantLoose || str(d.ReadOnly) != c.wantRO || d.Before != nil {
			t.Errorf("%v %v: got %v, %v", str(c.loose), str(c.readOnly), str(d.Loose), str(d.ReadOnly))
		}
	}
}

// Whose a folder is, is read at any moment while the person's libraries
// are saved: it was written again at each save, so a read between its
// being emptied and filled gave nobody, and a write in their library then
// was refused as "no such space".
func TestTheOwnerIsReadWholeWhileTheListIsSaved(t *testing.T) {
	u := &Users{IndexBase: t.TempDir()}
	id := "u-0123456789abcdef"
	if err := u.Save("ada", []UserDef{{ID: id}}); err != nil {
		t.Fatal(err)
	}
	root := RemoteRootOf("ada", id)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 2000 {
			u.Update("ada", id, func(d *UserDef) { d.Label = "runs" })
		}
	}()
	for n := 0; ; n++ {
		if o, err := u.OwnerOfRoot(root); err != nil || o != "ada" {
			t.Fatalf("read %d: owner %q, %v", n, o, err)
		}
		select {
		case <-done:
			return
		default:
		}
	}
}

// KeepOwner writes the name where it is missing or another's, for this
// account alone, and leaves one that is right as it is.
func TestKeepOwnerWritesOnce(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "owner")
	for _, before := range []string{"", "someone"} {
		if before != "" {
			os.WriteFile(file, []byte(before), 0o644)
		}
		if err := KeepOwner(dir, "ada"); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(file); string(b) != "ada" {
			t.Errorf("after %q: %q", before, b)
		}
	}
	was, _ := os.Stat(file)
	if err := KeepOwner(dir, "ada"); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.Stat(file); !os.SameFile(was, now) || !was.ModTime().Equal(now.ModTime()) {
		t.Error("written again")
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 {
		t.Errorf("left beside it: %v", left)
	}
}
