package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/speakrail"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows"
)

// On a Studio ACTIVATE started, the service is a run of the speakrail
// workflow on the Studio's host, which the Studio launches as the
// administrator who asks, and which then answers at the default address.
// Nothing about it needs the Studio deployed again.

// voiceWorkflow is the workflow; VOICE_WORKFLOW names another, for a
// platform that cannot read GitHub.
const voiceWorkflow = "github.com/parallelworks/workflows/workflows/speakrail/yamls/general.yaml@canary"

// startGrace is how long a service may take to answer after its run says
// it is up.
const startGrace = 3 * time.Minute

// launcher is what the hosted service takes from the workflows.
type launcher interface {
	Launch(req *http.Request, entry string, inputs any, trust bool) (workflows.Launched, error)
	CallAs(req *http.Request, args ...string) (string, error)
	RunInput(req *http.Request, slug string, path ...string) string
	RunState(slug string) string
}

// asked is what a request of Settings brings along: who asks, the host
// the Studio is on, and whether they approved the workflow's access.
type asked struct {
	req      *http.Request
	resource string
	trust    bool
}

type askedKey struct{}

func withAsked(ctx context.Context, a asked) context.Context {
	return context.WithValue(ctx, askedKey{}, a)
}

// needsTrust is a launch that waits for the person's approval.
type needsTrust struct{ message string }

func (e *needsTrust) Error() string { return e.message }

// hosted is the voice service on a hosted Studio's host.
type hosted struct {
	file     string
	fit      func(ctx context.Context) speakrail.Fit
	answers  func(ctx context.Context) bool
	launcher func() launcher
	wanted   func() bool
	// turn turns voice on or off in the Studio's settings.
	turn func(on bool) error
	// may says why the person may not start or stop it, or "".
	may func(r *http.Request) string
	// run is the Studio's own run, whose host is where the service goes.
	run string

	mu       sync.Mutex
	where    string
	lookedAt time.Time
	seen     *speakrail.Fit
	seenAt   time.Time
	busy     bool
	// told is why the record was said not to read (said).
	told string
}

// voiceRun is the run of the workflow the Studio started (file).
type voiceRun struct {
	Slug     string    `json:"slug"`
	Setup    string    `json:"setup"`
	Resource string    `json:"resource"`
	At       time.Time `json:"at"`
	Stopped  bool      `json:"stopped,omitempty"`
}

var pwURI = regexp.MustCompile(`^pw://[A-Za-z0-9._@-]+(/[A-Za-z0-9._@-]+)?$`)

// hostedManager is the service on this Studio's host.
func hostedManager(a *app.App, answers func(context.Context) bool) *hosted {
	home, _ := os.UserHomeDir()
	return &hosted{
		file: filepath.Join(a.Cfg.IndexBase, "voice-run.json"),
		fit: func(ctx context.Context) speakrail.Fit {
			return speakrail.HostFit(ctx, filepath.Join(home, "pw", "software", "speakrail"))
		},
		answers: answers,
		launcher: func() launcher {
			if r := workflows.Current(); r != nil {
				return r
			}
			return nil
		},
		wanted: func() bool { e := a.Settings.Effective(); return e.VoicePreview && ownAddress(e) },
		turn:   func(on bool) error { return turnVoice(a, on) },
		may: func(r *http.Request) string {
			if !a.Cfg.AuthEnabled() {
				return ""
			}
			return ownersOnly(os.Getenv("STUDIO_UPDATE_OWNERS"), auth.UserOf(r))
		},
		run: os.Getenv("PW_RUN_SLUG"),
	}
}

