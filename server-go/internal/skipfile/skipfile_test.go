package skipfile

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// A skip file reads as gufi_dir2index reads it: each line without its line
// ending, whole, empty lines left out.
func TestParse(t *testing.T) {
	got := Parse([]byte(".git\r\nnode_modules\n\n build\nmy data\r\n\r\nlast"))
	if want := []string{".git", "node_modules", " build", "my data", "last"}; !slices.Equal(got, want) {
		t.Fatalf("Parse = %q, want %q", got, want)
	}
	if got := Parse(nil); got == nil || len(got) != 0 {
		t.Fatalf("an empty file lists %q", got)
	}
}

func TestEnsureWritesOnlyAMissingFile(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	seed := func() []string { calls++; return Default }

	// Missing: written with the seed's names, its folder made.
	file := filepath.Join(dir, "libraries", "papers", "skip-dirs.txt")
	if got := Ensure(file, seed); !slices.Equal(got, Default) {
		t.Fatalf("new file lists %q", got)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != ".git\nnode_modules\n.venv\nvenv\n__pycache__\ndist\nbuild\n.cache\n.pytest_cache\nscreenshots\n.ipynb_checkpoints\n.claude\n.github\n.snapshot\n~snapshot\n.zfs\n.snapshots\n#snapshot\n.Trash\n.Trashes\n.Spotlight-V100\n.fseventsd\n.npm\n.cargo\n.local\n.config\n.svn\n.hg\n.ssh\n.gnupg\n.aws\n.kube\n.docker\n.azure\n.terraform.d\n.rustup\n.nvm\n.pyenv\n.conda\n.gradle\n.m2\n.gem\n.pnpm-store\n.yarn\n.bun\n.vagrant.d\n.minikube\n.ollama\n.next\n.nuxt\n.turbo\n.output\n.vercel\n.parcel-cache\n.tox\n.mypy_cache\n.ruff_cache\n.terraform\n.worktrees\n.idea\n.vscode\n.playwright-mcp\n.devstack\n.tanstack\n.vinxi\n.activate-studio\n" {
		t.Fatalf("new file %q %v", b, err)
	}
	// The mode os.WriteFile gave the file before.
	like := filepath.Join(dir, "like.txt")
	os.WriteFile(like, nil, 0o644)
	if got, want := mode(t, file), mode(t, like); got != want {
		t.Fatalf("new file's mode %v, want %v", got, want)
	}

	// Edited: read as it is, never written again, the seed not asked.
	edited := "data\nbuild-output\n"
	if err := os.WriteFile(file, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	calls = 0
	for range 3 {
		if got := Ensure(file, seed); !slices.Equal(got, []string{"data", "build-output"}) {
			t.Fatalf("edited file lists %q", got)
		}
	}
	if b, _ := os.ReadFile(file); string(b) != edited || calls != 0 {
		t.Fatalf("edited file %q, seed asked %d times", b, calls)
	}

	// Emptied: nothing is left out, and it stays empty.
	os.WriteFile(file, nil, 0o644)
	if got := Ensure(file, seed); len(got) != 0 {
		t.Fatalf("empty file lists %q", got)
	}
	if b, _ := os.ReadFile(file); len(b) != 0 {
		t.Fatalf("empty file written: %q", b)
	}

	// A new file seeded with no names is empty.
	none := filepath.Join(dir, "none.txt")
	if got := Ensure(none, func() []string { return []string{} }); len(got) != 0 {
		t.Fatalf("seeded with none: %q", got)
	}
	if b, err := os.ReadFile(none); err != nil || len(b) != 0 {
		t.Fatalf("seeded with none: %q %v", b, err)
	}
	for _, d := range []string{dir, filepath.Dir(file)} {
		if left, _ := filepath.Glob(filepath.Join(d, ".skip-dirs-*.tmp")); len(left) != 0 {
			t.Fatalf("temporary files left: %v", left)
		}
	}
}

func mode(t *testing.T, file string) os.FileMode {
	t.Helper()
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// Ensure's seed may itself be Ensure of another file, as a library's list
// is made from the main folder's; callers at once all read one whole file.
func TestEnsureFromAnotherAtOnce(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "skip-dirs.txt")
	lib := filepath.Join(dir, "libraries", "papers", "skip-dirs.txt")
	var wg sync.WaitGroup
	got := make([][]string, 16)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i] = Ensure(lib, func() []string { return Ensure(main, func() []string { return Default }) })
		}()
	}
	wg.Wait()
	for i, g := range got {
		if !slices.Equal(g, Default) {
			t.Fatalf("caller %d read %q", i, g)
		}
	}
	for _, f := range []string{main, lib} {
		if names, err := Read(f); err != nil || !slices.Equal(names, Default) {
			t.Fatalf("%s: %q %v", f, names, err)
		}
	}
}

