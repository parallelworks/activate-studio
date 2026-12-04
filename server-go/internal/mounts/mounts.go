// Package mounts finds the file system a path is on: where it is mounted,
// what is mounted there and its type, from /proc/self/mountinfo on Linux
// and statfs on macOS. It imports nothing of the Studio's, so any package
// can ask.
package mounts

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// Mount is one mounted file system: where it is mounted, what is mounted
// there (a device, a volume or a remote) and its type (ext4, nfs4, lustre).
type Mount struct {
	Point, Source, Type string
}

// Lookup is the mount that holds an absolute path, with false where it
// cannot be told: from /proc/self/mountinfo on Linux, statfs on macOS
// (mounts_darwin.go).
var Lookup = systemMountOf

// At is the mount path is on, after links, with the point "/" where none
// is known.
func At(path string) Mount {
	abs, err := filepath.Abs(path)
	if err != nil {
		return Mount{Point: "/"}
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if m, ok := Lookup(abs); ok && m.Point != "" {
		return m
	}
	return Mount{Point: "/"}
}

// Longest is the mount of a table whose point holds abs, the longest
// such point winning.
func Longest(abs string, table []Mount) (Mount, bool) {
	var best Mount
	found := false
	for _, m := range table {
		mp := m.Point
		if (abs == mp || mp == "/" || strings.HasPrefix(abs, strings.TrimSuffix(mp, "/")+"/")) && (!found || len(mp) > len(best.Point)) {
			best, found = m, true
		}
	}
	return best, found
}

// Table reads a /proc/self/mountinfo table.
func Table(file string) []Mount {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []Mount
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		// id parent major:minor root mountpoint options [optional...] - fstype source superoptions
		fields := strings.Fields(sc.Text())
		if len(fields) < 5 {
			continue
		}
		m := Mount{Point: Unescape(fields[4])}
		for i, f := range fields {
			if f == "-" && i+2 < len(fields) {
				m.Type, m.Source = fields[i+1], Unescape(fields[i+2])
				break
			}
		}
		out = append(out, m)
	}
	return out
}

// Unescape undoes mountinfo's octal escapes (\040 for a space).
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			n := 0
			ok := true
			for _, c := range s[i+1 : i+4] {
				if c < '0' || c > '7' {
					ok = false
					break
				}
				n = n*8 + int(c-'0')
			}
			if ok {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// networkTypes are the file systems read over a connection to a server,
// where each read the client cannot serve from its cache is a round trip:
// NFS, SMB, AFP and WebDAV shares, and sshfs and rclone mounts.
var networkTypes = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "afpfs": true, "webdav": true, "davfs": true,
	"fuse.sshfs": true, "fuse.rclone": true, "fuse.davfs": true,
}

// Network is the type of the network share path is on ("smbfs",
// "nfs4"), or "" for a file system of this computer or one it cannot tell.
func Network(path string) string {
	if m := At(path); networkTypes[m.Type] {
		return m.Type
	}
	return ""
}
