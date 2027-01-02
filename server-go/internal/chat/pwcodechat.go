package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/extensions"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/keycookie"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// pw code as the chat engine. A conversation answered by pw code keeps one
// pw code session (conversations.PWCodeLink): each message the person sends
// goes to that session, and the session's events stream back into the chat
// as the reply. The session has remote control on, so it also shows in PW
// Code on the web, and it carries this Studio's MCP server with a token
// sealed for the person, so its library tools search and read what they
// may.
//
// Whose pw code runs it: on a Studio one person uses, this host's daemon
// (the person's own account). Where sign-in is on, the person's own daemon
// on the Studio's cluster, reached with their own ACTIVATE sign-in or key,
// never the Studio's account. With no credential of theirs, pw code chat
// is not offered.

const (
	engineStudio = "studio"
	enginePWCode = "pwcode"
	engineAuto   = "auto"

	chatTokenPrefix = "studio-chat."
	chatTokenKind   = "chat-mcp"
	chatTokenTTL    = 7 * 24 * time.Hour
	// pwcodeTurnLimit bounds one turn the Studio follows.
	pwcodeTurnLimit = 4 * time.Hour
	// pwcodeContextTurns and pwcodeContextChars bound what a session is
	// told of the conversation it has not seen.
	pwcodeContextTurns = 12
	pwcodeContextChars = 2000
)

// pwState is the engine's state on the module.
type pwState struct {
	sealOnce sync.Once
	seal     *keycookie.Sealer

	// sendStarts are the sends waiting for this computer's daemon to
	// start, by session, all of them (two windows can each send one)
	// (pwcodesendstart.go).
	startsMu   sync.Mutex
	sendStarts map[string][]*startWait
	// heldSteers are the steers whose wait was ended, by session: piko's
	// view sends a refused steer on as a message, which is refused once.
	heldSteers map[string][]heldSteer

	mu    sync.Mutex
	avail map[string]pwAvail
	// now is the clock the kept answers are timed by; nil is time.Now.
	now func() time.Time
	// checking is, by viewer, the check of avail running now.
	checking map[string]*availFlight
	// down is, by site, why pw code last could not reach the Studio's tools.
	down map[string]pwAvail
	// turns is the turns the Studio follows in each conversation that has
	// any: the one that runs, then those whose messages wait for it.
	turns map[string][]*pwTurn
	// steerLanded is when each steer's frame said it landed or was taken
	// back, by session, note id and turn, for a moment (pwcodesteers.go).
	steerLanded map[string]time.Time
	// sending is the sends under a name on their way, and answers the
	// daemon's answers to them, by chat and name (pwcodesendid.go).
	sending map[string]chan struct{}
	answers map[string]sentAnswer
	// queueGrace is how long a steer left in a chat's queue waits for the
	// page to send it (pwcodesteers.go); 0 is queueGraceDefault.
	queueGrace time.Duration
	// queuedAt is when each chat's queue of steers was last kept.
	queuedAt map[string]time.Time
	// here is, by viewer, the daemon their pw code chat reached a moment
	// ago, for the Code page's reads.
	here map[string]pwHereAt
	// limits is, by viewer, the last limit piko on this computer gave the
	// Studio (pwcodelimitnow.go).
	limits map[string]string
	// needs is whether the viewer's pw code has no model of its own.
	needs map[string]pwNeedsAt
	// commands is pw code's own commands, by release; releases is the one
	// on each of the viewer's machines, as the platform last listed it.
	commands *pwCommandStore
	// last is the model each person chose last.
	last *lastModelStore
	// engine is the engine last chosen on a Studio of one.
	engine   *engineKeptStore
	releases map[string]string
	// sections: what the Studio's section of AGENTS.md was last written as, by
	// person, machine and folder.
	sections map[string]string
	// relays is which cluster each machine the relay reaches is, and what
	// its pw code was refused for last (pwcodeplatform.go).
	relays map[string]*relayMachineSeen
	// held is when each chat's session was last checked for another pw
	// code holding it (holderCheck).
	held map[string]time.Time
	// stamped is the last time an id was made of (stamp).
	stamped atomic.Int64
	// waitCheck is watchWait's, for a test.
	waitCheck time.Duration
	// bg is the work past the request that began it: what writes to the
	// chats, and what asks piko (a turn's events, a rename, an interrupt,
	// who a daemon is).
	bg sync.WaitGroup
	// starts is the messages on their way to their session, by
	// conversation, in their order (pwcodestarting.go); order keeps a
	// chat's messages and their starts in one order.
	starts map[string][]*pwStart
	order  sync.Mutex
	// filled is when each chat was last filled from its session as it was
	// opened (fillOnOpen), by chat and session; filling, the fills on
	// their way, by chat, each closed when it is done.
	filled  map[string]time.Time
	filling map[string]chan struct{}
	// feedTold is when each page and cursor was told its session's feed
	// cannot be replayed from it (pwcodefeedtold.go).
	feedTold map[string]time.Time
	// lostRead is the chats' last turns the session was read for as the
	// chat was opened, by chat and message (settleLostOnOpen).
	lostRead map[string]bool
	// looking is the chats whose session's end is being read for the
	// list, and looked when each session was saved as it was last read
	// (pwcodelook.go); turned counts, by whose pages show the chat, the
	// chats' last turns such reads moved.
	looking map[string]bool
	looked  map[string]time.Time
	turned  map[string]int
}

// following: the Studio still follows a turn in the conversation.
func (m *Module) following(convID string) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	_, ok := m.pw.turns[convID]
	return ok
}

func (m *Module) follow(t *pwTurn) {
	m.pw.mu.Lock()
	if m.pw.turns == nil {
		m.pw.turns = map[string][]*pwTurn{}
	}
	ts := m.pw.turns[t.convID]
	if len(ts) > 0 {
		t.ahead = ts[len(ts)-1]
	}
	m.pw.turns[t.convID] = append(ts, t)
	m.pw.mu.Unlock()
}

func (m *Module) unfollow(t *pwTurn) {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	left := slices.DeleteFunc(m.pw.turns[t.convID], func(x *pwTurn) bool { return x == t })
	if len(left) == 0 {
		delete(m.pw.turns, t.convID)
		return
	}
	m.pw.turns[t.convID] = left
}

// stamp is the time in milliseconds for a message's id, later than any
// before it: two messages may come within one.
func (s *pwState) stamp() string {
	for {
		was := s.stamped.Load()
		now := max(time.Now().UnixMilli(), was+1)
		if s.stamped.CompareAndSwap(was, now) {
			return strconv.FormatInt(now, 10)
		}
	}
}

// running is the turn of the conversation's that runs, or nil; s.mu is held.
func (s *pwState) running(convID string) *pwTurn {
	if ts := s.turns[convID]; len(ts) > 0 {
		return ts[0]
	}
	return nil
}

type pwAvail struct {
	why string
	// barred: pw code is not for this viewer here (no ACTIVATE sign-in of
	// theirs, or none set up for this Studio), as against pw code being
	// down or failing, which the Studio assistant does not answer for.
	barred bool
	// stalled: piko did not answer in time, or did not start in time
	// (pikoAnswer.stalled).
	stalled bool
	// endpoint: the answer is piko's on an endpoint of its own here
	// (pikoAnswer.endpoint).
	endpoint bool
	// activateWhy, accountWhy: pikoAnswer's.
	activateWhy, accountWhy string
	at                      time.Time
	// ttl is how long the answer holds for the page's own reads: a minute;
	// a failed start 15 seconds, or 5 minutes on a machine reached over pw
	// ssh (keepOfFailure). A person's press asks afresh what failed.
	ttl time.Duration
	// cli is whether this computer gave the Studio an ACTIVATE credential
	// then (studioSignedIn): the pw CLI signed in or out at a terminal
	// tells the Studio nothing, so a read that finds it changed asks again.
	cli bool
	// pw is where pw was then, and which file (pwStamp): a read that finds
	// it changed asks again.
	pw string
	// ep is whether piko answered here with an endpoint and no sign-in then
	// (endpointOnlyHere): an install or an endpoint added asks again.
	ep bool
}

func (m *Module) pwSealer() *keycookie.Sealer {
	m.pw.sealOnce.Do(func() { m.pw.seal = keycookie.New(m.A.Cfg.IndexBase) })
	return m.pw.seal
}

// chatToken is what a pw code chat session's MCP bearer seals: the person
// it acts for (nil on a Studio without sign-in), the conversation, and
// when it stops working. Harness is the outside harness one was made for,
// whose calls get the tools that only read (harnesschat.go).
type chatToken struct {
	Kind string     `json:"k"`
	User *auth.User `json:"u,omitempty"`
	Conv string     `json:"c"`
	Exp  int64      `json:"e"`

	Harness string `json:"h,omitempty"`
	// NoLibrary: the chat read no library as its session was made
	// (leftout.go), so the session is offered no tool that reads one, as
	// the Studio checked it would be.
	NoLibrary bool `json:"n,omitempty"`
}

func (m *Module) issueChatToken(u *auth.User, conv string) (string, error) {
	return m.sealToken(chatToken{Kind: chatTokenKind, User: u, Conv: conv, Exp: time.Now().Add(chatTokenTTL).Unix()})
}

// issueSessionToken is the MCP bearer of the piko session r makes for
// conv: it reads no library where r's chat reads none.
func (m *Module) issueSessionToken(r *http.Request, conv string) (string, error) {
	return m.sealToken(chatToken{Kind: chatTokenKind, User: user(r), Conv: conv, Exp: time.Now().Add(chatTokenTTL).Unix(), NoLibrary: readsNoLibrary(r)})
}

// issueHarnessChatToken is an outside harness's MCP bearer in conv, for u.
func (m *Module) issueHarnessChatToken(u *auth.User, conv, harness string) (string, error) {
	return m.sealToken(chatToken{Kind: chatTokenKind, User: u, Conv: conv, Harness: harness, Exp: time.Now().Add(chatTokenTTL).Unix()})
}

func (m *Module) sealToken(t chatToken) (string, error) {
	b, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	sealed, err := m.pwSealer().Encrypt(b)
	if err != nil {
		return "", err
	}
	return chatTokenPrefix + sealed, nil
}

// openChatToken is the token's grant, or false for anything else (a task
// token, a forged or expired one).
func (m *Module) openChatToken(tok string) (*chatToken, bool) {
	return m.unsealToken(tok, chatTokenKind)
}

// unsealToken opens a token of kind.
func (m *Module) unsealToken(tok, kind string) (*chatToken, bool) {
	rest, ok := strings.CutPrefix(tok, chatTokenPrefix)
	if !ok {
		return nil, false
	}
	b, err := m.pwSealer().Decrypt(rest)
	if err != nil {
		return nil, false
	}
	var t chatToken
	if json.Unmarshal(b, &t) != nil || t.Kind != kind || time.Now().Unix() > t.Exp {
		return nil, false
	}
	return &t, true
}

// pwTarget is where a person's pw code chat runs.
type pwTarget struct {
	client    pwcode.Client
	site      string
	workspace string
	// endpoint and endpointModel: a chat on an endpoint of piko's list, in
	// the Studio's endpoint daemon, on that model alone.
	endpoint, endpointModel string
	// inSpace: workspace is the top of the person's own library.
	inSpace bool
	// folderPicked: workspace is a folder the person chose, which the
	// Studio writes no instructions into (PWCodeLink.Picked).
	folderPicked bool
	// persona is the agent instructions the session's folder carries.
	persona string
	// chatModel is the model chosen under the message box, which a
	// session moves to when its own is not offered (pwcodemodel.go);
	// modelMoved says the session moved for this message.
	chatModel string
	// picked is the pw code model (and the allocation that bills it, nil
	// for none given) the person chose in a new pw code chat before its
	// first message, which its session is made with.
	picked      string
	pickedAlloc *string
	modelMoved  bool
	// start is what a session started on the Code page was asked for.
	start startPick
	// last is the model a new chat starts with where none is picked.
	last lastModel
	// modelStuck says the session should have moved and could not.
	modelStuck bool
	// relay: the session is on another machine, reached through the
	// platform (pwcoderelay.go).
	relay bool
	// gone says, in one line, that the chat's session was no longer on
	// its machine, and where the new one works (pwcodegone.go). moved: it
	// is there still, and the chat went on in the Studio's own pw code.
	gone  string
	moved bool
}

func pwErr(status int, msg string) error {
	kb := &apierr.Error{Status: status, Message: msg}
	if msg == pwcode.PikoGone {
		// A kept answer that piko is gone stays flagged so (pikoGone),
		// and a route that returns it answers with its status still.
		return goneErr{kb}
	}
	return kb
}

// goneErr is an API error that is also piko gone from this computer.
type goneErr struct{ kb *apierr.Error }

func (e goneErr) Error() string   { return e.kb.Message }
func (e goneErr) Unwrap() []error { return []error{e.kb, pwcode.Gone()} }

// pwSites is the agent sites service, or nil where agents are not set up
// (a test seam).
var pwSites = agentsites.Current

// pwcodeUnavailable says why pw code chat is not offered to r's viewer
// (cheap: no workspace is made), or "" when it is. Answers are kept a
// minute per viewer.
func (m *Module) pwcodeUnavailable(ctx context.Context, r *http.Request) string {
	why, _ := m.pwcodeAvailability(ctx, r)
	return why
}

// pwcodeAvailability is pwcodeUnavailable's answer, and whether it bars
// this viewer from pw code here (pwAvail.barred).
//
// A person's press (withPress) is not answered from a kept failure: it
// asks afresh. Asks at once share one check.
func (m *Module) pwcodeAvailability(ctx context.Context, r *http.Request) (string, bool) {
	a := m.pwcodeAnswer(ctx, r)
	return a.why, a.barred
}

