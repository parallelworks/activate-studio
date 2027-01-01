package transfers

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// madeCmds counts the commands asked of it; it makes none.
type madeCmds struct{ n atomic.Int64 }

func (m *madeCmds) RunOnce(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (remote.Result, error) {
	m.n.Add(1)
	return remote.Result{}, errors.New("not here")
}

func (m *madeCmds) Command(site, key string, argv []string) (Cmd, error) {
	m.n.Add(1)
	return nil, errors.New("not here")
}

func (m *madeCmds) Subsystem(site, key, name string) (Cmd, error) {
	m.n.Add(1)
	return nil, errors.New("not here")
}

// A read, a write, a part and an SFTP session whose time is up make no
// command, so no pipes are left open for the garbage collector.
func TestACallWhoseTimeIsUpMakesNoCommand(t *testing.T) {
	m := &madeCmds{}
	r := &RemoteFS{R: m, SiteID: "box.example.com", Dir: "/data", Name: "Box", Private: true}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Read(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Errorf("read: %v", err)
	}
	if _, err := r.Write(ctx, "a", strings.NewReader("x"), 0, 0o644); !errors.Is(err, context.Canceled) {
		t.Errorf("write: %v", err)
	}
	if err := r.WritePart(ctx, "p", 0, 1, strings.NewReader("x")); !errors.Is(err, context.Canceled) {
		t.Errorf("part: %v", err)
	}
	if _, err := dialSFTP(ctx, m, "box.example.com", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("sftp: %v", err)
	}
	if n := m.n.Load(); n != 0 {
		t.Errorf("%d commands made for calls given up", n)
	}
}