// The list for all libraries starts as Default; one an earlier Studio
// wrote, unchanged, becomes Default, snapshot and system folders and all;
// one a person changed stays as they made it.
func TestDirsUpgradesAnUnchangedEarlierDefault(t *testing.T) {
	dir := t.TempDir()
	fresh := filepath.Join(dir, "fresh", DirsFile)
	if got := Dirs(fresh); !slices.Equal(got, Default) || !slices.Contains(got, ".snapshot") {
		t.Fatalf("new: %q", got)
	}
	for i, e := range Earlier {
		old := filepath.Join(dir, fmt.Sprint("old", i), DirsFile)
		Write(old, e)
		if got := Dirs(old); !slices.Equal(got, Default) || !slices.Contains(got, ".Trash") {
			t.Fatalf("earlier default %d: %q", i, got)
		}
		if got, _ := Read(old); !slices.Equal(got, Default) {
			t.Fatalf("earlier default %d written: %q", i, got)
		}
	}
	edited := filepath.Join(dir, "edited", DirsFile)
	mine := append(slices.Clone(Earlier[0][:5]), "scratch")
	Write(edited, mine)
	if got := Dirs(edited); !slices.Equal(got, mine) {
		t.Fatalf("edited: %q", got)
	}
}

// A library's list follows the list for all until someone changes it;
// then it is theirs, until it is reset.
func TestFollow(t *testing.T) {
	dir := t.TempDir()
	lib := filepath.Join(dir, "libraries", "papers", DirsFile)
	all := []string{".git", ".snapshot"}

	got, own := Follow(lib, all, Earlier)
	if !slices.Equal(got, all) || own {
		t.Fatalf("new: %q own %v", got, own)
	}
	// The list for all changes: the copy follows.
	all = []string{".git", ".snapshot", "Archive"}
	if got, own = Follow(lib, all, Earlier); !slices.Equal(got, all) || own {
		t.Fatalf("follows: %q own %v", got, own)
	}
	if b, _ := Read(lib); !slices.Equal(b, all) {
		t.Fatalf("written: %q", b)
	}
	// A person changes it, by hand or in the app: it stays theirs.
	mine := []string{".git", "build"}
	Own(lib, mine)
	all = []string{".git"}
	if got, own = Follow(lib, all, Earlier); !slices.Equal(got, mine) || !own {
		t.Fatalf("own: %q own %v", got, own)
	}
	// Use the list for all again.
	Reset(lib, all)
	if got, own = Follow(lib, all, Earlier); !slices.Equal(got, all) || own {
		t.Fatalf("reset: %q own %v", got, own)
	}
}

// A copy written before seeds were kept follows where it lists an earlier
// default or the list for all, and is the person's where it lists
// anything else.
func TestFollowAnEarlierCopy(t *testing.T) {
	dir := t.TempDir()
	unchanged := filepath.Join(dir, "a", DirsFile)
	Write(unchanged, Earlier[0])
	if got, own := Follow(unchanged, Default, Earlier); !slices.Equal(got, Default) || own {
		t.Fatalf("earlier default: %q own %v", got, own)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", ".skip-dirs.txt.seed")); err != nil {
		t.Fatalf("no seed: %v", err)
	}
	same := filepath.Join(dir, "b", DirsFile)
	all := []string{".git", "data"}
	Write(same, all)
	if got, own := Follow(same, all, Earlier); !slices.Equal(got, all) || own {
		t.Fatalf("as the list for all: %q own %v", got, own)
	}
	edited := filepath.Join(dir, "c", DirsFile)
	mine := slices.Clone(Earlier[0][1:])
	Write(edited, mine)
	if got, own := Follow(edited, Default, Earlier); !slices.Equal(got, mine) || !own {
		t.Fatalf("edited: %q own %v", got, own)
	}
	if got, _ := Read(edited); !slices.Equal(got, mine) {
		t.Fatalf("edited, written: %q", got)
	}
}

func TestCleanAndMatchTypes(t *testing.T) {
	got := CleanTypes([]string{" .ISO", "vmdk", "*.tmp", "", ".", ".iso", "a/b", ".tar.gz"})
	if want := []string{".iso", ".vmdk", ".tmp", ".tar.gz"}; !slices.Equal(got, want) {
		t.Fatalf("CleanTypes = %q, want %q", got, want)
	}
	for name, want := range map[string]bool{"disk.ISO": true, "a.vmdk": true, "notes.md": false, "backup.tar.gz": true, "x.gz": false, "iso": false} {
		if TypeOf(name, got) != want {
			t.Errorf("TypeOf(%q) = %v", name, !want)
		}
	}
	if TypeOf("a.iso", nil) {
		t.Error("no types match nothing")
	}
	if got := CleanDirs([]string{" Archive ", "", "..", "a/b", "Archive", ".snapshot"}); !slices.Equal(got, []string{"Archive", ".snapshot"}) {
		t.Fatalf("CleanDirs = %q", got)
	}
	// No file: none, and an empty file is made for a person to find.
	f := filepath.Join(t.TempDir(), TypesFile)
	if got := Types(f); len(got) != 0 {
		t.Fatalf("Types = %q", got)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(f, []byte("ISO\n*.Tmp\n"), 0o644)
	if got := Types(f); !slices.Equal(got, []string{".iso", ".tmp"}) {
		t.Fatalf("hand edited: %q", got)
	}
}
