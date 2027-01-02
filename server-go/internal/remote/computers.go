package remote

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// What is kept of a computer, whichever library reaches it: the threads a
// query or a build there runs with, set on the page (computers.json at the
// top of INDEX_BASE). A computer is named by what it is, never by a
// library, so two libraries on it share what is kept:
//
//   - one reached over ssh, "ssh:" and where ssh -G says its connection
//     lands (Reached.Computer): its host name and port, with the jump or
//     proxy command in front of it where set. An alias and user@host, or
//     two libraries with other options, are one computer; two computers
//     behind two jumps are two.
//   - a cluster, its full name pw://<owner>/<name>. A bare name is one of
//     the key's own account: it is made full with the account the key acts
//     as, which is kept beside the counts, by the key's hash (KeyID), never
//     the key. A bare name whose account is not known has no setting; it
//     is never read bare, since two people's "gpu" are two computers.
//
// Nothing here starts a process a query would not start: a name not known
// without one is learned in the background, and only where a count is
// kept that it could be (computerOf). A file that is damaged or cannot be
// read is no settings, never a failed search; the Notices page says so, and
// it is not written over (unread.Kept): a damaged one is moved aside at the
// next save, and one that cannot be read refuses it.

// computersFile keeps the counts, and the accounts keys act as.
const computersFile = "computers.json"

const (
	// ThreadsMost is the most a count set for a computer may be.
	ThreadsMost = 256
	// ThreadsOwn is the most the Studio takes by itself from a computer's
	// processors.
	ThreadsOwn = 16
	// threadsUnsaid is the count where the computer does not say how many
	// processors it has.
	threadsUnsaid = 4
)

// Where a count comes from (ThreadCount.From).
const (
	FromComputer   = "computer"   // set for this computer on the page
	FromVariable   = "variable"   // STUDIO_REMOTE_THREADS, for every computer
	FromProcessors = "processors" // the computer's processors, up to ThreadsOwn
	FromUnsaid     = "unsaid"     // 4: the computer does not say how many it has
	FromNotRead    = "notRead"    // the page's only: its processors are not read yet
)

// ThreadCount is the threads a computer's queries run with, and why.
type ThreadCount struct {
	N    int    `json:"threads"`
	From string `json:"from"`
	// CPUs is the processors the computer said it has, where it did.
	CPUs int `json:"processors,omitempty"`
}

// learnAgain is how long a name that could not be learned is not asked
// for again.
const learnAgain = 10 * time.Minute

type computersDisk struct {
	Threads  map[string]int    `json:"threads,omitempty"`
	Accounts map[string]string `json:"accounts,omitempty"`
}

type computersState struct {
	compMu sync.Mutex
	comp   computersDisk
	// compFile is the file comp is of.
	compFile unread.Kept
	// learning: the keys (by KeyID) and sites whose computer's name is
	// being learned in the background, or was tried at, when.
	learning map[string]time.Time
	// learned is told when a background learning ends (tests).
	learned func()
}

// threadSource is one place a count may come from: ok false where it has
// none. ask false asks nothing of anyone (the page).
type threadSource func(p *Pool, ctx context.Context, site, key string, ask bool) (ThreadCount, bool)

// threadSources are asked in order, the first count wins: the computer's
// own, the one variable for all, then its processors (or the 4). A number
// an index carries for its computer would go between the variable and the
// processors.
var threadSources = []threadSource{(*Pool).computerThreads, (*Pool).variableThreads, (*Pool).processorThreads}

// Threads is remoteThreads: the count a query or a build on site runs
// with (threadSources).
func (p *Pool) Threads(ctx context.Context, site, key string) int {
	return p.threadCount(ctx, site, key, true).N
}

// ThreadsKnown is Threads as the page shows it, and where it comes from,
// asking nothing: FromNotRead where it would ask the computer.
func (p *Pool) ThreadsKnown(site, key string) ThreadCount {
	return p.threadCount(context.Background(), site, key, false)
}

func (p *Pool) threadCount(ctx context.Context, site, key string, ask bool) ThreadCount {
	for _, src := range threadSources {
		if c, ok := src(p, ctx, site, key, ask); ok {
			return c
		}
	}
	return ThreadCount{N: threadsUnsaid, From: FromUnsaid}
}

func (p *Pool) computerThreads(_ context.Context, site, key string, ask bool) (ThreadCount, bool) {
	name, learn := p.computerOf(site, key)
	if name == "" {
		if learn != nil && ask {
			learn()
		}
		return ThreadCount{}, false
	}
	p.compMu.Lock()
	n := p.compLocked().Threads[name]
	p.compMu.Unlock()
	if n < 1 {
		return ThreadCount{}, false
	}
	return ThreadCount{N: n, From: FromComputer}, true
}

