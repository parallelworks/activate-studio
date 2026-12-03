package cloudhome

import (
	"reflect"
	"testing"
)

func TestIsCloud(t *testing.T) {
	for _, c := range []struct {
		typ, csp string
		want     bool
	}{
		{"aws-slurm", "aws", true}, {"google-slurm", "", true}, {"azure-slurm", "azure", true},
		{"openstack-slurm", "openstack", true}, {"", "aws", true}, {"aws", "", true}, {"gcp", "", true},
		{"existing", "", false}, {"existing", "aws", false}, {"managed-cluster", "", false}, {"", "", false},
		{"kubernetes", "", false}, {"awsome", "", false},
	} {
		if got := IsCloud(c.typ, c.csp); got != c.want {
			t.Errorf("IsCloud(%q, %q) = %v, want %v", c.typ, c.csp, got, c.want)
		}
	}
}

const mounts = `/dev/root / ext4 rw,relatime,discard,errors=remount-ro 0 0
proc /proc proc rw,nosuid,nodev,noexec,relatime 0 0
10.0.0.5:/export/shared /shared nfs4 rw,relatime,vers=4.1 0 0
10.0.0.6@tcp:/lustre /lustre lustre rw,flock 0 0
my-bucket /mnt/bucket fuse.gcsfuse rw,nosuid,nodev,relatime,user_id=0 0 0
mountpoint-s3 /mnt/s3 fuse rw,nosuid,nodev,relatime 0 0
gvfsd-fuse /run/user/1000/gvfs fuse.gvfsd-fuse rw 0 0
10.0.0.5:/home/ann/x /home/ann/x nfs rw 0 0
10.0.0.7:/data /mnt/my\040data nfs rw 0 0
`

func TestShared(t *testing.T) {
	all := Parse(mounts)
	var got []string
	for _, m := range Shared(all, "/home/ann") {
		got = append(got, m.Path+" "+m.Kind)
	}
	want := []string{"/shared NFS", "/lustre Lustre", "/mnt/my data NFS", "/mnt/bucket bucket", "/mnt/s3 bucket"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Shared = %q, want %q", got, want)
	}
	if HomeShared(all, "/home/ann") {
		t.Fatal("home on the root disk is not shared")
	}
	if !HomeShared(Parse(mounts+"10.0.0.5:/home /home nfs rw 0 0\n"), "/home/ann") {
		t.Fatal("home on NFS is shared")
	}
}

func TestInHome(t *testing.T) {
	for _, c := range []struct {
		p    string
		want bool
	}{{"~", true}, {"~/studio", true}, {"$HOME/x", true}, {"/home/ann/studio", true}, {"/home/ann", true},
		{"/home/annie", false}, {"/shared/ann", false}, {"", false}} {
		if got := InHome(c.p, "/home/ann"); got != c.want {
			t.Errorf("InHome(%q) = %v", c.p, got)
		}
	}
}
