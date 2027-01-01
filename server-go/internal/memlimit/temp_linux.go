package memlimit

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// KeepTemp moves the temporary files of the server and what it starts off
// a memory-backed /tmp (tmpfs), where they would take the computer's
// memory without any process holding it, so neither the Governor nor the
// limit would see them: to a local disk with room, under base (beside the
// index) or /var/tmp; a shared filesystem (NFS, Lustre, GPFS) only when no
// local one has room, as staged copies and Office conversions there are
// slow and Office's locks can fail.
func KeepTemp(base string, log *slog.Logger) {
	was := os.TempDir()
	if !inMemory(was) {
		return
	}
	dirs := []string{filepath.Join(base, "tmp"), filepath.Join("/var/tmp", "studio-"+strconv.Itoa(os.Getuid()))}
	for _, local := range []bool{true, false} {
		for _, dir := range dirs {
			parent := filepath.Dir(dir)
			if inMemory(parent) || local && (shared(parent) || freeOn(parent) < 1<<30) || os.MkdirAll(dir, 0o700) != nil {
				continue
			}
			os.Setenv("TMPDIR", dir)
			log.Info("temporary files: "+dir+", as "+was+" is held in memory", "dir", dir)
			return
		}
	}
}

func inMemory(dir string) bool {
	var fs unix.Statfs_t
	if unix.Statfs(dir, &fs) != nil {
		return false
	}
	return fs.Type == unix.TMPFS_MAGIC || fs.Type == unix.RAMFS_MAGIC
}

// shared is whether dir is on a filesystem many computers share.
func shared(dir string) bool {
	var fs unix.Statfs_t
	if unix.Statfs(dir, &fs) != nil {
		return false
	}
	switch uint32(fs.Type) {
	case 0x6969, // NFS
		0x517b,     // SMB
		0xff534d42, // CIFS
		0xfe534d42, // SMB2
		0x65735546, // FUSE (gcsfuse, s3fs, sshfs)
		0x0bd00bd0, // Lustre
		0x47504653, // GPFS
		0x19830326, // BeeGFS
		0x00c36400: // Ceph
		return true
	}
	return false
}

// freeOn is the space free to this user on dir's filesystem.
func freeOn(dir string) uint64 {
	var fs unix.Statfs_t
	if unix.Statfs(dir, &fs) != nil {
		return 0
	}
	return fs.Bavail * uint64(fs.Bsize)
}
