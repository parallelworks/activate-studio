package libapi

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The shared library read as the person: a reading past its limit says the
// system did not answer in time, whether the request's time ran out or the
// command's own limit did; a sentence made once is the same made again;
// and an unnamed failure shows what the system said to an administrator
// alone, also after passing through a mapping that did not know who asked.
func TestAsPersonSentences(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": dir, "STUDIO_NODE": "off", "KB_ROOT": filepath.Join(dir, "kb")}
	cfg, _ := config.Load(func(k string) string { return env[k] })
	s := &Service{a: app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)}
	lib := kb.Library{AsPerson: true, Site: "pw://someone/home", Label: "Shared library"}
	for _, err := range []error{
		apierr.New(504, "home: the command did not finish in 120 s"),
		fmt.Errorf("reading: %w", context.DeadlineExceeded),
	} {
		got := s.asPersonErrFor(lib, err, false)
		if !strings.Contains(got.Error(), "did not answer in time") {
			t.Errorf("%v: %v", err, got)
		}
		if again := s.asPersonErrFor(lib, got, true); again.Error() != got.Error() {
			t.Errorf("made again: %v, was %v", again, got)
		}
	}
	for folder, want := range map[string]string{"/tmp": "in the temporary folder /tmp:", "": "in its temporary folder ($TMPDIR, else /tmp):"} {
		gone := fmt.Errorf("reading: %w", remote.LoopFolderGone("home", folder))
		if got := s.asPersonErrFor(lib, gone, false); !strings.Contains(got.Error(), "Your account's session on home, where Shared library is, could not keep its folder "+want) || !strings.Contains(got.Error(), "full, or is cleaned while it is in use") {
			t.Errorf("a session that loses its folder in %q: %v", folder, got)
		}
	}
	for what, reason := range map[string]error{
		"Your account's login on home, where Shared library is, prints too much": remote.ErrLoginPrintsTooMuch,
		"You have no account on home, where Shared library is":                   apierr.New(502, "home: error: SSH username is not set"),
	} {
		resting := fmt.Errorf("reading: %w", remote.RestingError(reason, 39100*time.Millisecond))
		got := s.asPersonErrFor(lib, resting, false)
		if !strings.Contains(got.Error(), what) || !strings.HasSuffix(got.Error(), ". The Studio logs in again in 40 seconds.") || strings.Count(got.Error(), "logs in again") != 1 {
			t.Errorf("in a rest, %v: %v", reason, got)
		}
	}
	loud := fmt.Errorf("reading: %w", remote.ErrLoginPrintsTooMuch)
	if got := s.asPersonErrFor(lib, loud, false); !strings.Contains(got.Error(), "Your account's login on home, where Shared library is, prints too much") || !strings.Contains(got.Error(), ".bashrc") {
		t.Errorf("a login that prints too much: %v", got)
	}
	odd := apierr.New(502, "odd trouble")
	once := s.asPersonErrFor(lib, odd, false)
	if strings.Contains(once.Error(), "odd trouble") {
		t.Errorf("an unnamed failure to someone who does not administer: %v", once)
	}
	if admin := s.asPersonErrFor(lib, once, true); !strings.Contains(admin.Error(), "odd trouble") {
		t.Errorf("the same to an administrator, after a mapping that did not know: %v", admin)
	}
	if other := s.asPersonErrFor(lib, once, false); other.Error() != once.Error() {
		t.Errorf("made again for someone who does not administer: %v", other)
	}
}