// pikoAnswer is whether piko answers a viewer here: why not ("" where it
// does), whether that bars them (pwAvail.barred), and whether it is piko
// that took a request and did not answer in time, or did not start in
// time (stalled). A stall bars nobody: a chat of piko's waits for it, with
// Retry, and the page asks again by itself. A pw that runs and fails to
// start its daemon is not a stall: waiting does not mend it.
//
// endpoint: the answer is piko's on an endpoint of its own list, on a
// Studio with no sign-in (endpointOnlyCheck), whether it answers now or
// not: piko is this Studio's, and the chat's menu keeps it, greyed with
// why where it does not answer.
type pikoAnswer struct {
	why                       string
	barred, stalled, endpoint bool
	// activateWhy: piko answers here on the Studio's own endpoint only, as
	// the account's daemon does not answer now, and this is why (Studio of
	// one, signed in: pwcodeactivatedown.go). why is "" then.
	activateWhy string
	// accountWhy is then the account's daemon's own reason, as it said it
	// (another platform, say), for what the page offers for it.
	accountWhy string
}

// pwcodeAnswer is pwcodeAvailability's answer, with whether it is a stall.
func (m *Module) pwcodeAnswer(ctx context.Context, r *http.Request) pikoAnswer {
	who := userID(r)
	cli, ep := m.studioSignedIn(), m.endpointOnlyHere(r)
	stamp := m.pwStamp()
	press, fresh := pressed(ctx), afresh(ctx)
	for {
		m.pw.mu.Lock()
		if a, ok := m.pw.avail[who]; ok && m.pwNowLocked().Sub(a.at) < a.ttl && a.cli == cli && a.ep == ep && a.pw == stamp && !(press && a.why != "") && !fresh {
			m.pw.mu.Unlock()
			return pikoAnswer{why: a.why, barred: a.barred, stalled: a.stalled, endpoint: a.endpoint, activateWhy: a.activateWhy, accountWhy: a.accountWhy}
		}
		if f := m.pw.checking[who]; f != nil {
			m.pw.mu.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				return pikoAnswer{why: m.notAnswering("")}
			}
			if f.learned {
				return f.answer
			}
			// That ask learned nothing (its page went away): this one asks.
			continue
		}
		f := &availFlight{done: make(chan struct{})}
		if m.pw.checking == nil {
			m.pw.checking = map[string]*availFlight{}
		}
		m.pw.checking[who] = f
		m.pw.mu.Unlock()
		return m.checkFor(ctx, r, who, f, cli, ep, stamp)
	}
}

// checkFor runs f, the check of whether piko answers who, and keeps its
// answer. However it ends, a panic included, f is taken out and those who
// wait for it are let go; one that learned nothing (learned false) leaves
// the next to ask itself.
func (m *Module) checkFor(ctx context.Context, r *http.Request, who string, f *availFlight, cli, ep bool, stamp string) pikoAnswer {
	defer func() {
		m.pw.mu.Lock()
		if m.pw.checking[who] == f {
			delete(m.pw.checking, who)
		}
		m.pw.mu.Unlock()
		close(f.done)
	}()
	a, ttl := m.pwcodeCheck(ctx, r)
	m.pw.mu.Lock()
	if m.pw.avail == nil {
		m.pw.avail = map[string]pwAvail{}
	}
	m.pw.avail[who] = pwAvail{why: a.why, barred: a.barred, stalled: a.stalled, endpoint: a.endpoint, activateWhy: a.activateWhy, accountWhy: a.accountWhy, at: m.pwNowLocked(), ttl: ttl, cli: cli, ep: ep, pw: stamp}
	f.answer, f.learned = a, ttl > 0
	m.pw.mu.Unlock()
	return a
}

// availFlight is one check of whether piko answers a viewer, which the
// asks that come while it runs wait for.
type availFlight struct {
	done    chan struct{}
	answer  pikoAnswer
	learned bool
}

// pwNowLocked is the time by the clock the kept answers are timed by, with
// m.pw.mu held.
func (m *Module) pwNowLocked() time.Time {
	if m.pw.now == nil {
		return time.Now()
	}
	return m.pw.now()
}

type pressKey struct{}

// withPress marks ctx as a person's press: Retry, a message, Check again,
// opening the piko menu. What it asks of piko on this computer is asked
// even where piko is kept as not answering (pwcode.Asked).
func withPress(ctx context.Context) context.Context {
	return context.WithValue(pwcode.Asked(ctx), pressKey{}, true)
}

// pressed reports whether ctx is a person's press (withPress).
func pressed(ctx context.Context) bool { return ctx != nil && ctx.Value(pressKey{}) != nil }

type afreshKey struct{}

// withAfresh marks ctx as a read that is not given the answer kept of
// whether piko answers, even one that it did: a model list opened, which
// lists ACTIVATE's models as usable only while piko for the account
// answers. Not a press: piko kept as not answering is not asked again, so
// such a read is answered at once then.
func withAfresh(ctx context.Context) context.Context {
	return context.WithValue(ctx, afreshKey{}, true)
}

// afresh reports whether ctx is such a read (withAfresh).
func afresh(ctx context.Context) bool { return ctx != nil && ctx.Value(afreshKey{}) != nil }

const (
	// failKeep is how long what the page asks by itself keeps a failed
	// start of piko on this computer: one that has piko again shows it
	// within that time, and polling starts pw no more often.
	failKeep = 15 * time.Second
	// reachKeep is the same for a machine reached over pw ssh, where each
	// ask costs a login.
	reachKeep = 5 * time.Minute
	// stallKeep is the same for piko on this computer that did not answer
	// in time: the page asks again every few seconds while it stalls
	// (web PWCodeEngine), and each ask waits at most the daemon's time to
	// answer its status.
	stallKeep = 2 * time.Second
)

// keepOfFailure is how long a failed start of piko is kept for the page's
// own reads; a person's press asks afresh whatever it is.
func keepOfFailure(err error) time.Duration {
	if site, ok := unreached(err); ok && site != "" {
		return reachKeep
	}
	if pwcode.Stalled(err) || errors.Is(err, context.DeadlineExceeded) {
		return stallKeep
	}
	return failKeep
}

// pwStamp is where this computer's pw is and which file it is, so a pw put
// in place again (an install or update, by the Studio or by hand), gone,
// or found at another place makes a kept answer stale; so does piko on
// this computer coming to be kept as not answering, or answering again
// after it was (pwcode.Service.SilenceTurns). pw is looked for
// afresh each time (FindCLI: a few stats), so one that is back at its
// place is used again at once, not when a later look finds it.
func (m *Module) pwStamp() string {
	if m.pf == nil {
		return ""
	}
	silence := ""
	if s := pwSites(); s != nil && s.Daemon != nil {
		silence = " " + strconv.FormatInt(s.Daemon.SilenceTurns(), 10)
	}
	p, _ := m.pf.FindCLI()
	if p == "" {
		return "none" + silence
	}
	st, err := os.Stat(p)
	if err != nil {
		return "none " + p + silence
	}
	return p + " " + strconv.FormatInt(st.Size(), 10) + " " + strconv.FormatInt(st.ModTime().UnixNano(), 10) + silence
}

// studioSignedIn says whether this computer gives the Studio an ACTIVATE
// credential (PW_API_KEY, or the pw CLI signed in), read afresh: cheap.
func (m *Module) studioSignedIn() bool {
	return m.pf != nil && m.pf.HasActivate() || m.accountsKeyOn()
}

// accountsKeyOn: the ACTIVATE key saved under Settings, Accounts is what
// turns piko on here (pwcode/accountskey.go).
func (m *Module) accountsKeyOn() bool {
	s := pwSites()
	return s != nil && s.Daemon != nil && s.Daemon.AccountsKeyOn()
}

// forgetPWCodeAvailability drops what was kept of whether pw code is
// offered to owner (a user id), or to everyone for "" (the Studio's own
// access changed), so the next read asks again.
func (m *Module) forgetPWCodeAvailability(owner string) {
	m.pw.mu.Lock()
	if owner == "" {
		m.pw.avail = nil
	} else {
		delete(m.pw.avail, owner)
	}
	m.pw.mu.Unlock()
}

// chatSignedIn says whether r's viewer reaches ACTIVATE from this Studio:
// the platform available to them and a gateway key.
func (m *Module) chatSignedIn(r *http.Request) bool {
	f := m.A.Providers.PlatformAvailable
	if f == nil || !f(r, userID(r)) {
		return false
	}
	return m.GatewayKey() != "" || m.accountsKeyOn()
}

// pwcodeCheck is pwcodeUnavailable's answer, whether it bars the viewer
// (pwAvail.barred), and how long it holds. pw code is offered only under
// ACTIVATE: a Studio with no platform connected (one run on its own, with
// any OpenAI-compatible endpoint) answers with the Studio assistant, and
// asks nothing of pw code.
func (m *Module) pwcodeCheck(ctx context.Context, r *http.Request) (pikoAnswer, time.Duration) {
	no := func(why string, barred bool, ttl time.Duration) (pikoAnswer, time.Duration) {
		return pikoAnswer{why: why, barred: barred}, ttl
	}
	s := pwSites()
	if s == nil {
		return no("piko is not set up on this Studio.", true, time.Minute)
	}
	if m.A.Cfg.AuthEnabled() {
		if user(r) == nil {
			return no("Sign in to use piko.", true, time.Minute)
		}
		if m.viewerPlatformKey(r) == "" {
			return no("piko runs as you: sign in with ACTIVATE under Settings, Accounts.", true, time.Minute)
		}
		if userlibs.HomeCluster() == "" {
			return no("This Studio does not know the cluster it runs on (STUDIO_HOME_CLUSTER), so it cannot reach your piko.", true, time.Minute)
		}
		// Its daemon is not asked; what it said last is kept.
		if pe := s.Daemon.LastRefused(s.Daemon.Remote(m.pwSite(), m.viewerPlatformKey(r))); pe != nil {
			return no(pe.Error(), false, platformWhyTTL)
		}
		return no("", false, time.Minute)
	}
	needs := "piko needs ACTIVATE: sign the pw CLI in, or add your ACTIVATE API key under Settings, Accounts."
	if m.pf != nil {
		// pw signed in, but only to other platforms: where, and what this
		// Studio uses.
		var elsewhere *platform.SignedInElsewhere
		if _, err := m.pf.NoKeyContext(); errors.As(err, &elsewhere) {
			needs = elsewhere.Error()
		}
		if host := pwcode.AccountsKeyElsewhere(m.pf); host != "" {
			needs = "The ACTIVATE key under Settings, Accounts is for " + host + ", and this Studio uses " + m.pf.StudioHost() + ", so piko does not use it. Save a key for " + m.pf.StudioHost() + " there, or sign the pw CLI in to it."
		}
	}
	signedIn := func() bool { return m.chatSignedIn(r) }
	// The credential the chat keeps is read again by the routes that use
	// it; a sign-in at a terminal reaches it here first.
	if !signedIn() && m.pf != nil {
		m.refreshAccess(r, 0)
	}
	if !signedIn() {
		// With no sign-in, piko answers only with an endpoint of its own,
		// through the endpoint daemon (pwcodeendpointonly.go).
		if a, ok := m.endpointOnlyCheck(ctx, r); ok {
			switch {
			case a.stalled && ctx.Err() != nil:
				// Asked by a page that went away, nothing was learned.
				return a, 0
			case a.stalled:
				return a, stallKeep
			}
			return a, time.Minute
		}
		return no(m.noSignInWhy(needs), true, time.Minute)
	}
	a, ttl := m.accountCheck(ctx)
	// The account's daemon does not answer: piko goes on with the Studio's
	// own endpoint where it has one (pwcodeactivatedown.go), and the
	// account's is asked again after failKeep.
	if e, ok := m.endpointInstead(ctx, r, a); ok {
		return e, failKeep
	}
	return a, ttl
}

