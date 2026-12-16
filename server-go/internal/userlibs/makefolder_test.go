package userlibs

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSudo puts a sudo on the PATH of the host name that logs what it is
// asked and, once allowed, runs it as the account itself: mkdir with the
// folder given to allow writable for that moment, as root could write
// there. A host's session keeps its PATH, so this comes before the first
// request; allow changes what it does after.
type sudoFake struct {
	log, mode string
	t         *testing.T
}

func fakeSudo(t *testing.T, h *harness, name string) *sudoFake {
	t.Helper()
	dir := t.TempDir()
	f := &sudoFake{log: filepath.Join(dir, "sudo.log"), mode: filepath.Join(dir, "mode"), t: t}
	exe(t, filepath.Join(dir, "sudo"), fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$*" >> %q
u=$(cat %q 2>/dev/null)
[ -n "$u" ] || { echo 'sudo: a password is required' >&2; exit 1; }
[ "$1" = -n ] && shift
if [ "$1" = mkdir ]; then chmod u+w "$u"; "$@"; s=$?; chmod u-w "$u"; exit $s; fi
exec "$@"
`, f.log, f.mode))
	h.path[name] = dir
	noSudoMu.Lock()
	clear(noSudo)
	noSudoMu.Unlock()
	return f
}

// allow lets sudo run, unlocking the folder unlock for mkdir; "" denies it.
func (f *sudoFake) allow(unlock string) {
	if err := os.WriteFile(f.mode, []byte(unlock), 0o600); err != nil {
		f.t.Fatal(err)
	}
	os.Remove(f.log)
}

// ran is what sudo was asked, a line a call.
func (f *sudoFake) ran() []string {
	b, _ := os.ReadFile(f.log)
	if len(b) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func TestNearReadsWhatIsThere(t *testing.T) {
	out := "near_base=/\nnear_first=sharde\nnear_dir=bin\nnear_dir=shared\nnear_dir=home\nnear_sudo=1\n"
	n := readNear("/sharde/ann/studio", out)
	eq(t, []any{n.Base, n.Sudo, n.Writable, n.Meant}, []any{"/", true, false, "/shared/ann/studio"}, "near")
	eq(t, meantLine(&n), " Did you mean /shared/ann/studio?", "meant")
	eq(t, cannotMakeLine("/sharde/ann/studio", "/", &n), "/sharde/ann/studio does not exist, and your account cannot make it: it cannot write in /.", "refused")
	eq(t, madeLine("/data/ann", "/data", "ann", true), "/data/ann does not exist yet, and your account cannot write in /data. When you confirm, the Studio makes it with sudo, owned by ann and closed to other accounts.", "sudo")
}

// A folder the account cannot make is made with sudo where it has it, after
// the person confirms, with mkdir -p, chown and chmod 700 alone; it is
// theirs, and checked as them after.
func TestAFolderIsMadeWithSudo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	h, homes := buildHarness(t)
	t.Setenv("STUDIO_HOME_CLUSTER", "cluster-a")
	h.m.GufiBin = fakeBundle(t, gufiBinDir())
	home := homes["cluster-a"]
	locked := filepath.Join(home, "locked")
	os.MkdirAll(locked, 0o755)
	os.Chmod(locked, 0o555)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	sudo := fakeSudo(t, h, "cluster-a")
	sudo.allow(locked)

	r := h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/locked/team/studio"})
	if r.Body["ok"] != true {
		t.Fatalf("%v", r.Body)
	}
	target := locked + "/team/studio"
	match(t, stepDetail(r, "folder"), `^`+target+` does not exist yet, and your account cannot write in .*/locked\. When you confirm, the Studio makes it with sudo, owned by \S+ and closed to other accounts\.$`, "line")
	eq(t, r.Body["create"], []any{target}, "create")
	eq(t, r.Body["sudo"], []any{target}, "sudo")
	for _, c := range sudo.ran() {
		eq(t, c, "-n true", "the check only asks")
	}
	if _, err := os.Stat(filepath.Join(locked, "team")); err == nil {
		t.Fatal("a check makes nothing")
	}

	refused := h.post("/api/user-libraries/space", map[string]any{"sourceRoot": "~/locked/team/studio", "depth": "names"})
	eq(t, refused.Status, 409, "confirm first")
	b := h.post("/api/user-libraries/space", map[string]any{"sourceRoot": "~/locked/team/studio", "create": true, "depth": "names"})
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, fi.Mode().Perm(), os.FileMode(0o700), "closed to others")
	owner, _ := exec.Command("stat", "-c", "%u", target).Output()
	eq(t, strings.TrimSpace(string(owner)), fmt.Sprint(os.Getuid()), "theirs")
	var ran []string
	for _, line := range sudo.ran() {
		if line != "-n true" {
			ran = append(ran, line)
		}
	}
	eq(t, ran, []string{"-n mkdir -p -- " + target, fmt.Sprintf("-n chown -- %d:%d %s", os.Getuid(), os.Getgid(), target), "-n chmod 700 -- " + target}, "only these under sudo")
	if got := h.waitFor(b.Body["id"].(string)); got["state"] != "ready" {
		t.Fatalf("%v", got)
	}
}

// No sudo where another account could change a folder above, or where sudo
// asks for a password: the refusal says why plainly, and a folder one or
// two letters off is offered.
func TestNoSudoAndDidYouMean(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	h, homes := buildHarness(t)
	t.Setenv("STUDIO_HOME_CLUSTER", "cluster-a")
	h.m.GufiBin = fakeBundle(t, gufiBinDir())
	home := homes["cluster-a"]
	open := filepath.Join(home, "open")
	os.MkdirAll(open, 0o755)
	os.Chmod(open, 0o557) // every account may write, its owner not
	t.Cleanup(func() { os.Chmod(open, 0o755) })
	sudo := fakeSudo(t, h, "cluster-a")
	sudo.allow(open)
	r := h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/open/x"})
	match(t, firstFailed(r), `open/x does not exist, and your account cannot make it: it cannot write in .*/open\.$`, "loose")
	eq(t, sudo.ran(), []string(nil), "not asked where another account could change it")

	os.MkdirAll(filepath.Join(home, "studio"), 0o700)
	r = h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/stuido/papers"})
	match(t, stepDetail(r, "folder"), `stuido/papers does not exist yet\. It is made, closed to other accounts, when you confirm\. Did you mean `+home+`/studio/papers\?$`, "meant")
	eq(t, r.Body["choices"], []any{map[string]any{"field": "source", "path": home + "/studio/papers"}}, "choices")

	sudo.allow("")
	locked := filepath.Join(home, "locked")
	os.MkdirAll(filepath.Join(locked, "papers"), 0o755)
	os.Chmod(locked, 0o555)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	r = h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/locked/paprs"})
	match(t, firstFailed(r), `locked/paprs does not exist, and your account cannot make it: it cannot write in .*/locked\. Did you mean `+locked+`/papers\?$`, "no sudo")
	eq(t, r.Body["choices"], []any{map[string]any{"field": "source", "path": locked + "/papers"}}, "offered with the refusal")
	eq(t, r.Body["create"], []any{}, "nothing to make")
	eq(t, sudo.ran(), []string{"-n true"}, "asked once")
	// A sudo that asked for a password is not asked again for a while: a
	// failed one is logged there.
	r = h.post("/api/user-libraries/space/test", map[string]any{"sourceRoot": "~/locked/other"})
	match(t, firstFailed(r), `cannot make it`, "again")
	eq(t, sudo.ran(), []string{"-n true"}, "not asked again")
}

// The index folder of a build on a remote system: made with sudo as the
// source folder is.
func TestAnIndexFolderIsMadeWithSudo(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes everywhere")
	}
	h, homes := buildHarness(t)
	box := homes["me@linux-box"]
	locked := filepath.Join(box, "scratch")
	os.MkdirAll(locked, 0o755)
	os.Chmod(locked, 0o555)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	sudo := fakeSudo(t, h, "me@linux-box")
	sudo.allow(locked)
	body := map[string]any{"destination": "me@linux-box:2222", "sourceRoot": "~/project", "indexRoot": "~/scratch/idx", "gufiBin": gufiBinDir()}
	r := h.post("/api/user-libraries/ssh/build/test", body)
	if r.Body["ok"] != true {
		t.Fatalf("%v", r.Body)
	}
	match(t, stepDetail(r, "index"), `scratch/idx does not exist yet, and your account cannot write in .*/scratch\. When you confirm, the Studio makes it with sudo`, "index line")
	eq(t, r.Body["sudo"], []any{locked + "/idx"}, "sudo")
	body["create"] = true
	body["depth"] = "names"
	b := h.post("/api/user-libraries/ssh/build", body)
	if b.Status != 200 {
		t.Fatalf("%v", b.Body)
	}
	if fi, err := os.Stat(locked + "/idx"); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("made: %v %v", err, fi)
	}
	if !strings.Contains(strings.Join(sudo.ran(), "|"), "-n mkdir -p -- "+locked+"/idx") {
		t.Fatalf("sudo log: %v", sudo.ran())
	}
	if got := h.waitFor(b.Body["id"].(string)); got["state"] != "ready" {
		t.Fatalf("%v", got)
	}
}

// Near and the sudo maker as they run on this computer, for the build of a
// folder here.
func TestNearHere(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "shared"), 0o755)
	n := NearHere(context.Background(), filepath.Join(d, "sharde", "x"))
	if n == nil || !n.Writable || n.Meant != filepath.Join(d, "shared", "x") {
		t.Fatalf("%+v", n)
	}
}
