//go:build !windows

package pwstand

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"syscall"
)

// asUser makes cmd run as the named user of this machine, with its groups,
// in a session of its own, as sshd starts a login.
func asUser(cmd *exec.Cmd, name string) error {
	u, err := user.Lookup(name)
	if err != nil {
		return fmt.Errorf("no account %s on this cluster", name)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	var groups []uint32
	if ids, err := u.GroupIds(); err == nil {
		for _, g := range ids {
			n, _ := strconv.Atoi(g)
			groups = append(groups, uint32(n))
		}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid), Groups: groups}, Setsid: true}
	return nil
}

// The broker lets a pw stand-in run by an unprivileged process (the
// Studio's account) log a key's account in as its own user: the client
// sends the arguments, the key and its three standard files over a unix
// socket, and the broker, running as root, runs the call with them and
// answers the exit code. The client going away ends the command, as a
// dropped ssh does.

type brokerRequest struct {
	Args []string `json:"args"`
	Key  string   `json:"key"`
}

// Serve runs the broker on a unix socket, readable by group gid (-1 for
// root alone). It reads the config at each call, so a test can change the
// platform (share a cluster, refuse a key) while it runs.
func Serve(socket, config string, gid int) error {
	os.Remove(socket)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		return err
	}
	if gid >= 0 {
		os.Chown(socket, 0, gid)
		os.Chmod(socket, 0o660)
	}
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			continue
		}
		go serveOne(c, config)
	}
}

func reply(c *net.UnixConn, code int) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(int32(code)))
	c.Write(b[:])
	c.Close()
}

func serveOne(c *net.UnixConn, config string) {
	buf := make([]byte, 1<<20)
	oob := make([]byte, syscall.CmsgSpace(3*4))
	n, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		c.Close()
		return
	}
	var files []*os.File
	if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
		for _, m := range msgs {
			if fds, err := syscall.ParseUnixRights(&m); err == nil {
				for _, fd := range fds {
					files = append(files, os.NewFile(uintptr(fd), "fd"))
				}
			}
		}
	}
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	var req brokerRequest
	if len(files) != 3 || json.Unmarshal([]byte(strings.TrimSpace(string(buf[:n]))), &req) != nil {
		reply(c, 255)
		return
	}
	cfg, err := Load(config)
	if err != nil {
		fmt.Fprintln(files[2], err)
		reply(c, 255)
		return
	}
	cfg.Posix = true
	done := make(chan struct{})
	go func() {
		var b [1]byte
		c.Read(b[:])
		close(done)
	}()
	code := cfg.Run(req.Args, req.Key, Stdio{In: files[0], Out: files[1], Err: files[2], Files: files, Done: done})
	reply(c, code)
}

// Client is the pw stand-in's side: it hands the call to the broker and
// exits with its code.
func Client(socket string, args []string, key string) int {
	b, _ := json.Marshal(brokerRequest{Args: args, Key: key})
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		fmt.Fprintf(os.Stderr, "pw: the platform stand-in is not running: %v\n", err)
		return 255
	}
	if _, _, err := c.WriteMsgUnix(append(b, '\n'), syscall.UnixRights(0, 1, 2), nil); err != nil {
		fmt.Fprintf(os.Stderr, "pw: %v\n", err)
		return 255
	}
	var code [4]byte
	if _, err := c.Read(code[:]); err != nil {
		return 255
	}
	return int(int32(binary.BigEndian.Uint32(code[:])))
}

// forward hands a pw ssh call to the broker on the machine it names, with
// the call's own three files, and answers its exit code: the bed's other
// hosts each run a broker of their own, reached over a socket they share.
// The caller going away (io.Done) hangs the call up there too.
func forward(socket string, args []string, key string, io Stdio) int {
	files := io.Files
	if len(files) != 3 {
		// Not from a broker: pipes for the call's streams.
		var made []*os.File
		var closers []func()
		ins, outs := []any{io.In, io.Out, io.Err}, make([]*os.File, 3)
		for i := range 3 {
			r, w, err := os.Pipe()
			if err != nil {
				fmt.Fprintln(io.Err, err)
				return 255
			}
			if i == 0 {
				outs[i] = r
				go func(src any) {
					if rd, ok := src.(interface{ Read([]byte) (int, error) }); ok && rd != nil {
						copyStream(w, rd)
					}
					w.Close()
				}(ins[i])
				closers = append(closers, func() { r.Close() })
			} else {
				outs[i] = w
				done := make(chan struct{})
				go func(dst any) {
					if wr, ok := dst.(interface{ Write([]byte) (int, error) }); ok && wr != nil {
						copyStream(wr, r)
					}
					r.Close()
					close(done)
				}(ins[i])
				closers = append(closers, func() { w.Close(); <-done })
			}
			made = append(made, outs[i])
		}
		files = made
		defer func() {
			for _, f := range closers {
				f()
			}
		}()
	}
	b, _ := json.Marshal(brokerRequest{Args: args, Key: key})
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
	if err != nil {
		fmt.Fprintf(files[2], "ssh: connect to host: %v\n", err)
		return 255
	}
	defer c.Close()
	if _, _, err := c.WriteMsgUnix(append(b, '\n'), syscall.UnixRights(int(files[0].Fd()), int(files[1].Fd()), int(files[2].Fd())), nil); err != nil {
		fmt.Fprintf(files[2], "ssh: %v\n", err)
		return 255
	}
	if io.Done != nil {
		go func() { <-io.Done; c.CloseWrite() }()
	}
	var code [4]byte
	if _, err := c.Read(code[:]); err != nil {
		return 255
	}
	return int(int32(binary.BigEndian.Uint32(code[:])))
}

func copyStream(dst interface{ Write([]byte) (int, error) }, src interface{ Read([]byte) (int, error) }) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// hangUpOn ends cmd's process group when done closes, once it has started.
func hangUpOn(cmd *exec.Cmd, done <-chan struct{}, exited <-chan struct{}) {
	if done == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	}
	go func() {
		select {
		case <-done:
			if cmd.Process != nil {
				syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
			}
		case <-exited:
		}
	}()
}
