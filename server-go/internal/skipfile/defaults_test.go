package skipfile

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var tsQuoted = regexp.MustCompile(`'([^']*)'`)

// nodeSkipLists reads the lists the Node server writes into a new skip
// file (server/src/skipfile.ts), which must be these: the packaged app
// runs the Node indexer unless STUDIO_GO_INDEX is set, and a home folder
// whose index entered .ssh or .aws would hold keys and tokens.
func nodeSkipLists(t *testing.T) (def []string, earlier [][]string) {
	t.Helper()
	path := filepath.Join("..", "..", "..", "server", "src", "skipfile.ts")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(b)

	const dmark = "export const DEFAULT_SKIP: string[] = ["
	i := strings.Index(src, dmark)
	if i < 0 {
		t.Fatalf("%s: %s not found", path, dmark)
	}
	rest := src[i+len(dmark):]
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		t.Fatalf("%s: DEFAULT_SKIP is not closed", path)
	}
	for _, m := range tsQuoted.FindAllStringSubmatch(rest[:end], -1) {
		def = append(def, m[1])
	}

	const emark = "export const EARLIER_SKIP: string[][] = ["
	i = strings.Index(src, emark)
	if i < 0 {
		t.Fatalf("%s: %s not found", path, emark)
	}
	rest = src[i+len(emark):]
	depth, cur := 0, ""
	for _, r := range rest {
		switch {
		case r == '[':
			depth++
			cur = ""
		case r == ']':
			if depth == 0 {
				return def, earlier
			}
			depth--
			var names []string
			for _, m := range tsQuoted.FindAllStringSubmatch(cur, -1) {
				names = append(names, m[1])
			}
			earlier = append(earlier, names)
		case depth == 1:
			cur += string(r)
		}
	}
	t.Fatalf("%s: EARLIER_SKIP is not closed", path)
	return nil, nil
}

// A skip file Node writes must list what this package's Default lists,
// and an unchanged file from an earlier Studio must be recognised as one
// of Earlier there too: the two servers index the same folders.
func TestNodeSkipListsMatch(t *testing.T) {
	def, earlier := nodeSkipLists(t)
	if !slices.Equal(def, Default) {
		t.Errorf("server/src/skipfile.ts DEFAULT_SKIP\n got: %q\nwant: %q", def, Default)
	}
	if len(earlier) != len(Earlier) {
		t.Fatalf("server/src/skipfile.ts EARLIER_SKIP lists %d defaults, want %d", len(earlier), len(Earlier))
	}
	for i := range Earlier {
		if !slices.Equal(earlier[i], Earlier[i]) {
			t.Errorf("EARLIER_SKIP[%d]\n got: %q\nwant: %q", i, earlier[i], Earlier[i])
		}
	}
}

// Both places the Node server writes a skip-dirs.txt (the main folder's
// index and a library's) and both places it scans with one must take the
// list from skipfile.ts: a literal list there is how the library build kept
// the old 13 names and scanned .ssh and .aws into a home-folder library.
func TestNodeSkipFilesTakeTheSharedList(t *testing.T) {
	const writes = `writeFileSync\([^,]+,\s*DEFAULT_SKIP\.join`
	for _, c := range []struct {
		name string
		need []string
	}{ // A library's file follows the list for all (skipfile.followSkip), which
		// is mainSkipNames(INDEX_BASE); a sync scans with the library's list.
		{"indexing.ts", []string{writes, `return DEFAULT_SKIP`, `const skip = new Set\(skipNames\(\)\)`, `scanLatestDetail\(KB_ROOT, \[\], skip\)`}},
		{"libraryBuild.ts", []string{`followSkip\(f, mainSkipNames\(INDEX_BASE\)\)`, `skipNamesOf\(libraryId\)`, `scanLatestDetail\(root, \[\], `}},
	} {
		path := filepath.Join("..", "..", "..", "server", "src", c.name)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		src := string(b)
		if !strings.Contains(src, "from './skipfile.js'") {
			t.Errorf("server/src/%s does not import from skipfile.ts", c.name)
		}
		for _, want := range c.need {
			if !regexp.MustCompile(want).MatchString(src) {
				t.Errorf("server/src/%s does not match %s; the skip file and scan must use DEFAULT_SKIP", c.name, want)
			}
		}
		if c.name == "libraryBuild.ts" && strings.Contains(src, "fs.writeFileSync(f, DEFAULT_SKIP") {
			t.Errorf("server/src/libraryBuild.ts writes the defaults into a library's skip file; it must follow the person's list")
		}
		// The scan must read the skip file alone, as gufi_dir2index does; a
		// browse-only list passed beside it keeps a folder out of the sync
		// after its name leaves the list.
		if regexp.MustCompile(`scanLatestDetail\([^)]*EXCLUDE_DIRS`).MatchString(src) {
			t.Errorf("server/src/%s passes EXCLUDE_DIRS to the scan; only the skip file decides what is left out", c.name)
		}
		if strings.Contains(src, "SKIP_ALSO") {
			t.Errorf("server/src/%s keeps a skip list of its own (SKIP_ALSO); use DEFAULT_SKIP", c.name)
		}
	}
	// The text readers must read the same list: gufi_dir2index and the scan
	// index a folder whose name left the list, and the words pass has to
	// enter it too, or its files are found by name and not by text.
	for _, c := range []struct {
		name string
		path string
		need []string
	}{
		{"enrich.py", filepath.Join("..", "..", "..", "indexer", "enrich.py"), []string{`--skip-file`, `part in skip for part in rel_dir.parts`}},
		{"preextract.ts", filepath.Join("..", "..", "..", "server", "src", "preextract.ts"), []string{`--skip-file`, `opts.skipFile`}},
		{"indexing.ts", filepath.Join("..", "..", "..", "server", "src", "indexing.ts"), []string{`'--skip-file', ensureSkipFile\(\)`}},
	} {
		b, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("read %s: %v", c.path, err)
		}
		src := string(b)
		for _, want := range c.need {
			if !regexp.MustCompile(want).MatchString(src) {
				t.Errorf("%s does not match %s; the text pass must read the list of what is left out", c.name, want)
			}
		}
	}
}
