package userlibs

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

func inoOf(t *testing.T, p string) string {
	t.Helper()
	out, err := exec.Command("stat", "-c", "%i", p).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// waysDown runs linkNamesSh here: the ways down top by inos.
func waysDown(t *testing.T, pre []string, top string, inos ...string) ([]kb.LinkWay, bool) {
	t.Helper()
	argv := append(append(pre, "bash", "-c", linkNamesSh, "_", top), inos...)
	out, err := exec.Command(argv[0], argv[1:]...).Output()
	if err != nil {
		t.Fatalf("%v", err)
	}
	return parseLinkNames(out, len(inos))
}

// namesDown is waysDown's ways to what opens as the Studio judges: with
// mode item a file or a folder, with folder a folder.
func namesDown(t *testing.T, pre []string, top, mode string, inos ...string) ([][]string, bool) {
	t.Helper()
	ways, ok := waysDown(t, pre, top, inos...)
	var out [][]string
	for _, w := range ways {
		if w.Open && (w.Kind == 'd' || mode == "item" && w.Kind == 'f') {
			out = append(out, w.Names)
		}
	}
	return out, ok
}

// The account goes down by numbers and names what it finds itself: hard
// links of one file are each named, so the names decide; names with a
// newline or bytes that are not UTF-8 come back as they are; it goes
// through no link and into no folder it may not list.
func TestTheAccountNamesWhatItFindsByNumber(t *testing.T) {
	top := t.TempDir()
	mk := func(rel string) string {
		p := filepath.Join(top, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		return p
	}
	mk("a/b/file.md")
	h1 := mk("a/h1.md")
	os.Link(h1, filepath.Join(top, "a", "h2.md"))
	odd := mk("a/new\nline \xff.md")
	os.Symlink(filepath.Join(top, "a"), filepath.Join(top, "sym"))
	mk("shut/in.md")
	os.Chmod(filepath.Join(top, "shut"), 0o311)
	t.Cleanup(func() { os.Chmod(filepath.Join(top, "shut"), 0o755) })
	a, b := inoOf(t, filepath.Join(top, "a")), inoOf(t, filepath.Join(top, "a/b"))
	got, _ := namesDown(t, nil, top, "item", a, b, inoOf(t, filepath.Join(top, "a/b/file.md")))
	if !slices.EqualFunc(got, [][]string{{"a", "b", "file.md"}}, slices.Equal) {
		t.Errorf("a/b/file.md: %q", got)
	}
	got, _ = namesDown(t, nil, top, "item", a, inoOf(t, h1))
	slices.SortFunc(got, func(x, y []string) int { return strings.Compare(x[1], y[1]) })
	if !slices.EqualFunc(got, [][]string{{"a", "h1.md"}, {"a", "h2.md"}}, slices.Equal) {
		t.Errorf("hard links: %q", got)
	}
	if got, _ = namesDown(t, nil, top, "item", a, inoOf(t, odd)); len(got) != 1 || got[0][1] != "new\nline \xff.md" {
		t.Errorf("an odd name: %q", got)
	}
	if got, _ = namesDown(t, nil, top, "folder", inoOf(t, filepath.Join(top, "sym"))); len(got) != 0 {
		t.Errorf("through a link: %q", got)
	}
	if got, _ = namesDown(t, nil, top, "item", inoOf(t, filepath.Join(top, "shut")), inoOf(t, filepath.Join(top, "shut/in.md"))); len(got) != 0 {
		t.Errorf("a folder it may enter but not list: %q", got)
	}
	if got, _ = namesDown(t, nil, top, "folder", a, inoOf(t, h1)); len(got) != 0 {
		t.Errorf("a file asked for as a folder: %q", got)
	}
	if _, ok := namesDown(t, nil, top, "folder"); !ok {
		t.Error("the top folder, which it may list")
	}
}

// Where find has no -printf (BSD, busybox), the account finds the same
// by stat.
func TestTheAccountFindsByStatWithoutFindPrintf(t *testing.T) {
	top, bin := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(top, "a b"), 0o755)
	os.WriteFile(filepath.Join(top, "a b", ".hidden"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(bin, "find"), []byte("#!/bin/sh\necho 'find: unknown predicate -printf' >&2\nexit 1\n"), 0o755)
	pre := []string{"env", "PATH=" + bin + ":" + os.Getenv("PATH")}
	got, _ := namesDown(t, pre, top, "item", inoOf(t, filepath.Join(top, "a b")), inoOf(t, filepath.Join(top, "a b", ".hidden")))
	if !slices.EqualFunc(got, [][]string{{"a b", ".hidden"}}, slices.Equal) {
		t.Errorf("by stat: %q", got)
	}
}

// A mount point inside the library: the listing's number is the folder's
// under the mount, stat's the mounted one; both sides use stat's.
func TestTheAccountFindsAMountPointByStatsNumber(t *testing.T) {
	if exec.Command("unshare", "-rm", "true").Run() != nil {
		t.Skip("no mount namespaces here")
	}
	top, other := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(top, "m"), 0o755)
	os.WriteFile(filepath.Join(other, "f.md"), []byte("x"), 0o644)
	under := inoOf(t, filepath.Join(top, "m"))
	mounted := inoOf(t, other)
	if under == mounted {
		t.Skip("the folders share a number")
	}
	pre := []string{"unshare", "-rm", "sh", "-c", `mount --bind "$1" "$2" && shift 2 && exec "$@"`, "_", other, filepath.Join(top, "m")}
	got, _ := namesDown(t, pre, top, "item", mounted, inoOf(t, filepath.Join(other, "f.md")))
	if !slices.EqualFunc(got, [][]string{{"m", "f.md"}}, slices.Equal) {
		t.Errorf("by stat's number: %q", got)
	}
	if got, _ = namesDown(t, pre, top, "folder", under); len(got) != 0 {
		t.Errorf("by the number under the mount: %q", got)
	}
}

// A folder of 100,000 entries: how long the account takes to find one.
func TestTheAccountFindsOneAmongMany(t *testing.T) {
	if testing.Short() {
		t.Skip("long")
	}
	top := t.TempDir()
	dir := filepath.Join(top, "many")
	os.MkdirAll(dir, 0o755)
	for i := 0; i < 100000; i++ {
		f, err := os.Create(filepath.Join(dir, "entry-"+strconv.Itoa(i)+".md"))
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	last := filepath.Join(dir, "entry-99999.md")
	t0 := time.Now()
	got, _ := namesDown(t, nil, top, "item", inoOf(t, dir), inoOf(t, last))
	took := time.Since(t0)
	t.Logf("one among 100,000 entries: %s", took.Round(time.Millisecond))
	if !slices.EqualFunc(got, [][]string{{"many", "entry-99999.md"}}, slices.Equal) {
		t.Errorf("%q", got)
	}
	fmt.Fprintf(os.Stderr, "linknames 100000: %s\n", took.Round(time.Millisecond))
}

// An answer with more ways down than an honest one has (one, or a few
// with hard links) opens nothing: an account answering for itself cannot
// send every guess at once and learn from "opened" which was the record's.
func TestALinkAnswerOfManyWaysOpensNothing(t *testing.T) {
	answer := func(n int) []byte {
		var b strings.Builder
		b.WriteString("0 open\x00")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "1 f 1 guess-%d.md\x00", i)
		}
		return []byte(b.String())
	}
	if got, _ := parseLinkNames(answer(linkWaysMax), 2); len(got) != linkWaysMax {
		t.Errorf("%d ways: %d taken", linkWaysMax, len(got))
	}
	if got, _ := parseLinkNames(answer(linkWaysMax+1), 2); got != nil {
		t.Errorf("%d ways: %d taken, want none", linkWaysMax+1, len(got))
	}
	if got, _ := parseLinkNames(answer(1000000), 2); got != nil {
		t.Errorf("a million ways: %d taken, want none", len(got))
	}
}

