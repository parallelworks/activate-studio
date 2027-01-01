package conversations

import "testing"

// A listing and a search's hits, like the commands, are shown to the
// person who asked only.
func TestOwnRowsAreTheAskers(t *testing.T) {
	c := &Conversation{ID: "c1", Messages: []Message{{ID: "m1", Role: "assistant", Parts: []Part{
		{Kind: "tool_call", ID: "t1", Name: "list_kb_dir", GufiViewer: "alice", Listing: &Listing{Total: 1, Entries: []ListEntry{{Path: "secret/plan.md"}}}},
		{Kind: "tool_call", ID: "t2", Name: "search_kb", GufiViewer: "alice", Hits: &Hits{Entries: []Hit{{Path: "secret/plan.md", Snippet: "the plan"}}}},
	}}}}
	bob := WithOwnCommands(c, "bob", true)
	for _, p := range bob.Messages[0].Parts {
		if p.Listing != nil || p.Hits != nil || p.GufiViewer != "" {
			t.Fatalf("another reader sees %+v", p)
		}
	}
	alice := WithOwnCommands(c, "alice", true)
	if alice.Messages[0].Parts[0].Listing == nil || alice.Messages[0].Parts[1].Hits == nil {
		t.Fatal("the asker lost their rows")
	}
	if open := WithOwnCommands(c, "", false); open.Messages[0].Parts[0].Listing == nil {
		t.Fatal("without sign-in everyone is the asker")
	}
}
