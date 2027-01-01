package pwcode

import (
	"bufio"
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// A daemon on this host that took a connection and did not answer its
// status within answerWait (one stopped by SIGSTOP, a loaded computer, a
// slow disk) is kept as silent. While it is, what a page reads of it by
// itself fails at once, as a stall (Stalled), instead of each read waiting
// answerWait again and holding the page's connections meanwhile. A
// person's own action (Asked, or any request that is not a GET) still
// asks, so the first one after the daemon answers again goes through, and
// that answer ends the mark. So does any other answer of that daemon.
//
// Nothing asks a silent daemon on a timer: a page's read that finds the
// mark older than recheckAfter still fails at once, and one check of the
// daemon's status runs behind it. With no page open, nothing asks.
//
// Only "accepted and no answer within answerWait" sets the mark: a
// refused socket, a connection reset, an answer that is an error, a
// request whose own caller went away (its context ended first), or one
// that waited less than answerWait (a shorter wait of its caller's) does
// not.

type silentFields struct {
	silentMu   sync.Mutex
	silentAt   map[place]time.Time
	rechecking map[place]bool
	// silenceTurns counts the marks begun and ended (SilenceTurns).
	silenceTurns atomic.Int64
}

// SilenceTurns counts the times a daemon on this host came to be kept as
// silent, and the times one so kept answered again, so what was kept of
// it before either can be asked afresh at once.
func (s *Service) SilenceTurns() int64 { return s.silenceTurns.Load() }

// Silent reports whether c, a daemon on this host, is kept as silent now:
// for Local, the account's daemon or the Studio's own beside it. It asks
// nothing.
func (s *Service) Silent(c Client) bool {
	l, ok := c.(*localClient)
	if !ok {
		return false
	}
	s.silentMu.Lock()
	defer s.silentMu.Unlock()
	if l.at == routed {
		_, a := s.silentAt[accounts]
		_, o := s.silentAt[studios]
		return a || o
	}
	_, ok = s.silentAt[l.at]
	return ok
}

// recheckAfter is how old a mark is before a page's read starts a check of
// the daemon behind it: twice answerWait, 10 s.
func recheckAfter() time.Duration { return 2 * answerWait }

type askedKey struct{}

// Asked marks ctx as a person's own action (a message, Retry, a start):
// what it asks of a daemon kept as silent is asked, not refused at once.
func Asked(ctx context.Context) context.Context { return context.WithValue(ctx, askedKey{}, true) }

func asked(ctx context.Context) bool { return ctx.Value(askedKey{}) != nil }

type pageReadKey struct{}

// pageRead marks ctx as a read the page makes by itself (a GET, not
// Asked), which a daemon kept as silent refuses at once.
func pageRead(ctx context.Context) context.Context {
	if asked(ctx) {
		return ctx
	}
	return context.WithValue(ctx, pageReadKey{}, true)
}

func isPageRead(ctx context.Context) bool { return ctx.Value(pageReadKey{}) != nil }

// silentError is a page's read refused as its daemon is kept as silent:
// a stall, as one waited out would be.
func silentError() error {
	return &DaemonError{Message: "piko daemon did not answer in time", Unreached: true, Late: true, kept: true}
}

// keptSilent reports whether err is a read refused at once (silentError),
// which asked nothing and so says nothing of the daemon.
func keptSilent(err error) bool {
	var de *DaemonError
	return errors.As(err, &de) && de.kept
}

// heldBack is silentError for a page's read of the daemon at, where it is
// kept as silent, nil where the read may go. A mark older than
// recheckAfter starts one check of the daemon, behind this read.
func (s *Service) heldBack(ctx context.Context, at place) error {
	if !isPageRead(ctx) {
		return nil
	}
	s.silentMu.Lock()
	defer s.silentMu.Unlock()
	t, ok := s.silentAt[at]
	if !ok {
		return nil
	}
	if time.Since(t) >= recheckAfter() && !s.rechecking[at] {
		if s.rechecking == nil {
			s.rechecking = map[place]bool{}
		}
		s.rechecking[at] = true
		go s.recheck(at)
	}
	return silentError()
}

// noteStatus keeps what asking the daemon at its status found (err, nil
// for an answer) after waiting waited: no answer within answerWait marks
// it silent, any answer ends a mark. Nothing is kept where the asker went
// away first (ctx ended), where it gave up sooner than answerWait, or
// where nothing was asked (keptSilent).
func (s *Service) noteStatus(ctx context.Context, at place, err error, waited time.Duration) {
	if ctx.Err() != nil || keptSilent(err) {
		return
	}
	if timedOut(err) {
		if waited >= answerWait {
			s.markSilent(at)
		}
		return
	}
	s.answered(at)
}

func (s *Service) markSilent(at place) {
	s.silentMu.Lock()
	defer s.silentMu.Unlock()
	if s.silentAt == nil {
		s.silentAt = map[place]time.Time{}
	}
	if _, was := s.silentAt[at]; !was {
		s.silenceTurns.Add(1)
	}
	s.silentAt[at] = time.Now()
}

// answered ends the mark of the daemon at, which answered.
func (s *Service) answered(at place) {
	s.silentMu.Lock()
	defer s.silentMu.Unlock()
	if _, ok := s.silentAt[at]; ok {
		delete(s.silentAt, at)
		s.silenceTurns.Add(1)
	}
}

// recheck asks the daemon at its status once, on a connection of its own,
// and keeps what it found. A dial that fails (nothing listens) ends the
// mark: there is no daemon there to be silent, and the next read finds
// that out for itself.
func (s *Service) recheck(at place) {
	defer func() {
		s.silentMu.Lock()
		delete(s.rechecking, at)
		s.silentMu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), answerWait+time.Second)
	defer cancel()
	conn, err := s.dialAt(ctx, at)
	if err != nil {
		s.answered(at)
		return
	}
	defer conn.Close()
	asked := time.Now()
	conn.SetDeadline(asked.Add(answerWait))
	_, err = statusOn(conn, bufio.NewReader(conn))
	s.noteStatus(ctx, at, err, time.Since(asked))
}

// noteAnswer keeps what a request of route to the daemon at found: its
// status asked and not answered in time marks it silent, and any answer,
// an error's included, ends a mark.
func (s *Service) noteAnswer(ctx context.Context, at place, path string, err error, waited time.Duration) {
	if at == routed {
		return
	}
	if path == "/v1/status" {
		s.noteStatus(ctx, at, err, waited)
		return
	}
	var de *DaemonError
	if err == nil || errors.As(err, &de) && de.Status > 0 {
		s.answered(at)
	}
}

// timedOut reports whether err is a request that was taken and not
// answered in time: a connection's deadline, or a request's own timeout.
func timedOut(err error) bool {
	if err == nil {
		return false
	}
	var de *DaemonError
	if errors.As(err, &de) {
		return de.Unreached && de.Late
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
