package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A volume bound in at INDEX_BASE, with real mounts in a mount namespace of
// the test's own (it runs itself again under unshare -rm): the volume bound
// in is this Studio's own disk; not mounted, or made anew, it is another,
// and the record, of this path and this main folder, is the one the card
// warns of; bound in again, its own once more.
func TestRealMounts(t *testing.T) {
	if os.Getenv("STUDIO_TEST_MOUNTNS") == "" {
		if _, err := exec.LookPath("unshare"); err != nil {
			t.Skip(err)
		}
		cmd := exec.Command("unshare", "-rm", os.Args[0], "-test.run=^TestRealMounts$", "-test.v", "-test.count=1")
		cmd.Env = append(os.Environ(), "STUDIO_TEST_MOUNTNS=1")
		out, err := cmd.CombinedOutput()
		if strings.Contains(string(out), "unshare failed") || strings.Contains(string(out), "Operation not permitted") && !strings.Contains(string(out), "--- ") {
			t.Skipf("no mount namespace here: %s", out)
		}
		if err != nil || !strings.Contains(string(out), "--- PASS: TestRealMounts") {
			t.Fatalf("%v\n%s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	mount := func(a ...string) {
		t.Helper()
		if b, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", a, b)
		}
	}
	dir := t.TempDir()
	kb, vol, base, rec := filepath.Join(dir, "kb"), filepath.Join(dir, "vol"), filepath.Join(dir, "ix"), filepath.Join(dir, "cfg")
	for _, d := range []string{kb, vol, base} {
		os.MkdirAll(d, 0o755)
	}
	p := IndexPlaces{IndexBase: base, DefaultTree: filepath.Join(base, "gufi", "kb"), Root: kb, Records: rec}
	expect := func(what string, state IndexState, lost bool, onlyDisk int) {
		t.Helper()
		in := ResolveIndex(p)
		t.Logf("%-40s state %v lost %v lines %d, only its disk %d; disk %+v", what, in.State, in.Lost, len(in.Elsewhere), len(in.OnlyItsDisk), DiskOf(base))
		if in.State != state || in.Lost != lost || len(in.OnlyItsDisk) != onlyDisk {
			t.Errorf("%s: state %v lost %v, only its disk %d; want %v %v %d", what, in.State, in.Lost, len(in.OnlyItsDisk), state, lost, onlyDisk)
		}
	}
	mount("mount", "--bind", vol, base)
	if err := WriteIndexRecord(rec, IndexRecord{Root: kb, KBRoot: kb, IndexBase: base}); err != nil {
		t.Fatal(err)
	}
	expect("the volume bound in, no choice", IndexNotKnown, true, 0)
	mount("umount", base)
	expect("the volume not mounted", IndexOff, false, 1)
	mount("mount", "--bind", vol, base)
	expect("bound in again (a container made again)", IndexNotKnown, true, 0)
	mount("umount", base)
	os.RemoveAll(vol)
	os.MkdirAll(vol, 0o755)
	mount("mount", "--bind", vol, base)
	expect("a volume made anew at the same place", IndexOff, false, 1)
	mount("umount", base)
	os.Remove(base)
	expect("INDEX_BASE not there", IndexOff, false, 0)
	if files, _ := filepath.Glob(filepath.Join(rec, "*.json")); len(files) != 1 {
		t.Errorf("records: %d", len(files))
	}
}

// D2 with real disks: two root disks made from one image have the same top
// folder, inode and creation time alike, so they are one disk to the rest
// of the record; the machine ids tell them apart where they differ. Needs
// root, for the loop mounts.
func TestTwoDisksFromOneImage(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("loop mounts need root")
	}
	if _, err := exec.LookPath("mkfs.ext4"); err != nil {
		t.Skip(err)
	}
	run := func(a ...string) {
		t.Helper()
		if b, err := exec.Command(a[0], a[1:]...).CombinedOutput(); err != nil {
			t.Skipf("%v: %s", a, b)
		}
	}
	dir := t.TempDir()
	img, a, b := filepath.Join(dir, "image"), filepath.Join(dir, "a"), filepath.Join(dir, "b")
	run("truncate", "-s", "8M", img)
	run("mkfs.ext4", "-q", "-F", img)
	run("cp", img, img+"-a")
	run("cp", img, img+"-b")
	os.MkdirAll(a, 0o755)
	os.MkdirAll(b, 0o755)
	run("mount", "-o", "loop", img+"-a", a)
	defer exec.Command("umount", a).Run()
	run("mount", "-o", "loop", img+"-b", b)
	defer exec.Command("umount", b).Run()
	was := machineID
	t.Cleanup(func() { machineID = was })
	id := filepath.Join(dir, "machine-id")
	os.WriteFile(id, []byte("host-a\n"), 0o444)
	machineID = id
	da := DiskOf(a)
	db := DiskOf(b)
	if da.TopIno == 0 || da.TopIno != db.TopIno || da.TopBorn == 0 || da.TopBorn != db.TopBorn {
		t.Fatalf("the two disks' top folders: %+v and %+v", da, db)
	}
	if same, known := SameDisk(da, db); !same || !known {
		t.Errorf("one machine id: same %v known %v, want the same disk (the limit)", same, known)
	}
	os.WriteFile(id, []byte("host-b\n"), 0o444)
	db = DiskOf(b)
	if same, known := SameDisk(da, db); same || !known {
		t.Errorf("two machine ids: same %v known %v, want another disk", same, known)
	}
}
