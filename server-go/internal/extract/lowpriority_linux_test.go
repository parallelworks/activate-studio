package extract

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestALowHelperRunsAtTheLowestPriority: a helper at a low priority, made
// here or by another package (runLow), runs at nice 19, and what it starts
// too; a helper of a build keeps the Studio's priority.
func TestALowHelperRunsAtTheLowestPriority(t *testing.T) {
	script := filepath.Join(t.TempDir(), "nice")
	// The child is started after the priority is set, and inherits it.
	body := "#!/bin/sh\nsleep 0.3\nsh -c 'cut -d\" \" -f19 /proc/$$/stat'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	own, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Skip(err)
	}
	// The field after the command's name, which is in brackets.
	ownNice := strings.Fields(string(own[bytes.LastIndexByte(own, ')')+2:]))[16]

	run := func(h *helperCmd) string {
		out, err := h.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	h, _, cancel := lowHelper(context.Background(), 10*time.Second, script)
	defer cancel()
	if got := run(h); got != "19" {
		t.Errorf("low helper: nice %q", got)
	}
	h, _, cancel2 := helper(context.Background(), 10*time.Second, script)
	defer cancel2()
	if got := run(h); got != ownNice {
		t.Errorf("helper: nice %q, the Studio's %q", got, ownNice)
	}
	cmd := exec.CommandContext(context.Background(), script)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := runLow(cmd); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "19" {
		t.Errorf("runLow: nice %q", got)
	}
}
