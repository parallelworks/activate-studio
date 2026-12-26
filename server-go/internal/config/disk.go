package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// DiskID names the disk a folder is on, the same from any host or
// container that mounts it: by the mount's source where it comes over the
// network (server:/export, a Lustre name), and by the inode and birth time
// of the mount's top folder; both are kept where both are there.
//
// Two more can only tell two disks apart, never make them one, as each may
// be the same for two: Machine, the host's /etc/machine-id, for a disk not
// over the network (two hosts made from one disk image have the same top
// folder, and the same id where the image was cloned with it); and NetFS,
// the file system id an NFS client keeps of the server's
// (/proc/fs/nfsfs/volumes), for two clusters whose file servers have one
// name.
type DiskID struct {
	Source string `json:"source,omitempty"`
	// As strings, as IndexRecord's Ino and Born.
	TopIno  uint64 `json:"topIno,omitempty,string"`
	TopBorn int64  `json:"topBorn,omitempty,string"`
	Machine string `json:"machine,omitempty"`
	NetFS   string `json:"netFs,omitempty"`
}

// Known is whether d names a disk at all.
func (d DiskID) Known() bool { return d.Source != "" || d.TopBorn != 0 }

func (d DiskID) key() string {
	return fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%s", d.Source, d.TopIno, d.TopBorn, d.Machine, d.NetFS)
}

// SameDisk is whether a and b name the same disk: each way of naming it
// that both have agrees. known false where either names none, or they
// share no way of naming one; a disk over the network on one side and not
// on the other is another.
func SameDisk(a, b DiskID) (same, known bool) {
	if !a.Known() || !b.Known() {
		return false, false
	}
	if (a.Source == "") != (b.Source == "") {
		// Over the network on one side and not the other: told apart.
		return false, true
	}
	compared := false
	if a.Source != "" && b.Source != "" {
		if a.Source != b.Source {
			return false, true
		}
		compared = true
	}
	if a.TopBorn != 0 && b.TopBorn != 0 {
		if a.TopIno != b.TopIno || a.TopBorn != b.TopBorn {
			return false, true
		}
		compared = true
	}
	// Each of these only tells them apart: the same, or not on a side,
	// says nothing.
	if a.Machine != "" && b.Machine != "" && a.Machine != b.Machine {
		return false, true
	}
	if a.NetFS != "" && b.NetFS != "" && a.NetFS != b.NetFS {
		return false, true
	}
	return compared, compared
}

// DiskOf names the disk the folder dir is on; a DiskID that is not Known
// where it cannot be named. Tests stand in for it.
var DiskOf = func(dir string) DiskID {
	m, ok := posixaccess.MountOf(dir)
	if !ok {
		return DiskID{}
	}
	var d DiskID
	if posixaccess.OverNetwork(m.Kind) && m.Source != "" {
		d.Source = m.Kind + ":" + m.Source
		if strings.HasPrefix(m.Kind, "nfs") {
			d.NetFS = nfsFsid(nfsVolumes, m.Dev)
		}
	} else if b, err := os.ReadFile(machineID); err == nil {
		d.Machine = strings.TrimSpace(string(b))
	}
	if ino, born, ok := folderID(m.Point); ok && born != 0 {
		d.TopIno, d.TopBorn = ino, born
	}
	return d
}

// machineID and nfsVolumes are read by DiskOf; tests stand in for them.
var (
	machineID  = "/etc/machine-id"
	nfsVolumes = "/proc/fs/nfsfs/volumes"
)

// nfsFsid is the file system id the NFS client keeps for the mount whose
// device is dev (major:minor), from the client's own list of volumes, read
// without asking the server; "" where it is not there.
//
//	NV SERVER   PORT DEV          FSID                              FSC
//	v4 0a000002  801 0:53         a3c9e1f2d4b5a6c7:0                no
func nfsFsid(volumes, dev string) string {
	b, err := os.ReadFile(volumes)
	if err != nil || dev == "" {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) >= 5 && f[3] == dev {
			return f[4]
		}
	}
	return ""
}

// realPath is p with its links followed; "" where it cannot be.
func realPath(p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return filepath.Clean(r)
}
