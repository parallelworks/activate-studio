package main

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// WebKit's network process writes the page's localStorage a moment after
// the page sets it (WebKitGTK 2.52 commits 500 ms after the first change).
// When its connection to the shell closes, it finishes that write and ends
// (WebKit's NetworkProcess::didClose, which flushes cookies too, though the
// window keeps none on disk); TERM ends it without the write. The shell's end of
// that connection is a Unix-domain socket whose peer is one of the network
// process's sockets: closeConnectionTo finds it through the kernel's
// socket diagnostics (what ss -x reads) and shuts it down, which the
// network process sees as the shell gone.

// From linux/unix_diag.h.
const (
	udiagShowPeer = 0x4
	unixDiagPeer  = 2
)

// closeConnectionTo shuts down this process's sockets connected to pid,
// and says how many there were. The descriptors stay open, so that no
// number WebKit holds is taken by another file.
func closeConnectionTo(pid int) (int, error) {
	theirs := socketInodes(strconv.Itoa(pid))
	if len(theirs) == 0 {
		return 0, errors.New("the process has no sockets")
	}
	peers, err := unixPeers()
	if err != nil {
		return 0, err
	}
	n := 0
	for fd, ino := range socketFDs() {
		if theirs[peers[ino]] {
			if unix.Shutdown(fd, unix.SHUT_RDWR) == nil {
				n++
			}
		}
	}
	return n, nil
}

// socketInodes are the inodes of the sockets process p ("self" or a PID)
// holds.
func socketInodes(p string) map[uint64]bool {
	out := map[uint64]bool{}
	for _, ino := range socketsOf(p) {
		out[ino] = true
	}
	return out
}

// socketFDs are this process's socket descriptors, with their inodes.
func socketFDs() map[int]uint64 {
	out := map[int]uint64{}
	links, _ := filepath.Glob("/proc/self/fd/*")
	for _, l := range links {
		if ino, ok := socketInode(l); ok {
			if fd, err := strconv.Atoi(filepath.Base(l)); err == nil {
				out[fd] = ino
			}
		}
	}
	return out
}

func socketsOf(p string) []uint64 {
	links, _ := filepath.Glob("/proc/" + p + "/fd/*")
	var out []uint64
	for _, l := range links {
		if ino, ok := socketInode(l); ok {
			out = append(out, ino)
		}
	}
	return out
}

// socketInode reads a /proc/PID/fd link of the form socket:[INODE].
func socketInode(link string) (uint64, bool) {
	to, err := os.Readlink(link)
	if err != nil || !strings.HasPrefix(to, "socket:[") || !strings.HasSuffix(to, "]") {
		return 0, false
	}
	ino, err := strconv.ParseUint(to[len("socket:["):len(to)-1], 10, 64)
	return ino, err == nil
}

// unixPeers maps each Unix-domain socket's inode to its peer's, from a
// NETLINK_SOCK_DIAG dump.
func unixPeers() (map[uint64]uint64, error) {
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_SOCK_DIAG)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	// nlmsghdr, then unix_diag_req: family, protocol, pad, states, ino,
	// show, cookie[2].
	req := make([]byte, unix.NLMSG_HDRLEN+24)
	ne := binary.NativeEndian
	ne.PutUint32(req[0:], uint32(len(req)))
	ne.PutUint16(req[4:], unix.SOCK_DIAG_BY_FAMILY)
	ne.PutUint16(req[6:], unix.NLM_F_REQUEST|unix.NLM_F_DUMP)
	ne.PutUint32(req[8:], 1)
	b := req[unix.NLMSG_HDRLEN:]
	b[0] = unix.AF_UNIX
	ne.PutUint32(b[4:], 0xffffffff)
	ne.PutUint32(b[12:], udiagShowPeer)
	if err := unix.Sendto(fd, req, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return nil, err
	}
	peers := map[uint64]uint64{}
	buf := make([]byte, 1<<16)
	for {
		n, _, err := unix.Recvfrom(fd, buf, 0)
		if err != nil {
			return nil, err
		}
		msgs, err := syscall.ParseNetlinkMessage(buf[:n])
		if err != nil {
			return nil, err
		}
		for _, m := range msgs {
			switch m.Header.Type {
			case unix.NLMSG_DONE:
				return peers, nil
			case unix.NLMSG_ERROR:
				return nil, errors.New("the kernel refused the socket diagnostics request")
			}
			// unix_diag_msg: family, type, state, pad, ino, cookie[2];
			// then attributes.
			d := m.Data
			if len(d) < 16 {
				continue
			}
			ino := uint64(ne.Uint32(d[4:]))
			for a := d[16:]; len(a) >= 4; {
				l, t := int(ne.Uint16(a[0:])), ne.Uint16(a[2:])
				if l < 4 || l > len(a) {
					break
				}
				if t == unixDiagPeer && l >= 8 {
					peers[ino] = uint64(ne.Uint32(a[4:]))
				}
				a = a[min((l+3)&^3, len(a)):]
			}
		}
	}
}
