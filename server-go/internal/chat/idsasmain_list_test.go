package chat

import (
	"os"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// toolsAsMainLeftOut are the tools that reach a library and are not in
// testdata/ids-as-main/tools.txt, with why.
var toolsAsMainLeftOut = map[string]string{
	"start_agent":    "starts an agent on a computer, which needs a platform; takes no library",
	"agent_status":   "reads a started agent's state, which needs a platform; takes no library",
	"agent_sessions": "lists started agents' sessions, which needs a platform; takes no library",
	"agent_steer":    "steers a started agent's session, which needs a platform; takes no library",
	"agent_goal":     "sets a started agent's goal, which needs a platform; takes no library",
	"agent_approve":  "answers a started agent's approval, which needs a platform; takes no library",
	"task_status":    "reads a delegated task's state, which needs a platform; takes no library",
	"studio_docs":    "reads docs/HELP.md, which every change people see edits; takes no library",

	// New with the reading of the remaining pages: the Studio before the
	// setting has no such tool.
	"read_remaining_pages": "held for a card and run only at the person's answer, judged again there (TestTheCardIsJudgedAgainAtTheAnswer)",
}

// TestToolIDsAsMainCoversEveryTool: TestToolLibraryIDsAnswerAsBefore calls
// every tool that reaches a library, and only tools the Studio has.
func TestToolIDsAsMainCoversEveryTool(t *testing.T) {
	b, err := os.ReadFile("testdata/ids-as-main/tools.txt")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, n := range strings.Fields(string(b)) {
		listed[n] = true
		if _, ok := goExecutors[n]; !ok {
			t.Errorf("tools.txt names %q, which the Studio does not have", n)
		}
		if toolsAsMainLeftOut[n] != "" {
			t.Errorf("%q is both called and left out", n)
		}
	}
	for n := range goExecutors {
		if foldergate.Tools[n].Reach != foldergate.None && !listed[n] && toolsAsMainLeftOut[n] == "" {
			t.Errorf("%q reaches a library and is not called with every id: add it to tools.txt and record answers.txt again, or say in toolsAsMainLeftOut why not", n)
		}
	}
	for n := range toolsAsMainLeftOut {
		if _, ok := goExecutors[n]; !ok {
			t.Errorf("toolsAsMainLeftOut names %q, which the Studio does not have", n)
		}
	}
}