// accountCheck is pwcodeCheck's answer for a viewer signed in on a Studio
// of one: whether the account's daemon on this computer answers.
func (m *Module) accountCheck(ctx context.Context) (pikoAnswer, time.Duration) {
	no := func(why string, barred bool, ttl time.Duration) (pikoAnswer, time.Duration) {
		return pikoAnswer{why: why, barred: barred}, ttl
	}
	s := pwSites()
	if err := m.localPWCodeRefused(); err != nil {
		return no(apiMessage(err), true, time.Minute)
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	st, err := s.Daemon.EnsureDaemon(cctx)
	if err != nil {
		if pe := pwcode.OnAnotherPlatform(err); pe != nil {
			return no(pe.Error(), false, platformWhyTTL)
		}
		if pwcode.OwnWaits(err) != nil {
			// Left to finish before it starts again with the key under
			// Accounts: said so, and asked again soon.
			return no(err.Error(), false, stallKeep)
		}
		if pwcode.IsGone(err) {
			// Kept until pw is back (pwStamp), said as it is.
			return no(pwcode.PikoGone, false, keepOfFailure(err))
		}
		if _, ok := unreached(err); ok || cctx.Err() != nil {
			m.A.Log.Warn("piko chat: piko did not start here", "err", err.Error())
			// Asked by a page that went away, nothing was learned: it is
			// not kept for the next ask.
			if ctx.Err() != nil {
				return no(m.notAnswering(""), false, 0)
			}
			if pwcode.Stalled(err) || cctx.Err() != nil {
				// It took the request and did not answer, or did not
				// start in time: a stall.
				return pikoAnswer{why: m.notAnswering(""), stalled: true}, stallKeep
			}
			// pw ran and its daemon did not start: said plainly, what pw
			// said in the log.
			return no(m.notStarted(), false, keepOfFailure(err))
		}
		return no("piko did not start here: "+err.Error(), false, keepOfFailure(err))
	}
	if why := pwcode.UnusableReason(st); why != "" {
		return no(why, false, failKeep)
	}
	return no("", false, time.Minute)
}

// viewerPlatformKey is the viewer's own ACTIVATE credential (their sign-in
// first, then a pasted key), or "".
func (m *Module) viewerPlatformKey(r *http.Request) string {
	if m.pf == nil {
		return ""
	}
	v, err := m.pf.ViewerOf(r)
	if err != nil || v.UserID() == "" {
		return ""
	}
	return v.PlatformKey()
}

// conversationEngine is what answers c when nothing is picked for a
// message (Conversation.AnsweredBy), "" for none yet.
func conversationEngine(c *conversations.Conversation) string {
	if c == nil {
		return ""
	}
	return c.AnsweredBy()
}

// pwcodeWhyFor says why pw code cannot answer c for r's viewer, "" when it
// can, and whether that bars the viewer (pwAvail.barred): a chat whose
// session runs on another machine needs the relay, which only a platform
// and the viewer's own ACTIVATE credential make, any other this Studio's
// own pw code.
func (m *Module) pwcodeWhyFor(r *http.Request, c *conversations.Conversation) (string, bool) {
	a := m.pwcodeAnswerFor(r, c)
	return a.why, a.barred
}

// pwcodeAnswerFor is pwcodeWhyFor's answer, with whether it is a stall of
// piko on this Studio's machine (pikoAnswer.stalled).
func (m *Module) pwcodeAnswerFor(r *http.Request, c *conversations.Conversation) pikoAnswer {
	if c != nil && c.PWCode != nil && c.PWCode.Endpoint != "" {
		// Never barred, so never answered in piko's place: a chat on an
		// endpoint goes nowhere else.
		return pikoAnswer{why: endpointWhy(c.PWCode)}
	}
	if endpointFirst(r.Context()) {
		// Its session starts on the Studio's own endpoint: the account's
		// daemon is not asked (pwcodeactivatedown.go).
		return m.endpointAnswer(r.Context())
	}
	if c != nil && c.PWCode != nil && c.PWCode.Relay {
		why := m.relayUnavailable(r)
		if why == "" {
			if pe := m.relayRefused(r, c.PWCode.Machine); pe != nil {
				return pikoAnswer{why: pe.Error()}
			}
		}
		return pikoAnswer{why: why, barred: why != ""}
	}
	if why := m.endpointOnlyWhyFor(r, c); why != "" {
		return pikoAnswer{why: why, barred: true}
	}
	return m.pwcodeAnswer(r.Context(), r)
}

// engineView is how a conversation stands for the chat bar and for its
// next message (engineState).
type engineView struct {
	// newChat is the engine a new chat starts with, current the one this
	// conversation answers with when the message picks none.
	newChat, current string
	// why says why pw code cannot answer the conversation, "" when it can;
	// stalled, that it is piko not answering in time (pikoAnswer.stalled).
	why     string
	stalled bool
	// endpoint: piko answers here on an endpoint of its own, or would but
	// cannot now (pikoAnswer.endpoint).
	endpoint bool
	// activateWhy: only the Studio's own endpoint answers now, and why
	// ACTIVATE's models do not (pikoAnswer.activateWhy); accountWhy, the
	// account's daemon's own reason then (pikoAnswer.accountWhy).
	activateWhy, accountWhy string
	// toolsDown says why auto answers with the Studio assistant for now.
	toolsDown string
	// fallback is the note on a reply the Studio assistant gives in pw
	// code's place: the conversation is pw code's (its own engine, the
	// last choice, or the deployment's setting), but pw code is not for
	// this viewer here. "" when the conversation's engine answers.
	fallback string
}

// platformWhy is the reason the page's restart for another platform is
// for (platformRefused): the account's daemon's own where only the
// Studio's endpoint answers, which why does not say then.
func (v engineView) platformWhy() string {
	if v.accountWhy != "" {
		return v.accountWhy
	}
	return v.why
}

// fallbackNote is the line under the Studio assistant's reply when it
// answers a pw code chat for a viewer pw code is not for (engineView.
// fallback). It is stored as a note after the reply, in markdown, its
// links marked with engineNoteMark so the chat draws it as a quiet line.
func fallbackNote(why string, c *conversations.Conversation) string {
	s := "piko is not available to you here, so the Studio answered. "
	if strings.Contains(why, "Settings, Accounts") {
		// Each such reason comes down to an ACTIVATE sign-in of the
		// viewer's own.
		s += "Sign in with ACTIVATE under [Settings, Accounts](#view=settings:accounts?open=activate&" + engineNoteMark + ") to switch back."
	} else {
		s += why + " [About switching](#view=help:chat?" + engineNoteMark + ")"
	}
	if c != nil && c.PWCode != nil && c.PWCode.Relay && c.PWCode.Session != "" {
		where := c.PWCode.MachineName
		if where == "" {
			where = c.PWCode.Machine
		}
		if where == "" {
			where = "its machine"
		}
		s += " The piko session on " + where + " keeps running there, and does not see this reply."
	}
	return s
}

// engineNoteMark is in each link of a fallback note (fallbackNote), which
// the chat's styles draw as a quiet line; the links' views ignore it.
const engineNoteMark = "note=engine"

// engineState is how a conversation stands for the chat bar and for its
// next message, from one rule (engineView): a new chat starts with the
// deployment's setting, where "auto" is pw code when it is offered and
// reached the Studio's tools lately; a conversation answers with its own
// engine, else the last choice for a new chat (hint), else a new chat's.
// Where that is pw code and pw code is not for this viewer here (barred:
// no ACTIVATE sign-in of theirs, say), the Studio assistant answers
// instead, with a note; where pw code is only down, it does not.
func (m *Module) engineState(r *http.Request, c *conversations.Conversation, hint string) engineView {
	// On a Studio of one the engine last chosen there, in any window,
	// stands for the browser's own.
	if kept := m.keptEngine(); kept != "" {
		hint = kept
	}
	a := m.pwcodeAnswerFor(r, c)
	if a.activateWhy != "" && onAccountDaemon(c) {
		// A chat begun with the account's daemon is not answered while
		// only the Studio's endpoint is, and is moved nowhere.
		a.why = a.activateWhy
	}
	why, barred := a.why, a.barred
	v := engineView{why: why, stalled: a.stalled, endpoint: a.endpoint, activateWhy: a.activateWhy, accountWhy: a.accountWhy}
	switch setting := m.eff().ChatEngine; {
	case setting == engineStudio:
		v.newChat = engineStudio
	case setting == enginePWCode:
		v.newChat = enginePWCode
	case why != "" && !a.stalled:
		// piko that only stalls is still what a new chat starts with: its
		// first message waits for it, with Retry.
		v.newChat = engineStudio
	default:
		v.newChat = enginePWCode
		if down := m.toolsDown(m.pwSite()); down != "" {
			v.toolsDown = "piko could not reach this Studio's tools at " + down + " a few minutes ago, so the Studio answers new chats by default for now."
			v.newChat = engineStudio
		}
	}
	if (why == "" || a.stalled) && m.endpointOnlyHere(r) {
		// piko with an endpoint and no sign-in answers only a person who
		// chose it: a new chat starts with the Studio assistant unless the
		// last choice (hint) was piko.
		v.newChat, v.toolsDown = engineStudio, ""
	}
	// A new chat starts with the last choice made in the person's browser
	// (hint), where it is one that may answer; the menu marks it default.
	if hint == enginePWCode || hint == engineStudio {
		v.newChat = hint
	} else if h := m.harnessNamed(hint); h != nil && m.harnessWhy(user(r), h) == "" {
		v.newChat = hint
	}
	v.current = conversationEngine(c)
	if v.current == "" {
		v.current = v.newChat
	} else if v.current != enginePWCode && v.current != engineStudio {
		// An outside harness's chat, where it does not answer now.
		if gone := m.harnessGone(r, v.current); gone != "" {
			v.current = engineStudio
			v.fallback = gone + " The Studio answered. [About switching](#view=help:chat?" + engineNoteMark + ")"
		}
	}
	if barred {
		if v.current == enginePWCode {
			v.current = engineStudio
			v.fallback = fallbackNote(why, c)
		}
		// A new chat of this viewer's starts with the Studio assistant.
		v.newChat = engineStudio
	}
	return v
}

// engineFor is the engine that answers this message, and the note to put
// under the reply when the Studio assistant answers in pw code's place
// (engineView.fallback): the message's own pick when it names one, else
// the conversation's (engineState). A message that picks pw code where pw
// code cannot answer is an error, as is a pw code chat's where pw code is
// down; one in a pw code chat whose viewer pw code is not for is the
// Studio assistant's. The engine is kept on the conversation, so the next
// message, from any browser, goes there too: a chat the Studio assistant
// answered in pw code's place stays with it, as after any switch, until
// the person switches it back.
func (m *Module) engineFor(r *http.Request, asked, hint, convID string) (string, string, error) {
	return m.engineForMessage(r, asked, hint, convID, "", "")
}

// engineForMessage is engineFor for a message whose composer picked a
// model (picked) and a machine to start at: one whose session starts on
// the Studio's own endpoint does not ask the account's daemon
// (pwcodeactivatedown.go).
func (m *Module) engineForMessage(r *http.Request, asked, hint, convID, picked, machine string) (string, string, error) {
	c := m.Conv.Get(convID)
	engine, note := asked, ""
	if h := m.harnessNamed(asked); h != nil {
		if why := m.harnessWhy(user(r), h); why != "" {
			return "", "", pwErr(409, why)
		}
	}
	var why, activateWhy, refusedWhy string
	if engine == enginePWCode || engine == "" {
		// A message sent (a new chat's first, Retry) is a person's press.
		ctx := withPress(r.Context())
		if m.firstOnOurEndpoint(r, c, picked, machine) {
			ctx = withEndpointFirst(ctx)
		}
		v := m.engineState(r.WithContext(ctx), c, hint)
		why, activateWhy, refusedWhy = v.why, v.activateWhy, v.platformWhy()
		if engine == "" {
			engine, note = v.current, v.fallback
		}
	}
	if engine == enginePWCode && why == "" && activateWhy != "" && m.platformRefused(r, c, refusedWhy) == nil {
		// Only the Studio's own endpoint answers now, and this message is
		// for the account's daemon: sent nothing, moved nowhere. (One on
		// another platform goes on to its refusal, which has its restart.)
		return "", "", pwErr(409, activateRefused(activateWhy, c))
	}
	if engine != enginePWCode {
		if m.harnessNamed(engine) == nil {
			engine = engineStudio
		}
	} else if why != "" && m.platformRefused(r, c, refusedWhy) == nil {
		return "", "", pwErr(409, why)
	}
	// (A refusal for pw code's platform is only what it said last: the
	// message asks it again, and goes nowhere where it is still so.)
	// A chat the Studio assistant answers in pw code's place is kept as
	// the Studio assistant's once that reply is stored (answer), so one it
	// could not answer either is still pw code's.
	if c != nil && note == "" {
		m.Conv.SetEngine(convID, engine)
	}
	return engine, note, nil
}

// localPWCodeRefused says why this computer's pw code is not used, on a
// Studio of one: it signs in with the computer's ACTIVATE login, or the
// key saved under Settings, Accounts, so with neither, or after Stop using
// the pw CLI, nothing reaches it (a daemon already running included).
func (m *Module) localPWCodeRefused() error {
	if m.pf != nil && !m.pf.HasActivate() && !m.accountsKeyOn() {
		return pwErr(409, "piko needs ACTIVATE. Sign in with ACTIVATE under Settings, Accounts.")
	}
	return nil
}

// pwcodeTarget is the daemon and folder for a conversation's session: the
// site and folder it already has, else the person's own (My library's
// folder when it is on the Studio's cluster, else ~/studio-chat).
func (m *Module) pwcodeTarget(ctx context.Context, r *http.Request, link *conversations.PWCodeLink) (*pwTarget, error) {
	return m.pwcodeTargetIn(ctx, r, link, "")
}

// pwcodeTargetIn is pwcodeTarget for a session made in folder, one the
// person chose on the machine the Studio drives for them, or "" for where
// it works otherwise.
func (m *Module) pwcodeTargetIn(ctx context.Context, r *http.Request, link *conversations.PWCodeLink, folder string) (*pwTarget, error) {
	if link != nil && link.Relay {
		return m.relayTarget(r, link)
	}
	if link != nil && link.Endpoint != "" {
		return m.endpointTarget(r, link, folder, link.Model)
	}
	s := pwSites()
	if s == nil {
		return nil, pwErr(409, "piko is not set up on this Studio.")
	}
	if !m.A.Cfg.AuthEnabled() {
		if err := m.localPWCodeRefused(); err != nil {
			return nil, err
		}
		// The session works in the shared library's folder as the Studio:
		// the second line, for a Studio whose setting was turned on when
		// it had sign-in.
		if err := m.mainGate(r); err != nil {
			return nil, err
		}
		if link != nil && link.Site == agentsites.Local && link.Workspace != "" {
			return &pwTarget{client: s.Daemon.Local(), site: agentsites.Local, workspace: link.Workspace, folderPicked: link.Picked}, nil
		}
		if folder != "" {
			return &pwTarget{client: s.Daemon.Local(), site: agentsites.Local, workspace: folder, folderPicked: true}, nil
		}
		return &pwTarget{client: s.Daemon.Local(), site: agentsites.Local, workspace: m.A.Cfg.KBRoot}, nil
	}
	u := user(r)
	if u == nil {
		return nil, pwErr(401, "Sign in to use piko.")
	}
	key := m.viewerPlatformKey(r)
	if key == "" {
		return nil, pwErr(409, "piko runs as you: sign in with ACTIVATE under Settings, Accounts.")
	}
	site := userlibs.HomeCluster()
	if site == "" {
		return nil, pwErr(409, "This Studio does not know the cluster it runs on (STUDIO_HOME_CLUSTER), so it cannot reach your piko.")
	}
	if link != nil && link.Site == site && link.Workspace != "" {
		return &pwTarget{client: s.Daemon.Remote(site, key), site: site, workspace: link.Workspace, folderPicked: link.Picked}, nil
	}
	if folder != "" {
		return &pwTarget{client: s.Daemon.Remote(site, key), site: site, workspace: folder, folderPicked: true}, nil
	}
	ws := m.spaceFolderOn(u.Username, site)
	inSpace := ws != ""
	if ws == "" {
		var err error
		if ws, err = s.MakeWorkspace(ctx, site, key, m.chatHome(ctx, r, site)); err != nil {
			return nil, err
		}
	}
	return &pwTarget{client: s.Daemon.Remote(site, key), site: site, workspace: ws, inSpace: inSpace}, nil
}

// studioChatFolder is where a person's pw code chat works on the Studio's
// cluster when they have no library of their own there.
const studioChatFolder = "~/studio-chat"

// spaceFolderOn is the folder of username's own library when it is on the
// cluster site, else "".
func (m *Module) spaceFolderOn(username, site string) string {
	if f := m.A.Providers.SpaceFolder; f != nil {
		if ssite, folder := f(username); folder != "" && sameCluster(ssite, site) {
			return folder
		}
	}
	return ""
}

// sameCluster: a and b name one cluster (pw://user/name or name).
func sameCluster(a, b string) bool {
	last := func(s string) string {
		s = strings.TrimSuffix(s, "/")
		if i := strings.LastIndex(s, "/"); i >= 0 {
			return s[i+1:]
		}
		return s
	}
	return a != "" && last(a) == last(b)
}

// pwcodePrompt is what the Studio tells each pw code chat session: that
// the studio MCP server is the fastest way into the libraries, and which of
// its tools to reach for, by the names pw code gives them, in a session that
// works in folder. chat: its calls are scoped to the chat's libraries.
func (m *Module) pwcodePrompt(tools []ToolSpec, folder folderKind, chat bool) string {
	return m.pwcodePromptFor(studioMCPName, tools, folder, chat)
}

// pwcodePromptFor is pwcodePrompt for a session whose MCP server for the
// Studio is entry.
func (m *Module) pwcodePromptFor(entry string, tools []ToolSpec, folder folderKind, chat bool) string {
	e := m.eff()
	t := func(n string) string { return entryPrefix(entry) + n }
	g := newToolGuide(specNames(tools), t, chat)
	g.folder, g.links = folder, true
	var b strings.Builder
	fmt.Fprintf(&b, "You are answering in %s, an ACTIVATE Studio, through the person's chat.", e.AppName)
	b.WriteString(" The " + entry + " MCP server is this Studio's index and tools. " + guideLead)
	b.WriteString(g.read())
	if g.has["write_kb_file"] {
		b.WriteString(g.write() + " Its description gives the document layout and writing style, and its result reports a check of the writing.")
		// Whether the shared library's top holds the file names it: not
		// looked at while the library follows its folders' permissions.
		if _, err := os.Stat(filepath.Join(m.A.Cfg.KBRoot, conventionsFile)); err == nil && !m.foldersOn() {
			b.WriteString(" This library's conventions, " + conventionsFile + " at its top, set its own writing and document style; read it with " + t("read_kb_file") + " before you write a document, and follow it where it differs.")
		}
	}
	if g.has["delegate"] {
		b.WriteString("\n- When the person asks to delegate work, hand it to an agent or have it done in the background, call " + t("delegate") + " with the objective (and the agent instructions they name): it starts a piko session of its own in a library folder, and the person follows it on the Code page. Do not do delegated work yourself in this chat. Give the person the link its result names, and check on it with " + t("agent_status") + " when they ask.")
	}
	b.WriteString(g.platform())
	b.WriteString(g.rest() + " Your working folder is where you may write other files the person asks for.")
	if m := strings.TrimSpace(e.KbMission); m != "" {
		b.WriteString("\n\nAbout the libraries: ")
		b.WriteString(m)
	}
	return b.String()
}

// pwcodeSession is the conversation's live session on t with the Studio's
// tools connected, made when it has none, its own is gone, or its own lost
// the tools; and whether it is new. A session that cannot reach the tools
// at any of this Studio's addresses is a *studioToolsError.
func (m *Module) pwcodeSession(ctx context.Context, r *http.Request, t *pwTarget, c *conversations.Conversation) (*conversations.PWCodeLink, bool, error) {
	// A session continued from the Code page is the person's own: it is
	// checked, never archived or replaced.
	if l := c.PWCode; l != nil && l.Continued && l.Session != "" {
		had := l.ToolsError
		if err := m.continuedSession(ctx, r, t, l); err != nil {
			return nil, false, err
		}
		if why := l.ToolsError; why != had {
			m.Conv.UpdatePWCode(c.ID, l.Session, func(now *conversations.PWCodeLink) { now.ToolsError = why })
		}
		return l, false, nil
	}
	tools := m.chatTools(r, true)
	want := specNames(tools)
	// A session is kept while its MCP token has a day left.
	planning := false
	if l := c.PWCode; l != nil && l.Site == t.site && l.Session != "" {
		d, err := pwcode.GetSession(ctx, t.client, l.Session)
		if _, ok := unreached(err); ok {
			// piko did not answer: the chat waits for it, in its session.
			return nil, false, err
		}
		if pwcode.NotStored(err) && !t.relay {
			if err := m.sessionGone(ctx, r, t, l); err != nil {
				return nil, false, err
			}
		}
		// The chat asked to plan: so does the session that takes over.
		planning = err == nil && jsonv.String(jsonv.Path(d, "permissionMode")) == pwcode.PlanMode
		if err == nil && l.Persona == t.persona && pwFresh(l.CreatedAt) && jsonv.String(jsonv.Path(d, "archivedAt")) == "" {
			ck := ensureStudioMCP(ctx, t.client, l.Session, want)
			if ck.Stalled != nil {
				return nil, false, ck.Stalled
			}
			if ck.OK {
				m.setToolsDown(t.site, "")
				m.pwcodeModel(ctx, r, t, l)
				if t.modelMoved || t.modelStuck {
					m.Conv.UpdatePWCode(c.ID, l.Session, func(now *conversations.PWCodeLink) {
						now.Model, now.ModelNote, now.ModelFrom = l.Model, l.ModelNote, l.ModelFrom
					})
				}
				return l, false, nil
			}
			m.A.Log.Warn("piko chat: the session lost the Studio's tools, so another starts", "session", l.Session, "detail", ck.Detail)
			_, _ = pwcode.ArchiveSession(ctx, t.client, l.Session)
		}
	}
	token, err := m.issueSessionToken(r, c.ID)
	if err != nil {
		return nil, false, err
	}
	e := m.eff()
	// The tools that only read run without asking, in read-only mode too.
	allowed := []any{}
	for _, s := range tools {
		if chatReadTools[s.Name] || chatNoAsk[s.Name] {
			allowed = append(allowed, studioToolPrefix+s.Name)
		}
	}
	m.studioSection(ctx, r, t, tools)
	prompt := m.pwcodePrompt(tools, m.folderKind(r, t), true) + m.pickedPersonaPrompt(t) + sessionClosedNote(r)
	// Where nobody chose a mode, the Studio's own machine starts in the
	// default its composer shows; another machine holds a session to its
	// own ceiling.
	mode := e.PWCodePermissionMode
	// A mode the person picked is held to piko's limit as piko gives it
	// now (pwcodelimitnow.go). Plan they picked starts as plan or not at
	// all: never in a mode wider than the composer showed.
	if !t.relay && t.start.mode != "" {
		st, err := m.limitNow(ctx, r, t, t.start.mode)
		if err != nil {
			return nil, false, err
		}
		if t.start.mode == pwcode.PlanMode {
			if why := m.planRefused(r, t, st); why != "" {
				return nil, false, pwErr(409, why)
			}
		}
	}
	if !t.relay && t.start.mode == "" && !planning {
		// A chat on an endpoint asks its own daemon, never the account's.
		mode = m.startModeNow(ctx, r, t, c.ID, mode)
	}
	// Only the endpoint daemon's chats start without WebFetch: one on the
	// person's own entry in the account's daemon has it as they have it.
	onEndpoint := t.endpoint != ""
	var tried []reachTry
	for _, url := range m.mcpURLs(t.site != agentsites.Local) {
		studio := jsonv.NewObject(
			"description", "ACTIVATE Studio chat",
			"prompt", prompt,
			"mcpServers", []any{jsonv.NewObject(studioMCPName, jsonv.NewObject(
				"type", "http", "url", url,
				"headers", jsonv.NewObject("Authorization", "Bearer "+token)))},
		)
		if onEndpoint {
			studio.Set("disallowedTools", pwcode.NoWebFetch)
		}
		agents := jsonv.NewObject("studio", studio)
		agentsJSON, err := jsonv.Marshal(agents)
		if err != nil {
			return nil, false, err
		}
		req := jsonv.NewObject("workspace", t.workspace, "remoteControl", true, "agent", "studio", "agentsJson", string(agentsJSON), "allowedTools", allowed)
		if mode != "" {
			req.Set("permissionMode", mode)
		}
		if planning {
			req.Set("permissionMode", pwcode.PlanMode)
		}
		if t.start.mode != "" {
			req.Set("permissionMode", t.start.mode)
		}
		if t.start.effort != "" {
			req.Set("effort", t.start.effort)
		}
		if t.start.account != "" {
			req.Set("claudeAccount", t.start.account)
		}
		if e.PWCodeModel != "" {
			req.Set("model", e.PWCodeModel)
		}
		// The model the person chose before the first message wins over
		// the Studio's, with the allocation that bills it.
		if t.picked != "" {
			req.Set("model", t.picked)
			if t.pickedAlloc != nil {
				req.Set("allocation", *t.pickedAlloc)
			}
		}
		if t.endpointModel != "" {
			// On its endpoint's model alone, billed to no allocation, and
			// with no remote control, which opens a tunnel to ACTIVATE.
			req.Set("remoteControl", false)
			req.Set("model", t.endpointModel)
			req.Delete("allocation")
			req.Delete("claudeAccount")
		}
		last := t.last
		if t.picked != "" {
			last = lastModel{}
		}
		s, err := m.createWithLast(auth.ContextWithUser(ctx, user(r)), r, t.client, req, last)
		if err != nil {
			return nil, false, m.goneErr(ctx, r, t, err)
		}
		id := jsonv.String(jsonv.Path(s, "id"))
		if id == "" {
			return nil, false, errors.New("piko made no session")
		}
		if ck := ensureStudioMCP(ctx, t.client, id, want); ck.Stalled != nil {
			// piko stalled as the session was made: nothing says the tools
			// are out of its reach, so the Studio assistant does not take
			// the message, and new chats stay piko's. The session is
			// archived once piko answers again; the message waits, with
			// Retry, and makes a session of its own then.
			m.A.Log.Warn("piko chat: piko did not answer as the session was made", "session", id, "detail", ck.Detail)
			m.archiveLater(t.client, id)
			return nil, false, ck.Stalled
		} else if !ck.OK {
			m.A.Log.Warn("piko chat: the session could not reach the Studio's tools", "url", url, "detail", ck.Detail)
			tried = append(tried, reachTry{url, shortMCPError(ck.Detail)})
			_, _ = pwcode.ArchiveSession(ctx, t.client, id)
			continue
		}
		link := &conversations.PWCodeLink{Site: t.site, Session: id, Workspace: t.workspace, CreatedAt: m.Conv.Now(), MCPURL: url, Persona: t.persona, Picked: t.folderPicked, Endpoint: t.endpoint}
		if t.endpoint != "" {
			_, link.EndpointURL, _ = pwSites().Daemon.EndpointURL(id)
		}
		if st, err := pwcode.SessionState(ctx, t.client, id); err == nil {
			link.URL = jsonv.String(jsonv.Path(st, "remoteUrl"))
			link.Model = jsonv.String(jsonv.Path(st, "model"))
		}
		if t.endpoint != "" {
			link.Model = t.endpointModel
		}
		m.pwcodeModel(ctx, r, t, link)
		m.Conv.SetPWCode(c.ID, link)
		m.choseModel(r, t.picked, t.pickedAlloc, t.relay)
		m.setToolsDown(t.site, "")
		return link, true, nil
	}
	why := saidTries(tried, " or ")
	m.setToolsDown(t.site, why)
	return nil, false, &studioToolsError{detail: why}
}

// archiveLater archives session id once its daemon answers, within a few
// minutes: piko stalled as it was made, and nothing of the chat is in it.
func (m *Module) archiveLater(c pwcode.Client, id string) {
	m.pw.bg.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		for ctx.Err() == nil {
			_, err := pwcode.ArchiveSession(ctx, c, id)
			if _, ok := unreached(err); !ok {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	})
}

// pwFresh: a session made at created still has a day of its token left.
func pwFresh(created string) bool {
	at, err := time.Parse(time.RFC3339Nano, created)
	return err == nil && time.Since(at) < chatTokenTTL-24*time.Hour
}

// pwcodeContext is the conversation the session has not seen, before the
// person's new message: every earlier turn for a new session, else those
// after its last reply.
func pwcodeContext(c *conversations.Conversation, fresh bool, current ...string) string {
	return contextBetween(c, forPiko, contextAfter(c, fresh), "", current...)
}

// contextAfter is the id of the last message the session has seen, "" for
// none of the conversation.
func contextAfter(c *conversations.Conversation, fresh bool) string {
	switch {
	case fresh || c.PWCode == nil:
		return ""
	case c.PWCode.Owed != nil:
		return c.PWCode.Owed.After
	}
	return c.PWCode.LastMessage
}

// recapReader is who reads a recap: the chat's piko session, or an outside
// harness (harnessText).
type recapReader int

const (
	forPiko recapReader = iota
	forHarness
)

// contextBetween is pwcodeContext for the messages after one, up to
// another ("" for all there are), as the reader is to hear them.
func contextBetween(c *conversations.Conversation, reader recapReader, after, upto string, current ...string) string {
	msgs := c.Messages
	at := func(id string) int {
		return slices.IndexFunc(msgs, func(mm conversations.Message) bool { return mm.ID == id })
	}
	start, end := 0, len(msgs)
	if after != "" {
		if start = at(after) + 1; start == 0 {
			start = end
		}
	}
	if i := at(upto); upto != "" && i >= start {
		end = i + 1
	}
	var lines []string
	for _, mm := range msgs[start:end] {
		// A fallback note (fallbackNote) is about pw code, not for it. A
		// message that was not sent is no turn: sent again, it is there.
		if slices.Contains(current, mm.ID) || mm.Unsent || mm.Content == nil || strings.TrimSpace(*mm.Content) == "" || strings.HasPrefix(mm.ID, "note-engine-") {
			continue
		}
		// A message of the person's that is part of one of the session's
		// turns (a steer it took, or another message its history gave the
		// chat) is one the session has, wherever it stands now: as a turn
		// ends, the chat has it before it notes the session saw it. A
		// harness has not seen it.
		if reader == forPiko && start > 0 && mm.Role == "user" && mm.PikoTurn != "" {
			continue
		}
		who := "The person"
		if mm.Role == "assistant" {
			who = "The Studio"
			if mm.Model != nil && conversations.PikoReply(*mm.Model) {
				who = "You, in an earlier session"
				if reader == forHarness {
					who = "piko"
				}
			} else if mm.Model != nil && strings.HasPrefix(mm.ID, harnessReplyPrefix) {
				who, _, _ = strings.Cut(*mm.Model, " · ")
			}
		}
		text := *mm.Content
		if r := []rune(text); len(r) > pwcodeContextChars {
			text = string(r[:pwcodeContextChars]) + " [cut]"
		}
		lines = append(lines, who+": "+text)
	}
	if len(lines) > pwcodeContextTurns {
		lines = lines[len(lines)-pwcodeContextTurns:]
	}
	if len(lines) == 0 {
		return ""
	}
	// A session that answered here before is told what came since; a new
	// one, what came before it.
	head := "Earlier in this conversation, before you joined it:"
	if start > 0 {
		head = "In this conversation since your last reply:"
	}
	return head + "\n\n" + strings.Join(lines, "\n\n") + "\n\nThe person's new message:\n\n"
}

// streamPWCode answers the message with the conversation's pw code session.
func (m *Module) streamPWCode(r *http.Request, res *sseWriter, body *streamBody, convID string) error {
	ctx := r.Context()
	msgID := deref(body.UserMessageID)
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	// pw code works as the chat's owner: another person's message to an
	// existing chat does not start or reach a session there.
	if old := m.Conv.Get(convID); old != nil {
		if _, err := m.ownPWChat(r, convID); err != nil {
			res.event("error", reqbody.O("message", pwSaid(apiMessage(err)), "kind", "pwcode"))
			return nil
		}
	}
	// The person's messages this turn brings are kept, and go to the
	// session as one message, in their order a blank line apart, with what
	// they attached in the chat's composer (pwcodeattach.go): those sent
	// while a new chat was made or a reply was written, and those not sent
	// before. turnIDs is their ids, the turn's own last.
	// A Retry of a message on its way, or answered now, is a new message
	// with its parent, words and attachments: it is not sent again.
	_, retried, _ := sentWith(body.Messages)
	again := retryOf(retried, deref(body.ParentMessageID))
	if m.onItsWay(convID, again) {
		res.event("error", reqbody.O("message", "This message is on its way to piko already; its reply shows in this chat.", "kind", "pwcode"))
		return nil
	}
	// The message is the Studio's to send from the moment it is recorded,
	// past the request (pwcodestarting.go), after any of the chat's before
	// it; page is the request's own, for what is the page's alone.
	page := ctx
	sctx, scancel := context.WithTimeout(context.WithoutCancel(page), pwcodeStartLimit)
	defer scancel()
	var own sentMessage
	var kept []string
	st := m.recordStart(func() { own, kept = m.recordTurn(r, convID, body, owner) }, convID, userID(r), msgID, again, scancel)
	defer m.endStart(convID, st)
	ctx, r = sctx, r.WithContext(sctx)
	if err := waitAhead(ctx, st); err != nil {
		for _, id := range append(slices.Clone(kept), msgID) {
			m.Conv.MarkUnsentIn(convID, id, msgID)
		}
		// After the person's own Stop, nothing more is to be said.
		if m.stoppedStart(st) {
			res.event("done", reqbody.O("finishReason", "stopped", "model", nil))
			return nil
		}
		res.event("error", reqbody.O("message", pwSaid("the message before it is still on its way"), "kind", "pwcode"))
		return nil
	}
	content, attached, with := m.together(convID, msgID, own, kept)
	// A message kept with this turn that does not go with it (one the page
	// held, brought by a Retry of a failed message in its place, which the
	// chat keeps after it) goes nowhere: kept as not sent, with a Retry of
	// its own.
	for _, id := range kept {
		if id != msgID && !slices.Contains(with, id) {
			m.Conv.MarkUnsentOnce(convID, id)
		}
	}
	turnIDs := append(with, msgID)
	m.Conv.SentAgain(convID, with)
	// machine is the one a first message was to start on, which the chat
	// does not have yet.
	machine := ""
	// may is that pw code may have the message, though its sending failed.
	may := false
	fail := func(err error) error {
		if !may {
			for _, id := range turnIDs {
				m.Conv.MarkUnsentIn(convID, id, msgID)
			}
		}
		// Stopped by the person before it went: nothing more is to be said.
		if m.stoppedStart(st) {
			res.event("done", reqbody.O("finishReason", "stopped", "model", nil))
			return nil
		}
		// pw code where it would go is not signed in: what to do, and the
		// machine, which Check again asks afresh.
		var signIn *signInError
		if errors.As(err, &signIn) {
			res.event("error", reqbody.O("message", signIn.si.Message, "kind", "pwcode", "signIn", signIn.si))
			return nil
		}
		// The chat's endpoint has another address now, or is gone from
		// piko's list: nothing went, and the page offers to go on there.
		if mv := pwcode.EndpointMoved(err); mv != nil {
			res.event("error", reqbody.O("message", mv.Error(), "kind", "pwcode", "endpoint", mv.JSON()))
			return nil
		}
		// A mode refused at piko's limit on this computer: the page narrows
		// its list to the limit at once (web pwcode/pikoLimit.ts).
		if lr := limitRefusalOf(err); lr != nil {
			res.event("error", reqbody.O("message", lr.Error(), "kind", "pwcode", "pikoLimit", lr.ceiling))
			return nil
		}
		// The endpoint daemon found a sign-in in its empty folder: the page
		// offers to start it again with a new one.
		var ed *pwcode.EndpointDaemonError
		if errors.As(err, &ed) {
			res.event("error", reqbody.O("message", ed.Error(), "kind", "pwcode", "endpointDaemon", reqbody.O("signIn", ed.SignIn)))
			return nil
		}
		// pw code there runs on another ACTIVATE platform: nothing went.
		if pe := pwcode.OnAnotherPlatform(err); pe != nil {
			m.forgetPWCodeAvailability(userID(r))
			where := pe.JSON()
			if machine != "" {
				where.Set("machine", machine)
			}
			res.event("error", reqbody.O("message", pe.Error(), "kind", "pwcode", "platform", where))
			return nil
		}
		if _, ok := unreached(err); ok {
			// piko did not answer this message: what was kept of it
			// answering a moment ago is not, so the page's next look
			// finds it stalled and keeps asking until it answers.
			m.forgetPWCodeAvailability(userID(r))
		}
		said, detail := m.failure(err)
		out := reqbody.O("message", said, "kind", "pwcode")
		if detail != "" {
			out.SetValue("detail", detail)
		}
		if pwcode.IsGone(err) {
			out.SetValue("pikoGone", true)
		}
		res.event("error", out)
		return nil
	}
	if strings.TrimSpace(content) == "" && len(attached) == 0 {
		return fail(errors.New("there is no message to send"))
	}
	c := m.Conv.Get(convID)
	if c == nil {
		return fail(errors.New("the conversation is gone"))
	}
	// A session works in the folder of the conversation's agent
	// instructions; choosing others starts a session in theirs.
	persona := ""
	if body.Agent != nil {
		persona = extensions.NormalizeName(*body.Agent)
	}
	prior := c.PWCode
	if prior != nil && !prior.Continued && prior.Persona != persona {
		prior = nil
	}
	// Where the person chose to start it counts for the session a first
	// message makes; a later one works in the folder they chose then.
	//
	// Before anything else that goes there over pw ssh, the folder it works
	// in included, pw code on the Studio's own machine is asked whether it
	// is signed in: without that it would retry for minutes and then fail.
	asked := false
	signedIn := func() error {
		own := m.ownCluster()
		if asked || own == "" {
			return nil
		}
		asked = true
		return m.signInBefore(ctx, r, own, agentSiteName(own), directMachine, prior == nil || prior.Session == "")
	}
	if at := strings.TrimSpace(deref(body.PWCodeMachine)); prior != nil && prior.Session != "" && !prior.Relay || (prior == nil || prior.Session == "") && (at == "" || at == directMachine) {
		if err := signedIn(); err != nil {
			return fail(err)
		}
	}
	start, err := m.startFor(r, body, c, prior)
	if err != nil {
		return fail(err)
	}
	if machine = start.machine; machine != "" {
		if prior, err = m.startElsewhere(ctx, r, body, start, persona); err != nil {
			return fail(err)
		}
		m.Conv.SetPWCode(convID, prior)
		if c = m.Conv.Get(convID); c == nil {
			return fail(errors.New("the conversation is gone"))
		}
	}
	if machine == "" && (prior == nil || !prior.Relay) {
		if err := signedIn(); err != nil {
			return fail(err)
		}
	}
	var t *pwTarget
	if em := m.newEndpointModel(r, prior, start.machine, strings.TrimSpace(deref(body.PWCodeModel)), m.startModel(r).Model); em != "" {
		t, err = m.endpointTarget(r, prior, start.folder, em)
	} else if (prior == nil || prior.Endpoint == "") && m.endpointOnlyHere(r) {
		// No sign-in: never the account's daemon. (A chat on an endpoint
		// goes on in the endpoint daemon, pwcodeTargetIn.)
		err = pwErr(409, "Choose one of your endpoint's models for piko: this Studio is not signed in to ACTIVATE.")
	} else {
		t, err = m.pwcodeTargetIn(ctx, r, prior, start.folder)
	}
	if err != nil {
		return fail(err)
	}
	t.chatModel = StripAvailabilityMark(jsString(body.Model))
	// A pick is for the session a first message makes: one the chat has
	// already keeps its own model.
	if prior == nil || prior.Session == "" {
		t.picked, t.pickedAlloc = strings.TrimSpace(deref(body.PWCodeModel)), body.PWCodeAllocation
		if t.picked == "" && prior != nil && prior.Model != "" {
			// A chat moved to another model's owner: the model it moved to.
			t.picked = prior.Model
		}
		t.start.effort = pwcodeEffort(body.PWCodeEffort)
		t.last = m.startModel(r)
		// The mode chosen for the Studio's own machine (startFor); another
		// machine's session started with its own (startElsewhere).
		if start.machine == "" {
			t.start.mode = start.mode
		}
	}
	if old := c.PWCode; old != nil && prior == nil && !old.Continued && old.Session != "" && old.Site == t.site {
		_, _ = pwcode.ArchiveSession(ctx, t.client, old.Session)
	}
	if prior == nil && (c.PWCode == nil || !c.PWCode.Continued) {
		m.personaFolder(r, t, persona)
	} else if prior != nil {
		t.persona = prior.Persona
	}
	link, fresh, err := m.pwcodeSession(ctx, r, t, c)
	if err != nil {
		// The Studio assistant answers when pw code cannot have the tools.
		var down *studioToolsError
		if errors.As(err, &down) {
			return err
		}
		return fail(m.signedOutFirst(ctx, r, t, err))
	}
	if c = m.Conv.Get(convID); c == nil {
		return fail(errors.New("the conversation is gone"))
	}
	// The link as the chat has it now, which another request may have
	// changed as the session was checked.
	if c.PWCode == nil || c.PWCode.Session != link.Session {
		return fail(pwErr(409, "This chat went on in another session as the message was sent. Send it again."))
	}
	link = c.PWCode
	carried := startContext(c, fresh, st, msgID, turnIDs...)
	// The page takes the message from here, once the session is there; one
	// with attachments is sent from here, which has them.
	takes := body.OpensSession && carried == "" && len(attached) == 0
	opens := body.OpensSession && len(attached) == 0 && len(with) == 0 && slashLine.MatchString(strings.TrimSpace(content))
	if opens {
		// A command takes no turns with it: they go with the first message
		// sent from the view. Its own turn goes as it is handed (handFirst).
		link.Owed = owedTurns(c, fresh, carried, msgID)
	}
	// The session's tool calls run in the scope of this message; the
	// session is told of a scope it has not seen, with its first message,
	// and of a change of it (decided by id, scopetold.go), after what the
	// person typed (scopeTail), as a message from piko's view says it
	// (pwcodescope.go): the chat, the session's name and its transcript
	// have only what they typed.
	scopeTail := ""
	// A session a command opens is told nothing yet: the Scope it ran in
	// is the one its first message from the view is measured from.
	var toldNow *conversations.ScopeTold
	was := m.toldOf(r, link.Library, link.LabelScope, link.ScopeTold, link.ScopeNote)
	toldWords := m.pwScope(r, body, link)
	now := m.scopeHeld(r, link.Library, link.LabelScope, toldWords)
	if fresh {
		was = &conversations.ScopeTold{Library: now.Library, Labels: now.Labels, Note: link.ScopeNote, Before: true}
	}
	if !t.relay && !opens {
		switch {
		case fresh:
			scopeTail = toldWords
			toldNow = now
		case !sameTold(was, now):
			scopeTail = scopeLine(was, now)
			toldNow = now
		}
	}
	// A session on another machine is given the Studio's instructions with
	// its first message: nothing else takes them there.
	told := ""
	if link.Untold {
		told = m.relayWords(r)
	}
	m.changeLink(c, func(l *conversations.PWCodeLink) {
		l.Library, l.LabelScope, l.Tools = link.Library, link.LabelScope, link.Tools
		if toldNow != nil {
			l.ScopeNote, l.ScopeTold = toldNow.Note, toldNow
		} else {
			l.ScopeTold = toldKept(l.ScopeTold, l.ScopeNote, was)
		}
		if opens {
			l.Owed = link.Owed
		}
	})
	link = c.PWCode
	if fresh || start.machine != "" {
		m.learnAtStart(r, t.client, link)
	}
	res.event("pwcode", reqbody.O("session", link.Session, "url", link.URL, "site", link.Site, "workspace", link.Workspace, "model", link.Model, "modelNote", link.ModelNote, "modelFrom", link.ModelFrom, "modelMoved", t.modelMoved, "modelStuck", t.modelStuck, "gone", t.gone, "moved", t.moved, "endpoint", link.Endpoint))
	// What is handed to the page goes to it only while it has the
	// request: once it has let go, nobody would run it, and it is kept in
	// the chat, unsent, with Retry, as a message piko did not take is.
	if opens {
		if page.Err() != nil {
			return fail(errors.New("the command was not run: the page that sent it closed as piko's session was made"))
		}
		m.handFirst(res, convID, msgID, content, nil)
		return nil
	}
	if takes {
		kept := fail
		fail = func(err error) error {
			if page.Err() != nil {
				return kept(err)
			}
			m.handFirst(res, convID, msgID, content, err)
			return nil
		}
	}
	if err := m.refusedLine(content); err != nil {
		return fail(err)
	}
	d, err := pwcode.GetSession(ctx, t.client, link.Session)
	if err != nil {
		return fail(err)
	}
	after := int64(0)
	if n, ok := jsonv.Num(jsonv.Path(d, "lastSeq")); ok {
		after = int64(n)
	}
	images, note := m.pwcodeAttachments(ctx, r, t.client, link.Session, attached, jsonv.Path(d, "history"))
	text := carried + withAttachments(content, images, note)
	text = m.withStudioWords(text, told, scopeTail, m.linkedWords(r, convID, content))

	// The turn runs on past the request, so its reply is recorded when the
	// person has left; the request writes its events while it lasts.
	tctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), pwcodeTurnLimit)
	turn := &pwTurn{m: m, res: res, convID: convID, link: link, parent: body.UserMessageID, again: again, started: time.Now(), done: make(chan struct{}), spaceChanged: m.workspaceSpace(r, link),
		client: t.client, key: m.viewerPlatformKey(r), machine: firstNonEmpty(relayName(link), agentSiteName(t.site))}
	if !t.relay {
		turn.cluster = m.clusterOfTarget(t)
	}
	events := make(chan *jsonv.Object, 256)
	followErr := make(chan error, 1)
	m.pw.bg.Go(func() {
		followErr <- pwcode.Follow(tctx, t.client, link.Session, after, func(ev *jsonv.Object) bool {
			select {
			case events <- ev:
				return true
			case <-tctx.Done():
				return false
			}
		})
		close(events)
	})
	if m.startSends(st) {
		cancel()
		return fail(context.Canceled)
	}
	sent, err := pwcode.SendMessageWith(tctx, t.client, link.Session, text, images)
	if err != nil {
		cancel()
		_, cut := unreached(err)
		may = cut && pwssh.Of(err) == nil
		return fail(m.goneErr(ctx, r, t, m.sentUnsure(err, t)))
	}
	m.notGone(c)
	if link.Owed != nil || told != "" {
		m.changeLink(c, func(l *conversations.PWCodeLink) {
			l.Owed = nil
			if told != "" {
				l.Untold = false
			}
		})
	}
	// One continued from elsewhere has its name already.
	// One that takes over the chat gets its earlier turns too (carried),
	// and a new one its Scope (scopeTail), which pw code would name it
	// after.
	if (told != "" && link.LastMessage == "") || (fresh && (carried != "" || scopeTail != "")) {
		m.nameTold(r, c, t, content)
	}
	turn.id = jsonv.String(jsonv.Path(sent, "turnId"))
	st.sent = msgID
	m.giveWaitingName(r, c, t)
	m.follow(turn)
	// A Stop from here finds the turn (stopStart).
	m.endStart(convID, st)
	m.pw.bg.Go(func() {
		defer cancel()
		turn.run(events, followErr)
	})
	select {
	case <-turn.done:
	case <-page.Done():
	}
	return nil
}

