package pwcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// An ACTIVATE key saved under Settings, Accounts turns piko on, as that page
// says, on a Studio without sign-in where nothing else does: no key in the
// Studio's environment and no sign-in of pw's for the Studio's platform. The
// key is the person's own, for this Studio's platform only. It reaches pw as
// PW_API_KEY in the environment of the Studio's own daemon alone (the one it
// runs beside the account's, with a state folder of its own), with
// PW_PLATFORM_HOST set to the Studio's host (platform.EnvironFor): never on
// a command line, in a log, or in pw's config or sign-ins. New chats go to
// that daemon while the key is what turns piko on; a chat stays on the
// daemon its session is in. The endpoint daemon never gets it.
//
// The own daemon is started again with the key, or without it, when that
// changes, and only while it has nothing a stop would cut off (ownBusy):
// until then it goes on as it was started. One the Studio did not start
// (pw in a terminal started it, with a command the Studio showed) is
// started again the same way while the key is what turns piko on, as its
// environment cannot be read.

// AccountsKey is the ACTIVATE key saved under Settings, Accounts where it is
// what turns piko on here (above), "" otherwise. A key that names another
// platform than the Studio's is not it (AccountsKeyElsewhere).
func AccountsKey(p *platform.Platform) string {
	k := savedKey(p)
	if k == "" {
		return ""
	}
	if h := KeyHost(k); h != "" && platform.NormalizeHost(h) != platform.NormalizeHost(p.StudioHost()) {
		return ""
	}
	return k
}

// AccountsKeyOn: the key saved under Settings, Accounts is what turns piko
// on here, and the Studio can run a daemon of its own to give it to.
func (s *Service) AccountsKeyOn() bool { return s.ownState() != "" && AccountsKey(s.p) != "" }

// AccountsKeyElsewhere is the platform a key saved under Settings, Accounts
// names where it is not the Studio's and would otherwise turn piko on, ""
// otherwise.
func AccountsKeyElsewhere(p *platform.Platform) string {
	k := savedKey(p)
	if k == "" {
		return ""
	}
	if h := KeyHost(k); h != "" && platform.NormalizeHost(h) != platform.NormalizeHost(p.StudioHost()) {
		return h
	}
	return ""
}

// savedKey is the one owner's saved ACTIVATE key, where nothing else turns
// piko on: sign-in off, the pw CLI in use, the gateway a platform's, and no
// key in the environment or sign-in of pw's for it (GatewayKey).
func savedKey(p *platform.Platform) string {
	if p == nil || p.AuthEnabled() || p.Stopped() || p.OwnKeys == nil || !p.PlatformGateway() || p.StudioHost() == "" || p.GatewayKey() != "" {
		return ""
	}
	k, _ := p.OwnKeys(nil, platform.SingleOwner)
	if k == nil || k.BaseURL != "" {
		return ""
	}
	return strings.TrimSpace(k.Key)
}

// keyMark names a key without holding it: "" for none.
func keyMark(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("studio own daemon key\x00" + key))
	return hex.EncodeToString(sum[:8])
}

// ownMarkFile keeps, in the own daemon's state folder, which key (keyMark)
// it was last started with and the pid it had, so a Studio started again
// knows.
func ownMarkFile(state string) string { return filepath.Join(state, "studio-key-mark") }

// ownStartEnv is the environment the own daemon is started with: its state
// folder, and the Accounts key where it is what turns piko on.
func (s *Service) ownStartEnv(state string) (map[string]string, string) {
	env := map[string]string{"XDG_STATE_HOME": state}
	key := AccountsKey(s.p)
	if key != "" {
		env["PW_API_KEY"] = key
	}
	return env, keyMark(key)
}

// noteOwnMark keeps the key the own daemon was started with, and its pid.
func noteOwnMark(state, mark string, pid int) {
	_ = os.WriteFile(ownMarkFile(state), []byte(mark+" "+strconv.Itoa(pid)), 0o600)
}

// readOwnMark is what noteOwnMark kept in state: the key mark ("" for no
// key) and the pid, as written. The mark is "<key mark> <pid>", and with
// no key its first field is empty (" 2794"): only the line's end is taken
// off, never its front, or that pid would read as the mark. err is the
// file's, os.ErrNotExist where none was kept.
func readOwnMark(state string) (mark, pid string, err error) {
	b, err := os.ReadFile(ownMarkFile(state))
	if err != nil {
		return "", "", err
	}
	mark, pid, _ = strings.Cut(strings.TrimRight(string(b), "\r\n"), " ")
	return mark, pid, nil
}

