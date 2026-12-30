package server

import (
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// search_kb with several passages of each file, while the shared library
// follows its folders' permissions, shows a person nothing the search
// without passages does not. As built, both are refused on the shared
// library alike. With the assistant's piece taken as built, the files and
// the words of the answer with passages are those of the answer without,
// and one passage asked for is the answer without, word for word.
func TestSearchKBPassagesAsThePerson(t *testing.T) {
	newTwoAccountBed(t, false)
	ask := func(who, args string) string {
		t.Helper()
		r := auth.WithUser(httptest.NewRequest("POST", "/api/chat/stream", nil), &auth.User{ID: who, Username: who})
		o, err := chat.Default.Tools.Execute(r, "search_kb", args, chat.ToolCtx{UserID: &who})
		if err != nil || o == nil {
			t.Fatalf("%s %s: %v %+v", who, args, err, o)
		}
		return o.Result
	}
	queries := []string{secretWord, secretName, closedFileWord, openWord}
	for _, q := range queries {
		plain := ask("nob", `{"query":"`+q+`","library":"kb"}`)
		five := ask("nob", `{"query":"`+q+`","library":"kb","passages":5}`)
		if five != plain || !strings.Contains(five, "folders' permissions") {
			t.Errorf("as built, nob %s: with passages %q, without %q", q, five, plain)
		}
	}

	saved := foldergate.Built
	foldergate.Built = 4
	t.Cleanup(func() { foldergate.Built = saved })
	files := regexp.MustCompile(`[\w./-]+\.md`)
	words := regexp.MustCompile(`zq\w+`)
	for _, q := range queries {
		plain := ask("nob", `{"query":"`+q+`","library":"kb"}`)
		five := ask("nob", `{"query":"`+q+`","library":"kb","passages":5}`)
		if one := ask("nob", `{"query":"`+q+`","library":"kb","passages":1}`); one != plain {
			t.Errorf("nob %s: one passage answers otherwise:\n%s\n--\n%s", q, one, plain)
		}
		for _, re := range []*regexp.Regexp{files, words} {
			for _, w := range re.FindAllString(five, -1) {
				if !slices.Contains(re.FindAllString(plain, -1), w) {
					t.Errorf("nob %s: %q with passages, not without:\n%s\n--\n%s", q, w, five, plain)
				}
			}
		}
	}
}