func (p *Pool) variableThreads(context.Context, string, string, bool) (ThreadCount, bool) {
	v, err := strconv.ParseFloat(p.o.Getenv("STUDIO_REMOTE_THREADS"), 64)
	if err != nil || v != math.Trunc(v) || v < 1 {
		return ThreadCount{}, false
	}
	return ThreadCount{N: int(min(v, ThreadsMost)), From: FromVariable}, true
}

func (p *Pool) processorThreads(ctx context.Context, site, key string, ask bool) (ThreadCount, bool) {
	var n int
	var said bool
	if ask {
		n, said = p.cpusSaid(ctx, site, key)
	} else if n, said = p.cpusKnown(site, key); n == 0 {
		return ThreadCount{From: FromNotRead}, true
	}
	if !said {
		return ThreadCount{N: threadsUnsaid, From: FromUnsaid}, true
	}
	return ThreadCount{N: min(n, ThreadsOwn), From: FromProcessors, CPUs: n}, true
}

// clusterNameRe is a cluster's bare name (userlibs' clusterRe).
var clusterNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,119}$`)

// fullCluster is the owner and name of pw://<owner>/<name>.
func fullCluster(site string) (owner, name string, ok bool) {
	rest, found := strings.CutPrefix(site, "pw://")
	if !found {
		return "", "", false
	}
	owner, name, found = strings.Cut(rest, "/")
	return owner, name, found && owner != "" && clusterNameRe.MatchString(name)
}

// computerOf is the name site's computer is kept under, as key reaches it,
// where that is known without a process: "" where it is not. learn, where
// not nil, finds the name out in the background for the next search; it
// is given only where a count is kept that the name could be.
func (p *Pool) computerOf(site, key string) (string, func()) {
	if IsSSH(site) {
		if r := p.ReachedKnown(site); r != nil && r.Computer != "" {
			return "ssh:" + r.Computer, nil
		}
		if !p.keeps(func(c string) bool { return strings.HasPrefix(c, "ssh:") }) {
			return "", nil
		}
		return "", func() {
			p.learnInBackground("site|"+site, func(context.Context) bool { return p.ReachedHost(site) != nil })
		}
	}
	if owner, name, ok := fullCluster(site); ok {
		return "pw://" + owner + "/" + name, nil
	}
	if key == "" || !clusterNameRe.MatchString(site) {
		return "", nil
	}
	id := KeyID(key)
	p.compMu.Lock()
	account := p.compLocked().Accounts[id]
	p.compMu.Unlock()
	if account != "" {
		return "pw://" + account + "/" + site, nil
	}
	if !p.keeps(func(c string) bool { return strings.HasPrefix(c, "pw://") && strings.HasSuffix(c, "/"+site) }) {
		return "", nil
	}
	return "", func() {
		p.learnInBackground("key|"+id, func(ctx context.Context) bool {
			_, err := p.Account(ctx, key)
			return err == nil
		})
	}
}

// keeps is whether a count is kept for a computer whose name ok takes.
func (p *Pool) keeps(ok func(string) bool) bool {
	p.compMu.Lock()
	defer p.compMu.Unlock()
	for c := range p.compLocked().Threads {
		if ok(c) {
			return true
		}
	}
	return false
}

// learnInBackground runs learn once for what, in its own time: not again
// while it runs, nor for learnAgain after it failed.
func (p *Pool) learnInBackground(what string, learn func(context.Context) bool) {
	p.compMu.Lock()
	if p.learning == nil {
		p.learning = map[string]time.Time{}
	}
	if at, ok := p.learning[what]; ok && time.Since(at) < learnAgain {
		p.compMu.Unlock()
		return
	}
	p.learning[what] = time.Now()
	told := p.learned
	p.compMu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if learn(ctx) {
			p.compMu.Lock()
			delete(p.learning, what)
			p.compMu.Unlock()
		}
		if told != nil {
			told()
		}
	}()
}

// ErrNoAccount is Account where the platform did not say whose the key is.
var ErrNoAccount = errors.New("the platform did not say which account your ACTIVATE key is of")

// Account is the platform account key acts as, asked of the platform and
// kept (by the key's hash) so that a cluster it names bare can be found.
func (p *Pool) Account(ctx context.Context, key string) (string, error) {
	if key == "" {
		return "", ErrNoAccount
	}
	whoami := p.o.Whoami
	if whoami == nil {
		whoami = func(ctx context.Context, key string) (string, bool, error) {
			u, err := url.Parse(p.o.GatewayBase())
			if err != nil || u.Scheme == "" || u.Host == "" {
				return "", false, errors.New("the platform's address is not known")
			}
			return platform.Whoami(ctx, u.Scheme+"://"+u.Host, key)
		}
	}
	name, ok, err := whoami(ctx, key)
	if err != nil {
		return "", err
	}
	if !ok || !platformAccountRe.MatchString(name) {
		return "", ErrNoAccount
	}
	id := KeyID(key)
	p.compMu.Lock()
	defer p.compMu.Unlock()
	if p.compLocked().Accounts[id] != name {
		if p.changeComputersLocked(func(d *computersDisk) { d.Accounts[id] = name }) != nil {
			// Not kept on disk is still known until the next start.
			p.comp = p.compCopyLocked()
			p.comp.Accounts[id] = name
		}
	}
	return name, nil
}

// platformAccountRe is an account's name on the platform, as a cluster's
// full name holds it.
var platformAccountRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@+-]{0,119}$`)

