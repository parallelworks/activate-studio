//go:build windows

package terminal

// The terminal on Windows: the program runs on a pseudo console (ConPTY,
// Windows 10 1809 and later), which turns what it writes to the console into
// the same terminal bytes a PTY carries, and reads keys from what is typed,
// so the page's terminal draws it as it draws a Unix shell. os/exec cannot
// start a program on one (it needs CreateProcess with the console in the
// start's attribute list), so the program is started here.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                      = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole       = kernel32.NewProc("CreatePseudoConsole")
	procUpdateProcThreadAttribute = kernel32.NewProc("UpdateProcThreadAttribute")
)

// localShell is the shell a person opens on Windows: $SHELL when it names a
// program (a shell of their choosing), else PowerShell 7 when it is
// installed, else Windows PowerShell, else the command prompt.
func localShell() *exec.Cmd {
	if sh := os.Getenv("SHELL"); filepath.IsAbs(sh) && isFile(sh) {
		return exec.Command(sh)
	}
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		return exec.Command(p, "-NoLogo")
	}
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	if p := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"); isFile(p) {
		return exec.Command(p, "-NoLogo")
	}
	if c := os.Getenv("ComSpec"); c != "" {
		return exec.Command(c)
	}
	return exec.Command(filepath.Join(root, "System32", "cmd.exe"))
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// conPTY is a program on a pseudo console.
type conPTY struct {
	console windows.Handle
	in      *os.File // what is typed, to the console
	out     *os.File // what the console draws
	// consoleMu keeps Resize off a console Close has freed (gone).
	consoleMu sync.RWMutex
	gone      bool

	mu      sync.Mutex
	process windows.Handle // closed by Wait, once the program has ended
	ended   bool
	closed  sync.Once
}

func coord(size winsize) windows.Coord {
	return windows.Coord{X: int16(size.Cols), Y: int16(size.Rows)}
}

// startPTY starts cmd on a new pseudo console of the given size. cmd's Path,
// Args, Env and Dir are used, as os/exec would use them.
func startPTY(cmd *exec.Cmd, size winsize) (ptyProc, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	if procCreatePseudoConsole.Find() != nil {
		return nil, errors.New("this version of Windows has no pseudo console (Windows 10 1809 or later has one)")
	}
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, err
	}
	var console windows.Handle
	err := windows.CreatePseudoConsole(coord(size), inR, outW, 0, &console)
	// The console keeps its own copies of its ends.
	windows.CloseHandle(inR)
	windows.CloseHandle(outW)
	if err != nil {
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, fmt.Errorf("the pseudo console: %w", err)
	}
	process, err := startOn(console, cmd)
	if err != nil {
		windows.ClosePseudoConsole(console)
		windows.CloseHandle(inW)
		windows.CloseHandle(outR)
		return nil, err
	}
	return &conPTY{
		console: console,
		in:      os.NewFile(uintptr(inW), "conpty-in"),
		out:     os.NewFile(uintptr(outR), "conpty-out"),
		process: process,
	}, nil
}

// startOn starts cmd attached to console, and is its process.
func startOn(console windows.Handle, cmd *exec.Cmd) (windows.Handle, error) {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, err
	}
	defer attrs.Delete()
	// The console's handle is the attribute's value itself, not a pointer to
	// one, so it goes to the call as a number.
	if r, _, err := procUpdateProcThreadAttribute.Call(uintptr(unsafe.Pointer(attrs.List())), 0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(console), unsafe.Sizeof(console), 0, 0); r == 0 {
		return 0, fmt.Errorf("UpdateProcThreadAttribute: %w", err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	// Standard handles named, as none: without the flag a program whose
	// parent's output goes to a file or a pipe (the server's goes to its
	// log) writes there instead of to the console.
	si.Flags = windows.STARTF_USESTDHANDLES
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return 0, err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(cmd.Args))
	if err != nil {
		return 0, err
	}
	var dir *uint16
	if cmd.Dir != "" {
		if dir, err = windows.UTF16PtrFromString(cmd.Dir); err != nil {
			return 0, err
		}
	}
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	block := envBlock(env)
	var pi windows.ProcessInformation
	// No handles inherited: the program's console is the pseudo console.
	if err := windows.CreateProcess(app, line, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		&block[0], dir, &si.StartupInfo, &pi); err != nil {
		return 0, fmt.Errorf("starting %s: %w", cmd.Path, err)
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, nil
}

// envBlock is an environment as CreateProcess takes it: each KEY=value
// ended by a zero, and a zero after the last. An entry with a zero in it
// cannot be given and is left out.
func envBlock(env []string) []uint16 {
	var b []uint16
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			continue
		}
		b = append(b, utf16.Encode([]rune(kv))...)
		b = append(b, 0)
	}
	if len(b) == 0 {
		b = append(b, 0)
	}
	return append(b, 0)
}

func (c *conPTY) Read(p []byte) (int, error)  { return c.out.Read(p) }
func (c *conPTY) Write(p []byte) (int, error) { return c.in.Write(p) }

// Resize resizes the console while it is open: one closed, or closing, is
// freed, and a resize then would use freed memory.
func (c *conPTY) Resize(size winsize) error {
	c.consoleMu.RLock()
	defer c.consoleMu.RUnlock()
	if c.gone {
		return nil
	}
	return windows.ResizePseudoConsole(c.console, coord(size))
}

// Close closes the console, which ends the program attached to it. The
// console writes its last output as it closes, which the reader is still
// taking, so it is closed apart from the caller, then the output's end.
func (c *conPTY) Close() error {
	c.closed.Do(func() {
		_ = c.in.Close()
		go func() {
			// A resize under way ends first; none starts after.
			c.consoleMu.Lock()
			c.gone = true
			c.consoleMu.Unlock()
			windows.ClosePseudoConsole(c.console)
			_ = c.out.Close()
		}()
	})
	return nil
}

func (c *conPTY) Wait() int {
	c.mu.Lock()
	h := c.process
	c.mu.Unlock()
	if h == 0 {
		return -1
	}
	code := -1
	if ev, err := windows.WaitForSingleObject(h, windows.INFINITE); err == nil && ev == windows.WAIT_OBJECT_0 {
		var n uint32
		if windows.GetExitCodeProcess(h, &n) == nil {
			code = int(n)
		}
	}
	c.mu.Lock()
	if !c.ended {
		c.ended = true
		windows.CloseHandle(h)
		c.process = 0
	}
	c.mu.Unlock()
	return code
}

func (c *conPTY) Kill() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ended && c.process != 0 {
		_ = windows.TerminateProcess(c.process, 1)
	}
}
