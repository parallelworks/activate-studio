package extdb

import (
	"os"
	"path/filepath"
	"testing"
)

// The file system id is the host and the mount point of the files, from a
// mount table; STUDIO_FSID overrides it.
func TestFsidFromMountTable(t *testing.T) {
	dir := t.TempDir()
	real, _ := filepath.EvalSymlinks(dir)
	table := []Mount{{Point: "/", Source: "/dev/root"}, {Point: filepath.Dir(real), Source: "/dev/data"}, {Point: real + "-other", Source: "x"}}
	old := mountOf
	t.Cleanup(func() { mountOf = old })
	mountOf = func(abs string) (Mount, bool) { return longestMount(abs, table) }
	host, _ := os.Hostname()
	if host == "" {
		host = "localhost"
	}
	t.Setenv(FsidEnv, "")
	if got, want := Fsid(filepath.Join(dir, "a.txt")), host+":"+filepath.Dir(real); got != want {
		t.Errorf("Fsid = %q, want %q", got, want)
	}
	// Nothing known: the root.
	mountOf = func(string) (Mount, bool) { return Mount{}, false }
	if got := MountPoint(dir); got != "/" {
		t.Errorf("no mount: %q", got)
	}
	t.Setenv(FsidEnv, " site-fs-7 ")
	if got := Fsid(dir); got != "site-fs-7" {
		t.Errorf("STUDIO_FSID: %q", got)
	}
}

// mountinfo's fields, with its octal escapes and the source after "-".
func TestMountInfo(t *testing.T) {
	f := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(f, []byte("22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw\n"+
		"30 22 8:2 / /mnt/my\\040data rw - xfs /dev/sdb1 rw\n"+
		"31 22 0:40 / /mnt/my rw - nfs server:/export rw\n"), 0o644)
	table := mountInfo(f)
	if len(table) != 3 || table[1].Point != "/mnt/my data" || table[1].Source != "/dev/sdb1" || table[2].Source != "server:/export" {
		t.Fatalf("%+v", table)
	}
	for path, want := range map[string]string{"/mnt/my data/x": "/mnt/my data", "/mnt/my/x": "/mnt/my", "/mnt/mydata": "/", "/": "/"} {
		if m, ok := longestMount(path, table); !ok || m.Point != want {
			t.Errorf("%s: %+v, want %s", path, m, want)
		}
	}
}
