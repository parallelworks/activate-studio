package remote

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// A call that hears nothing: a query, or a file's preview, on a shared
// connection that died after the computer slept or changed network would
// wait its whole time (120 s) and then say only that the session ended,
// when ssh gives up. A query over a big index that works says nothing for
// minutes too, so silence alone does not tell the two apart. What does is
// the far side's answer to a new session on the same master (stale.go,
// sessionLine): once a call riding on a live master has heard nothing for
// askFirst, the master is asked for a session that runs `true`. The far
// side's confirmation, or the command's end, says the connection works,
// and the call waits on, asked again after each askAgain of silence. No
// confirmation within answerWait (20 s, past the queue of a slow uplink,
// longer after slow answers: waitFor) says it does not answer: the call ends
// with the computer's name and the time it waited, and the connection is
// marked silent, so the person's next press proves it and goes over a new
// one (stale.go). Nothing is ended here, and nobody signs in.
//
// Anything heard on the connection meanwhile (this call, another call, a
// transfer, the terminal) counts as an answer. Where this ssh is not known
// to say sessionLine (lineSure), no answer ends nothing: the call waits as
// before.
var (
	// askFirst is how long a call hears nothing before the master is
	// asked: as long as a listing waits for a computer.
	askFirst = 10 * time.Second
	// askAgain is how long a call that was answered for hears nothing
	// before the master is asked again.
	askAgain = 30 * time.Second
	// answerWait is how long the master has to answer. ssh has one TCP
	// stream for the whole master, so the question waits behind what is
	// queued ahead of it on a slow uplink: a paste in a terminal, or an
	// upload on another connection that fills the router's queue, held
	// the answer 5 to 17 s on a link of 1 Mbit with a queue of 1 MB.
	// Writes the Studio makes on the master (a transfer, the terminal)
	// count as heard while they go through, so no question is asked
	// beside them.
	answerWait = 20 * time.Second
	// A master that answered slowly lately has slowTimes its slowest
	// answer in the last slowKept, where that is longer than answerWait,
	// at most answerMost: the queue of a slow link grows as an upload
	// beside it goes on (on 256 kbit with a queue of 1 MB, answers took
	// 9, 11 and then 17 s as a copy on another connection went on).
	slowTimes  = 3
	slowKept   = 5 * time.Minute
	answerMost = 90 * time.Second
	// answerSure is how long a question may go unconfirmed, with nothing
	// heard, for a call its caller gave up on at its own limit (a search
	// at its time limit) to be said not answered (Unanswered). It only
	// words what the caller says: nothing is cut by it.
	answerSure = 5 * time.Second
)

// askNote is the last question asked of a socket's master: when, whether
// it has ended, whether it was answered, and whether its ssh is one known
// to say sessionLine.
type askNote struct {
	at      time.Time
	done    bool
	ok      bool
	openssh bool
}

// Unanswered is whether site's computer did not answer a call begun at
// since that its caller gave up on: nothing was heard on its shared
// connection since, and a question of the master asked since then found
// it not answering, or has had no confirmation for answerSure where the
// master has not answered slower than that lately (a slow link's queue).
// False wherever it cannot tell: no shared connection, no question asked
// yet, an ssh not known to say sessionLine.
func (p *Pool) Unanswered(site string, since time.Time) bool {
	if !IsSSH(site) {
		return false
	}
	sock := p.sockFor(site, "")
	if sock == "" {
		return false
	}
	p.staleMu.Lock()
	defer p.staleMu.Unlock()
	if p.heardSinceLocked(sock, since) || p.noLine.Load() {
		return false
	}
	n, ok := p.asked[sock]
	if !ok || n.at.Before(since) || !n.openssh {
		return false
	}
	if n.done {
		return !n.ok
	}
	if was, ok := p.slow[sock]; ok && time.Since(was.at) <= slowKept && was.took >= answerSure {
		return false
	}
	return time.Since(n.at) >= answerSure
}

// slowAnswer is how long a master took to answer, and when.
type slowAnswer struct {
	took time.Duration
	at   time.Time
}

// noteAnswer keeps how long sock's master took to answer, where it is the
// slowest of the last slowKept.
func (p *Pool) noteAnswer(sock string, took time.Duration) {
	p.staleMu.Lock()
	defer p.staleMu.Unlock()
	if was, ok := p.slow[sock]; !ok || took >= was.took || time.Since(was.at) > slowKept {
		p.slow[sock] = slowAnswer{took, time.Now()}
	}
}

