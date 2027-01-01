//go:build !windows

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// behindJump has the pool reach s through a second sshd, the jump, given
// as -J in the site's options, as a person adds a host behind a jump
// host. It gives the jump.
func (s *realSSHD) behindJump() *realSSHD {
	s.t.Helper()
	j := startSSHD(s.t)
	pub, _ := os.ReadFile(filepath.Join(s.dir, "id.pub"))
	os.WriteFile(j.keys, pub, 0o600)
	// ssh gives the jump's own ssh the same -F: the key and known hosts
	// for both go there.
	os.WriteFile(filepath.Join(s.dir, "config"), []byte("Host 127.0.0.1\n  IdentityFile "+filepath.Join(s.dir, "id")+"\n  IdentitiesOnly yes\n  UserKnownHostsFile "+filepath.Join(s.dir, "kh")+"\n  StrictHostKeyChecking no\n"), 0o600)
	name := SiteName(s.site)
	port, _ := strconv.Atoi(name[strings.LastIndex(name, ":")+1:])
	jname := SiteName(j.site)
	user := os.Getenv("USER")
	opts := []string{"-F", filepath.Join(s.dir, "config"), "-i", filepath.Join(s.dir, "id"), "-o", "IdentitiesOnly=yes", "-o", "UserKnownHostsFile=" + filepath.Join(s.dir, "kh"), "-o", "StrictHostKeyChecking=no",
		"-J", user + "@127.0.0.1:" + jname[strings.LastIndex(jname, ":")+1:]}
	site, err := SSHSite(user+"@127.0.0.1", port, opts)
	if err != nil {
		s.t.Fatal(err)
	}
	s.site = site
	return j
}

// Behind a jump host given as -J, a call over what is open rides on the
// master like any other: it runs, and an sftp over it too, with no
// sign-in on the computer or the jump. Before, ssh refused -J beside the
// ProxyCommand that bars a connection of its own, and the call read as
// nothing open.
func TestOverOpenBehindAJump(t *testing.T) {
	s := startSSHDConf(t, []string{"Subsystem sftp internal-sftp"})
	j := s.behindJump()
	s.shareUp()
	before, jBefore := s.signIns(), j.signIns()
	dir := filepath.Join(s.dir, "gone")
	os.Mkdir(dir, 0o755)
	r, err := s.p.OverOpen(context.Background(), s.site, "", []string{"rmdir", dir}, 10*time.Second, nil)
	if err != nil || r.Code != 0 {
		t.Fatalf("over the master behind the jump: %+v %v", r, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the folder is still there: %v", err)
	}
	cmd, err := s.p.SubsystemOverOpen(s.site, "sftp")
	if err != nil {
		t.Fatalf("sftp over the master behind the jump: %v", err)
	}
	cmd.Stdin = strings.NewReader("")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sftp over the master behind the jump: %v %s", err, out)
	}
	time.Sleep(300 * time.Millisecond)
	if n, jn := s.signIns(), j.signIns(); n != before || jn != jBefore {
		t.Fatalf("sign-ins: computer %d (was %d), jump %d (was %d)", n, before, jn, jBefore)
	}
	// With the master gone it is nothing open, and it signs in nowhere.
	s.endMaster(true)
	if _, err := s.p.OverOpen(context.Background(), s.site, "", []string{"true"}, 10*time.Second, nil); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("with the master gone: %v", err)
	}
	if n, jn := s.signIns(), j.signIns(); n != before || jn != jBefore {
		t.Fatalf("sign-ins with the master gone: computer %d (was %d), jump %d (was %d)", n, before, jn, jBefore)
	}
}

// Behind a jump host given as -J, a dead connection is found and ended as
// anywhere else: the press after a silence goes over a new connection in
// a few seconds. Before, the probe over the old master was refused by ssh
// at once (-J beside ProxyCommand), read as the master answering, and the
// dead connection stayed.
func TestAPressAfterASilenceBehindAJump(t *testing.T) {
	quick(t)
	s := startSSHD(t)
	s.behindJump()
	old := s.shareUp()
	before := s.signIns()
	s.dropOld()
	s.quiet()
	s.quiet()
	if n := s.signIns(); n != before {
		t.Fatalf("calls the Studio made by itself signed in: %d, was %d", n, before)
	}
	began := time.Now()
	r, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "y"}, 10*time.Second, nil)
	took := time.Since(began)
	if err != nil || strings.TrimSpace(r.Stdout) != "y" {
		t.Fatalf("the press: %+v %v after %v", r, err, took)
	}
	if limit := 6 * time.Second; took > limit && os.Getenv("STUDIO_TEST_REAL_WAITS") != "1" {
		t.Fatalf("the press took %v", took)
	}
	if n := s.signIns(); n != before+2 {
		t.Fatalf("sign-ins: %d, want %d (the proof's and the new master's)", n, before+2)
	}
	if m := s.masterOf(); m == "" || m == old {
		t.Fatalf("master %q, the old one was %s", m, old)
	}
	t.Logf("the press behind the jump went through in %v", took.Round(10*time.Millisecond))
}
