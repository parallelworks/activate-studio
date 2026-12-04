package skipfile

import (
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
	if err != nil || string(b) != ".git\nnode_modules\n.venv\nvenv\n__pycache__\ndist\nbuild\n.cache\n.pytest_cache\nscreenshots\n.ipynb_checkpoints\n.claude\n.github\n" {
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
