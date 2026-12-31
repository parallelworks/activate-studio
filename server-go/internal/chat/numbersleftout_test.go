package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// An excluded word that begins with a digit may be meant as a number: "seal
// rated -40" leaves out the files holding 40. search_kb's answer says so in
// one line, with the quoted form that searches for it (search.NumbersNote);
// other exclusions, a quoted "-40" and a refined search have no such line.
func TestSearchSaysANumberLeftOutWasLeftOut(t *testing.T) {
	bin := os.Getenv("STUDIO_GUFI_BIN")
	if bin == "" {
		bin = "/opt/gufi/bin"
	}
	if exec.Command(filepath.Join(bin, "gufi_query"), "--version").Run() != nil {
		t.Skip("GUFI not installed")
	}
	m, _ := eightLibraries(t, bin)
	r := httptest.NewRequest(http.MethodPost, "/api/chat/stream", nil)
	line := `Files holding "40" were left out, as -40 leaves a word out. To search for it, write "-40" in quotes.`
	// The main library is not indexed yet here; the others are, and their
	// files are found by name.
	for _, c := range []struct {
		args       string
		has, found bool
	}{
		{`{"query":"reservoir -40","library":"desktop"}`, true, true},
		{`{"query":"reservoir -40","library":"desktop,papers"}`, true, true},
		{`{"query":"reservoir -40","library":"desktop","passages":3}`, true, true},
		{`{"query":"reservoir -40"}`, true, false},
		{`{"query":"reservoir \"-40\"","library":"desktop"}`, false, false},
		{`{"query":"reservoir -alarm","library":"desktop"}`, false, true},
		{`{"text":"reservoir NOT 40","library":"desktop"}`, false, false},
	} {
		o, ok := m.executeInGo(r, "search_kb", c.args, ToolCtx{})
		if !ok || o == nil {
			t.Fatalf("%s: not run", c.args)
		}
		if strings.Contains(o.Result, line) != c.has {
			t.Errorf("%s: the line is there: %v\n%s", c.args, !c.has, o.Result)
		}
		if strings.Contains(o.Result, "reservoir-") != c.found {
			t.Errorf("%s: a file found: %v\n%s", c.args, !c.found, o.Result)
		}
		if c.has && strings.Count(o.Result, "were left out") != 1 {
			t.Errorf("%s: not one line:\n%s", c.args, o.Result)
		}
	}
}
