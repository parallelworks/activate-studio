package chat

import (
	"context"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSharedTextLeftOutOfTheContext: while the shared library follows its
// folders' permissions, the assistant's context brings in none of its text
// by any way other than a tool: not its CLAUDE.md or its file counts in the
// system prompt, not its personas, not a file the message links, not a
// file attached from it. Each place says in one line that it is left out.
// With the setting off each is there as before.
func TestSharedTextLeftOutOfTheContext(t *testing.T) {
	m := twoLibraries(t)
	kbRoot := m.A.Cfg.KBRoot
	write := func(rel, s string) {
		p := filepath.Join(kbRoot, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("CLAUDE.md", "SHARED-CONVENTIONS-7731")
	write(".agents/shared_helper.md", "---\nname: shared_helper\ndescription: SHARED-PERSONA-4410\n---\nbody")
	write("uploads/chat/note.txt", "SHARED-ATTACHMENT-9902")
	write("plans/notes.md", "SHARED-MENTION-5521")
	attach := encodeAttachID("uploads/chat/note.txt")
	r := httptest.NewRequest("POST", "/api/chat/stream", nil)
	look := func() (prompt, mention, attached string) {
		m.InvalidateContext()
		prompt = m.systemPrompt(context.Background(), false, false)
		mention = m.mentionNote(r, "see @[kb:plans/notes.md]", ToolCtx{Library: []string{"desktop"}})
		attached = m.attachmentContext(r, []string{attach})
		return
	}

	m.A.SetFolderState(app.FoldersOff)
	prompt, _, attached := look()
	for _, want := range []string{"SHARED-CONVENTIONS-7731", "SHARED-PERSONA-4410"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("setting off: %s missing from the system prompt", want)
		}
	}
	if !strings.Contains(attached, "SHARED-ATTACHMENT-9902") {
		t.Errorf("setting off: the attachment's text is missing: %q", attached)
	}

	m.A.SetFolderState(app.FoldersOn)
	prompt, mention, attached := look()
	all := prompt + mention + attached
	for _, leak := range []string{"SHARED-CONVENTIONS-7731", "SHARED-PERSONA-4410", "SHARED-ATTACHMENT-9902", "SHARED-MENTION-5521", "Indexed corpus"} {
		if strings.Contains(all, leak) {
			t.Errorf("setting on: %s is in the assistant's context", leak)
		}
	}
	for name, s := range map[string]string{"prompt": prompt, "mention": mention, "attachment": attached} {
		if !strings.Contains(s, "folders' permissions") {
			t.Errorf("setting on: the %s does not say what is left out: %q", name, s)
		}
	}
}
