package pwcode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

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
// changes, and only while none of its turns runs: until then it goes on as
// it was started.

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
// it was last started with, so a Studio started again knows.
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

// noteOwnMark keeps the key the own daemon was started with.
func noteOwnMark(state, mark string) {
	_ = os.WriteFile(ownMarkFile(state), []byte(mark), 0o600)
}

// ownMarkStale: the own daemon was started with another key than the one
// it would be started with now, or with one and none is wanted now.
func (s *Service) ownMarkStale() bool {
	state := s.ownState()
	if state == "" {
		return false
	}
	b, err := os.ReadFile(ownMarkFile(state))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	return strings.TrimSpace(string(b)) != keyMark(AccountsKey(s.p))
}

// SettleOwnKey stops the own daemon where it was started with another key
// than the one it would be started with now, and none of its turns runs:
// the next message starts it again. It answers whether it stopped it.
func (s *Service) SettleOwnKey(ctx context.Context) bool {
	if !s.ownMarkStale() {
		return false
	}
	s.ownStart.Lock()
	defer s.ownStart.Unlock()
	if !s.ownMarkStale() {
		return false
	}
	// Found busy a moment ago: not asked again on each request meanwhile.
	if time.Since(s.ownBusyAt) < busyAgain {
		return false
	}
	st := s.Status(ctx, s.own)
	if st == nil {
		// Not running: the next start has the key it should.
		return false
	}
	if s.ownBusy(ctx) {
		s.ownBusyAt = time.Now()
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
	s.ownFailed, s.ownFailedAt = nil, time.Time{}
	if s.ownLog != nil {
		s.ownLog.Info("piko: the Studio's own stopped, to start again with the ACTIVATE key under Settings, Accounts as it is now")
	}
	return true
}

// busyAgain is how long after the own daemon was found busy SettleOwnKey
// asks it again.
var busyAgain = 2 * time.Second

// ownBusy: a turn of the own daemon's runs, or what it runs cannot be read.
func (s *Service) ownBusy(ctx context.Context) bool {
	v, err := s.own.Call(ctx, http.MethodGet, "/v1/sessions", nil, 0)
	if err != nil {
		return true
	}
	rows := jsonv.Arr(v)
	if rows == nil {
		rows = jsonv.Arr(jsonv.Path(v, "sessions"))
	}
	for _, r := range rows {
		if jsonv.String(jsonv.Path(r, "status")) == "running" {
			return true
		}
	}
	return false
}
