package chat

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// Sign pw code in on <machine> (pwcode/devicesignin.go): the Studio runs
// `pw auth --device` on the machine over pw ssh as the viewer, shows the
// code, and once it is approved and pw there says it is the viewer, has
// the viewer's live sessions there read the sign-in.

// deviceWait is how long a start waits for pw there to print its code.
const deviceWait = 25 * time.Second

// deviceTarget is the cluster, name and key of the machine a device
// sign-in request names, for the viewer.
func (m *Module) deviceTarget(r *http.Request, machine string) (cluster, name, key string, err error) {
	key, ok := m.signInCheckable(r)
	if !ok {
		return "", "", "", pwErr(409, "This Studio signs pw code in only for someone signed in with ACTIVATE here: sign in under Settings, Accounts first.")
	}
	cluster, name, err = m.clusterFor(r, strings.TrimSpace(machine))
	return cluster, name, key, err
}

func (m *Module) pwcodeDeviceRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	// Starts the sign-in, or answers the one already waiting.
	h("POST /api/chat/pwcode/signin/device", func(w http.ResponseWriter, r *http.Request) error {
		if bridgeCrossSite(r) {
			return pwErr(403, "Sign pw code in from this Studio's own pages.")
		}
		b, err := reqbody.Read(r)
		if err != nil {
			return err
		}
		u := user(r)
		if u == nil || u.Username == "" {
			return pwErr(401, "Sign in to sign pw code in.")
		}
		cluster, name, key, err := m.deviceTarget(r, b.Str("machine"))
		if err != nil {
			return err
		}
		d := pwSites().Daemon
		st, err := d.StartDeviceSignIn(cluster, key, u.Username, name, deviceWait, func() {
			// What pw code there could not say while it had no sign-in.
			d.ForgetRefused(d.Remote(cluster, key))
			m.forgetPWCodeAvailability(u.ID)
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			n, failed, err := d.ReauthenticateLive(ctx, cluster, key)
			switch {
			case err != nil:
				m.A.Log.Warn("pw code sign-in: the live sessions were not told", "machine", name, "err", err.Error())
			case len(failed) > 0:
				m.A.Log.Warn("pw code sign-in: some live sessions did not take it", "machine", name, "took", n, "failed", strings.Join(failed, "; "))
			default:
				m.A.Log.Info("pw code sign-in: done", "machine", name, "sessions", n)
			}
		})
		if err != nil {
			return pwErr(409, err.Error())
		}
		m.A.Log.Info("pw code sign-in: started", "user", u.Username, "machine", name, "state", st.State)
		return reqbody.OK(w, st)
	})
	// How it stands, for any tab of the viewer's.
	h("GET /api/chat/pwcode/signin/device", func(w http.ResponseWriter, r *http.Request) error {
		cluster, _, key, err := m.deviceTarget(r, r.URL.Query().Get("machine"))
		if err != nil {
			return err
		}
		st, ok := pwSites().Daemon.DeviceState(cluster, key)
		if !ok {
			return reqbody.OK(w, reqbody.O("state", "none"))
		}
		return reqbody.OK(w, st)
	})
	// Cancel: the pw ssh is ended by its recorded PID.
	h("POST /api/chat/pwcode/signin/device/cancel", func(w http.ResponseWriter, r *http.Request) error {
		if bridgeCrossSite(r) {
			return pwErr(403, "Cancel from this Studio's own pages.")
		}
		b, err := reqbody.Read(r)
		if err != nil {
			return err
		}
		cluster, _, key, err := m.deviceTarget(r, b.Str("machine"))
		if err != nil {
			return err
		}
		st, ok := pwSites().Daemon.CancelDeviceSignIn(cluster, key)
		if !ok {
			return reqbody.OK(w, reqbody.O("state", "none"))
		}
		return reqbody.OK(w, st)
	})
}
