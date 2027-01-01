package nested

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const sep = "\x01"

func folders() []Folder {
	return []Folder{
		{ID: "kb", Root: "/home/a/notes", Order: 0},
		{ID: "inner", Root: "/home/a/notes/inner", Order: 1},
		{ID: "other", Root: "/home/a/other", Order: 2},
	}
}

func TestNoNestingIsNil(t *testing.T) {
	n := Of([]Folder{{ID: "kb", Root: "/home/a/notes"}, {ID: "x", Root: "/home/a/notes2"}, {ID: "y", Root: "/home/a/note"}})
	if n != nil {
		t.Fatalf("folders that share only a prefix of their name are not nested: %+v", n)
	}
	if n.Depth() != 1 || n.Moves([]string{"kb" + sep + "a.md"}, sep) != nil || n.Pairs() != nil {
		t.Fatal("no nesting: depth 1, nothing moves, no pairs")
	}
}

func TestAFileBothFoundIsTheInnerOnes(t *testing.T) {
	n := Of(folders())
	if n == nil || n.Depth() != 2 {
		t.Fatalf("nesting: %+v", n)
	}
	got := n.Moves([]string{
		"kb" + sep + "inner/set000/lynx.md",
		"inner" + sep + "set000/lynx.md",
		"kb" + sep + "inner/only-outer.md", // the inner library left it out, or is behind
		"kb" + sep + "top.md",
		"other" + sep + "inner/set000/lynx.md", // another folder, same names
	}, sep)
	want := map[string]string{"kb" + sep + "inner/set000/lynx.md": "inner" + sep + "set000/lynx.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("moves %q, want %q", got, want)
	}
}

func TestAnOuterHitStaysWhenTheInnerFoundNothing(t *testing.T) {
	n := Of(folders())
	if got := n.Moves([]string{"kb" + sep + "inner/set000/lynx.md"}, sep); len(got) != 0 {
		t.Fatalf("only the outer library found it, so it stays there: %q", got)
	}
}

func TestDeepNestingGoesToTheClosest(t *testing.T) {
	n := Of([]Folder{
		{ID: "a", Root: "/d", Order: 0},
		{ID: "b", Root: "/d/e", Order: 1},
		{ID: "c", Root: "/d/e/f", Order: 2},
	})
	if n.Depth() != 3 {
		t.Fatalf("depth %d", n.Depth())
	}
	got := n.Moves([]string{"a" + sep + "e/f/x", "b" + sep + "f/x", "c" + sep + "x", "a" + sep + "e/y", "b" + sep + "y"}, sep)
	want := map[string]string{"a" + sep + "e/f/x": "c" + sep + "x", "b" + sep + "f/x": "c" + sep + "x", "a" + sep + "e/y": "b" + sep + "y"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("moves %q, want %q", got, want)
	}
	if p := n.Pairs(); !reflect.DeepEqual(p, [][2]string{{"b", "a"}, {"c", "b"}}) {
		t.Fatalf("pairs %q", p)
	}
}

func TestOneFolderAddedTwiceIsTheFirstListed(t *testing.T) {
	n := Of([]Folder{{ID: "x", Root: "/d", Order: 0}, {ID: "y", Root: "/d", Order: 1}})
	got := n.Moves([]string{"y" + sep + "a", "x" + sep + "a"}, sep)
	if !reflect.DeepEqual(got, map[string]string{"y" + sep + "a": "x" + sep + "a"}) {
		t.Fatalf("moves %q", got)
	}
	if p := n.Pairs(); !reflect.DeepEqual(p, [][2]string{{"x", "y"}}) {
		t.Fatalf("pairs %q", p)
	}
}

func TestOtherComputersAreNotCompared(t *testing.T) {
	n := Of([]Folder{{ID: "here", Root: "/d"}, {ID: "there", Host: "h1", Root: "/d/e"}})
	if n != nil {
		t.Fatal("folders on two computers are never nested")
	}
	n = Of([]Folder{{ID: "p", Host: "h1", Root: "/d"}, {ID: "q", Host: "h1", Root: "/d/e", Order: 1}})
	if got := n.Moves([]string{"p" + sep + "e/a", "q" + sep + "a"}, sep); got["p"+sep+"e/a"] != "q"+sep+"a" {
		t.Fatalf("two on one computer: %q", got)
	}
}

func TestTheInnerFolderItself(t *testing.T) {
	n := Of(folders())
	got := n.Moves([]string{"kb" + sep + "inner", "inner" + sep + ""}, sep)
	if got["kb"+sep+"inner"] != "inner"+sep+"" {
		t.Fatalf("moves %q", got)
	}
}

func TestRealFolderFollowsLinks(t *testing.T) {
	d := t.TempDir()
	real := filepath.Join(d, "notes", "inner")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(d, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	n := Of([]Folder{{ID: "kb", Root: RealFolder(filepath.Join(d, "notes"))}, {ID: "inner", Root: RealFolder(link), Order: 1}})
	if n == nil {
		t.Fatal("a library added by a link to a folder inside another is nested in it")
	}
}
