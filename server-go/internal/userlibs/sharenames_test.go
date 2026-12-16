//go:build !windows

package userlibs

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/testshells"
)

// fakeDirectory is a bin folder whose id and getent answer as a cluster
// would; getent exits 2 where passwd or group is "" (enumeration refused
// as some NSS setups do), and is missing where both are "missing". A group
// is looked up by name or number, the first in the file winning, in group
// and then in more, which holds what the cluster knows and does not list.
// groups are the person's, by number.
func fakeDirectory(t *testing.T, me, groups, passwd, group string, more ...string) string {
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
	fakeCluster(t, bin, me, groups, passwd, group, more...)
	return bin
}

func fakeCluster(t *testing.T, bin, me, groups, passwd, group string, more ...string) {
	t.Helper()
	exe(t, filepath.Join(bin, "id"), "#!/bin/sh\ncase \"$*\" in -u) echo 2001;; -un) echo "+me+";; -G) echo '"+groups+"';; *) echo 1;; esac\n")
	if passwd == "missing" {
		return
	}
	os.WriteFile(filepath.Join(bin, "passwd.txt"), []byte(passwd), 0o644)
	os.WriteFile(filepath.Join(bin, "group.txt"), []byte(group), 0o644)
	os.WriteFile(filepath.Join(bin, "known.txt"), []byte(group+strings.Join(more, "")), 0o644)
	exe(t, filepath.Join(bin, "getent"), `#!/bin/sh
d=$(dirname "$0"); db=$1; shift; [ "$1" = -- ] && shift
if [ $# -gt 0 ]; then
  awk -F: -v k="$1" '(k ~ /^[0-9]+$/ ? $3==k : $1==k) {print; f=1; exit} END {exit f?0:2}' "$d/known.txt"; exit
fi
[ -s "$d/$db.txt" ] || exit 2
cat "$d/$db.txt"
`)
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

func runNames(t *testing.T, bin string, activate ...platform.Group) *shareNames {
	t.Helper()
	cmd := exec.Command(filepath.Join(bin, "sh"), append([]string{"-c", shareNamesScript, "_"}, askable(activate)...)...)
	cmd.Env = []string{"PATH=" + bin}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("script: %v", err)
	}
	return parseShareNames(string(out), "cluster-a", activate)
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
	n := runNames(t, fakeDirectory(t, "ada", "1001 27 999 2000", passwdFile, groupFile))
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
	n := runNames(t, fakeDirectory(t, "dana", "5001 5002", local, "root:x:0:\nlocaladmin:x:1000:\n", "dana:x:5001:\nlab:x:5002:\n"))
	if !n.Partial || !strings.Contains(n.Why, "type a name") {
		t.Errorf("partial: %v %q", n.Partial, n.Why)
	}
	if got := userNames(n); got != "localadmin=" {
		t.Errorf("people: %q", got)
	}
	// Their own groups are there all the same, each looked up.
	if got := groupNames(n); got != "dana* lab*" {
		t.Errorf("groups: %q", got)
	}
	// getent refuses to list at all, or is not there.
	for _, bin := range []string{fakeDirectory(t, "dana", "5001", "", ""), fakeDirectory(t, "dana", "5001", "missing", "")} {
		n := runNames(t, bin)
		if !n.Partial || len(n.Users) != 0 || len(n.Groups) != 0 || !strings.Contains(n.Why, "did not list") {
			t.Errorf("no listing: %+v", n)
		}
	}
}

