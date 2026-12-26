package workflows

import (
	"os"
	"testing"
)

// ACTIVATE runs no workflow file over 102,400 bytes, the saved
// activate-studio workflow included, which reads deploy/workflow.yaml from
// main. The test fails before that, so the pull request that grows the file
// fails rather than everyone's next launch.
//
// The cap was 95,000 until the launch's check of the folder permissions
// (setup's .folder-permissions.sh). The 3.9 KB left under the limit is the
// last of it: the next addition moves a step's script out of the file, into
// the bundle or a file the launch fetches, instead of raising the cap again.
func TestDeployWorkflowIsUnderActivatesSizeLimit(t *testing.T) {
	const max = 98_500
	b, err := os.ReadFile("../../../deploy/workflow.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > max {
		t.Fatalf("deploy/workflow.yaml is %d bytes, over the %d this test allows. "+
			"ACTIVATE's limit for a workflow file is 100 KB (102,400 bytes); over it every launch fails with "+
			`"workflow YAML exceeds 100KB limit". Shorten it: comments of a line or two, longer reasons in docs/DEPLOY.md.`, len(b), max)
	}
}
