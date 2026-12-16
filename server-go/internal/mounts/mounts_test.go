package mounts

import (
	"testing"
)

// A folder on an NFS, SMB, AFP or WebDAV share, or an sshfs or rclone
// mount, is on a network share; a disk of this computer, a cluster's
// parallel file system and a folder whose mount cannot be told are not.
func TestNetwork(t *testing.T) {
	old := Lookup
	t.Cleanup(func() { Lookup = old })
	for typ, want := range map[string]string{
		"smbfs": "smbfs", "nfs4": "nfs4", "nfs": "nfs", "cifs": "cifs", "afpfs": "afpfs", "webdav": "webdav",
		"fuse.sshfs": "fuse.sshfs", "fuse.rclone": "fuse.rclone",
		"apfs": "", "ext4": "", "xfs": "", "lustre": "", "gpfs": "", "fuse.portal": "",
	} {
		Lookup = func(string) (Mount, bool) { return Mount{Point: "/mnt/x", Source: "server:/x", Type: typ}, true }
		if got := Network("/mnt/x/folder"); got != want {
			t.Errorf("%s: %q, want %q", typ, got, want)
		}
	}
	Lookup = func(string) (Mount, bool) { return Mount{}, false }
	if got := Network("/anywhere"); got != "" {
		t.Errorf("unknown mount: %q", got)
	}
}