// pwTurn follows one turn of a pw code session into the chat.
type pwTurn struct {
	m      *Module
	res    *sseWriter
	convID string
	// link is the chat's as the turn started, the turn's own copy: what
	// the chat keeps may have changed since.
	link   *conversations.PWCodeLink
	parent *string
	// again is what a Retry of the message it answers is (retryOf), for
	// a turn a chat's message started ("" for another).
	again   string
	id      string
	started time.Time
	done    chan struct{}

	content  strings.Builder
	parts    []conversations.Part
	model    string
	failed   string
	finished bool
	// stopped: the person stopped the turn (Stop), so its ending in an
	// error is what they asked for (under m.pw.mu).
	stopped bool
	// asks is the approvals the session has asked for in this turn and
	// not had answered (under m.pw.mu).
	asks []*jsonv.Object
	// spaceChanged queues the build of the person's space when the
	// session works in it; nil when it does not. wrote: the turn ran a
	// tool of pw code's own that may change files (its Studio tools tell
	// the index themselves).
	spaceChanged func()
	wrote        bool
	// client reaches the session; cluster is the cluster it runs on ("" for
	// a machine reached otherwise), machine its name, and key the viewer's,
	// whose answers about the machine's sign-in are kept.
	client                pwcode.Client
	cluster, machine, key string
	// reads reaches the session to read its history, for a turn whose
	// client is not set (one begun from the session's view).
	reads pwcode.Client
	// signIn is set when the turn showed that pw code there is not signed
	// in to ACTIVATE; told: the turn was stopped for it.
	signIn *pwcode.SignIn
	told   bool
	// said is what pw code said that showed it.
	said string
	// waits: the message waited for another turn, and none of its own has
	// been seen yet. dropped: it will have none (withdrawn, watchWait);
	// cancel ends the following. All under m.pw.mu.
	waits, dropped bool
	cancel         context.CancelFunc
	// ahead is the turn followed before it, nil for none.
	ahead *pwTurn
	// pikoMsg is piko's id for the message the turn began with, as its
	// user_message event named it ("" until then).
	pikoMsg string
	// heardTurn is piko's id for the turn as that event named it, where
	// the answer that began the turn named none (under m.pw.mu): what a
	// steer given to it is kept by.
	heardTurn string
}

