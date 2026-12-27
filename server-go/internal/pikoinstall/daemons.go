package pikoinstall

import (
	"context"
	"debug/buildinfo"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// Daemon is one piko daemon the Studio runs turns in. An update and a
// removal look at every one: none may be cut short, and none may go on
// running a program that is gone or old.
type Daemon struct {
	Name string
	// State is what it says of itself; nil where none answers.
	State func(ctx context.Context) *DaemonState
	// Turns is how many turns run in it, approvals waited on included.
	Turns func(ctx context.Context) (int, error)
	// Busy: it has something a stop would cut off, by piko's own rule
	// (pwcode's Busy): more than a turn, a command left running in the
	// background say. Nil where only Turns is known.
	Busy func(ctx context.Context) bool
	// Stop asks it to stop and returns once it has; its sessions stay
	// saved. Start starts it again, from the pw found.
	Stop  func(ctx context.Context) error
	Start func(ctx context.Context) error
}

// DaemonState is a daemon's own account of itself.
type DaemonState struct {
	// Version is the build it runs: pw's, for a pw's piko.
	Version  string
	PID      int
	Sessions int
}

// daemonStopLimit bounds a daemon's stop.
var daemonStopLimit = 60 * time.Second

// daemons is the list: tests give their own.
func (m *Module) daemons() []Daemon {
	if m.Daemons != nil {
		return m.Daemons()
	}
	sites := agentsites.Current()
	if sites == nil || sites.Daemon == nil {
		return nil
	}
	return daemonsFrom(sites.Daemon)
}

// daemonSource is what pwcode gives of this host's daemons: a client for
// each, its status, and its start.
type daemonSource interface {
	Account() pwcode.Client
	Own() pwcode.Client
	Endpoint() pwcode.Client
	Status(ctx context.Context, c pwcode.Client) *jsonv.Object
	Busy(ctx context.Context, c pwcode.Client) bool
	EnsureDaemon(ctx context.Context) (*jsonv.Object, error)
	EnsureOwn(ctx context.Context) (*jsonv.Object, error)
	EnsureEndpoint(ctx context.Context) (*jsonv.Object, error)
}

// daemonsFrom is this host's three daemons, each by its own client: the
// account's (pw's own state folder), the Studio's own (owndaemon.go) and
// the endpoints' (endpointdaemon.go). All three run the pw found, so an
// update and a removal look at each; one that does not answer is passed
// over. Each is started again as the Studio starts it.
func daemonsFrom(src daemonSource) []Daemon {
	return []Daemon{
		daemonAt("piko", src, src.Account(), src.EnsureDaemon),
		daemonAt("the Studio's own piko", src, src.Own(), src.EnsureOwn),
		daemonAt("the endpoints' piko", src, src.Endpoint(), src.EnsureEndpoint),
	}
}

// daemonAt is the daemon c reaches.
func daemonAt(name string, src daemonSource, c pwcode.Client, ensure func(ctx context.Context) (*jsonv.Object, error)) Daemon {
	state := func(ctx context.Context) *DaemonState {
		st := src.Status(ctx, c)
		if st == nil {
			return nil
		}
		pid, _ := jsonv.Num(jsonv.Path(st, "pid"))
		n, _ := jsonv.Num(jsonv.Path(st, "sessions"))
		return &DaemonState{Version: jsonv.Str(jsonv.Path(st, "version")), PID: int(pid), Sessions: int(n)}
	}
	return Daemon{
		Name:  name,
		State: state,
		Busy:  func(ctx context.Context) bool { return src.Busy(ctx, c) },
		Turns: func(ctx context.Context) (int, error) {
			if state(ctx) == nil {
				return 0, nil
			}
			v, err := c.Call(ctx, http.MethodGet, "/v1/sessions", nil, 10*time.Second)
			if err != nil {
				return 0, errors.New(name + " did not say what it is running: " + err.Error())
			}
			n := 0
			for _, s := range jsonv.Arr(v) {
				switch jsonv.Str(jsonv.Path(jsonv.Obj(s), "status")) {
				case "running", "awaiting_approval":
					n++
				}
			}
			return n, nil
		},
		Stop: func(ctx context.Context) error {
			was := state(ctx)
			if was == nil {
				return nil
			}
			if _, err := c.Call(ctx, http.MethodPost, "/v1/shutdown", nil, 10*time.Second); err != nil {
				return err
			}
			until := time.Now().Add(daemonStopLimit)
			for {
				now := state(ctx)
				if now == nil || now.PID != was.PID {
					return nil
				}
				if time.Now().After(until) {
					return errors.New("it did not stop within a minute")
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(250 * time.Millisecond):
				}
			}
		},
		Start: func(ctx context.Context) error {
			_, err := ensure(ctx)
			return err
		},
	}
}

// turnsRunning is how many turns run in all of them; none where none answers.
func (m *Module) turnsRunning(ctx context.Context) (int, error) {
	n := 0
	for _, d := range m.daemons() {
		k, err := d.Turns(ctx)
		if err != nil {
			return 0, err
		}
		n += k
	}
	return n, nil
}

// stopDaemons stops every one that answers, each looked at once more just
// before: one where a turn began meanwhile is left running, and nothing
// after it is stopped. piko's own stop has no "only while idle", so what
// is left is the moment between that look and the stop.
func (m *Module) stopDaemons(ctx context.Context) error {
	for _, d := range m.daemons() {
		if d.State(ctx) == nil {
			continue
		}
		n, err := d.Turns(ctx)
		if err != nil {
			return err
		}
		if n > 0 {
			return &TurnsRunning{N: n}
		}
		if err := d.Stop(ctx); err != nil {
			return &notStopped{name: d.Name, err: err}
		}
	}
	return nil
}

type notStopped struct {
	name string
	err  error
}

func (e *notStopped) Error() string { return e.name + " did not stop: " + e.err.Error() }

// pikoVersionOf is the piko a pw carries, read from the program's build
// record (pw names its piko module there; piko's own build is piko); ""
// where it does not say. Kept by the file's time and size, as versionOf.
func pikoVersionOf(path string) string {
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if s, ok := pikoVersions.Load(path); ok {
		if s.(versionSeen).same(fi) {
			return s.(versionSeen).v
		}
	}
	v := ""
	if bi, err := buildinfo.ReadFile(path); err == nil {
		if bi.Main.Path == pikoModule {
			v = bi.Main.Version
		}
		for _, d := range bi.Deps {
			if d.Path == pikoModule {
				v = d.Version
				if d.Replace != nil && d.Replace.Version != "" {
					v = d.Replace.Version
				}
			}
		}
	}
	if v == "(devel)" {
		v = ""
	}
	pikoVersions.Store(path, versionSeen{fi: fi, mod: fi.ModTime(), size: fi.Size(), v: v})
	return v
}

const pikoModule = "github.com/parallelworks/piko"
