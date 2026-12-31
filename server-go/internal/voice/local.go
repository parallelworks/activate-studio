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

// Local is the voice service the Studio sets up: Speakrail on this computer
// (package speakrail), or the speakrail workflow on a hosted Studio's host
// (hosted); tests give their own.
type Local interface {
	State(ctx context.Context, fresh bool) speakrail.State
	// Here is whether it is set up, or being set up.
	Here() bool
	Setup(ctx context.Context, id string) error
	Cancel()
	Start(ctx context.Context) error
	Stop(ctx context.Context) error
	Remove(ctx context.Context) error
	// Ready starts it where needed and gives its address and token.
	Ready(ctx context.Context, say func(string)) (url, token string, err error)
	Talking() func()
}

// Why a Studio does not set voice up: one that several people sign in to
// without ACTIVATE is run by others than its administrators, and one in a
// scheduler's job may be on another node than the service.
const (
	notHere = "Voice is set up by whoever runs this Studio."
	inAJob  = "This Studio runs in a scheduler's job. Start the speakrail workflow where it can reach the service, and enter the service's address."
)

// localService is the voice service this Studio sets up.
func localService(a *app.App, m *Module) Local {
	if os.Getenv("PW_PLATFORM_HOST") != "" && os.Getenv("PW_RUN_SLUG") != "" {
		if os.Getenv("SLURM_JOB_ID") == "" && os.Getenv("PBS_JOBID") == "" {
			return hostedManager(a, m.defaultAnswers)
		}
		return localManager(a, inAJob)
	}
	if a.Cfg.AuthEnabled() || os.Getenv("PW_PLATFORM_HOST") != "" {
		return localManager(a, notHere)
	}
	return localManager(a, "")
}

// turnVoice turns voice on or off in a's settings. On, an address saved
// before goes, since it would be used in this service's place.
func turnVoice(a *app.App, on bool) error {
	if on {
		return a.Settings.Update(map[string]any{"voicePreview": true, "voiceService": nil})
	}
	return a.Settings.Update(map[string]any{"voicePreview": false})
}

// localManager is this Studio's Speakrail, run by a's lifecycle, unless it
// is elsewhere.
func localManager(a *app.App, elsewhere string) *speakrail.Manager {
	data := os.Getenv("STUDIO_DATA_DIR")
	if data == "" {
		data = a.Cfg.IndexBase
	}
	o := speakrail.Options{
		Home: speakrail.Home(data), Log: a.Log,
		Wanted:    func() bool { e := a.Settings.Effective(); return e.VoicePreview && ownAddress(e) },
		Hold:      a.Settings.Closed,
		Installed: func(on bool) error { return turnVoice(a, on) },
		Elsewhere: elsewhere,
	}
	m := speakrail.New(o)
	a.OnStart("voice: stop a Speakrail left running", m.Sweep)
	a.OnStopWait("voice: stop Speakrail", m.Cut, m.WaitCut)
	a.AddBusyAs("a voice conversation or its setup", m.Busy)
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
	apierr.JSON(w, 200, m.local.State(withAsked(r.Context(), asked{req: r}), r.URL.Query().Get("check") == "1"))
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
	var body struct {
		Setup, Resource string
		Trust           bool
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		apierr.Write(w, m.log, platform.KbError(400, "invalid request"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	ctx = withAsked(ctx, asked{r, body.Resource, body.Trust})
	var err error
	switch r.PathValue("action") {
	case "setup":
		err = m.local.Setup(ctx, body.Setup)
	case "cancel":
		m.local.Cancel()
	case "start":
		err = m.local.Start(ctx)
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
	var ask *needsTrust
	if errors.As(err, &ask) {
		st := m.local.State(ctx, false)
		st.Trust = ask.message
		apierr.JSON(w, 200, st)
		return
	}
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	apierr.JSON(w, 200, m.local.State(ctx, false))
}