// ownersOnly is why the person u may not start the service, "" where they
// may. It runs in the account that starts it, and the Studio reads its
// token there, so it is for the people who started the Studio, where the
// deployment names them.
func ownersOnly(owners string, u *auth.User) string {
	names := strings.FieldsFunc(owners, func(r rune) bool { return strings.ContainsRune(", \t\n", r) })
	if len(names) == 0 {
		return ""
	}
	for i, o := range names {
		names[i] = strings.TrimPrefix(o, "user:")
		if u != nil && (strings.EqualFold(names[i], u.Username) || strings.EqualFold(names[i], strings.TrimPrefix(u.ID, "user:"))) {
			return ""
		}
	}
	return "The voice service runs in the account this Studio runs in, so only " + strings.Join(names, " or ") + " can start or stop it."
}

// record is the run the Studio started, nil where there is none. A record
// that is there but cannot be read (its mode, a disk error, not JSON,
// empty) never counts as none: a run it names may go on, so nothing is
// started over it and nothing stopped or removed on a guess, and the
// error says so (notRead). It is read again at the next try.
func (h *hosted) record() (*voiceRun, error) {
	b, err := unread.ReadFile(h.file)
	if errors.Is(err, fs.ErrNotExist) {
		h.said("")
		return nil, nil
	}
	var r voiceRun
	why := ""
	var ue *unread.Error
	switch {
	case errors.As(unread.Of(h.file, b, err, func(b []byte) bool { return json.Unmarshal(b, &r) == nil && r.Slug != "" }), &ue):
		why = ue.Why
	case r.Slug == "":
		why = "it is empty"
	}
	h.said(why)
	if why != "" {
		return nil, notRead(why)
	}
	return &r, nil
}

// notRead is the record not read for why.
type notRead string

func (why notRead) Error() string { return string(why) }

// said says in the log once that the record does not read, for why, or
// that it reads again ("").
func (h *hosted) said(why string) {
	h.mu.Lock()
	was := h.told
	h.told = why
	h.mu.Unlock()
	if why == was {
		return
	}
	if why == "" {
		unread.Show(h.file, nil)
	} else {
		// On the Notices page for administrators, looked at again with
		// the next read.
		unread.Show(h.file, []unread.Held{{File: h.file, Why: why, Title: "voice-run.json could not be read",
			Admin: "voice-run.json in the Studio's data folder, the record of the voice service's run, could not be read (" + why + "). Until it can, the Studio cannot tell whether a run goes on, so no run is started, stopped or removed. Make it readable by the Studio's account, or repair it; or, once you are sure on ACTIVATE that no run of the voice service goes on, remove the file. It is read again at the next try.",
			Again: func() { h.record() }}})
	}
	if unread.Log != nil {
		if why == "" {
			unread.Log(h.file + " reads again")
		} else {
			unread.Log(h.file + " could not be read: " + why + ". No voice service run is started, stopped or removed until it can be read")
		}
	}
}

// cannotTell is the refusal of what needs the record when it is not read:
// did, what was not done, and why the Studio cannot tell.
func cannotTell(did string, err error) error {
	return refused(did + ": voice-run.json in the Studio's data folder, the record of the voice service's run, could not be read (" + err.Error() + "), so the Studio cannot tell whether a run goes on. An administrator can make it readable by the Studio's account, or repair it; or, once it is sure on ACTIVATE that no run of the voice service goes on, remove the file. It is read again at the next try.")
}

func (h *hosted) save(r voiceRun) error {
	b, _ := json.MarshalIndent(r, "", " ")
	tmp := h.file + ".new"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, h.file)
}

