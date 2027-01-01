package kb

import (
	"errors"
	"fmt"
	"os"
	"strconv"

	"golang.org/x/sys/windows"
)

// fileInfo is GetFileInformationByHandle for a path (a folder too).
func fileInfo(abs string, flags uint32) (windows.ByHandleFileInformation, bool) {
	var fi windows.ByHandleFileInformation
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return fi, false
	}
	h, err := windows.CreateFile(p, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
	if err != nil {
		return fi, false
	}
	defer windows.CloseHandle(h)
	if windows.GetFileInformationByHandle(h, &fi) != nil {
		return fi, false
	}
	return fi, true
}

func fileIndex(fi windows.ByHandleFileInformation) uint64 {
	return uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow)
}

// FileIndex is a path's file index, which Cygwin, and so GUFI built there,
// reports as its inode; 0 when it cannot be read.
func FileIndex(abs string, followLinks bool) uint64 {
	var flags uint32
	if !followLinks {
		flags = windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	fi, ok := fileInfo(abs, flags)
	if !ok {
		return 0
	}
	return fileIndex(fi)
}

// fileStamp changes when a file is replaced or written: size,
// modification time and file index, "none" when it is not there.
func fileStamp(f string) string {
	fi, ok := fileInfo(f, 0)
	if !ok {
		return "none"
	}
	size := int64(fi.FileSizeHigh)<<32 | int64(fi.FileSizeLow)
	return fmt.Sprintf("%d:%d:%d", size, fi.LastWriteTime.Nanoseconds(), fileIndex(fi))
}

// identity is a path's volume serial and file index, creation time in
// nanoseconds and kind: what libuv reports as dev, ino and birthtime on
// Windows, so the overlay's keys match Node's there.
func identity(abs string) (key, btime string, dir bool, ok bool) {
	fi, ok := fileInfo(abs, 0)
	if !ok {
		return "", "", false, false
	}
	key = strconv.FormatUint(uint64(fi.VolumeSerialNumber), 10) + "." + strconv.FormatUint(fileIndex(fi), 10)
	return key, strconv.FormatInt(fi.CreationTime.Nanoseconds(), 10), fi.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0, true
}

// noSpaceLeft reports an error for want of space.
func noSpaceLeft(err error) bool {
	return errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL) || errors.Is(err, windows.ERROR_DISK_QUOTA_EXCEEDED)
}

// umask: Windows has none, so a new file keeps the mode it is given.
func umask() os.FileMode { return 0 }

// fileIno is the file index of the file at abs, as GUFI records it.
func fileIno(abs string, _ os.FileInfo) uint64 { return FileIndex(abs, true) }
