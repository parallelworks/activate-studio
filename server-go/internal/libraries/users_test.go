package libraries

import "testing"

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
