package libapi

import (
	"os"
	"testing"
)

// The record that a bucket refused the Library's writes is not removed or
// written over while it cannot be read, and the Library does not write in
// that bucket meanwhile; once it reads, what it holds counts again.
func TestABucketRefusalNotReadIsNotWrittenOver(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("an account that permissions apply to")
	}
	f := newBuildFixture(t)
	s := f.s
	s.builds.bw.refuse(s, "lib1", "AccessDenied")
	file := s.refusalFile("lib1")
	good, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(file, 0)
	t.Cleanup(func() { os.Chmod(file, 0o644) })
	// As at a restart.
	s.builds.bw = bucketWriting{}

	if why := s.builds.bw.refusedOf(s, "lib1"); why != refusalUnread {
		t.Fatalf("while it cannot be read: %q", why)
	}
	s.builds.bw.refuse(s, "lib1", "")
	if why := s.builds.bw.refusedOf(s, "lib1"); why != refusalUnread {
		t.Fatalf("forgotten while it cannot be read: %q", why)
	}
	os.Chmod(file, 0o644)
	if b, err := os.ReadFile(file); err != nil || string(b) != string(good) {
		t.Fatalf("removed or written over: %v %s", err, b)
	}
	if why := s.builds.bw.refusedOf(s, "lib1"); why != "AccessDenied" {
		t.Fatalf("read again: %q", why)
	}
	s.builds.bw.refuse(s, "lib1", "")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("not forgotten once it reads: %v", err)
	}
}

// One not JSON, repaired in place while the Studio runs, is read at the
// next look.
func TestABucketRefusalRepairedInPlaceIsRead(t *testing.T) {
	f := newBuildFixture(t)
	s := f.s
	s.builds.bw.refuse(s, "lib1", "AccessDenied")
	file := s.refusalFile("lib1")
	good, _ := os.ReadFile(file)
	os.WriteFile(file, []byte("{not json"), 0o644)
	s.builds.bw = bucketWriting{}
	if why := s.builds.bw.refusedOf(s, "lib1"); why != "" {
		t.Fatalf("not JSON: %q", why)
	}
	os.WriteFile(file, good, 0o644)
	if why := s.builds.bw.refusedOf(s, "lib1"); why != "AccessDenied" {
		t.Fatalf("repaired: %q", why)
	}
}
