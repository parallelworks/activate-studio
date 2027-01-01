package voice

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/speakrail"
	"github.com/parallelworks/activate-studio/server-go/internal/workflows"
)

// fakeLauncher is the workflows: it tells what it was asked.
type fakeLauncher struct {
	did   []string
	state string
	trust bool // whether the workflow's access was approved before
	err   error
}

func (f *fakeLauncher) Launch(_ *http.Request, entry string, inputs any, trust bool) (workflows.Launched, error) {
	if f.err != nil {
		return workflows.Launched{}, f.err
	}
	if !f.trust && !trust {
		return workflows.Launched{NeedsTrust: true, Permissions: []string{"*"}}, nil
	}
	f.did = append(f.did, "run "+entry+" "+string(jsonv.MustMarshal(inputs)))
	f.state = "running"
	return workflows.Launched{Slug: "calm-otter"}, nil
}
func (f *fakeLauncher) CallAs(_ *http.Request, args ...string) (string, error) {
	f.did = append(f.did, strings.Join(args, " "))
	if args[1] == "runs" {
		f.state = "canceled"
	}
	return "", nil
}
func (f *fakeLauncher) RunInput(_ *http.Request, slug string, _ ...string) string {
	if slug == "studio-1" {
		return "pw://ann/gpu"
	}
	return ""
}
func (f *fakeLauncher) RunState(string) string { return f.state }

func hostedFixture(t *testing.T) (h *hosted, l *fakeLauncher, up *bool, on *bool) {
	l, up, on = &fakeLauncher{trust: true}, new(bool), new(bool)
	h = &hosted{
		file: filepath.Join(t.TempDir(), "voice-run.json"),
		fit: func(context.Context) speakrail.Fit {
			return speakrail.Fit{Options: []speakrail.Option{{ID: "nvidia-e4b-16gb"}, {ID: "nvidia-e4b-12gb"}}}
		},
		answers:  func(context.Context) bool { return *up },
		launcher: func() launcher { return l },
		wanted:   func() bool { return *on },
		turn:     func(b bool) error { *on = b; return nil },
		may:      func(*http.Request) string { return "" },
		run:      "studio-1",
	}
	return
}

func TestHostedServiceIsAWorkflowRun(t *testing.T) {
	h, l, up, on := hostedFixture(t)
	ctx := withAsked(t.Context(), asked{req: httptest.NewRequest("POST", "/", nil)})
	if st := h.State(ctx, false); st.State != speakrail.NotSet || !st.Hosted || st.Resource != "pw://ann/gpu" || len(st.Fit.Options) != 2 {
		t.Fatalf("at first: %+v", st)
	}
	if err := h.Setup(ctx, "nvidia-12b-24gb-highctx"); err == nil {
		t.Error("takes a setup that does not fit")
	}
	if err := h.Setup(ctx, ""); err != nil {
		t.Fatal(err)
	}
	want := "run " + voiceWorkflow + ` {"resource":"pw://ann/gpu","cluster":{"scheduler":false},"service":{"name":"speakrail","setup":"nvidia-e4b-16gb","studio":false,"port":8770}}`
	if !slices.Equal(l.did, []string{want}) || !*on {
		t.Errorf("did %q, voice on %v", l.did, *on)
	}
	if st := h.State(ctx, false); st.State != speakrail.Starting || st.Run != "calm-otter" || !strings.Contains(st.Detail, "calm-otter") {
		t.Errorf("starting: %+v", st)
	}
	if err := h.Setup(ctx, ""); err == nil {
		t.Error("starts it twice")
	}
	// The run ends once the service's endpoint is up; the service goes on.
	l.state = "completed"
	if st := h.State(ctx, false); st.State != speakrail.Starting {
		t.Errorf("the run ended and its service does not answer yet: %+v", st)
	}
	*up = true
	if st := h.State(ctx, false); st.State != speakrail.Ready || !st.On {
		t.Errorf("up: %+v", st)
	}
	l.did = nil
	if err := h.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.did, []string{"endpoints delete speakrail-calm-otter"}) {
		t.Errorf("stopping did %q", l.did)
	}
	*up = false
	if st := h.State(ctx, false); st.State != speakrail.Stopped {
		t.Errorf("stopped: %+v", st)
	}
	l.did = nil
	if err := h.Start(ctx); err != nil || len(l.did) != 1 || l.did[0] != want {
		t.Errorf("again: %v, did %q", err, l.did)
	}
	// One still starting is cancelled.
	l.did = nil
	if err := h.Remove(ctx); err != nil {
		t.Fatal(err)
	}
	if rec, err := h.record(); !slices.Equal(l.did, []string{"workflows runs cancel calm-otter", "endpoints delete speakrail-calm-otter"}) || *on || rec != nil || err != nil {
		t.Errorf("removing did %q, voice on %v", l.did, *on)
	}
}