// machineID is the id Check again names the turn's machine by.
func (t *pwTurn) machineID() string {
	if t.link != nil && t.link.Relay && t.link.Machine != "" {
		return t.link.Machine
	}
	return directMachine
}

// sawSignIn notes that pw code where the turn runs cannot reach ACTIVATE
// for want of a sign-in, and stops the turn, which would retry for
// minutes before failing the same way.
func (t *pwTurn) sawSignIn(said string, expired, stop bool) {
	if t.said == "" {
		t.said = strings.TrimSpace(strings.SplitN(said, "\n", 2)[0])
	}
	if t.signIn == nil {
		var si pwcode.SignIn
		if s := pwSites(); s != nil {
			si = s.Daemon.NoteSignIn(t.cluster, t.key, t.machine, expired)
			if t.link != nil && t.link.Site == agentsites.Local {
				const stop = "pw code daemon stop"
				si.Message = strings.ReplaceAll(si.Message, stop, s.Daemon.Command(t.link.Session, stop))
			}
		} else {
			si = pwcode.SignIn{State: pwcode.SignedOut, Machine: t.machine, Message: pwcode.SignInMessage(t.machine, "", expired)}
		}
		si.MachineID = t.machineID()
		t.signIn = &si
		t.emit("pwcode_signin", reqbody.O("conversationId", t.convID, "signIn", si))
	}
	if stop && !t.told && t.client != nil && t.link != nil {
		t.told = true
		client, session := t.client, t.link.Session
		t.m.pw.bg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = pwcode.InterruptSession(ctx, client, session)
		})
	}
}

