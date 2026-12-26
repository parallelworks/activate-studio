package chat

import "testing"

// TestShortMCPErrorIsTheStudiosSentence: where the Studio refused piko's
// MCP request with a sentence of its own, as while the shared library
// follows its folders' permissions, the notice says that sentence, whole;
// a daemon's chain of causes still comes down to its last.
func TestShortMCPErrorIsTheStudiosSentence(t *testing.T) {
	said := "Not available while the shared library follows its folders' permissions (Preview): the Studio's MCP tools does not read it as you yet. An administrator can turn that off under Settings, Indexing, Libraries."
	for in, want := range map[string]string{
		`Streamable HTTP error: Error POSTing to endpoint (HTTP 403): {"error":"` + said + `","folderPermissions":true}`: said,
		"connect: calling http://x/api/mcp: dial tcp 127.0.0.1:7811: connect: connection refused":                        "connection refused",
		"it did not connect": "it did not connect",
	} {
		if got := shortMCPError(in); got != want {
			t.Errorf("%q\ngot  %q\nwant %q", in, got, want)
		}
	}
}
