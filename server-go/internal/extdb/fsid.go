package extdb

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// FsidEnv names the site's file system id for the files of this
// computer's file systems, as the site writes it in extra_info.
const FsidEnv = "STUDIO_FSID"

// Mount is one mounted file system: where it is mounted and what is
// mounted there (a device, a volume or a remote).
type Mount struct {
	Point, Source string
}

// mountOf is the mount that holds an absolute path, with false where it
// cannot be told: from /proc/self/mountinfo on Linux, statfs on macOS
// (fsid_darwin.go). Tests replace it.
var mountOf = systemMountOf

// Fsid is the extra_info of the files at path: the site's id where it set
// one (FsidEnv), and otherwise this computer's name and the mount point of
// the file system path is on ("host:/mnt/data"). An inode is unique within
// one file system, so either qualifies it.
func Fsid(path string) string {
	if v := strings.TrimSpace(os.Getenv(FsidEnv)); v != "" {
		return v
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}
	return host + ":" + MountPoint(path)
}

// MountPoint is the mount point of the file system path is on, "/" where
// none is known.
func MountPoint(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "/"
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		abs = r
	}
	if m, ok := mountOf(abs); ok && m.Point != "" {
		return m.Point
	}
	return "/"
}

// longestMount is the mount of a table whose point holds abs, the longest
// such point winning.
func longestMount(abs string, table []Mount) (Mount, bool) {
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

// mountInfo reads a /proc/self/mountinfo table.
func mountInfo(file string) []Mount {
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
		m := Mount{Point: unescapeMount(fields[4])}
		for i, f := range fields {
			if f == "-" && i+2 < len(fields) {
				m.Source = unescapeMount(fields[i+2])
				break
			}
		}
		out = append(out, m)
	}
	return out
}

// unescapeMount undoes mountinfo's octal escapes (\040 for a space).
func unescapeMount(s string) string {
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