// A folder named "-" (to cd, the folder before) and a CDPATH that holds a
// folder of the same name as one on the way: the account goes into the
// library's own.
func TestTheAccountGoesIntoTheLibrarysOwnFolders(t *testing.T) {
	top, other := t.TempDir(), t.TempDir()
	for _, p := range []string{"-/in.md", "a/-/x.md", "a/b/f.md"} {
		os.MkdirAll(filepath.Join(top, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(top, p), []byte("x"), 0o644)
	}
	os.MkdirAll(filepath.Join(other, "a", "b"), 0o755)
	ino := func(rel string) string { return inoOf(t, filepath.Join(top, rel)) }
	for _, c := range []struct {
		rel string
		pre []string
	}{
		{"-/in.md", nil},
		{"a/-/x.md", nil},
		{"a/b/f.md", []string{"env", "CDPATH=" + other}},
	} {
		var inos []string
		parts := strings.Split(c.rel, "/")
		for i := range parts {
			inos = append(inos, ino(strings.Join(parts[:i+1], "/")))
		}
		got, _ := namesDown(t, c.pre, top, "item", inos...)
		if !slices.EqualFunc(got, [][]string{parts}, slices.Equal) {
			t.Errorf("%s %v: %q", c.rel, c.pre, got)
		}
	}
}

// Every link sends the same: the top folder and the numbers. The account
// says what the last entry is and whether it may open it, and the Studio
// judges; an answer in any other form opens nothing.
func TestTheAccountSaysWhatTheLastEntryIs(t *testing.T) {
	top := t.TempDir()
	for _, p := range []string{"f.md", "shut.md", "d/in.md", "nolist/in.md"} {
		os.MkdirAll(filepath.Join(top, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(top, p), []byte("x"), 0o644)
	}
	os.Chmod(filepath.Join(top, "shut.md"), 0o200)
	os.Chmod(filepath.Join(top, "nolist"), 0o311)
	t.Cleanup(func() { os.Chmod(filepath.Join(top, "nolist"), 0o755) })
	exec.Command("mkfifo", filepath.Join(top, "pipe")).Run()
	if os.Getuid() == 0 {
		t.Skip("root opens everything")
	}
	for _, c := range []struct {
		rel  string
		kind byte
		open bool
	}{{"f.md", 'f', true}, {"shut.md", 'f', false}, {"d", 'd', true}, {"nolist", 'd', false}, {"pipe", 'o', false}} {
		ways, _ := waysDown(t, nil, top, inoOf(t, filepath.Join(top, c.rel)))
		if len(ways) != 1 || ways[0].Kind != c.kind || ways[0].Open != c.open || !slices.Equal(ways[0].Names, []string{c.rel}) {
			t.Errorf("%s: %+v", c.rel, ways)
		}
	}
	for _, bad := range []string{"0 f.md\x00", "0 x 1 f.md\x00", "0 f 2 f.md\x00", "0 f 1 \x00", "0 f1 f.md\x00"} {
		if ways, _ := parseLinkNames([]byte(bad), 1); ways != nil {
			t.Errorf("%q: %+v", bad, ways)
		}
	}
}
