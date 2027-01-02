package chat

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The query tool's text tells a library's own top folder from a folder of
// the library's name inside it, in one library and across all.
func TestTheQueryToolTellsALibraryFromAFolderOfItsName(t *testing.T) {
	bin := corpusGufiBin(t)
	m, roots := eightLibraries(t, bin)
	ix := filepath.Dir(roots["papers"])
	src := filepath.Join(filepath.Dir(filepath.Dir(ix)), "src", "papers")
	os.MkdirAll(filepath.Join(src, "Papers"), 0o755)
	os.WriteFile(filepath.Join(src, "Papers", "in.txt"), []byte(strings.Repeat("x", 500)), 0o644)
	os.RemoveAll(roots["papers"])
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for library, lead := range map[string]string{"papers": "", "all": "Papers | "} {
		o, err := goTools{m}.Execute(httptest.NewRequest("POST", "/api/mcp", nil), "query_corpus",
			`{"canned":"big_directories","n":50,"library":"`+library+`"}`, ToolCtx{Library: []string{"all"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range []string{lead + "Papers (top folder) | 1 | ", lead + "Papers | 1 | 500"} {
			if strings.Count("\n"+o.Result, "\n"+row) != 1 {
				t.Errorf("%s: no one row %q in\n%s", library, row, o.Result)
			}
		}
	}
}

// A library one of whose index folders cannot be read is named as answered
// in part: its own rows alone read as all there is.
func TestTheQueryToolSaysALibraryAnsweredInPart(t *testing.T) {
	bin := corpusGufiBin(t)
	if os.Getuid() == 0 {
		t.Skip("root reads every folder")
	}
	m, roots := eightLibraries(t, bin)
	ix := filepath.Dir(roots["papers"])
	src := filepath.Join(filepath.Dir(filepath.Dir(ix)), "src", "papers")
	os.MkdirAll(filepath.Join(src, "shut"), 0o755)
	os.WriteFile(filepath.Join(src, "shut", "in.txt"), []byte("x"), 0o644)
	os.RemoveAll(roots["papers"])
	if out, err := exec.Command(filepath.Join(bin, "gufi_dir2index"), "-x", src, ix).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	run := func(library string) string {
		o, err := goTools{m}.Execute(httptest.NewRequest("POST", "/api/mcp", nil), "query_corpus",
			`{"canned":"big_directories","n":50,"library":"`+library+`"}`, ToolCtx{Library: []string{"all"}})
		if err != nil {
			t.Fatal(err)
		}
		return o.Result
	}
	if got := run("papers"); !strings.Contains(got, "\nshut | 1 | 1") || strings.Contains(got, "in part") {
		t.Errorf("with every folder read: %s", got)
	}
	shut := filepath.Join(roots["papers"], "shut")
	os.Chmod(shut, 0)
	t.Cleanup(func() { os.Chmod(shut, 0o755) })
	for _, library := range []string{"papers", "all"} {
		if got := run(library); !strings.Contains(got, "\nLeft out or searched in part: ") || !strings.Contains(got, "Papers (the account on this computer may not open a folder of its index, such as shut;") || strings.Contains(got, "shut | 1") {
			t.Errorf("%s: the library is not named as answered in part: %s", library, got)
		}
	}
}
