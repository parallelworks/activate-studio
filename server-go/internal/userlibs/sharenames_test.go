//go:build !windows

package userlibs

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// fakeDirectory is a bin folder whose id and getent answer as a cluster
// would; getent exits 2 where passwd or group is "" (enumeration refused
// as some NSS setups do), and is missing where both are "missing".
func fakeDirectory(t *testing.T, me, groups, passwd, group string) string {
	t.Helper()
	bin := t.TempDir()
	// Only what the script needs, so the host's own getent is not found.
	for _, tool := range []string{"sh", "awk", "cat", "dirname"} {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("no %s", tool)
		}
		os.Symlink(p, filepath.Join(bin, tool))
	}
	write := func(name, body string) {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755)
	}
	write("id", `case "$1" in -un) echo `+me+`;; -Gn) echo `+groups+`;; *) echo 1;; esac`+"\n")
	if passwd != "missing" {
		os.WriteFile(filepath.Join(bin, "passwd.txt"), []byte(passwd), 0o644)
		os.WriteFile(filepath.Join(bin, "group.txt"), []byte(group), 0o644)
		write("getent", `f="$(dirname "$0")/$1.txt"; [ -s "$f" ] || exit 2; cat "$f"`+"\n")
	}
	return bin
}

const passwdFile = `root:x:0:0:root:/root:/bin/bash
daemon:x:1:1:daemon:/usr/sbin:/usr/sbin/nologin
nobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin
ada:x:1001:1001:Ada Example,,,:/home/ada:/bin/tcsh
bob:x:1002:1002:Bob Example:/home/bob:/bin/csh
svc:x:1500:1500:a service:/home/svc:/usr/sbin/nologin
nohome:x:1600:1600::/:/bin/bash
cy:x:1003:1003::/home/cy:/bin/bash
bad name:x:1700:1700::/home/x:/bin/bash
`

const groupFile = `root:x:0:
sudo:x:27:ada
docker:x:999:ada
ada:x:1001:
bob:x:1002:
team:x:2000:ada,bob
lab:x:2001:bob
nogroup:x:65534:
`

func runNames(t *testing.T, bin string) *shareNames {
	t.Helper()
	cmd := exec.Command(filepath.Join(bin, "sh"), "-c", shareNamesScript)
	cmd.Env = []string{"PATH=" + bin}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("script: %v", err)
	}
	return parseShareNames(string(out))
}

func userNames(n *shareNames) string {
	var out []string
	for _, u := range n.Users {
		out = append(out, u.Name+"="+u.Full)
	}
	return strings.Join(out, " ")
}

