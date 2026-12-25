//go:build !windows

package pwcode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// longFolder is a Studio's folder, and a home, with too long a path for a
// socket, as at a site whose accounts have long names.
func longFolder(t *testing.T) string {
	long := filepath.Join(t.TempDir(), strings.Repeat("a-long-folder-name/", 6))
	os.MkdirAll(long, 0o700)
	t.Setenv("HOME", long)
	return long
}

func privateFolder(t *testing.T, mode os.FileMode) string {
	d, err := os.MkdirTemp("", "run")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	os.Chmod(d, mode)
	return d
}

// Where the Studio's folder and the home folder both have too long a path
// for the endpoint daemon's socket, it starts through a short link, in
// XDG_RUNTIME_DIR, to its state in the Studio's folder, where its sessions
// stay; the link taken away (a logout) or replaced is made again at the
// next start, and the checks of whose daemon it is are those of any start.
func TestALongFolderStartsTheEndpointDaemonThroughAShortLink(t *testing.T) {
	long := longFolder(t)
	run := privateFolder(t, 0o700)
	b := newEndpointBedAt(t, long, map[string]string{"HOME": long, "XDG_RUNTIME_DIR": run})
	ctx := context.Background()
	if _, err := CreateSession(ctx, b.s.Endpoint(), endpointSession("inference-server/lab/coder")); err != nil {
		t.Fatal(err)
	}
	link, state := b.s.endpointState(), filepath.Join(long, "piko", "endpoint")
	if filepath.Dir(link) != run || len(link) > maxOwnState() || len(state) <= maxOwnState() {
		t.Fatalf("the link %q (%d, %d at most), the state %d long", link, len(link), maxOwnState(), len(state))
	}
	if to, err := os.Readlink(link); err != nil || to != state {
		t.Fatalf("the link leads to %q: %v", to, err)
	}
	if !strings.Contains(b.started(), "XDG_STATE_HOME="+link+"\n") {
		t.Errorf("started with:\n%s", b.started())
	}
	if _, err := os.Stat(filepath.Join(state, "pw", "code-sessions")); err != nil {
		t.Errorf("its sessions are not in the Studio's folder: %v", err)
	}
	if !strings.Contains(b.s.ResumeCommand("e1"), "XDG_STATE_HOME="+link+" ") {
		t.Errorf("resume: %s", b.s.ResumeCommand("e1"))
	}
	// Another Studio of this account, with another folder: a link of its
	// own, which this one's start leaves alone.
	other := filepath.Join(long, "other")
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "XDG_RUNTIME_DIR": run, "HOME": long}
	o := New(platform.New(platform.Options{IndexBase: other, Home: long, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	if ol := o.endpointState(); ol == link || filepath.Dir(ol) != run {
		t.Fatalf("two Studios' links: %s and %s", link, ol)
	}
	if why := o.ensureShortState(o.endpointState()); why != "" {
		t.Fatal(why)
	}
	for _, how := range []func(){
		func() { os.Remove(link) },
		func() { os.Remove(link); os.Symlink(t.TempDir(), link) },
		func() { os.Remove(link); os.Mkdir(link, 0o700) },
	} {
		how()
		if _, err := b.s.EnsureEndpoint(ctx); err != nil {
			t.Fatal(err)
		}
		if to, err := os.Readlink(link); err != nil || to != state {
			t.Fatalf("the link made again leads to %q: %v", to, err)
		}
	}
	if to, _ := os.Readlink(o.endpointState()); to != filepath.Join(other, "piko", "endpoint") {
		t.Errorf("the other Studio's link leads to %q", to)
	}
}

// Without XDG_RUNTIME_DIR, or where it is open to other accounts, the
// link's folder is /tmp/pws-<uid>, made 0700; found otherwise (open
// to others, another account's, or a link), the start says why and runs
// nothing. Where even the link's path is too long, it says so with the
// lengths.
func TestTheShortLinksFolderIsTheStudiosOwn(t *testing.T) {
	long := longFolder(t)
	root := privateFolder(t, 0o755)
	saved := shortRoot
	shortRoot = root
	t.Cleanup(func() { shortRoot = saved })
	dir := filepath.Join(root, "pws-"+strconv.Itoa(os.Getuid()))
	b := newEndpointBedAt(t, long, map[string]string{"HOME": long, "XDG_RUNTIME_DIR": privateFolder(t, 0o755)})
	if got := filepath.Dir(b.s.endpointState()); got != dir {
		t.Fatalf("the link's folder: %s", got)
	}
	for _, c := range []struct {
		name, why string
		make      func()
	}{
		{"open to others", "can be opened by other accounts (0755)", func() { os.Mkdir(dir, 0o755); os.Chmod(dir, 0o755) }},
		{"a link", "is not a folder", func() { os.Symlink(t.TempDir(), dir) }},
		{"a file", "is not a folder", func() { os.WriteFile(dir, nil, 0o600) }},
	} {
		os.RemoveAll(dir)
		c.make()
		_, err := b.s.EnsureEndpoint(context.Background())
		var pe *EndpointPathError
		if !errors.As(err, &pe) || !strings.Contains(err.Error(), c.why) || b.started() != "" {
			t.Errorf("%s: %v, ran %q", c.name, err, b.started())
		}
		b.s.endpointFailed, b.s.endpointFailedAt = nil, time.Time{}
	}
	os.RemoveAll(dir)
	if _, err := b.s.EnsureEndpoint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
		t.Errorf("the folder made: %v %v", fi, err)
	}

	// Even the link's path too long: said with the lengths, nothing run.
	shortRoot = filepath.Join(long, "x")
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PATH": "/usr/bin:/bin", "HOME": long}
	s := New(platform.New(platform.Options{IndexBase: long, Home: long, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	_, err := s.EnsureEndpoint(context.Background())
	var pe *EndpointPathError
	if !errors.As(err, &pe) || pe.N != len(filepath.Join(long, "piko", "endpoint")) || pe.Max != maxOwnState() {
		t.Fatalf("%v", err)
	}
	if !strings.HasPrefix(err.Error(), "piko could not start: this Studio's folder has too long a path (") {
		t.Errorf("%q", err)
	}
	// Settings, piko says it too, from the start that failed.
	if got := s.EndpointNotStarted(); got != err.Error() {
		t.Errorf("not started: %q", got)
	}
}

// XDG_RUNTIME_DIR that is the account's own but itself too long for the
// link's path to have room for piko's socket: the link goes in
// /tmp/pws-<uid> instead, with the same checks of its folder, and the
// daemon starts. Where that has no room either, the start names it, not
// only the Studio's folder.
func TestALongRuntimeDirLeavesTheLinkToTmp(t *testing.T) {
	long := longFolder(t)
	run := filepath.Join(long, "run")
	if err := os.Mkdir(run, 0o700); err != nil {
		t.Fatal(err)
	}
	root := privateFolder(t, 0o755)
	saved := shortRoot
	shortRoot = root
	t.Cleanup(func() { shortRoot = saved })
	dir := filepath.Join(root, "pws-"+strconv.Itoa(os.Getuid()))
	if len(filepath.Join(dir, "e12345678")) > maxOwnState() {
		t.Skipf("the temporary folder %s is too long for this test", root)
	}
	b := newEndpointBedAt(t, long, map[string]string{"HOME": long, "XDG_RUNTIME_DIR": run})
	link := b.s.endpointState()
	if filepath.Dir(link) != dir {
		t.Fatalf("the link: %q (XDG_RUNTIME_DIR %d long, %d at most for the link)", link, len(run), maxOwnState())
	}
	if _, err := b.s.EnsureEndpoint(context.Background()); err != nil {
		t.Fatal(err)
	}
	if to, err := os.Readlink(link); err != nil || to != filepath.Join(long, "piko", "endpoint") {
		t.Fatalf("the link leads to %q: %v", to, err)
	}
	if fi, err := os.Lstat(dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("its folder: %v %v", fi, err)
	}

	// /tmp too long as well: said with the link it tried.
	shortRoot = filepath.Join(long, "x")
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PATH": "/usr/bin:/bin", "HOME": long, "XDG_RUNTIME_DIR": run}
	s := New(platform.New(platform.Options{IndexBase: long, Home: long, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	_, err := s.EnsureEndpoint(context.Background())
	tried := filepath.Join(long, "x", "pws-"+strconv.Itoa(os.Getuid()))
	if err == nil || !strings.Contains(err.Error(), "and so has the short link it tried instead, "+tried+"/e") {
		t.Errorf("%v", err)
	}
}

// Where even the short link has no room for piko's socket because the
// computer's name takes it (the name is part of the socket's name), the
// name is what is said, not the Studio's folder.
func TestAComputerNameWithNoRoomIsSaid(t *testing.T) {
	host := "a-build-node-with-a-very-long-name.cluster.example.org"
	link := "/run/user/1000/e1a2b3c4d"
	max := 103 - len("/pw/code-.peer-4194304.sock") - len(host)
	e := &EndpointPathError{N: 92, Max: max, Link: link, Host: host}
	want := "piko could not start: this computer's name (a-build-node-with-a-very-long-name.cluster.example.org, 54 characters) is part of the path of piko's socket, and leaves no room for it even in /run/user/1000/e1a2b3c4d (105 characters, 103 at most)."
	if e.Error() != want {
		t.Errorf("%q", e.Error())
	}
	// A link folder longer than the name: the folder is said, as before.
	e = &EndpointPathError{N: 92, Max: 27, Link: "/" + strings.Repeat("x", 80), Host: "box"}
	if !strings.HasPrefix(e.Error(), "piko could not start: this Studio's folder has too long a path (92 characters, 27 at most)") {
		t.Errorf("%q", e.Error())
	}
}
