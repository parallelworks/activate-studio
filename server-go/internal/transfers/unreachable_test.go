//go:build !windows

package transfers

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// savedRig is a Service with two saved locations, one on port 2222, over
// a real pool whose logins, while refuse is set, say said and end with
// 255, and otherwise run here.
func savedRig(t *testing.T, said string) (*Service, *atomic.Bool) {
	t.Helper()
	var refuse atomic.Bool
	refuse.Store(true)
	p := remote.New(remote.Options{IndexBase: t.TempDir(), Getenv: func(string) string { return "" }, Spawn: func(site, key, command string) *exec.Cmd {
		if refuse.Load() {
			return exec.Command("bash", "-c", "echo '"+said+"' >&2; exit 255")
		}
		return exec.Command("bash", "-c", command)
	}})
	t.Cleanup(p.Close)
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "home", "Downloads"), 0o755)
	data := filepath.Join(dir, "data")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "a.txt"), []byte("a"), 0o644)
	set := DefaultSettings()
	set.SavedLocations = []SavedLocation{
		{ID: "box", Label: "File drop", Host: "ada@box.example.com", Root: data},
		{ID: "disk", Label: "Lab disk", Host: "ada@disk.example.com", Root: data, Port: 2222},
	}
	env := map[string]string{}
	s := New(Deps{
		IndexBase: filepath.Join(dir, "ix"),
		Getenv:    func(k string) string { return env[k] },
		Runner:    PoolRunner{P: p},
		Shell:     PoolRunner{P: p}.RemoteShell,
		Libraries: func(ctx context.Context, v Viewer) []LibraryLoc { return nil },
		Clusters:  func(ctx context.Context, v Viewer) ([]string, error) { return nil, nil },
		Settings:  &MemorySettings{S: set},
		Index:     &recIndex{},
		Home:      filepath.Join(dir, "home"),
	})
	return s, &refuse
}

// A saved location (one that takes SFTP only, or ssh) whose account
// refused the sign-in has no Check: a plan from it, or to it, says what
// it was told and what works there, the key and how to see why, and what
// tries it again, which a run of that plan says too. A copy library's card
// reads back what the location was told alone.
func TestASavedLocationThatRefusedSaysWhatToDo(t *testing.T) {
	s, _ := savedRig(t, "ada@box.example.com: Permission denied (publickey).")
	for _, c := range []struct{ id, label, ssh string }{
		{"box", "File drop", "ssh ada@box.example.com"},
		{"disk", "Lab disk", "ssh -p 2222 ada@disk.example.com"},
	} {
		for _, q := range []Request{
			req(ActionCopy, "saved:"+c.id, []string{"a.txt"}, "computer:Downloads", ""),
			req(ActionCopy, "computer:Downloads", []string{"a.txt"}, "saved:"+c.id, ""),
		} {
			_, err := s.Plan(remote.Act(context.Background(), time.Now()), single, q)
			if err == nil {
				t.Fatalf("%s: a plan", c.label)
			}
			msg := err.Error()
			for _, want := range []string{
				c.label + " cannot be reached: ",
				"Permission denied (publickey).",
				"The account there did not take a key from this computer.",
				"to ~/.ssh/authorized_keys there, or name a key it takes with -i in the location's ssh options",
				"run " + c.ssh + " in a terminal to see why.",
				"Then make the plan again, or press Test on the location in Settings, Transfers.",
			} {
				if !strings.Contains(msg, want) {
					t.Errorf("%s: %q lacks %q", c.label, msg, want)
				}
			}
			if got := SaidOfUnreached(msg); !strings.HasSuffix(got, "Permission denied (publickey).") || strings.Contains(got, "cannot be reached") || strings.Contains(got, "key from") {
				t.Errorf("read back: %q", got)
			}
		}
	}
}

// A plan made while the key was taken, started once it is refused, is not
// started and says to start it again.
func TestARunRefusedAtAStartSaysWhatToDo(t *testing.T) {
	s, refuse := savedRig(t, "ada@box.example.com: Permission denied (publickey).")
	refuse.Store(false)
	p, err := s.Plan(remote.Act(context.Background(), time.Now()), single, req(ActionCopy, "saved:box", []string{"a.txt"}, "computer:Downloads", ""))
	if err != nil {
		t.Fatalf("plan with the key taken: %v", err)
	}
	refuse.Store(true)
	// The sessions the plan opened end, as a master's end takes them.
	s.d.Runner.(PoolRunner).P.Close()
	_, err = s.Start(remote.Act(context.Background(), time.Now()), single, p.ID, "", "")
	if err == nil || !strings.Contains(err.Error(), "File drop cannot be reached: ") || !strings.HasSuffix(err.Error(), "Then start the transfer again, or press Test on the location in Settings, Transfers.") {
		t.Fatalf("start: %v", err)
	}
}

// One that did not answer says to make the plan again once it does,
// or to press Test; a library or another kind of location says nothing
// more than before.
func TestASavedLocationThatDidNotAnswerSaysWhatToDo(t *testing.T) {
	s, _ := savedRig(t, "ssh: connect to host box.example.com port 22: Connection timed out")
	_, err := s.Plan(remote.Act(context.Background(), time.Now()), single, req(ActionCopy, "saved:box", []string{"a.txt"}, "computer:Downloads", ""))
	if err == nil || !strings.HasSuffix(err.Error(), "Connection timed out. Make the plan again once it answers, or press Test on the location in Settings, Transfers.") {
		t.Fatalf("no answer: %v", err)
	}
	if got := SaidOfUnreached(err.Error()); strings.Contains(got, "ake the plan") {
		t.Errorf("read back: %q", got)
	}
	l := Location{Kind: KindLibrary, Why: "ada@box.example.com: Permission denied (publickey)."}
	if got := CannotReach(l, "Rock cores", AgainPlan).Error(); got != "Rock cores cannot be reached: ada@box.example.com: Permission denied (publickey)." {
		t.Errorf("a library: %q", got)
	}
}

// What a copy library's card reads of its location is the same whatever was
// to be done again, and its own look says to press Update now.
func TestACopysLookSaysUpdateNow(t *testing.T) {
	s, _ := savedRig(t, "ssh: connect to host box.example.com port 22: Connection timed out")
	_, err := s.Pull(remote.Act(context.Background(), time.Now()), single, PullRequest{Location: "saved:box", LibraryID: "u-copy", Label: "Seals", Dir: t.TempDir()})
	if err == nil || !strings.HasSuffix(err.Error(), "Connection timed out. Press Update now once it answers, or press Test on the location in Settings, Transfers.") {
		t.Fatalf("pull: %v", err)
	}
	l := Location{Kind: KindSaved, site: "ssh:ada@box.example.com", Why: "Connection timed out"}
	for _, a := range []Again{AgainPlan, AgainStart, AgainAdd, AgainUpdate} {
		if got := SaidOfUnreached(CannotReach(l, "File drop", a).Error()); got != "Connection timed out." {
			t.Errorf("%s: read back %q", a, got)
		}
	}
}
