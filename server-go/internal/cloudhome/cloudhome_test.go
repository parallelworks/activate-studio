package cloudhome

import (
	"os"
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

// Where the Studio's data is under home on a cloud cluster, the note says
// which of the workflow's inputs to change, and to what.
func TestStudioNoteMoves(t *testing.T) {
	home, shared := t.TempDir(), t.TempDir()
	nfs := Parse("10.0.0.5:/export " + shared + " nfs4 rw 0 0\n")
	own := shared + "/ann"
	moves := func(m ...Move) *Note { return &Note{own, m} }
	kb := Move{"Knowledge Base Directory", home + "/knowledge-base", own + "/knowledge-base"}
	work := Move{"Work Directory", home + "/studio-work", own + "/studio-work"}
	for _, c := range []struct {
		name, index, kb string
		mounts          []Mount
		want            *Note
	}{
		{"both", home + "/studio-work/data/index", home + "/knowledge-base", nfs, moves(work, kb)},
		{"a scheduler job", home + "/studio-work/studio-index", "/shared/kb", nfs, moves(work)},
		{"an Index Directory", home + "/idx", "/shared/kb", nfs, moves(Move{"Index Directory", home + "/idx", own + "/idx"})},
		{"the knowledge base only", "/shared/idx", home + "/knowledge-base", nfs, moves(kb)},
		{"neither", "/shared/idx", "/shared/kb", nfs, nil},
		{"no shared storage", home + "/studio-work/data/index", "/shared/kb", nil, &Note{"", []Move{{"Work Directory", home + "/studio-work", ""}}}},
		{"a bucket only", home + "/studio-work/data/index", "/shared/kb", Parse("b " + shared + " fuse.gcsfuse rw 0 0\n"),
			&Note{"", []Move{{"Work Directory", home + "/studio-work", ""}}}},
		{"home on shared storage", home + "/studio-work/data/index", home + "/knowledge-base", Parse("10.0.0.5:/home " + home + " nfs4 rw 0 0\n"), nil},
	} {
		if got := studioNote(c.index, c.kb, home, "ann", c.mounts); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	// A folder named for the account that it cannot write to is not its own.
	if os.Getuid() > 0 {
		os.Mkdir(own, 0o500)
		if n := studioNote(home+"/idx", "", home, "ann", nfs); n == nil || n.Storage != "" {
			t.Errorf("a folder it cannot write to: %+v", n)
		}
	}
}

func TestStudioNote(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	index, kb := home+"/studio-work/data/index", "/srv/kb"
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "existing")
	if n := StudioNote(index, kb); n != nil {
		t.Fatalf("on an existing cluster: %v", n)
	}
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "")
	if n := StudioNote(index, kb); n != nil {
		t.Fatalf("not started by the workflow: %v", n)
	}
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "aws")
	if n := StudioNote("/shared/studio-index", kb); n != nil {
		t.Fatalf("outside home: %v", n)
	}
}