func (h *hosted) State(ctx context.Context, fresh bool) speakrail.State {
	st := speakrail.State{State: speakrail.NotSet, Hosted: true, On: h.wanted()}
	rec, err := h.record()
	up := h.answers(ctx)
	if err != nil {
		st.State, st.Detail = speakrail.Failed, cannotTell("Nothing can be started or stopped", err).Error()
		if up {
			st.State = speakrail.Ready
		}
		return st
	}
	if rec == nil {
		if up {
			// Someone runs one here already: the switch is all it takes.
			st.Elsewhere = "A voice service already runs on this Studio's host."
			return st
		}
		f := h.look(ctx, fresh)
		st.Fit, st.Resource = &f, h.resource(ctx)
		return st
	}
	st.Run = rec.Slug
	st.Installed = &speakrail.Installed{Setup: rec.Setup, Label: speakrail.Label(rec.Setup)}
	run := ""
	if l := h.launcher(); l != nil {
		run = l.RunState(rec.Slug)
	}
	switch {
	case rec.Stopped:
		st.State = speakrail.Stopped
	case up:
		st.State = speakrail.Ready
	case run != "" && !workflows.Ended(run):
		st.State, st.Detail = speakrail.Starting, "The speakrail workflow is starting it (run "+rec.Slug+"). The first start downloads the models, which can take half an hour."
	case run == "completed" && time.Since(h.endOf(rec)) < startGrace:
		st.State, st.Detail = speakrail.Starting, "Loading the voice models"
	case run != "" && run != "completed":
		st.State, st.Detail = speakrail.Failed, "Run "+rec.Slug+" of the speakrail workflow ended ("+run+"). Its log on ACTIVATE says why."
	default:
		st.State = speakrail.Stopped
	}
	return st
}

// endOf is when the run was first seen to have ended.
func (h *hosted) endOf(rec *voiceRun) time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lookedAt.Before(rec.At) {
		h.lookedAt = time.Now()
	}
	return h.lookedAt
}

// look is what fits here, as of up to 20 seconds ago.
func (h *hosted) look(ctx context.Context, fresh bool) speakrail.Fit {
	h.mu.Lock()
	seen, at := h.seen, h.seenAt
	h.mu.Unlock()
	if seen != nil && !fresh && time.Since(at) < 20*time.Second {
		return *seen
	}
	f := h.fit(ctx)
	h.mu.Lock()
	h.seen, h.seenAt = &f, time.Now()
	h.mu.Unlock()
	return f
}

// resource is the host the Studio's own run named, "" where it is not
// known.
func (h *hosted) resource(ctx context.Context) string {
	h.mu.Lock()
	where := h.where
	h.mu.Unlock()
	l := h.launcher()
	a, _ := ctx.Value(askedKey{}).(asked)
	if where != "" || h.run == "" || l == nil || a.req == nil {
		return where
	}
	where = l.RunInput(a.req, h.run, "resource_and_execution", "resource")
	if !pwURI.MatchString(where) {
		return ""
	}
	h.mu.Lock()
	h.where = where
	h.mu.Unlock()
	return where
}

// Here is false: conversations go to the service by its address.
func (h *hosted) Here() bool { return false }

// Setup launches the workflow with the setup id on the host asked for.
func (h *hosted) Setup(ctx context.Context, id string) error {
	a, _ := ctx.Value(askedKey{}).(asked)
	h.mu.Lock()
	if h.busy {
		h.mu.Unlock()
		return refused("The voice service is being started already.")
	}
	h.busy = true
	h.mu.Unlock()
	defer func() { h.mu.Lock(); h.busy = false; h.mu.Unlock() }()

	l := h.launcher()
	if l == nil {
		return refused("This Studio runs no workflows.")
	}
	if why := h.may(a.req); why != "" {
		return refused(why)
	}
	where := a.resource
	if where == "" {
		where = h.resource(ctx)
	}
	if !pwURI.MatchString(where) {
		return refused("Choose the host this Studio runs on.")
	}
	rec, err := h.record()
	if err != nil {
		return cannotTell("Nothing was started", err)
	}
	if rec != nil && !rec.Stopped {
		if s := l.RunState(rec.Slug); s != "" && !workflows.Ended(s) {
			return refused("The voice service is being started already.")
		}
	}
	if !h.answers(ctx) {
		f := h.look(ctx, true)
		if id == "" && len(f.Options) > 0 {
			id = f.Options[0].ID
		}
		if !offers(f, id) {
			return refused("That setup does not fit this Studio's host.")
		}
		entry := os.Getenv("VOICE_WORKFLOW")
		if entry == "" {
			entry = voiceWorkflow
		}
		got, err := l.Launch(a.req, entry, jsonv.NewObject("resource", where, "cluster", jsonv.NewObject("scheduler", false),
			"service", jsonv.NewObject("name", "speakrail", "setup", id, "studio", false, "port", h.port())), a.trust)
		switch {
		case err != nil:
			return err
		case got.NeedsTrust:
			return &needsTrust{"The workflow's repository asks for access to your account variables on ACTIVATE (" + strings.Join(got.Permissions, ", ") +
				"). It keeps the access until you revoke it with pw workflows permissions revoke."}
		case got.Slug == "":
			return refused(got.Message)
		}
		if err := h.save(voiceRun{Slug: got.Slug, Setup: id, Resource: where, At: time.Now()}); err != nil {
			return err
		}
	}
	return h.turn(true)
}

