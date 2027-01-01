package index

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Mount is whether a folder below a library's top was a mount when a
// scan read it: its device another than its parent folder's in that
// scan. The two devices are of one scan, so a device that changes over a
// restart or on a network file system does not count. Below the top,
// only a folder that was a mount when the last pass recorded it is held
// for another folder (heldBelow): a folder moved aside or deleted and
// made again in its place (mv results results-old && mkdir results) is
// followed. A bind of a folder on the same disk is not seen as a mount.
type Mount uint8

const (
	// NotAMount: on the device of its parent folder, or on a platform whose
	// scan reads no device (Windows), where folders are followed.
	NotAMount Mount = iota
	// AMount: on a device of its own.
	AMount
	// MountNotKnown: not recorded, such as at the first sync after the
	// record began, or a parent folder the scan could not read.
	MountNotKnown
)

// The mount record lives in the inodes' file (InoPath) as keys no path
// has, since a path holds no NUL: an older Studio reads them as inodes of
// no folder and drops them at its next write, with the mark, after which
// every folder is MountNotKnown again till a pass records them.
const (
	mountsMark      = "\x00mounts"
	mountSuffix     = "\x00mount"
	mountNotKnownSx = "\x00unknown"
)

// MountOf is a folder's mount as the last pass recorded it.
func (c Ctimes) MountOf(rel string) Mount {
	if !c.mountsRecorded {
		return MountNotKnown
	}
	if m, ok := c.mounts[rel]; ok {
		return m
	}
	return NotAMount
}

// MountOf is a folder's mount as the scan read it; MountNotKnown where it
// read none.
func (sc Scan) MountOf(rel string) Mount {
	if m, ok := sc.Mounts[rel]; ok {
		return m
	}
	return MountNotKnown
}

// takeMounts takes the mount record's keys out of the inodes read from
// the file.
func (c *Ctimes) takeMounts() {
	for k, v := range c.inos {
		if !strings.Contains(k, "\x00") {
			continue
		}
		delete(c.inos, k)
		switch {
		case k == mountsMark:
			c.mountsRecorded = v != 0
		case strings.HasSuffix(k, mountSuffix) && v != 0:
			c.mount(strings.TrimSuffix(k, mountSuffix), AMount)
		case strings.HasSuffix(k, mountNotKnownSx) && v != 0:
			c.mount(strings.TrimSuffix(k, mountNotKnownSx), MountNotKnown)
		}
	}
}

func (c *Ctimes) mount(rel string, m Mount) {
	if c.mounts == nil {
		c.mounts = map[string]Mount{}
	}
	c.mounts[rel] = m
}

// putMounts adds to the inodes about to be written the mounts of the
// folders they name: the scan's, but the last pass's for a folder kept
// (keep) or left untouched, as for the inodes.
func (c Ctimes) putMounts(ino map[string]uint64, sc Scan, keep func(rel string) bool) {
	saved := make(map[string]Mount, len(c.inos))
	for rel := range c.inos {
		saved[rel] = c.MountOf(rel)
	}
	now := make(map[string]Mount, len(sc.Ino))
	for rel := range sc.Ino {
		now[rel] = sc.MountOf(rel)
	}
	for rel, m := range merged(saved, now, keep, sc.Untouched()) {
		if _, in := ino[rel]; !in {
			continue
		}
		switch m {
		case AMount:
			ino[rel+mountSuffix] = 1
		case MountNotKnown:
			ino[rel+mountNotKnownSx] = 1
		}
	}
	ino[mountsMark] = 1
}

// heldBelow is the rule for a folder below a library's top that a sync
// found with nothing at all in it, where its index holds files: whether it
// is kept as the last pass indexed it, and whether it is another folder
// than the one indexed (HeldFolder.Other), in which nothing is written. A
// folder the last pass did not record is new, and one with the inode the
// last pass recorded is the folder its owner emptied: both are followed.
// An inode the file system gives again to a folder deleted and made again
// (rm -rf, then mkdir) counts as the same folder. Otherwise the mount the
// last pass recorded decides: a folder that was not a mount is one moved
// aside or deleted and made again, and is followed; one that was is most
// likely a drive not connected, and is kept as another folder where both
// inodes are known. Where its mount was not recorded, or an inode is not
// known, it is kept, but writes go on.
func (c Ctimes) heldBelow(sc Scan, rel string) (held, other bool) {
	was, recorded := c.inos[rel]
	if !recorded {
		return false, false
	}
	now := sc.Ino[rel]
	if was != 0 && was == now {
		return false, false
	}
	switch c.MountOf(rel) {
	case NotAMount:
		return false, false
	case MountNotKnown:
		return true, false
	}
	return true, was != 0 && now != 0
}

// testMounts are the folders a scan reads as mounts, for a test that cannot
// mount a drive (SetTestDevices): by path and inode, since the file system
// may give the inode of one deleted to a folder made elsewhere.
var testMounts atomic.Pointer[map[testMountKey]bool]

type testMountKey struct {
	path string
	ino  uint64
}

// SetTestDevices has a scan read each folder in dirs, the folder there now
// (by its inode), as on a device of its own, as a drive mounted there
// would be; a folder made later in its place is on its parent's device.
// With no dirs it ends that. Only for tests that cannot mount.
func SetTestDevices(dirs ...string) error {
	if len(dirs) == 0 {
		testMounts.Store(nil)
		return nil
	}
	m := map[testMountKey]bool{}
	for _, d := range dirs {
		st, err := os.Stat(d)
		if err != nil {
			return err
		}
		m[testMountKey{filepath.Clean(d), inodeOf(d, st)}] = true
	}
	testMounts.Store(&m)
	return nil
}

// testMount says SetTestDevices named the folder abs.
func testMount(abs string, st os.FileInfo) bool {
	m := testMounts.Load()
	return m != nil && (*m)[testMountKey{filepath.Clean(abs), inodeOf(abs, st)}]
}

// deviceOf is the device of the folder abs as a scan reads it.
func deviceOf(_ string, st os.FileInfo) (uint64, bool) { return devOf(st) }

// parentDevice is the device of the folder above root, for the mount of
// root itself.
func parentDevice(root string) (uint64, bool) {
	up := filepath.Dir(root)
	st, err := os.Stat(up)
	if err != nil {
		return 0, false
	}
	return deviceOf(up, st)
}

// mountFrom is a folder's mount from its device and its parent's.
func mountFrom(dev uint64, devOK bool, parent uint64, parentOK bool) Mount {
	switch {
	case !devOK || !parentOK:
		return MountNotKnown
	case dev != parent:
		return AMount
	}
	return NotAMount
}