// waitFor is how long sock's master has to answer: wait, or slowTimes its
// slowest answer of the last slowKept where that is longer, at most
// answerMost.
func (p *Pool) waitFor(sock string, wait time.Duration) time.Duration {
	p.staleMu.Lock()
	defer p.staleMu.Unlock()
	if was, ok := p.slow[sock]; ok && time.Since(was.at) <= slowKept {
		return max(wait, min(time.Duration(slowTimes)*was.took, answerMost))
	}
	return wait
}

// askWaits is askFirst, askAgain and answerWait, as a call read them when
// it began: a timer may ask after the call.
type askWaits struct{ first, again, wait time.Duration }

func currentAskWaits() askWaits { return askWaits{askFirst, askAgain, answerWait} }

// worth is whether a call of that time is ever asked about.
func (w askWaits) worth(timeout time.Duration) bool { return timeout > w.first+w.wait }

// notAnswered is what a call says that the master found not answering:
// the words a listing says, with the computer's name.
func notAnswered(site string, waited time.Duration) error {
	return apierr.New(504, "%s did not answer in %d seconds. Check the address, and that this machine can reach it (a VPN, for example).", SiteName(site), int(waited.Round(time.Second)/time.Second))
}

// asking is a question of a socket's master under way, its answer shared
// by every call that asks meanwhile.
type asking struct {
	done chan struct{}
	ok   bool
}

// answers is whether sock's master still has the far side's answer: a
// session that runs `true` is confirmed (sessionLine), or its command
// ends, or anything is heard on sock, within w.wait. A master gone, or an
// ssh not known to say the line, counts as an answer: nothing is cut.
func (p *Pool) answers(site, sock string, w askWaits) bool {
	p.staleMu.Lock()
	if a := p.asking[sock]; a != nil {
		p.staleMu.Unlock()
		<-a.done
		return a.ok
	}
	a := &asking{done: make(chan struct{})}
	p.asking[sock] = a
	note := &askNote{at: time.Now()}
	p.asked[sock] = note
	p.staleMu.Unlock()
	a.ok = p.ask(site, sock, w, func() {
		p.staleMu.Lock()
		note.openssh = true
		p.staleMu.Unlock()
	})
	p.staleMu.Lock()
	delete(p.asking, sock)
	note.done, note.ok = true, a.ok
	p.staleMu.Unlock()
	close(a.done)
	return a.ok
}

func (p *Pool) ask(site, sock string, w askWaits, isOpenSSH func()) bool {
	if !masterLive(sock) {
		return true
	}
	argv, err := p.probeArgv(site, sock, true)
	if err != nil {
		return true
	}
	stop := make(chan struct{})
	defer close(stop)
	start := time.Now()
	confirmed := make(chan struct{})
	var once sync.Once
	var openssh atomic.Bool
	end := probe(argv, stop, func(l string) {
		if strings.HasPrefix(l, "OpenSSH_") {
			openssh.Store(true)
			isOpenSSH()
		}
		if strings.Contains(l, sessionLine) {
			once.Do(func() { close(confirmed) })
		}
	})
	limit := time.NewTimer(p.waitFor(sock, w.wait))
	defer limit.Stop()
	select {
	case <-confirmed:
		p.noteAnswer(sock, time.Since(start))
		return true
	case e := <-end:
		if e.code == 0 && !strings.Contains(e.stderr, sessionLine) {
			p.noLine.Store(true)
		}
		return true
	case <-limit.C:
		p.staleMu.Lock()
		heard := p.heardSinceLocked(sock, start)
		p.staleMu.Unlock()
		return heard || !openssh.Load() || p.noLine.Load()
	}
}

// watchAnswer asks sock's master whether site still answers once a call
// sent at sent has heard nothing on sock for w.first, and again after each
// w.again of silence after an answer, until done is closed. Where it does
// not answer it calls cut with how long the call waited, and returns.
func (p *Pool) watchAnswer(site, sock string, sent time.Time, w askWaits, done <-chan struct{}, cut func(waited time.Duration)) {
	heardSince := func(t time.Time) bool {
		p.staleMu.Lock()
		defer p.staleMu.Unlock()
		return p.heardSinceLocked(sock, t)
	}
	lastHeard := func() time.Time {
		p.staleMu.Lock()
		defer p.staleMu.Unlock()
		if c := p.heard[sock]; c != nil {
			return time.Unix(0, c.Load())
		}
		return time.Time{}
	}
	from, wait := sent, w.first
	for {
		t := time.NewTimer(time.Until(from.Add(wait)))
		select {
		case <-done:
			t.Stop()
			return
		case <-t.C:
		}
		if heardSince(from) {
			from, wait = lastHeard(), w.first
			continue
		}
		asked := time.Now()
		if p.answers(site, sock, w) {
			from, wait = asked, w.again
			continue
		}
		select {
		case <-done:
			return
		default:
		}
		cut(time.Since(sent))
		return
	}
}