func offers(f speakrail.Fit, id string) bool {
	for _, o := range f.Options {
		if o.ID == id {
			return true
		}
	}
	return false
}

// port is where the Studio looks for the service.
func (h *hosted) port() int { return 8770 }

// Cancel is for a setup the Studio runs itself; here Stop ends the run.
func (h *hosted) Cancel() {}

// Start launches the workflow again as it was launched.
func (h *hosted) Start(ctx context.Context) error {
	rec, err := h.record()
	if err != nil {
		return cannotTell("Nothing was started", err)
	}
	if rec == nil {
		return refused("The voice service is not set up here yet.")
	}
	a, _ := ctx.Value(askedKey{}).(asked)
	a.resource = rec.Resource
	return h.Setup(withAsked(ctx, a), rec.Setup)
}

// Stop ends the run where it goes on and deletes the service's endpoint,
// which ends the service.
func (h *hosted) Stop(ctx context.Context) error {
	a, _ := ctx.Value(askedKey{}).(asked)
	rec, err := h.record()
	if err != nil {
		return cannotTell("Nothing was stopped", err)
	}
	l := h.launcher()
	if rec == nil || l == nil || rec.Stopped {
		return nil
	}
	if why := h.may(a.req); why != "" {
		return refused(why)
	}
	if s := l.RunState(rec.Slug); s != "" && !workflows.Ended(s) {
		if _, err := l.CallAs(a.req, "workflows", "runs", "cancel", rec.Slug); err != nil {
			return err
		}
	}
	// Its endpoint (the workflow's service name and the run), which a run
	// that did not get that far does not have.
	if _, err := l.CallAs(a.req, "endpoints", "delete", "speakrail-"+rec.Slug); err != nil && h.answers(ctx) {
		return err
	}
	rec.Stopped = true
	return h.save(*rec)
}

// Remove stops the service and turns voice off. What the workflow
// installed on the host stays, as the workflow's.
func (h *hosted) Remove(ctx context.Context) error {
	if err := h.Stop(ctx); err != nil {
		return err
	}
	if err := h.turn(false); err != nil {
		return err
	}
	if err := os.Remove(h.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Ready is not asked of the service here (Here).
func (h *hosted) Ready(context.Context, func(string)) (string, string, error) {
	return "", "", refused("The voice service runs at its own address.")
}

func (h *hosted) Talking() func() { return func() {} }

func refused(why string) error { return &speakrail.Refusal{Message: why} }

// defaultAnswers is whether a service answers at the default address. One
// that asks for another token is still one that runs.
func (m *Module) defaultAnswers(ctx context.Context) bool {
	u, err := url.Parse(m.settings().VoiceService)
	if err != nil || u.Host == "" || !ownAddress(m.settings()) {
		return false
	}
	// The default address is this host's own, where no person signs in.
	_, err = m.signIn(ctx, &http.Request{}, u)
	return err == nil || errors.Is(err, errRefused)
}