// ownKeyHost is the platform of the Studio's own daemon with status st
// where the Studio started it with the key saved under Settings, Accounts:
// the mark beside its state names that key and the pid that answers. pw
// writes its version over its environment, so the key it was given cannot
// be read back from its process, and the login's variables and pw's
// contexts say nothing of it. "" otherwise, and for a key that names no
// platform: such a daemon is judged as any other.
func (s *Service) ownKeyHost(st *jsonv.Object) string {
	pid := pidOf(st)
	key := AccountsKey(s.p)
	state := s.ownState()
	if pid <= 1 || key == "" || state == "" {
		return ""
	}
	mark, was, err := readOwnMark(state)
	if err != nil || mark != keyMark(key) || was != strconv.Itoa(pid) {
		return ""
	}
	return platform.NormalPlatformHost(KeyHost(key))
}

// ownMarkStale: the own daemon was started with another key than the one
// it would be started with now, or with one and none is wanted now; or,
// with pid (the running one's, 0 for not asked) and a key wanted, it is
// not the one the Studio started.
func (s *Service) ownMarkStale(pid int) bool {
	stale, _ := s.ownMarkStaleWhy(pid)
	return stale
}

// ownMarkStaleWhy is ownMarkStale, and whether it is so only as the pid is
// not the one the Studio started.
func (s *Service) ownMarkStaleWhy(pid int) (bool, bool) {
	state := s.ownState()
	if state == "" {
		return false, false
	}
	mark, was, err := readOwnMark(state)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, false
	}
	want := keyMark(AccountsKey(s.p))
	if mark != want {
		return true, false
	}
	other := want != "" && pid > 0 && was != strconv.Itoa(pid)
	return other, other
}

// SettleOwnKey stops the own daemon where it was started with another key
// than the one it would be started with now, and it has nothing a stop
// would cut off: the next message starts it again. It answers whether it
// stopped it. Each request to the own daemon asks it; the daemon itself is
// asked only where the mark says so.
func (s *Service) SettleOwnKey(ctx context.Context) bool { return s.settleOwnKey(ctx, false) }

// settleOwnKey is SettleOwnKey; asked, it also asks the daemon its pid,
// to start again one the Studio did not start (EnsureDaemon does).
func (s *Service) settleOwnKey(ctx context.Context, asked bool) bool {
	if !asked && !s.ownMarkStale(0) {
		s.ownWaits.Store(false)
		return false
	}
	s.ownStart.Lock()
	defer s.ownStart.Unlock()
	if !asked && !s.ownMarkStale(0) {
		s.ownWaits.Store(false)
		return false
	}
	// Found busy a moment ago: not asked again on each request meanwhile.
	if time.Since(s.ownBusyAt) < busyAgain {
		return false
	}
	s.ownWaits.Store(false)
	st := s.Status(ctx, s.own)
	if st == nil {
		// Not running: the next start has the key it should.
		return false
	}
	stale, other := s.ownMarkStaleWhy(pidOf(st))
	if !stale {
		return false
	}
	// One the Studio did not start is stopped once for a key: pw in a
	// terminal starts one again at the next message typed there, and it
	// is not stopped under that terminal over and over.
	want := keyMark(AccountsKey(s.p))
	if other && s.ownOtherStopped == want {
		return false
	}
	// What it refused under the key it was started with is not kept as
	// the answer under the key there is now (ensureOwn keeps a failure a
	// minute).
	s.ownFailed, s.ownFailedAt = nil, time.Time{}
	if s.ownBusy(ctx, st) {
		s.ownBusyAt = time.Now()
		s.ownWaits.Store(true)
		return false
	}
	old := pidOf(st)
	if _, err := s.own.Call(ctx, http.MethodPost, "/v1/shutdown", nil, stopLimit); err != nil && !notRunning(err) {
		var de *DaemonError
		if !errors.As(err, &de) || !de.Unreached {
			return false
		}
	}
	for until := time.Now().Add(stopLimit); old > 1 && s.daemonAlive(old); {
		if time.Now().After(until) || ctx.Err() != nil {
			return false
		}
		time.Sleep(100 * time.Millisecond)
	}
	if other {
		s.ownOtherStopped = want
	}
	s.ownFailed, s.ownFailedAt = nil, time.Time{}
	if s.ownLog != nil {
		s.ownLog.Info("piko: the Studio's own stopped, to start again with the ACTIVATE key under Settings, Accounts as it is now")
	}
	return true
}

