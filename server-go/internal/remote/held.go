package remote

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Held is a command whose standard streams that are no file go through
// pipes held here, copied here, so that a kill lets go of them.
//
// exec copies such a stream itself, and Wait waits for the copy to end,
// which is when every holder of the far end has closed it. An ssh that
// rides on a shared connection hands its streams to the connection's
// master, which holds them until it ends: on a computer that froze or
// dropped off the network, that is ServerAliveInterval times three, about
// 90 s, after ssh itself was killed. Once Kill is called, Wait gives the
// copies letGo to end, then closes this side's ends and waits for the
// copies to stop, so nothing is written to the command's writers once
// Wait returns. A command that ends by itself is read to the end, as
// exec reads it, however slow its writer is: only a kill cuts it short.
//
// Pipes from StdinPipe and StdoutPipe are the caller's, not copied here:
// Kill closes them too (after killing), so a read from or a write to one
// that waits on a frozen master returns.
type Held struct {
	*exec.Cmd
	// Moved, where set before the streams are, is called each time data
	// goes through one of them, either way: on a shared connection that
	// shows it works (stale.go).
	Moved   func()
	killed  chan struct{}
	once    sync.Once
	mu      sync.Mutex
	ours    []io.Closer // this side's ends of the copied streams
	handed  []io.Closer // pipes given out by StdinPipe and StdoutPipe
	copies  sync.WaitGroup
	copyErr error
}

// letGo is how long a killed command's copies have to end by themselves
// before this side's ends are closed.
const letGo = time.Second

// Hold wraps cmd, not started.
func Hold(cmd *exec.Cmd) *Held {
	return &Held{Cmd: cmd, killed: make(chan struct{})}
}

// StdinPipe is exec's, closed by Kill.
func (h *Held) StdinPipe() (io.WriteCloser, error) {
	w, err := h.Cmd.StdinPipe()
	if err == nil {
		h.mu.Lock()
		h.handed = append(h.handed, w)
		h.mu.Unlock()
		if h.Moved != nil {
			return movedWriteCloser{w, h.Moved}, nil
		}
	}
	return w, err
}

// StdoutPipe is exec's, closed by Kill.
func (h *Held) StdoutPipe() (io.ReadCloser, error) {
	r, err := h.Cmd.StdoutPipe()
	if err == nil {
		h.mu.Lock()
		h.handed = append(h.handed, r)
		h.mu.Unlock()
		if h.Moved != nil {
			return movedReadCloser{r, h.Moved}, nil
		}
	}
	return r, err
}

// movedWriteCloser and movedReadCloser call f as data goes through.
type movedWriteCloser struct {
	io.WriteCloser
	f func()
}

func (m movedWriteCloser) Write(p []byte) (int, error) {
	n, err := m.WriteCloser.Write(p)
	if n > 0 {
		m.f()
	}
	return n, err
}

type movedReadCloser struct {
	io.ReadCloser
	f func()
}

func (m movedReadCloser) Read(p []byte) (int, error) {
	n, err := m.ReadCloser.Read(p)
	if n > 0 {
		m.f()
	}
	return n, err
}

// movedWriter is w, calling f once a write has gone through: a write
// into a command that stopped reading says nothing moved.
type movedWriter struct {
	w io.Writer
	f func()
}

func (m movedWriter) Write(p []byte) (int, error) {
	n, err := m.w.Write(p)
	if n > 0 {
		m.f()
	}
	return n, err
}

// same is whether two writers are one, as exec tells it (a writer that
// cannot be compared is not the same).
func same(a, b io.Writer) (eq bool) {
	defer func() {
		if recover() != nil {
			eq = false
		}
	}()
	return a == b
}

// Start starts the command, with its input, output and error streams
// that are set and are no file going through pipes of its own.
func (h *Held) Start() error {
	var child []*os.File
	var starts []func()
	closeAll := func() {
		for _, f := range child {
			f.Close()
		}
		for _, c := range h.ours {
			c.Close()
		}
		h.ours = nil
	}
	if r := h.Stdin; r != nil {
		if _, ok := r.(*os.File); !ok {
			pr, pw, err := os.Pipe()
			if err != nil {
				return err
			}
			h.Stdin, child, h.ours = pr, append(child, pr), append(h.ours, pw)
			var to io.Writer = pw
			if h.Moved != nil {
				to = movedWriter{pw, h.Moved}
			}
			starts = append(starts, func() {
				// As exec: a command that stopped reading is no error.
				_, err := io.Copy(to, r)
				if cerr := pw.Close(); err == nil {
					err = cerr
				}
				if errors.Is(err, os.ErrClosed) || isPipeErr(err) {
					err = nil
				}
				h.noteErr(err)
			})
		}
	}
	output := func(w io.Writer) (*os.File, error) {
		pr, pw, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		child, h.ours = append(child, pw), append(h.ours, pr)
		if h.Moved != nil {
			w = movedWriter{w, h.Moved}
		}
		starts = append(starts, func() {
			_, err := io.Copy(w, pr)
			pr.Close()
			if errors.Is(err, os.ErrClosed) {
				err = nil
			}
			h.noteErr(err)
		})
		return pw, nil
	}
	var outFile *os.File
	stdout := h.Stdout
	if w := h.Stdout; w != nil {
		if _, ok := w.(*os.File); !ok {
			f, err := output(w)
			if err != nil {
				closeAll()
				return err
			}
			h.Stdout, outFile = f, f
		}
	}
	if w := h.Stderr; w != nil {
		if _, ok := w.(*os.File); !ok {
			if outFile != nil && same(w, stdout) {
				// One writer for both, as exec gives it one pipe.
				h.Stderr = outFile
			} else {
				f, err := output(w)
				if err != nil {
					closeAll()
					return err
				}
				h.Stderr = f
			}
		}
	}
	if err := h.Cmd.Start(); err != nil {
		closeAll()
		return err
	}
	for _, f := range child {
		f.Close()
	}
	h.copies.Add(len(starts))
	for _, f := range starts {
		go func() {
			defer h.copies.Done()
			f()
		}()
	}
	return nil
}

func (h *Held) noteErr(err error) {
	if err == nil {
		return
	}
	h.mu.Lock()
	if h.copyErr == nil {
		h.copyErr = err
	}
	h.mu.Unlock()
}

// Kill kills the process and closes the pipes given out; Wait, after,
// lets go of the streams copied here within letGo.
func (h *Held) Kill() error {
	h.once.Do(func() { close(h.killed) })
	var err error
	if h.Process != nil {
		err = h.Process.Kill()
	}
	h.mu.Lock()
	handed := h.handed
	h.mu.Unlock()
	for _, c := range handed {
		c.Close()
	}
	return err
}

// Wait waits for the process, then for the copies: to their end, or, once
// Kill was called, for at most letGo before this side's ends are closed.
// When it returns nothing more is written to the command's writers. An
// error in a copy is its error where the command itself ended well.
func (h *Held) Wait() error {
	err := h.Cmd.Wait()
	copied := make(chan struct{})
	go func() {
		h.copies.Wait()
		close(copied)
	}()
	select {
	case <-copied:
	case <-h.killed:
		t := time.NewTimer(letGo)
		select {
		case <-copied:
		case <-t.C:
			for _, c := range h.ours {
				c.Close()
			}
			<-copied
		}
		t.Stop()
	}
	if err == nil {
		h.mu.Lock()
		err = h.copyErr
		h.mu.Unlock()
	}
	return err
}
