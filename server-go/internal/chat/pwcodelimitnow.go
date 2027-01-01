package chat

import (
	"context"
	"errors"
	"net/http"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A chat on this computer is held to piko's limit as piko gives it at the
// moment the chat starts in a mode the person picked, or its mode is
// changed (the list, /permissions, a plan's answer, /plan). The machine
// record the page has can be a minute old (pwcodeHereCached), and the
// limit may have been lowered meanwhile in piko's own settings, so the
// status is read again from the daemon the start or the change goes to,
// right before it. A mode above the limit is refused, never narrowed: the
// person sees what they asked for was not sent, and why.
//
// Read only is above no limit and is not read for. A daemon that does not
// answer the read is not taken to allow what it allowed before: Auto and
// Bypass permissions are refused, and so is a mode above the last limit
// it gave. The start or change would go to the same daemon right after,
// so the refusal costs nothing it would have done.

// limitRank is piko's order of the modes (permissions.Clamp): a limit of
// Read only leaves Plan out too.
var limitRank = map[string]int{"read-only": 0, pwcode.PlanMode: 1, "accept-edits": 2, "auto": 3, "bypass-permissions": 4}

// limitWords are the modes as the mode list names them.
var limitWords = map[string]string{"read-only": "Read only", pwcode.PlanMode: "Plan", "accept-edits": "Accept edits", "auto": "Auto", "bypass-permissions": "Bypass permissions"}

// limitUnanswered is the refusal where piko on this computer did not
// answer the read.
const limitUnanswered = "piko on this computer is not answering, so its limit could not be read."

// errKeptSilent is a read not made, as the daemon is kept as not
// answering.
var errKeptSilent = errors.New("piko on this computer is kept as not answering")

// limitRefusal is a mode refused at piko's limit on this computer. ceiling
// is the limit read, "" where piko did not answer: the page narrows its
// list to it at once.
type limitRefusal struct {
	err     *apierr.Error
	ceiling string
}

func (e *limitRefusal) Error() string { return e.err.Message }
func (e *limitRefusal) Unwrap() error { return e.err }

// limitRefusalOf is err's limitRefusal, nil where it is none.
func limitRefusalOf(err error) *limitRefusal {
	var lr *limitRefusal
	if errors.As(err, &lr) {
		return lr
	}
	return nil
}

// noteLimit keeps st's limit as the viewer's last; nil keeps nothing.
// Every daemon here reads the same settings file, so it is one limit
// whichever daemon gave it.
func (m *Module) noteLimit(r *http.Request, st *jsonv.Object) {
	if st == nil {
		return
	}
	ceiling, _ := remoteCeiling(st)
	m.pw.mu.Lock()
	if m.pw.limits == nil {
		m.pw.limits = map[string]string{}
	}
	m.pw.limits[userID(r)] = ceiling
	m.pw.mu.Unlock()
}

// lastLimit is the viewer's last limit, Read only where none was read.
func (m *Module) lastLimit(r *http.Request) string {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if c := m.pw.limits[userID(r)]; c != "" {
		return c
	}
	return "read-only"
}

// limitNow refuses mode for a chat on this computer (t not relayed) where
// piko's limit, read now from t's daemon, leaves it out, or where that
// daemon does not answer and mode is one the rules above refuse then. It
// gives the status it read, nil where none was read. A mode it does not
// rank is left to the caller's own check.
func (m *Module) limitNow(ctx context.Context, r *http.Request, t *pwTarget, mode string) (*jsonv.Object, error) {
	rank, ok := limitRank[mode]
	if t == nil || t.relay || !ok || rank == 0 {
		return nil, nil
	}
	s := pwSites()
	if s == nil || s.Daemon == nil || t.client == nil {
		return nil, nil
	}
	before := m.lastLimit(r)
	// A daemon kept as not answering (pwcode silent.go) is taken at its
	// mark, and not waited on for the read.
	var st *jsonv.Object
	err := errKeptSilent
	if !s.Daemon.Silent(t.client) {
		st, err = s.Daemon.StatusBefore(ctx, t.client)
	}
	if err != nil {
		if rank >= limitRank["auto"] || rank > limitRank[before] {
			m.A.Log.Warn("piko chat: a mode was refused, as piko on this computer did not answer for its limit", "mode", mode,
				"last", before, "endpoint", t.endpoint != "", "err", err.Error())
			return nil, &limitRefusal{err: &apierr.Error{Status: http.StatusConflict, Message: limitUnanswered}}
		}
		return nil, nil
	}
	if jsonv.String(jsonv.Path(st, "remoteMaxPermissionMode")) == "" {
		// A pw older than piko's limit names none, and holds nothing to one.
		return st, nil
	}
	m.noteLimit(r, st)
	ceiling, _ := remoteCeiling(st)
	if ceiling != before {
		// The page's record of this computer is read again at its next look.
		m.forgetHere()
	}
	if rank <= limitRank[ceiling] {
		return st, nil
	}
	m.A.Log.Info("piko chat: a mode above piko's limit on this computer was refused", "mode", mode, "limit", ceiling, "endpoint", t.endpoint != "")
	raise := "raise the limit in Settings, piko, Permissions."
	if m.A.Cfg.AuthEnabled() {
		raise = "raise the limit in piko: run /settings."
	}
	msg := "piko on this computer allows at most " + limitWords[ceiling] + " from the Studio, so " + limitWords[mode] + " was not used. Choose a narrower mode, or " + raise
	return st, &limitRefusal{err: &apierr.Error{Status: http.StatusConflict, Message: msg}, ceiling: ceiling}
}