// pwReadOnlyTools are pw code's own tools that change no file.
var pwReadOnlyTools = map[string]bool{"read": true, "grep": true, "glob": true, "ls": true, "list": true,
	"webfetch": true, "websearch": true, "todoread": true, "todowrite": true}

// workspaceSpace is how a turn tells the person's space that it changed,
// when the session's folder is in it: pw code's own tools write there on
// disk, which the space's index does not hear of, so the turn's end
// queues its build as a write from the Library does. nil when the folder
// is not in the space.
func (m *Module) workspaceSpace(r *http.Request, link *conversations.PWCodeLink) func() {
	f := m.A.Providers.SpaceFolder
	u := user(r)
	if link == nil || link.Relay || link.Workspace == "" || f == nil || u == nil || kb.SpaceFiles == nil {
		return nil
	}
	site, folder := f(u.Username)
	folder = strings.TrimSuffix(folder, "/")
	ws := strings.TrimSuffix(link.Workspace, "/")
	if folder == "" || !sameCluster(site, link.Site) || (ws != folder && !strings.HasPrefix(ws, folder+"/")) {
		return nil
	}
	lib, ok := ownSpaceLib(r)
	if !ok {
		return nil
	}
	// The turn ends after the request has.
	rr := r.WithContext(context.WithoutCancel(r.Context()))
	return func() { kb.SpaceFiles.Changed(rr, lib, nil) }
}

func (t *pwTurn) mine(ev *jsonv.Object) bool {
	id := jsonv.String(jsonv.Path(ev, "turnId"))
	return id == "" || t.id == "" || id == t.id
}

func (t *pwTurn) run(events <-chan *jsonv.Object, followErr <-chan error) {
	// Last of all, the chat's steers not seen landing are settled.
	defer t.m.steersAfter(t)
	// The turn stops being followed before done is closed, so a status read
	// as soon as the reply ends does not still say answering.
	defer close(t.done)
	defer t.m.unfollow(t)
	defer func() { t.ahead = nil }()
	for ev := range events {
		if t.handle(ev) {
			t.afterAhead()
			t.finish()
			return
		}
	}
	err := <-followErr
	if t.isDropped() {
		return
	}
	if err != nil && t.failed == "" {
		t.failed = t.lostReply(err)
	}
	if t.failed == "" {
		t.failed = "the connection to piko ended first"
	}
	t.afterAhead()
	t.finish()
}

// afterAhead waits for the turn before this one to be kept: each is
// followed by itself, and its end may be heard later.
func (t *pwTurn) afterAhead() {
	if t.ahead == nil {
		return
	}
	select {
	case <-t.ahead.done:
	case <-time.After(10 * time.Second):
	}
}

// studioToolPrefix is how pw code names the Studio's MCP tools. The chat
// shows them by their own names, which its renderers know.
const studioToolPrefix = "mcp__studio__"

