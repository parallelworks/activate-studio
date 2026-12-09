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