// ErrThreads is a count out of its range.
var ErrThreads = errors.New("threads: a whole number from 1 to 256, or empty to take the setting back")

// SetThreads keeps n as the count of site's computer as key reaches it, or
// takes it back with 0, from the next query on. It may ask: ssh -G where
// the site is over ssh, the platform for the account of a bare cluster
// name. It never keeps a count under a bare name.
func (p *Pool) SetThreads(ctx context.Context, site, key string, n int) error {
	if n < 0 || n > ThreadsMost {
		return ErrThreads
	}
	var name string
	switch owner, short, full := fullCluster(site); {
	case IsSSH(site):
		r := p.ReachedHost(site)
		if r == nil || r.Computer == "" {
			return errors.New("ssh could not say which computer " + SiteName(site) + " is")
		}
		name = "ssh:" + r.Computer
	case full:
		name = "pw://" + owner + "/" + short
	case clusterNameRe.MatchString(site):
		account, err := p.Account(ctx, key)
		if err != nil {
			return errors.New("the account your ACTIVATE key is of could not be read, so the count was not saved: " + err.Error())
		}
		name = "pw://" + account + "/" + site
	default:
		return errors.New("this library's computer cannot keep a count")
	}
	p.compMu.Lock()
	defer p.compMu.Unlock()
	return p.changeComputersLocked(func(d *computersDisk) {
		if n == 0 {
			delete(d.Threads, name)
		} else {
			d.Threads[name] = n
		}
	})
}

// compLocked is what is kept, read again first where the file was not
// (put right since, it counts without a restart).
func (p *Pool) compLocked() computersDisk {
	if b, ok := p.compFile.Again(); ok {
		p.takeComputersLocked(b)
	}
	return p.comp
}

// changeComputersLocked makes change to what is kept and saves it, or
// changes nothing and says why: the file is there and cannot be read.
func (p *Pool) changeComputersLocked(change func(*computersDisk)) error {
	if p.o.IndexBase != "" {
		b, err := p.compFile.Before()
		if err != nil {
			return err
		}
		if b != nil {
			p.takeComputersLocked(b)
		}
	}
	next := p.compCopyLocked()
	change(&next)
	if err := p.saveComputersLocked(next); err != nil {
		return err
	}
	p.comp = next
	return nil
}

// compCopyLocked is a copy of what is kept, to change and save.
func (p *Pool) compCopyLocked() computersDisk {
	next := computersDisk{Threads: map[string]int{}, Accounts: map[string]string{}}
	for k, v := range p.comp.Threads {
		next.Threads[k] = v
	}
	for k, v := range p.comp.Accounts {
		next.Accounts[k] = v
	}
	return next
}

// loadComputers reads what is kept: nothing where the file is not there,
// cannot be read, or is damaged.
func (p *Pool) loadComputers() {
	if p.o.IndexBase == "" {
		return
	}
	p.compMu.Lock()
	defer p.compMu.Unlock()
	p.compFile = unread.Kept{IndexBase: p.o.IndexBase, File: filepath.Join(p.o.IndexBase, computersFile), Kind: func(b []byte) bool {
		return json.Unmarshal(b, new(computersDisk)) == nil
	}}
	p.takeComputersLocked(p.compFile.Load())
}

// takeComputersLocked takes what the file holds into memory, in place of
// what was there: a count out of range, and a name no account has, left
// out. What was learned of accounts while the file was not read stays.
func (p *Pool) takeComputersLocked(b []byte) {
	var d computersDisk
	if b != nil {
		_ = json.Unmarshal(b, &d) // Kind has read it
	}
	for k, n := range d.Threads {
		if n < 1 || n > ThreadsMost {
			delete(d.Threads, k)
		}
	}
	for k, a := range d.Accounts {
		if !platformAccountRe.MatchString(a) {
			delete(d.Accounts, k)
		}
	}
	for k, a := range p.comp.Accounts {
		if d.Accounts == nil {
			d.Accounts = map[string]string{}
		}
		d.Accounts[k] = a
	}
	p.comp = d
}

// saveComputersLocked writes d whole, in place of the file at once.
func (p *Pool) saveComputersLocked(d computersDisk) error {
	if p.o.IndexBase == "" {
		return nil
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.o.IndexBase, 0o755); err != nil {
		return err
	}
	f := filepath.Join(p.o.IndexBase, computersFile)
	tmp, err := os.CreateTemp(p.o.IndexBase, "."+computersFile+".*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(b)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), f)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