// handle passes one event on; true when the turn has ended.
func (t *pwTurn) handle(ev *jsonv.Object) bool {
	str := func(k string) string { return jsonv.String(jsonv.Path(ev, k)) }
	if t.id != "" && str("turnId") == t.id {
		t.begun()
	}
	switch str("type") {
	case "user_message":
		if t.id == "" && str("turnId") != "" {
			t.m.pw.mu.Lock()
			if t.heardTurn == "" {
				t.heardTurn = str("turnId")
			}
			t.m.pw.mu.Unlock()
		}
		// The chat's message is marked with piko's id for it, by which the
		// session's history is read for what else the turn took.
		if id := str("messageId"); id != "" && t.id != "" && str("turnId") == t.id && t.pikoMsg == "" && t.parent != nil {
			t.pikoMsg = id
			t.m.Conv.MarkPikoTurn(t.convID, *t.parent, conversations.PikoMark{Turn: t.id, Message: id})
		}
	case "user_note", "user_note_withdrawn":
		// A steer landed in the turn, or was taken back: the Studio's list
		// of steers waiting leaves it.
		own := t.id
		if own == "" {
			t.m.pw.mu.Lock()
			own = t.heardTurn
			t.m.pw.mu.Unlock()
		}
		turn := str("turnId")
		if turn == "" && str("type") == "user_note_withdrawn" {
			turn = own
		}
		if t.link != nil && turn != "" && turn == own {
			dropped := t.m.steerSeen(t.convID, t.link.Session, str("noteId"), turn, str("type") == "user_note")
			// One with "before" (the message it lands ahead of) was held
			// over from a turn of this daemon's that was stopped while it
			// waited, under that turn: the newest of its note goes.
			if !dropped && str("type") == "user_note" && str("before") != "" {
				t.m.dropNewestNote(t.convID, t.link.Session, str("noteId"), true)
			}
		}
	case "state":
		t.m.Conv.SessionNamed(t.convID, t.link.Session, jsonv.String(jsonv.Path(ev, "state", "name")), jsonv.String(jsonv.Path(ev, "state", "autoName")))
		if u := jsonv.String(jsonv.Path(ev, "state", "remoteUrl")); u != "" && u != t.link.URL {
			t.link.URL = u
			t.m.Conv.UpdatePWCode(t.convID, t.link.Session, func(l *conversations.PWCodeLink) { l.URL = u })
			t.emit("pwcode", reqbody.O("session", t.link.Session, "url", u, "site", t.link.Site, "workspace", t.link.Workspace, "model", t.link.Model, "modelNote", t.link.ModelNote))
		}
	case "chunk":
		if t.mine(ev) {
			s := str("content")
			t.content.WriteString(s)
			t.emit("content", reqbody.O("text", s))
		}
	case "reasoning":
		if s := str("content"); s != "" && t.mine(ev) {
			t.emit("reasoning", reqbody.O("text", s))
		}
	case "tool_start":
		if t.mine(ev) {
			id := str("callId")
			name, studios := studioTool(str("name"))
			if !studios && !pwReadOnlyTools[strings.ToLower(name)] {
				t.wrote = true
			}
			t.parts = append(t.parts, conversations.Part{Kind: "tool_call", ID: id, Name: name, Args: str("args"), Status: "running"})
			t.emit("tool", reqbody.O("phase", "call", "id", id, "name", name, "args", str("args")))
		}
	case "tool_end":
		if t.mine(ev) {
			// Without the Studio's words above its answer (tooltold.go).
			id, result := str("callId"), str("result")
			name, studios := studioTool(str("name"))
			if studios {
				result = t.m.cutAnswer(result)
			}
			// piko marks a failed call of its own tools by its words
			// alone (stepfailed.go).
			bad := jsonv.Truthy(jsonv.Path(ev, "isError")) || stepFailed(str("name"), result)
			for i := range t.parts {
				if t.parts[i].ID == id {
					status := "ok"
					if bad {
						status = "error"
					}
					t.parts[i].Status = status
					r := keptResult(str("name"), result)
					t.parts[i].Result = &r
				}
			}
			t.emit("tool", reqbody.O("phase", "result", "id", id, "name", name, "summary", firstLine(result, 160), "error", bad))
		}
	case "approval_request":
		a := jsonv.Obj(jsonv.Path(ev, "approval"))
		if a != nil {
			// A Studio tool is asked for by its own name.
			for _, k := range []string{"tool", "command"} {
				if v, studios := studioTool(jsonv.String(jsonv.Path(a, k))); studios {
					a.Set(k, v)
				}
			}
			t.ask(a)
			t.emit("pwcode_approval", reqbody.O("conversationId", t.convID, "session", t.link.Session, "url", t.link.URL, "approval", a))
		}
	case "approval_resolved":
		t.answered(str("approvalId"))
		t.emit("pwcode_approval_resolved", reqbody.O("conversationId", t.convID, "approvalId", str("approvalId")))
	case "notice":
		// pw code retries a model call that failed: one that failed for
		// want of a sign-in fails every time.
		if failed, expired := pwcode.SignInFailure(str("content")); failed && t.mine(ev) {
			t.sawSignIn(str("content"), expired, true)
		}
	case "warning":
		if s := str("content"); strings.HasPrefix(s, "mcp studio:") {
			t.m.A.Log.Warn("piko chat: the Studio's MCP server did not connect", "session", t.link.Session, "detail", s)
			t.emit("reasoning", reqbody.O("text", "\n↳ the Studio's library tools did not connect to piko\n"))
		}
	case "error":
		if t.mine(ev) {
			t.failed = firstNonEmpty(str("content"), str("message"), "piko reported an error")
			if s := jsonv.String(jsonv.Path(ev, "turn", "model")); s != "" {
				t.model = s
			}
			if failed, expired := pwcode.SignInFailure(t.failed); failed {
				t.sawSignIn(t.failed, expired, false)
			}
			return true
		}
	case "done":
		if t.mine(ev) {
			if s := str("content"); s != "" {
				if t.content.Len() == 0 {
					t.emit("content", reqbody.O("text", s))
				}
				t.content.Reset()
				t.content.WriteString(s)
			}
			t.model = jsonv.String(jsonv.Path(ev, "turn", "model"))
			return true
		}
	}
	return false
}

func (t *pwTurn) finish() {
	if t.finished {
		return
	}
	t.finished = true
	m := t.m
	if t.wrote && t.spaceChanged != nil {
		t.spaceChanged()
	}
	messageID := "pwc-" + m.pw.stamp()
	content := t.content.String()
	m.pw.mu.Lock()
	stopped := t.stopped
	m.pw.mu.Unlock()
	// A turn cancelled where the Studio did not stop it: a Stop pressed in
	// the session's view, or the session closed. Where pw code there is
	// not signed in, that is why it was stopped (it retried for minutes).
	canceled := !stopped && t.signIn == nil && pwcode.Canceled(t.failed)
	if canceled && t.cluster != "" && t.key != "" {
		if s := pwSites(); s != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if si := s.Daemon.CheckSignIn(ctx, t.cluster, t.key, t.machine, false); si.Blocks() {
				si.MachineID = t.machineID()
				t.signIn = &si
				t.emit("pwcode_signin", reqbody.O("conversationId", t.convID, "signIn", si))
			}
			cancel()
		}
	}
	raw, noKey := "", ""
	if t.signIn != nil && t.failed != "" && strings.TrimSpace(content) == "" {
		raw, t.failed = firstNonEmpty(t.said, t.failed), ""
		content = t.signIn.Message
		t.emit("content", reqbody.O("text", content))
	} else if canceled && t.signIn == nil {
		stopped = true
	}
	if stopped && t.failed != "" {
		// A stopped turn ends with the daemon's error for it (its model
		// call cancelled): it was stopped, not failed.
		t.failed = ""
		if strings.TrimSpace(content) == "" {
			content = "Stopped."
			t.emit("content", reqbody.O("text", content))
		}
	}
	if t.failed != "" && strings.TrimSpace(content) == "" && t.link.Endpoint != "" && pikoinstall.KeyUnread(t.failed) {
		// piko has no key for the chat's endpoint now: said in words, and
		// over the composer the way to give it again.
		said, ours := m.pikoNoKey(t.link.Endpoint)
		noKey, t.failed, content = t.failed, "", said
		t.emit("content", reqbody.O("text", content))
		t.emit("pwcode_endpoint_key", reqbody.O("conversationId", t.convID, "name", t.link.Endpoint, "ours", ours, "message", said))
	}
	if t.failed != "" && strings.TrimSpace(content) == "" && t.link.Endpoint != "" && pikoinstall.KeyRefused(t.failed) {
		// The endpoint refused the key of an entry the Studio handed piko:
		// said in the Studio's words, with the way to give it again; an
		// entry the person made keeps piko's own advice.
		// piko holding an older key than the saved one is mended by giving
		// it again; else the saved key is the one refused, put right in
		// Settings, Accounts.
		if _, ours := m.pikoNoKey(t.link.Endpoint); ours {
			older := pikoinstall.Of(m.A).OlderKey(t.link.Endpoint)
			said := pikoinstall.Refused
			if older {
				said = pikoinstall.RefusedOlder
			}
			noKey, t.failed, content = t.failed, "", said
			t.emit("content", reqbody.O("text", content))
			t.emit("pwcode_endpoint_key", reqbody.O("conversationId", t.convID, "name", t.link.Endpoint, "ours", true, "refused", true, "older", older, "message", content))
		}
	}
	gone := ""
	if entry, model := pikoinstall.ModelName(firstNonEmpty(t.model, t.link.Model)); t.failed != "" && strings.TrimSpace(content) == "" && model != "" && pikoinstall.ModelGone(t.failed, model) {
		// The endpoint does not serve the chat's model: said first, with
		// where to pick another, and the endpoint's answer as it came
		// behind the reply's details.
		gone, t.failed, content = t.failed, "", m.pikoModelGone(entry, model)
		t.emit("content", reqbody.O("text", content))
	}
	if t.failed != "" && strings.TrimSpace(content) == "" {
		content = PikoUnfinished + t.failed
		t.emit("content", reqbody.O("text", content))
	}
	model := t.model
	if model == "" {
		model = t.link.Model
	}
	shown := "piko"
	if model != "" {
		shown += " · " + model
	}
	calls := 0
	for i := range t.parts {
		if t.parts[i].Status == "running" {
			t.parts[i].Status = "error"
		}
		calls++
	}
	reasoning := ""
	if calls > 0 {
		s := "s"
		if calls == 1 {
			s = ""
		}
		reasoning = fmt.Sprintf("piko ran %d tool call%s%s.", calls, s, tookWords(time.Since(t.started)))
		t.emit("reasoning", reqbody.O("text", reasoning))
	}
	// What pw code said, behind the reply's details toggle.
	if raw != "" {
		said := "What piko on " + t.machine + " said: " + raw
		if reasoning != "" {
			reasoning += "\n\n"
			said = "\n\n" + said
		}
		reasoning += strings.TrimPrefix(said, "\n\n")
		t.emit("reasoning", reqbody.O("text", said))
		m.A.Log.Warn("piko chat turn did not finish: piko there is not signed in to ACTIVATE", "session", t.link.Session, "machine", t.machine, "why", raw)
	}
	if gone != "" {
		said := "What the endpoint answered: " + pikoinstall.AsAnswered(gone)
		if reasoning != "" {
			said = "\n\n" + said
		}
		reasoning += said
		t.emit("reasoning", reqbody.O("text", said))
		m.A.Log.Warn("piko chat turn did not finish: the endpoint does not serve the chat's model", "session", t.link.Session, "model", t.link.Model)
	}
	if noKey != "" {
		said := "What piko said: " + noKey
		if reasoning != "" {
			said = "\n\n" + said
		}
		reasoning += said
		t.emit("reasoning", reqbody.O("text", said))
		m.A.Log.Warn("piko chat turn did not finish: piko has no key for the endpoint, or the endpoint refused it", "session", t.link.Session, "endpoint", t.link.Endpoint)
	}
	// A turn that did not finish is kept so (UnfinishedReason), and where
	// piko's first words are its reply, the chat's words for why follow
	// them behind the reply's details.
	finish := "stop"
	if t.failed != "" {
		finish = UnfinishedReason
		if !strings.HasPrefix(content, PikoUnfinished) {
			if reasoning != "" {
				reasoning += "\n\n"
			}
			reasoning += PikoUnfinished + t.failed
		}
	}
	// The messages the turn took after its first follow it, as the
	// session's history has them, and the reply follows them.
	parent := t.parent
	last, done := m.fillOwnTurn(t)
	if last != nil {
		parent = last
	}
	if turnSettling != nil {
		turnSettling(t.convID, "filled")
	}
	m.Conv.RecordReply(t.convID, conversations.Message{
		ID: messageID, Role: "assistant", Content: sp(content), ParentID: parent, Timestamp: nowISO(),
		Model: sp(shown), HasModel: true, Reasoning: reasoning, Parts: t.parts, FinishReason: finish,
	})
	if turnSettling != nil {
		turnSettling(t.convID, "recorded")
	}
	m.Conv.UpdatePWCode(t.convID, t.link.Session, func(l *conversations.PWCodeLink) {
		l.LastMessage = messageID
		// The reply is the chat's last message, and the chat lacks
		// nothing the session's history has.
		if done {
			l.MarkFilled(messageID)
		}
	})
	if t.failed != "" {
		m.A.Log.Warn("piko chat turn did not finish", "session", t.link.Session, "why", t.failed)
	}
	t.emit("done", reqbody.O("content", content, "finishReason", "stop", "model", shown, "messageId", messageID))
	if t.res != nil {
		t.res.end()
	}
}

// turnSettling, set by tests only, is called as a turn's end puts its
// messages in the chat ("filled") and records its reply ("recorded"),
// before the chat says the session has seen them.
var turnSettling func(convID, stage string)

// sliceRunes is s cut to n runes.
func sliceRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// keptRunes is how much of a step's result a chat keeps.
const keptRunes = 4000

// keptResult is what a chat keeps of a piko step's result: its first
// keptRunes runes, and of a shell command's its start and its end, keptRunes
// in all, since its exit code and what it wrote to STDERR come last. The
// page reads a result of keptRunes as one that may have been cut
// (web/src/pwcode/stepFailed.ts, KEPT).
func keptResult(name, result string) string {
	r := []rune(result)
	if name != "Bash" || len(r) <= keptRunes {
		return sliceRunes(result, keptRunes)
	}
	const head = keptRunes / 2
	tail := keptRunes - head
	for {
		mark := fmt.Sprintf("\n\n... %d characters left out ...\n\n", len(r)-head-tail)
		n := keptRunes - head - len([]rune(mark))
		if n == tail {
			return string(r[:head]) + mark + string(r[len(r)-tail:])
		}
		tail = n
	}
}

// apiMessage is an error's message for the person: an apierr's own text.
func apiMessage(err error) string {
	var ae *apierr.Error
	if errors.As(err, &ae) {
		return pwssh.Plain(ae.Message)
	}
	return pwssh.Plain(err.Error())
}