func TestHostedServiceThatFails(t *testing.T) {
	h, l, _, _ := hostedFixture(t)
	ctx := withAsked(t.Context(), asked{req: httptest.NewRequest("POST", "/", nil), resource: "pw://ann/gpu"})
	if err := h.Setup(ctx, ""); err != nil {
		t.Fatal(err)
	}
	l.state = "error"
	if st := h.State(ctx, false); st.State != speakrail.Failed || !strings.Contains(st.Detail, "calm-otter") {
		t.Errorf("%+v", st)
	}
	if err := h.Start(ctx); err != nil {
		t.Errorf("trying again: %v", err)
	}
	h2, l2, _, on := hostedFixture(t)
	l2.err = errors.New("no")
	err := h2.Setup(ctx, "")
	if rec, _ := h2.record(); err == nil || *on || rec != nil {
		t.Errorf("a launch that fails: %v, voice on %v", err, *on)
	}
}

func TestHostedServiceAsksFirst(t *testing.T) {
	h, l, up, on := hostedFixture(t)
	l.trust = false
	req := httptest.NewRequest("POST", "/", nil)
	var ask *needsTrust
	if err := h.Setup(withAsked(t.Context(), asked{req: req}), ""); !errors.As(err, &ask) || !strings.Contains(ask.message, "(*)") || *on || len(l.did) > 0 {
		t.Errorf("%v, did %q, voice on %v", err, l.did, *on)
	}
	if err := h.Setup(withAsked(t.Context(), asked{req: req, trust: true}), ""); err != nil || len(l.did) != 1 {
		t.Errorf("approved: %v, did %q", err, l.did)
	}

	// The host has to be known, and be a name.
	h, l, up, _ = hostedFixture(t)
	h.run = ""
	for _, where := range []string{"", "gpu", "pw://a/b; rm", "pw://a/b/c"} {
		if err := h.Setup(withAsked(t.Context(), asked{req: req, resource: where}), ""); err == nil {
			t.Errorf("takes the host %q", where)
		}
	}
	// Only who the Studio runs as.
	h.may = func(*http.Request) string { return "only ann" }
	if err := h.Setup(withAsked(t.Context(), asked{req: req, resource: "pw://ann/gpu"}), ""); err == nil || err.Error() != "only ann" {
		t.Error(err)
	}
	if len(l.did) > 0 {
		t.Errorf("did %q", l.did)
	}
	// One that runs already is only turned on.
	*up = true
	if st := h.State(t.Context(), false); st.Elsewhere == "" {
		t.Errorf("%+v", st)
	}
}

func TestOwnersOnly(t *testing.T) {
	ann := &auth.User{ID: "user:u1", Username: "Ann.Lee"}
	for owners, ok := range map[string]bool{"": true, "ann.lee": true, "user:Ann.Lee, bo": true, "bo": false, "u1": true} {
		if got := ownersOnly(owners, ann) == ""; got != ok {
			t.Errorf("%q: %v", owners, got)
		}
	}
	if ownersOnly("bo", nil) == "" {
		t.Error("takes nobody")
	}
}

// The approval reaches the page as a question, not as a refusal.
func TestApprovalIsAsked(t *testing.T) {
	s := localStudio(t, "http://127.0.0.1:8770", true, true, &fakeLocal{err: &needsTrust{"It asks for access (*)."}})
	req, _ := http.NewRequest("POST", s.URL+"/api/voice/local/setup", strings.NewReader(`{"setup":"x","resource":"pw://a/b"}`))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b := make([]byte, 400)
	n, _ := res.Body.Read(b)
	if res.StatusCode != 200 || !strings.Contains(string(b[:n]), `"trust":"It asks for access (*)."`) {
		t.Errorf("%d %s", res.StatusCode, b[:n])
	}
}
