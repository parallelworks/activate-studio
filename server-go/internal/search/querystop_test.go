package search

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// running is the GUFI commands on this computer whose arguments hold mark.
func running(mark string) (out []string) {
	all, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, f := range all {
		b, _ := os.ReadFile(f)
		s := strings.ReplaceAll(string(b), "\x00", " ")
		if strings.Contains(s, mark) && !strings.Contains(s, ".test") {
			out = append(out, s[:min(len(s), 160)])
		}
	}
	return out
}

// A query stopped, as where a person ticks another library before it has
// answered, ends with its commands: the statement across libraries, and what
// that started here and on a host.
func TestAStoppedQueryEndsItsCommands(t *testing.T) {
	if _, err := os.Stat("/proc/self/cmdline"); err != nil {
		t.Skip("reads /proc")
	}
	e := vtEngine(t)
	for _, c := range []struct{ name, library, mark string }{
		{"here", `"kb"`, "stop-mark-here"}, {"on a host", `"u-proj"`, "stop-mark-there"}, {"across", `"all"`, "stop-mark-across"},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			body := `{"library":` + c.library + `,"sql":"SELECT '` + c.mark + `', count(*) FROM (WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 300000000) SELECT i FROM n)"}`
			ended := make(chan error, 1)
			go func() {
				_, err := e.QueryScope(ctx, []byte(body), libraries.ViewerOf(""), "kb")
				ended <- err
			}()
			seen := func() bool {
				for _, s := range running(c.mark) {
					if strings.Contains(s, "gufi_query") {
						return true
					}
				}
				return false
			}
			for i := 0; !seen(); i++ {
				select {
				case err := <-ended:
					t.Fatalf("ended by itself: %v", err)
				case <-time.After(50 * time.Millisecond):
				}
				if i > 400 {
					t.Fatal("never ran")
				}
			}
			// Long enough that a host's command is stopped, not left to end.
			time.Sleep(3 * time.Second)
			stop()
			select {
			case err := <-ended:
				if err == nil {
					t.Fatal("answered")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("still waiting")
			}
			for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
				left := running(c.mark)
				if len(left) == 0 {
					return
				}
				if time.Now().After(end) {
					t.Fatalf("left running:\n%s", strings.Join(left, "\n"))
				}
			}
		})
	}
}
