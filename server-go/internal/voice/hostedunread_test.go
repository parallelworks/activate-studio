package voice

import (
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/speakrail"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A record of the hosted run that cannot be read never counts as none: a
// second run is not started over one that may go on, Stop and Remove say
// they cannot tell which run to end and leave the record, and the state
// says why.
func TestARunRecordNotReadIsNotNone(t *testing.T) {
	for _, c := range []struct {
		name string
		bad  func(file string)
	}{
		{"mode 000", func(f string) { os.Chmod(f, 0) }},
		{"not JSON", func(f string) { os.WriteFile(f, []byte(`{"slug":`), 0o600) }},
		{"empty", func(f string) { os.WriteFile(f, nil, 0o600) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "mode 000" && (runtime.GOOS == "windows" || os.Geteuid() == 0) {
				t.Skip("modes")
			}
			h, l, _, on := hostedFixture(t)
			ctx := withAsked(t.Context(), asked{req: httptest.NewRequest("POST", "/", nil)})
			if err := h.Setup(ctx, ""); err != nil {
				t.Fatal(err)
			}
			c.bad(h.file)
			l.did = nil
			for what, err := range map[string]error{"setup": h.Setup(ctx, ""), "start": h.Start(ctx), "stop": h.Stop(ctx), "remove": h.Remove(ctx)} {
				if err == nil || !strings.Contains(err.Error(), "voice-run.json") || !strings.Contains(err.Error(), "cannot tell") {
					t.Errorf("%s: %v", what, err)
				}
			}
			if len(l.did) != 0 {
				t.Errorf("asked of the workflows: %v", l.did)
			}
			if !*on {
				t.Error("voice turned off")
			}
			if _, err := os.Lstat(h.file); err != nil {
				t.Errorf("the record is gone: %v", err)
			}
			if st := h.State(ctx, false); st.State != speakrail.Failed || !strings.Contains(st.Detail, "voice-run.json") {
				t.Errorf("state: %+v", st)
			}
			var held []unread.Held
			for _, x := range unread.HeldFiles() {
				if x.File == h.file {
					held = append(held, x)
				}
			}
			if len(held) != 1 || !strings.Contains(held[0].Admin, "no run is started, stopped or removed") || held[0].Again == nil {
				t.Fatalf("on the Notices page: %+v", held)
			}
			os.Chmod(h.file, 0o600)
			os.WriteFile(h.file, []byte(`{"slug":"run1"}`), 0o600)
			held[0].Again()
			for _, x := range unread.HeldFiles() {
				if x.File == h.file {
					t.Errorf("still held once it reads: %+v", x)
				}
			}
		})
	}
}
