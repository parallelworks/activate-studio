package extract

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"time"
)

// helperWaitDelay is how long Wait waits, after the helper is stopped, for
// pipes a leftover descendant still holds before closing them itself.
const helperWaitDelay = 5 * time.Second

// helperCmd is a helper process. Start, Run, Output and Wait are
// exec.Cmd's, with the platform's hold on the process tree taken right
// after the start and let go after the wait.
type helperCmd struct {
	*exec.Cmd
	tree tree
	// low runs the helper at the lowest priority the system gives a
	// process (lowPriority): the reading of pages a person asked for
	// after a build, which must not slow the computer.
	low bool
}

// helper is a helper process (tesseract, pdftoppm, pdfinfo, pdftotext,
// soffice, a contributed extractor) bounded by timeout: on expiry, or when
// ctx ends, it is killed with every process it started, so a wrapper
// script or LibreOffice's soffice.bin goes with it. On Unix the helper
// runs in a process group of its own, which is killed; on Linux it is
// also killed if the pass itself dies. On Windows it runs in a job object
// that kills the tree when stopped, or when the pass's handle to it
// closes, the pass dying included. The returned context ends when the
// helper's time is up (or ctx ends); call cancel when done.
func helper(ctx context.Context, timeout time.Duration, bin string, args ...string) (*helperCmd, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	h := &helperCmd{Cmd: exec.CommandContext(ctx, bin, args...)}
	h.Env = helperEnv()
	h.WaitDelay = helperWaitDelay
	h.tree.prepare(h.Cmd)
	return h, ctx, cancel
}

// lowHelper is helper at a low priority.
func lowHelper(ctx context.Context, timeout time.Duration, bin string, args ...string) (*helperCmd, context.Context, context.CancelFunc) {
	h, hctx, cancel := helper(ctx, timeout, bin, args...)
	h.low = true
	return h, hctx, cancel
}

// runLow runs a command made elsewhere (the tesseract of downmark's OCR
// engine) as a helper at a low priority: in the tree a helper runs in,
// killed with it, and with the helpers' environment.
func runLow(cmd *exec.Cmd) error {
	h := &helperCmd{Cmd: cmd, low: true}
	h.Env = helperEnv()
	h.WaitDelay = helperWaitDelay
	h.tree.prepare(cmd)
	return h.Run()
}

func (h *helperCmd) Start() error {
	if h.low {
		lowBeforeStart(h.Cmd)
	}
	if err := h.Cmd.Start(); err != nil {
		h.tree.release()
		return err
	}
	if h.low {
		// Before the process runs on Windows, which starts it suspended;
		// at once after it started elsewhere.
		lowAfterStart(h.Cmd)
	}
	if err := h.tree.attach(h.Cmd); err != nil {
		h.Process.Kill()
		h.Cmd.Wait()
		h.tree.release()
		return err
	}
	return nil
}

func (h *helperCmd) Wait() error {
	err := h.Cmd.Wait()
	h.tree.release()
	return err
}

func (h *helperCmd) Run() error {
	if err := h.Start(); err != nil {
		return err
	}
	return h.Wait()
}

func (h *helperCmd) Output() ([]byte, error) {
	if h.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var out bytes.Buffer
	h.Stdout = &out
	err := h.Run()
	return out.Bytes(), err
}