// busyAgain is how long after the own daemon was found busy SettleOwnKey
// asks it again.
var busyAgain = 2 * time.Second

// ownBusy: the own daemon, with status st, has something a stop would cut
// off, or what it has cannot be read (busyWith). Where the platform check
// alone refuses its sessions (it does not say which platform it runs on,
// or names another), its status, which the check lets through, decides:
// busy there and false is idle, busy true or missing is busy. Its key
// changing is what would start it on the Studio's platform, so waiting
// for its sessions to be read would wait for ever.
func (s *Service) ownBusy(ctx context.Context, st *jsonv.Object) bool {
	return busyRead(ctx, s.own, st, true)
}

// ownWaitsWhy is what the page is told while the own daemon, refused by
// the platform check, is left running until it is idle.
const ownWaitsWhy = "piko on this computer is finishing what it was doing: a turn, an approval or a question waiting for an answer, or work left running in the background. It starts again with the ACTIVATE key under Settings, Accounts as it is now once that is done."

// OwnWaitsError is the own daemon refused by the platform check while it
// is left to finish what it is doing, to start again with the key saved
// under Settings, Accounts as it is now (ownBusy).
type OwnWaitsError struct{}

func (e *OwnWaitsError) Error() string { return ownWaitsWhy }

// Unwrap gives the routes the status and the words to answer with.
func (e *OwnWaitsError) Unwrap() error { return apierr.New(http.StatusConflict, "%s", ownWaitsWhy) }

// OwnWaits is the OwnWaitsError in err, or nil.
func OwnWaits(err error) *OwnWaitsError {
	var w *OwnWaitsError
	if errors.As(err, &w) {
		return w
	}
	return nil
}

// ownWaitsFor is err, the own daemon's, or where the platform check
// refused it while SettleOwnKey last found it busy, OwnWaitsError: what
// the page says then is that it waits, not which platform it is on.
func (s *Service) ownWaitsFor(err error) error {
	if err != nil && s.ownWaits.Load() && OnAnotherPlatform(err) != nil {
		return &OwnWaitsError{}
	}
	return err
}

// Busy: the daemon c reaches has something a stop would cut off, or what
// it has cannot be read, by the rule the own daemon's key change waits on
// (busyWith); false where none answers.
func (s *Service) Busy(ctx context.Context, c Client) bool {
	st := s.Status(ctx, c)
	if st == nil {
		return false
	}
	return busyWith(ctx, c, st)
}

// busyWith: the daemon c reaches, with status st, has something a stop
// would cut off, or what it has cannot be read. Its status's busy is
// piko's own rule, the one its idle stop and its move to a newer pw go by:
// a turn, an approval or a question waiting for an answer, a queued
// message, a goal, a schedule, a subagent, a command or a monitor left
// running in the background. And a session listed with any status but
// idle (what piko also gives one not loaded) counts, a word not known here
// included: a background command reads as running there.
func busyWith(ctx context.Context, c Client, st *jsonv.Object) bool {
	return busyRead(ctx, c, st, false)
}

// busyRead is busyWith; byStatus, a refusal of the platform check's for
// its sessions goes by its status alone (ownBusy).
func busyRead(ctx context.Context, c Client, st *jsonv.Object, byStatus bool) bool {
	b, said := jsonv.Path(st, "busy").(bool)
	if said && b {
		return true
	}
	v, err := c.Call(ctx, http.MethodGet, "/v1/sessions", nil, 0)
	if err != nil {
		return !(byStatus && said && OnAnotherPlatform(err) != nil)
	}
	rows := jsonv.Arr(v)
	if rows == nil {
		rows = jsonv.Arr(jsonv.Path(v, "sessions"))
	}
	for _, r := range rows {
		if jsonv.String(jsonv.Path(r, "status")) != "idle" {
			return true
		}
	}
	return false
}