func firstLine(s string, n int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return sliceRunes(s, n)
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---- routes ----

func (m *Module) pwcodeRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	// What answers in chat for this person, and whether pw code is offered.
	// For a conversation (?conversation=), by the same rule its next
	// message is sent by (engineState): default is what a new chat starts
	// with, current what this one answers with, and pwcode whether pw
	// code can answer it, with why not; stalled, that the reason is piko
	// not answering now, which the page asks about again by itself;
	// onEndpoint, that piko is this Studio's on an endpoint of its own,
	// which the menu keeps where it cannot answer now.
	h("GET /api/chat/engine", func(w http.ResponseWriter, r *http.Request) error {
		var c *conversations.Conversation
		if id := r.URL.Query().Get("conversation"); id != "" {
			if v, err := m.visibleChat(r, id); err == nil {
				c = v
			}
		}
		// ask=1: the piko menu opened, a person's press. check=1: a model
		// list opened, which asks whether piko answers afresh (withAfresh).
		if r.URL.Query().Get("ask") == "1" {
			r = r.WithContext(withPress(r.Context()))
		}
		if r.URL.Query().Get("check") == "1" {
			r = r.WithContext(withAfresh(r.Context()))
		}
		v := m.engineState(r, c, r.URL.Query().Get("last"))
		def, current, why, down, stalled := v.newChat, v.current, v.why, v.toolsDown, v.stalled
		var reason, tools, activateWhy any
		if v.activateWhy != "" {
			activateWhy = v.activateWhy
		}
		if why != "" {
			reason = why
		}
		if down != "" {
			tools = down
		}
		// lastModel is the one the person chose last for pw code, with the
		// allocation that billed it, which a new chat's session runs on
		// unless they pick another first; model, where they have none, the
		// one Settings names ("" for pw code's own).
		last := m.startModel(r)
		agent := ""
		if c != nil && c.Harness != nil {
			agent = c.Harness.Agent
		}
		return reqbody.OK(w, reqbody.O("setting", m.eff().ChatEngine, "default", def, "current", current, "answered", conversationEngine(c) != "",
			"pwcode", why == "", "reason", reason, "stalled", stalled, "onEndpoint", v.endpoint, "activateWhy", activateWhy, "platform", m.platformRefused(r, c, v.platformWhy()), "toolsDown", tools, "model", m.eff().PWCodeModel, "lastModel", last.Model, "lastAllocation", last.Allocation,
			"harnesses", m.harnessList(r), "harnessAgent", agent))
	})
	h("PUT /api/chat/engine", m.switchNewChat)
	h("POST /api/chat/pwcode/restart", m.pwcodeRestart)
	// Whether a new pw code chat needs a model chosen first.
	h("GET /api/chat/pwcode/model", func(w http.ResponseWriter, r *http.Request) error {
		return reqbody.OK(w, reqbody.O("needed", m.pwcodeNeedsModel(r)))
	})
	h("PUT /api/chat/pwcode/model", m.rememberModel)
	// The person switches what answers a conversation, between turns.
	h("PUT /api/chat/conversations/{id}/engine", func(w http.ResponseWriter, r *http.Request) error {
		c, err := m.ownChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		b, err := reqbody.Read(r)
		if err != nil {
			return err
		}
		engine := jsString(b.M()["engine"])
		outside := m.harnessNamed(engine)
		if engine != enginePWCode && engine != engineStudio && outside == nil {
			return apierr.New(400, "engine is pwcode, studio, or a harness this Studio offers")
		}
		if m.Conv.Answering(c.ID) || m.following(c.ID) {
			return apierr.New(409, "A reply is being written in this chat; switch when it ends.")
		}
		// The menu offers pw code only where it can answer (engineState).
		if engine == enginePWCode {
			if why, _ := m.pwcodeWhyFor(r, c); why != "" {
				return pwErr(409, why)
			}
		}
		if outside != nil {
			if why := m.harnessWhy(user(r), outside); why != "" {
				return pwErr(409, why)
			}
		}
		was := conversationEngine(c)
		m.Conv.SetEngine(c.ID, engine)
		m.keepEngine(engine)
		// say: the person's Install and use moved this chat to piko; one
		// that already has messages says who answers from here on.
		noted := false
		if b.M()["say"] == true && engine == enginePWCode && was != enginePWCode && len(c.Messages) > 0 && m.endpointOnlyHere(r) {
			noted = m.Conv.AppendNoteKind(c.ID, "engine-switch", m.endpointOnlyNote(b.Str("model")))
		}
		return reqbody.OK(w, reqbody.O("engine", engine, "noted", noted))
	})
	// The conversation's pw code session as it is now: whether a turn is
	// running, what it waits to be approved, and where it shows on the web,
	// so a page that lost the reply's stream picks the turn up again.
	h("GET /api/chat/pwcode/{id}", func(w http.ResponseWriter, r *http.Request) error {
		// A chat pw code has not answered has nothing to show.
		if c, err := m.visibleChat(r, r.PathValue("id")); err != nil {
			return err
		} else if c.PWCode == nil || c.PWCode.Session == "" {
			return reqbody.OK(w, reqbody.O("session", nil, "status", "idle", "answering", false, "approvals", []any{}))
		}
		c, t, err := m.ownPWCode(r)
		if err != nil {
			return err
		}
		d, err := pwcode.GetSession(r.Context(), t.client, c.PWCode.Session)
		if pwcode.IsGone(err) {
			return pwErr(http.StatusServiceUnavailable, pwcode.PikoGone)
		}
		if why := pwcode.NotStartedWhy(err); why != "" {
			return pwErr(http.StatusConflict, why)
		}
		if err != nil {
			return err
		}
		approvals := jsonv.Arr(jsonv.Path(d, "approvals"))
		if approvals == nil {
			approvals = []any{}
		}
		// How the session's studio server stands, for the chat bar's menu.
		var tools any
		if t.relay {
			// The platform does not pass a session's MCP state on, so the
			// menu says what is known: whether pw code on that machine has
			// this Studio, which sessions started there since have.
			tools = reqbody.O("connected", false, "count", 0, "relay", true, "has", c.PWCode.HasTools, "machineHas", m.bridgePrefs().get(m.toolsWho(r), c.PWCode.Machine).URL != "")
		} else if s, err := studioMCPState(r.Context(), t.client, c.PWCode.Session); err == nil && s != nil {
			v, _ := s.Get("connected")
			_, n := serverTools(s)
			tools = reqbody.O("connected", jsonv.Truthy(v) && jsonv.String(jsonv.Path(s, "err")) == "", "count", n, "error", jsonv.String(jsonv.Path(s, "err")))
		}
		var codePage any
		if c.PWCode.Continued && c.PWCode.Machine != "" {
			codePage = CodePageLink(c.PWCode.Machine, c.PWCode.Session)
		}
		return reqbody.OK(w, reqbody.O("session", c.PWCode.Session, "url", c.PWCode.URL, "status", jsonv.String(jsonv.Path(d, "status")),
			"answering", m.following(c.ID), "approvals", approvals, "tools", tools, "continued", c.PWCode.Continued, "codePage", codePage, "model", c.PWCode.Model, "modelNote", c.PWCode.ModelNote,
			"relay", c.PWCode.Relay, "machine", relayMachine(c.PWCode)))
	})
	// A chat whose session runs on another machine moves to a new session
	// there, which has the tools pw code on that machine has now (a session
	// keeps the ones it started with); its next message gives the new
	// session the conversation so far. The old session is left as it is.
	h("POST /api/chat/pwcode/{id}/new-session", func(w http.ResponseWriter, r *http.Request) error {
		c, t, err := m.ownPWCode(r)
		if err != nil {
			return err
		}
		if !t.relay {
			return pwErr(409, "This chat's session is one the Studio reaches itself: it checks the tools before each message.")
		}
		if m.Conv.Answering(c.ID) || m.following(c.ID) {
			return pwErr(409, "A reply is being written in this chat; start a new session when it ends.")
		}
		has := m.bridgePrefs().get(m.toolsWho(r), c.PWCode.Machine).URL != ""
		if relayed, up, why := m.toolsRelayReady(r.Context(), r, c.PWCode.Machine, 15*time.Second); relayed && !up {
			return pwErr(502, "A new session would not have the Studio's tools: "+relayDownWhy(firstNonEmpty(c.PWCode.MachineName, c.PWCode.Machine), why)+". Try again in a moment.")
		}
		link := m.newRelaySession(r.Context(), t, c, has)
		if link.err != nil {
			return link.err
		}
		m.Conv.SetPWCode(c.ID, link.link)
		m.Conv.SetEngine(c.ID, enginePWCode)
		m.A.Log.Info("piko chat: started a new session on the chat's machine", "conversation", c.ID, "machine", link.link.Machine, "from", c.PWCode.Session, "session", link.link.Session)
		return reqbody.OK(w, reqbody.O("session", link.link.Session, "url", link.link.URL, "model", link.link.Model, "machine", relayMachine(link.link)))
	})
	h("POST /api/chat/pwcode/{id}/interrupt", func(w http.ResponseWriter, r *http.Request) error {
		c, t, err := m.ownPWCode(r)
		if err != nil {
			return err
		}
		// The turn is marked before the session is stopped: its error for
		// the stop can reach the chat before the interrupt is answered.
		m.pw.mu.Lock()
		turn := m.pw.running(c.ID)
		if turn != nil {
			turn.stopped = true
		}
		m.pw.mu.Unlock()
		if _, err := pwcode.InterruptSession(r.Context(), t.client, c.PWCode.Session); err != nil {
			if turn != nil {
				m.pw.mu.Lock()
				turn.stopped = false
				m.pw.mu.Unlock()
			}
			return err
		}
		return reqbody.OK(w, reqbody.O("ok", true))
	})
	h("POST /api/chat/pwcode/{id}/approvals/{approval}", func(w http.ResponseWriter, r *http.Request) error {
		c, t, err := m.ownPWCode(r)
		if err != nil {
			return err
		}
		return m.answerApproval(w, r, c, t)
	})
	// The same for the session the Code page has open, in a chat or not.
	h("POST /api/chat/pwcode/page/{machine}/{id}/approvals/{approval}", func(w http.ResponseWriter, r *http.Request) error {
		c, t, err := m.proxiedSession(r)
		if err != nil {
			return err
		}
		return m.answerApproval(w, r, c, t)
	})
}

// answerApproval sends the viewer's answer to what their session waits on.
func (m *Module) answerApproval(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget) error {
	approval := r.PathValue("approval")
	if !approvalRe(approval) {
		return pwErr(400, "not an approval id")
	}
	rb, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	var in struct {
		Allowed bool   `json:"allowed"`
		Message string `json:"message"`
		// An ask's answers, one per question, or chat to talk them
		// through instead; a plan's feedback with a rejection.
		Answers []askAnswer `json:"answers"`
		Chat    bool        `json:"chat"`
		Kind    string      `json:"kind"`
		// Mode is what an approved plan leaves plan mode into.
		Mode string `json:"mode"`
	}
	if rb.Present {
		_ = json.Unmarshal(rb.Raw, &in)
	}
	if in.Kind == "ask" {
		answer, err := askAnswerBody(in.Answers, in.Chat)
		if err != nil {
			return err
		}
		if _, err := pwcode.AnswerApproval(r.Context(), t.client, c.PWCode.Session, approval, answer); err != nil {
			return asPage(c, err)
		}
		return reqbody.OK(w, reqbody.O("ok", true))
	}
	answer := jsonv.NewObject("allowed", in.Allowed)
	mode := ""
	if in.Kind == "plan" && in.Allowed {
		mode = planMode(in.Mode, t.relay)
		// The mode it leaves plan mode into is held to piko's limit on
		// this computer as piko gives it now (pwcodelimitnow.go).
		if _, err := m.limitNow(r.Context(), r, t, mode); err != nil {
			return err
		}
		answer.Set("mode", mode)
	} else if in.Kind == "plan" && !in.Allowed {
		if msg := sliceRunes(strings.TrimSpace(in.Message), 2000); msg != "" {
			answer.Set("feedback", msg)
		}
	} else if !in.Allowed {
		msg := sliceRunes(strings.TrimSpace(in.Message), 500)
		if msg == "" {
			msg = "Denied from the Studio."
		}
		answer.Set("denyMessage", msg)
	}
	if _, err := pwcode.AnswerApproval(r.Context(), t.client, c.PWCode.Session, approval, answer); err != nil {
		return asPage(c, err)
	}
	if mode != "" {
		m.logModeChange(r, c, t, mode, "chat plan answer")
	}
	return reqbody.OK(w, reqbody.O("ok", true))
}

// planMode is the mode an approved plan's session leaves plan mode into.
// pw code changes the mode only when the answer names one, so without it
// the session stays in plan mode and refuses every edit. The direct path
// takes auto, as the terminal's Approve does; through the relay the
// machine refuses a mode above its remote ceiling, accept-edits unless its
// owner widened it, so that is the default there.
func planMode(asked string, relay bool) string {
	switch asked {
	case "auto", "accept-edits":
		if !(relay && asked == "auto") {
			return asked
		}
	}
	if relay {
		return "accept-edits"
	}
	return "auto"
}

// ownPWChat is the viewer's own chat id: 404 where they cannot see it, 403
// where it is someone else's shared with them.
func (m *Module) ownPWChat(r *http.Request, id string) (*conversations.Conversation, error) {
	c, err := m.visibleChat(r, id)
	if err != nil {
		return nil, err
	}
	if m.A.Cfg.AuthEnabled() {
		u := user(r)
		if u == nil || c.Owner == nil || *c.Owner != u.Username {
			return nil, pwErr(403, "Only the person whose chat this is can direct its piko session.")
		}
	}
	return c, nil
}

func approvalRe(s string) bool {
	if s == "" || len(s) > 80 {
		return false
	}
	for _, c := range s {
		if !(c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// ownPWCode is the viewer's own conversation with a pw code session, and
// that session's daemon reached as them.
func (m *Module) ownPWCode(r *http.Request) (*conversations.Conversation, *pwTarget, error) {
	c, err := m.ownPWChat(r, r.PathValue("id"))
	if err != nil {
		return nil, nil, err
	}
	if c.PWCode == nil || c.PWCode.Session == "" {
		return nil, nil, pwErr(409, "This chat has no piko session.")
	}
	t, err := m.pwcodeTarget(r.Context(), r, c.PWCode)
	if err != nil {
		return nil, nil, err
	}
	if t.site != c.PWCode.Site {
		return nil, nil, pwErr(409, "This chat's piko session is on "+c.PWCode.Site+", which this Studio does not reach for you.")
	}
	return c, t, nil
}

// emit writes one event to the request following the turn, when one is:
// a turn the Studio records in the background has none.
func (t *pwTurn) emit(name string, payload any) {
	if t.res != nil {
		t.res.event(name, payload)
	}
}

// failedResult says whether a piko tool result is a failed call's: pw code
// begins one with "Error:", and a Studio tool that refused with "Tool
// error:", from before the Studio's MCP server marked it isError.
func failedResult(result string) bool {
	return strings.HasPrefix(result, "Error:") || strings.HasPrefix(result, "Tool error:")
}
