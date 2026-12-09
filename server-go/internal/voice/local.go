package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/speakrail"
)

// Local is the Speakrail the Studio sets up on this computer
// (package speakrail); tests give their own.
type Local interface {
	State(ctx context.Context, fresh bool) speakrail.State
	// Here is whether it is set up, or being set up.
	Here() bool
	Setup(ctx context.Context, id string) error
	Cancel()
	Start() error
	Stop(ctx context.Context) error
	Remove(ctx context.Context) error
	// Ready starts it where needed and gives its address and token.
	Ready(ctx context.Context, say func(string)) (url, token string, err error)
	Talking() func()
}

// notHere is why a hosted Studio does not set voice up itself: what runs
// on a cluster is launched through ACTIVATE.
const notHere = "On a Studio started from ACTIVATE, the speakrail workflow runs the voice service."

// localManager is this Studio's Speakrail, run by a's lifecycle.
func localManager(a *app.App) *speakrail.Manager {
	data := os.Getenv("STUDIO_DATA_DIR")
	if data == "" {
		data = a.Cfg.IndexBase
	}
	o := speakrail.Options{
		Home: speakrail.Home(data), Log: a.Log,
		Wanted: func() bool { e := a.Settings.Effective(); return e.VoicePreview && ownAddress(e) },
		Installed: func(on bool) error {
			if on {
				// An address saved before would be used in its place.
				return a.Settings.Update(map[string]any{"voicePreview": true, "voiceService": nil})
			}
			return a.Settings.Update(map[string]any{"voicePreview": false})
		},
	}
	if a.Cfg.AuthEnabled() || os.Getenv("PW_PLATFORM_HOST") != "" {
		o.Elsewhere = notHere
	}
	m := speakrail.New(o)
	a.OnStart("voice: stop a Speakrail left running", m.Sweep)
	a.OnStop("voice: stop Speakrail", m.Close)
	a.AddBusy(m.Busy)
	return m
}

// ownAddress is whether no service elsewhere is set.
func ownAddress(e settings.Effective) bool { return e.VoiceService == settings.DefaultVoiceService }

// here is whether conversations go to the Speakrail on this computer: it
// is set up, and no other address is.
func (m *Module) here() bool {
	return m.local != nil && ownAddress(m.settings()) && m.local.Here()
}

// localSocket is the conversation with this computer's Speakrail, which
// starts for it where it does not run. The page is told meanwhile, as the
// service itself tells it that its models load.
func (m *Module) localSocket(w http.ResponseWriter, r *http.Request) {
	srv := websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			defer m.local.Talking()()
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			addr, tok, err := m.local.Ready(ctx, func(s string) {
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if websocket.JSON.Send(ws, map[string]string{"type": "info", "code": "loading", "message": s + "…"}) != nil {
					// The page has gone; Speakrail goes on starting.
					cancel()
				}
			})
			var up *websocket.Conn
			if err == nil {
				var target *url.URL
				if target, err = url.Parse(addr); err == nil {
					up, err = m.dial(ctx, target, bearer(tok))
				}
			}
			if err != nil {
				if ctx.Err() == nil {
					m.log.Warn("voice: no conversation", "err", err.Error())
					_ = websocket.JSON.Send(ws, map[string]any{"type": "error", "error": map[string]string{"code": "host_unavailable", "message": err.Error()}})
				}
				return
			}
			defer up.Close()
			pipe(ctx, ws, up)
		},
	}
	srv.ServeHTTP(hijacker{w}, r)
}

// bearer is tok as the sign-in of a service's live API.
func bearer(tok string) outbound.Credential {
	return outbound.Credential{Header: "Authorization", Value: "Bearer " + tok}
}

// localState is GET /api/voice/local: how this computer's Speakrail
// stands. With check=1 the computer is looked at again.
func (m *Module) localState(w http.ResponseWriter, r *http.Request) {
	if ok, why := m.administers(r); !ok {
		apierr.Write(w, m.log, platform.KbError(403, why))
		return
	}
	if m.local == nil {
		apierr.JSON(w, 200, speakrail.State{State: speakrail.NotSet, Elsewhere: notHere})
		return
	}
	apierr.JSON(w, 200, m.local.State(r.Context(), r.URL.Query().Get("check") == "1"))
}

// localAction is POST /api/voice/local/{action}: setup (with the setup to
// take, or the one that fits best), cancel, start, stop and remove. It
// answers with how Speakrail then stands.
func (m *Module) localAction(w http.ResponseWriter, r *http.Request) {
	if sessions.OtherSite(r, os.Getenv("STUDIO_SELF_URL")) {
		apierr.Write(w, m.log, platform.KbError(403, "This opens only from the Studio's own pages."))
		return
	}
	if ok, why := m.administers(r); !ok {
		apierr.Write(w, m.log, platform.KbError(403, why))
		return
	}
	if m.local == nil {
		apierr.Write(w, m.log, platform.KbError(409, notHere))
		return
	}
	var body struct{ Setup string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		apierr.Write(w, m.log, platform.KbError(400, "invalid request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	var err error
	switch r.PathValue("action") {
	case "setup":
		err = m.local.Setup(ctx, body.Setup)
	case "cancel":
		m.local.Cancel()
	case "start":
		err = m.local.Start()
	case "stop":
		err = m.local.Stop(ctx)
	case "remove":
		err = m.local.Remove(ctx)
	default:
		err = platform.KbError(404, "not found")
	}
	var no *speakrail.Refusal
	if errors.As(err, &no) {
		err = platform.KbError(409, no.Message)
	}
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	apierr.JSON(w, 200, m.local.State(r.Context(), false))
}
