package nearname

import "testing"

func TestNear(t *testing.T) {
	root := []string{"bin", "boot", "dev", "etc", "home", "lib", "opt", "proc", "shared", "srv", "tmp", "usr", "var", ".snapshots"}
	for _, c := range []struct {
		typed string
		dirs  []string
		want  string
	}{
		{"sharde", root, "shared"},  // two letters swapped
		{"shard", root, "shared"},   // a letter missing
		{"sharred", root, "shared"}, // a letter added
		{"shored", root, "shared"},  // a letter changed
		{"sahred", root, "shared"},
		{"Shared", root, "shared"}, // case only
		{"shxxed", root, "shared"}, // two letters changed
		{"sxxxed", root, ""},       // three
		{"hme", root, "home"},
		{"tnp", root, "tmp"},
		{"xyz", root, ""},
		{"op", root, "opt"},
		{"snapshots", root, ""}, // hidden only for hidden
		{"data2", []string{"data"}, ""},
		{"data-old", []string{"data"}, ""},
		{"studio", []string{"studio2", "stdio"}, "stdio"},
		{"projcet", []string{"project", "projects"}, "project"},
		{"", root, ""},
	} {
		if got := Near(c.typed, c.dirs); got != c.want {
			t.Errorf("Near(%q) = %q, want %q", c.typed, got, c.want)
		}
	}
}

func TestSuggest(t *testing.T) {
	for _, c := range []struct{ typed, base, first, name, want string }{
		{"/sharde/ann/studio", "/", "sharde", "shared", "/shared/ann/studio"},
		{"/sharde", "/", "sharde", "shared", "/shared"},
		{"/home/ann/projcet/a", "/home/ann", "projcet", "project", "/home/ann/project/a"},
		{"/home/ann/projcetx", "/home/ann", "projcet", "project", ""},
		{"/elsewhere/x", "/home", "x", "y", ""},
	} {
		if got := Suggest(c.typed, c.base, c.first, c.name); got != c.want {
			t.Errorf("Suggest(%q) = %q, want %q", c.typed, got, c.want)
		}
	}
}