func groupNames(n *shareNames) string {
	var out []string
	for _, g := range n.Groups {
		s := g.Name
		if g.Mine {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// A cluster's people are its accounts from UID_MIN with a home and a login
// shell, without the person sharing; its groups are the person's own from
// GID_MIN, since a folder is shared only with a group its owner is in.
func TestShareNamesAreTheClustersPeopleAndGroups(t *testing.T) {
	n := runNames(t, fakeDirectory(t, "ada", "ada sudo docker team", passwdFile, groupFile))
	if got := userNames(n); got != "bob=Bob Example cy=" {
		t.Errorf("people: %q", got)
	}
	if got := groupNames(n); got != "ada* team*" {
		t.Errorf("groups: %q", got)
	}
	if n.Partial || n.Why != "" {
		t.Errorf("partial: %v %q", n.Partial, n.Why)
	}
}

// Where the cluster lists only its local accounts (SSSD or LDAP with
// enumerate off), the person's own account is not among them: the list is
// marked partial, and a typed name still goes.
func TestShareNamesWhereTheDirectoryIsNotEnumerated(t *testing.T) {
	local := "root:x:0:0:root:/root:/bin/bash\nlocaladmin:x:1000:1000::/home/localadmin:/bin/bash\n"
	n := runNames(t, fakeDirectory(t, "dana", "dana lab", local, "root:x:0:\nlocaladmin:x:1000:\n"))
	if !n.Partial || !strings.Contains(n.Why, "type a name") {
		t.Errorf("partial: %v %q", n.Partial, n.Why)
	}
	if got := userNames(n); got != "localadmin=" {
		t.Errorf("people: %q", got)
	}
	// getent refuses to list at all, or is not there.
	for _, bin := range []string{fakeDirectory(t, "dana", "dana", "", ""), fakeDirectory(t, "dana", "dana", "missing", "")} {
		n := runNames(t, bin)
		if !n.Partial || len(n.Users) != 0 || len(n.Groups) != 0 || !strings.Contains(n.Why, "did not list") {
			t.Errorf("no listing: %+v", n)
		}
	}
}

// The script runs as any login shell reads it, through the shared helper
// for a command line (remote.Sh): csh and tcsh included.
func TestShareNamesThroughEachLoginShell(t *testing.T) {
	bin := fakeDirectory(t, "ada", "ada team", passwdFile, groupFile)
	testshells.Each(t, func(t *testing.T, name, path string) {
		cmd := exec.Command(path, "-c", remote.Sh(shareNamesScript))
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		n := parseShareNames(string(out))
		if got := userNames(n); got != "bob=Bob Example cy=" || groupNames(n) != "ada* team*" {
			t.Errorf("%s: %q %q", name, got, groupNames(n))
		}
	})
}

// Each cluster's names come from that cluster, as the person, and are kept
// for it alone: another cluster's are never given.
func TestShareNamesComeFromTheShareCluster(t *testing.T) {
	h := newSharedHarness(t)
	h.user = &auth.User{ID: "bob", Username: "bob"}
	h.homes["cluster-b"] = filepath.Join(h.dir, "cluster-b")
	os.MkdirAll(h.homes["cluster-b"], 0o755)
	cluster := func(site, me, groups, passwd, group string) {
		dir := filepath.Join(h.dir, "dir-"+site)
		exe(t, filepath.Join(dir, "id"), "#!/bin/sh\ncase \"$*\" in -u) echo 2001;; -un) echo "+me+";; -Gn) echo '"+groups+"';; esac\n")
		os.WriteFile(filepath.Join(dir, "passwd.txt"), []byte(passwd), 0o644)
		os.WriteFile(filepath.Join(dir, "group.txt"), []byte(group), 0o644)
		exe(t, filepath.Join(dir, "getent"), "#!/bin/sh\ncat \"$(dirname \"$0\")/$1.txt\"\n")
		h.path[site] = dir
	}
	cluster("cluster-a", "bob", "bob team", "bob:x:1002:1002::/home/bob:/bin/bash\nada:x:1001:1001:Ada:/home/ada:/bin/bash\n", "bob:x:1002:\nteam:x:2000:\n")
	cluster("cluster-b", "bob", "bob", "bob:x:1002:1002::/home/bob:/bin/bash\nzed:x:1009:1009::/home/zed:/bin/bash\n", "bob:x:1002:\nfar:x:3000:\n")

	got := func(q string) (string, string, int) {
		a := h.do(http.MethodGet, "/api/user-libraries/share-names?"+q, nil)
		var us, gs []string
		users, _ := a.Body["users"].([]any)
		groups, _ := a.Body["groups"].([]any)
		for _, u := range users {
			us = append(us, u.(map[string]any)["name"].(string))
		}
		for _, g := range groups {
			gs = append(gs, g.(map[string]any)["name"].(string))
		}
		return strings.Join(us, " "), strings.Join(gs, " "), a.Status
	}
	if u, g, c := got("cluster=cluster-a"); c != 200 || u != "ada" || g != "bob team" {
		t.Fatalf("cluster-a: %d %q %q", c, u, g)
	}
	if u, g, c := got("cluster=cluster-b"); c != 200 || u != "zed" || g != "bob" {
		t.Fatalf("cluster-b: %d %q %q", c, u, g)
	}
	// Kept briefly: a change on cluster-a shows after the cache, and
	// cluster-b's stay its own.
	os.WriteFile(filepath.Join(h.dir, "dir-cluster-a", "passwd.txt"), []byte("bob:x:1002:1002::/home/bob:/bin/bash\n"), 0o644)
	if u, _, _ := got("cluster=cluster-a"); u != "ada" {
		t.Errorf("cluster-a again: %q", u)
	}
	if u, _, _ := got("cluster=cluster-b"); u != "zed" {
		t.Errorf("cluster-b again: %q", u)
	}
	// Not one of the person's clusters by its form, nor signed out.
	if _, _, c := got("cluster=" + url.QueryEscape("x;y")); c != 400 {
		t.Errorf("a bad name: %d", c)
	}
	h.user = nil
	if a := h.do(http.MethodGet, "/api/user-libraries/share-names?cluster=cluster-a", nil); a.Status != 401 {
		t.Errorf("signed out: %d", a.Status)
	}
}
