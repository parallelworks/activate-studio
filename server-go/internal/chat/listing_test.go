package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// realTools runs the Studio's own tools, with the test's model access.
type realTools struct {
	goTools
	fake fakeTools
}

func (r realTools) Access(req *http.Request, n int) (*Access, error) { return r.fake.Access(req, n) }

// A listing call keeps the folder's entries on the call and streams them,
// for the call's row to show: its first ListedMax entries and the count.
// The model still gets every entry as text.
func TestListingKeepsTheEntriesForTheRow(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	m.Tools = realTools{goTools{m: m}, m.Tools.(fakeTools)}
	month := filepath.Join(os.Getenv("KB_ROOT"), "mail", "2025-03")
	os.MkdirAll(filepath.Join(month, "attachments"), 0o755)
	for i := 1; i <= 213; i++ {
		name := fmt.Sprintf("2025-03-%02d message %d.eml", i%31+1, i)
		os.WriteFile(filepath.Join(month, name), []byte(fmt.Sprintf("Subject: Message %d\n\nBody.\n", i)), 0o644)
	}
	long := strings.Repeat("March has 213 messages and a folder of attachments. ", 5)
	gw.load([]reply{call("list_kb_dir", `{"path":"mail/2025-03"}`), text(long)})
	sse := post(t, srv.URL, map[string]any{"model": "test-model", "conversationId": "c-mail", "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "How much mail came in March?"}}})

	var streamed *conversations.Listing
	for _, block := range strings.Split(sse, "\n\n") {
		if data, ok := strings.CutPrefix(block, "event: tool\ndata: "); ok && strings.Contains(data, `"phase":"result"`) {
			var ev struct{ Listing *conversations.Listing }
			json.Unmarshal([]byte(data), &ev)
			streamed = ev.Listing
		}
	}
	check := func(what string, l *conversations.Listing) {
		if l == nil {
			t.Fatalf("%s: no listing", what)
		}
		if l.Total != 214 || len(l.Entries) != conversations.ListedMax || l.Library != "" {
			t.Errorf("%s: total %d, %d entries, library %q", what, l.Total, len(l.Entries), l.Library)
		}
		if e := l.Entries[0]; e.Path != "mail/2025-03/attachments" || !e.Dir || e.Size != nil {
			t.Errorf("%s: first entry %+v", what, e)
		}
		if e := l.Entries[1]; e.Dir || e.Size == nil || *e.Size == 0 {
			t.Errorf("%s: a file's entry %+v", what, e)
		}
	}
	check("streamed", streamed)

	time.Sleep(150 * time.Millisecond)
	res, err := http.Get(srv.URL + "/api/chat/conversations/c-mail")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var stored struct {
		Messages []struct{ Parts []conversations.Part }
	}
	json.NewDecoder(res.Body).Decode(&stored)
	var part *conversations.Part
	for _, m := range stored.Messages {
		for i := range m.Parts {
			if m.Parts[i].Name == "list_kb_dir" {
				part = &m.Parts[i]
			}
		}
	}
	if part == nil || part.Result == nil || *part.Result != "214 entries" {
		t.Fatalf("stored call %+v", part)
	}
	check("stored", part.Listing)

	sent := string(gw.requests[len(gw.requests)-1])
	if n := strings.Count(sent, ".eml ("); n != 213 {
		t.Errorf("the model got %d of the 213 files", n)
	}
}