// The script runs as any login shell reads it, through the shared helper
// for a command line (remote.Sh): csh and tcsh included.
func TestShareNamesThroughEachLoginShell(t *testing.T) {
	bin := fakeDirectory(t, "ada", "1001 2000", passwdFile, groupFile)
	testshells.Each(t, func(t *testing.T, name, path string) {
		cmd := exec.Command(path, "-c", remote.Sh(shareNamesScript))
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		n := parseShareNames(string(out), "cluster-a", nil)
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
		fakeCluster(t, dir, me, groups, passwd, group)
		h.path[site] = dir
	}
	cluster("cluster-a", "bob", "1002 2000", "bob:x:1002:1002::/home/bob:/bin/bash\nada:x:1001:1001:Ada:/home/ada:/bin/bash\n", "bob:x:1002:\nteam:x:2000:\n")
	cluster("cluster-b", "bob", "1002", "bob:x:1002:1002::/home/bob:/bin/bash\nzed:x:1009:1009::/home/zed:/bin/bash\n", "bob:x:1002:\nfar:x:3000:\n")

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

// Which of the person's ACTIVATE groups a share can name: those the
// cluster has under the same name and number, with the person in them. A
// name alone is never enough, and each of the rest says why.
func TestShareNamesTellTheActivateGroups(t *testing.T) {
	groups := groupFile + `research:x:10001:ada
taken:x:3000:ada
later:x:10004:bob
twice:x:4000:bob
twice:x:10006:ada
`
	g := func(name string, gid int) platform.Group {
		return platform.Group{Name: name, GID: gid, Description: "About " + name, Members: 4, Organization: "lab"}
	}
	n := runNames(t, fakeDirectory(t, "ada", "1001 2000 10001 3000 10006", passwdFile, groups),
		g("research", 10001), g("taken", 10002), g("away", 10003), g("later", 10004), g("10001", 10005), g("twice", 10006), g("team", 0))
	if got := groupNames(n); got != "ada* research* taken* team*" {
		t.Errorf("groups: %q", got)
	}
	for _, x := range n.Groups {
		if (x.Activate != nil) != (x.Name == "research") {
			t.Errorf("%s: %+v", x.Name, x.Activate)
		}
	}
	if a := n.Groups[1].Activate; a == nil || a.Description != "About research" || a.Members != 4 {
		t.Errorf("what the platform tells: %+v", a)
	}
	want := map[string]string{
		"10001": "would read the name 10001 as a number",
		"away":  "away is not a group on cluster-a",
		"later": "Your account on cluster-a is not in later there",
		"taken": "has a group named taken that is not this one",
		"team":  "has a group named team that is not this one",
		// Theirs by number, and the name gives another group.
		"twice": "has a group named twice that is not this one",
	}
	for _, x := range n.Absent {
		if want[x.Name] == "" || !strings.Contains(x.Why, want[x.Name]) || strings.Contains(x.Why, "\n") {
			t.Errorf("%s: %q", x.Name, x.Why)
		}
		delete(want, x.Name)
	}
	if len(want) != 0 {
		t.Errorf("not listed: %v", want)
	}
	// With nothing from the platform, the list is the cluster's own.
	n = runNames(t, fakeDirectory(t, "ada", "1001 2000 10001", passwdFile, groups))
	if got := groupNames(n); got != "ada* research* team*" || len(n.Absent) != 0 || n.Groups[1].Activate != nil {
		t.Errorf("without the platform: %q %+v", got, n.Absent)
	}
	// A cluster that answers for no group is not said to lack one.
	if n := runNames(t, fakeDirectory(t, "ada", "1001", "missing", ""), g("research", 10001)); len(n.Absent) != 0 {
		t.Errorf("no getent: %+v", n.Absent)
	}
}

// Names the platform gives never reach the cluster as an option, a second
// line or a command: those a system name cannot be are not asked about.
func TestShareNamesAskOnlyForNames(t *testing.T) {
	var groups []platform.Group
	for i, n := range []string{"-s", "--service=files", "a\nm:0:0:root", "a b", "$(id)", "`id`", "a;id", "", "10170", "ok"} {
		groups = append(groups, platform.Group{Name: n, GID: 10001 + i})
	}
	if got := strings.Join(askable(groups), "|"); got != "ok" {
		t.Fatalf("asked about %q", got)
	}
	n := runNames(t, fakeDirectory(t, "ada", "1001", passwdFile, groupFile), groups...)
	if got := groupNames(n); got != "ada*" {
		t.Errorf("groups: %q", got)
	}
}

// A share with a name that is a number would go to whoever has the number.
func TestAShareNamesNobodyByNumberOrOption(t *testing.T) {
	info := libraries.SpaceInfo{Account: "ada", ACL: true}
	for _, kind := range []string{"user", "group"} {
		for _, name := range []string{"0", "10170", "-R", "--all", "team\nroot", "team,o", "team:rwx", "a b", "", "$(id)"} {
			if _, err := shareRequest(jsonv.NewObject("kind", kind, "name", name, "access", "write"), info); err == nil {
				t.Errorf("%s %q was taken", kind, name)
			}
		}
		if a, err := shareRequest(jsonv.NewObject("kind", kind, "name", "team2", "access", "read"), info); err != nil || a.name != "team2" {
			t.Errorf("%s team2: %v", kind, err)
		}
	}
}

// Both scripts take the group's number from its name and look for that
// number among the person's groups: with two groups of one name, being in
// one does not share with the other. Taking a share back asks for neither.
func TestAShareWithAGroupTheOwnerIsNotIn(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "proj")
	os.MkdirAll(dir, 0o755)
	tool := filepath.Join(base, "tool")
	exe(t, tool, "#!/bin/sh\necho \"ran $*\"\n")
	bin := filepath.Join(base, "bin")
	fakeCluster(t, bin, "ada", "1001 10006", passwdFile, "twice:x:4000:bob\ntwice:x:10006:ada\nres:x:1001:\n")
	uid := strconv.Itoa(os.Getuid())
	exe(t, filepath.Join(bin, "setfacl"), "#!/bin/sh\necho \"setfacl $*\"\n")
	exe(t, filepath.Join(bin, "getfacl"), "#!/bin/sh\n")
	b, _ := os.ReadFile(filepath.Join(bin, "id"))
	os.WriteFile(filepath.Join(bin, "id"), []byte(strings.Replace(string(b), "echo 2001", "echo "+uid, 1)), 0o755)
	run := func(script string, args ...string) string {
		cmd := exec.Command("bash", append([]string{"-c", script, "_"}, args...)...)
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	for name, refused := range map[string]bool{"twice": true, "res": false} {
		sh := run(shareSh, "apply", dir, "group", name, "r", base, "", "")
		ht := run(shareToolSh, tool, "", "share", base, "proj", "group", name, "r", "")
		for what, out := range map[string]string{"the script": sh, "the helper": ht} {
			if got := strings.Contains(out, "You are not in the group "+name); got != refused {
				t.Errorf("%s, %s: %s", what, name, out)
			}
			if refused && (strings.Contains(out, "setfacl ") || strings.Contains(out, "ran ")) {
				t.Errorf("%s, %s: set anyway: %s", what, name, out)
			}
		}
	}
	if out := run(shareSh, "revoke", dir, "group", "twice", "r", base, "", ""); !strings.Contains(out, "revoked") {
		t.Errorf("revoke by someone no longer in the group: %s", out)
	}
	if out := run(shareToolSh, tool, "", "unshare", base, "proj", "group", "twice", "r", ""); !strings.Contains(out, "ran ") {
		t.Errorf("the helper's: %s", out)
	}
}
