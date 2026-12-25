package platform

import (
	"os"
	"path/filepath"
	"testing"
)

// piko's install is on by default on a Studio of one person run as their
// own account, and each thing that says otherwise turns it off, with its
// reason.
func TestPikoOffSaysWhere(t *testing.T) {
	person := func() account {
		return account{goos: "linux", euid: 1000, uidMin: 1000, home: "/home/ada",
			homeDir: func(string) (int, bool) { return 1000, true }, exists: func(string) bool { return false }}
	}
	cases := []struct {
		name string
		env  map[string]string
		auth bool
		acct func(*account)
		want string
	}{
		{name: "a person's own Studio", want: ""},
		{name: "STUDIO_PIKO_SETUP=on, as before", env: map[string]string{"STUDIO_PIKO_SETUP": "on"}, want: ""},
		{name: "STUDIO_PIKO_SETUP=off", env: map[string]string{"STUDIO_PIKO_SETUP": "off"}, want: PikoOffAdministrator},
		{name: "STUDIO_PIKO_OFFER=off", env: map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_OFFER": "off"}, want: PikoOffAdministrator},
		{name: "people sign in", auth: true, want: PikoOffSignIn},
		{name: "root", acct: func(a *account) {
			a.euid = 0
			a.home = "/root"
			a.homeDir = func(string) (int, bool) { return 0, true }
		}, want: PikoOffRoot},
		{name: "root of a user namespace, a person outside it", acct: func(a *account) {
			a.euid, a.uidMap = 0, "         0       1000          1\n"
			a.homeDir = func(string) (int, bool) { return 0, true }
		}, want: ""},
		{name: "root of a user namespace, root outside it", acct: func(a *account) {
			a.euid, a.uidMap = 0, "         0          0 4294967295\n"
			a.homeDir = func(string) (int, bool) { return 0, true }
		}, want: PikoOffRoot},
		{name: "a system account", acct: func(a *account) { a.euid = 998; a.homeDir = func(string) (int, bool) { return 998, true } }, want: PikoOffSystem},
		{name: "a person, UID_MIN 500", acct: func(a *account) {
			a.euid, a.uidMin = 600, 500
			a.homeDir = func(string) (int, bool) { return 600, true }
		}, want: ""},
		{name: "a macOS person", acct: func(a *account) {
			a.goos, a.euid, a.uidMin = "darwin", 501, 500
			a.homeDir = func(string) (int, bool) { return 501, true }
		}, want: ""},
		{name: "no home", acct: func(a *account) { a.home = "" }, want: PikoOffHome},
		{name: "home /", acct: func(a *account) { a.home = "/" }, want: PikoOffHome},
		{name: "home not a folder", acct: func(a *account) { a.home = "/nonexistent"; a.homeDir = func(string) (int, bool) { return 0, false } }, want: PikoOffHome},
		{name: "home another account's", acct: func(a *account) { a.homeDir = func(string) (int, bool) { return 0, true } }, want: PikoOffHome},
		{name: "Docker", acct: func(a *account) { a.exists = func(p string) bool { return p == "/.dockerenv" } }, want: PikoOffContainer},
		{name: "Podman", acct: func(a *account) { a.exists = func(p string) bool { return p == "/run/.containerenv" } }, want: PikoOffContainer},
		{name: "Apptainer, as the person", acct: func(a *account) { a.exists = func(p string) bool { return p == "/.singularity.d" } }, want: ""},
		{name: "Windows: no account read", acct: func(a *account) { a.goos, a.euid, a.home = "windows", -1, "" }, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := person()
			if c.acct != nil {
				c.acct(&a)
			}
			saved := accountOff
			accountOff = func() string { return a.off() }
			defer func() { accountOff = saved }()
			if got := PikoOff(func(k string) string { return c.env[k] }, c.auth); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// The account read from this computer: the person running the tests, whose
// home is theirs.
func TestPikoOffReadsThisAccount(t *testing.T) {
	a := readAccount()
	if a.goos == "windows" {
		t.Skip("no account is read on Windows")
	}
	home := t.TempDir()
	if owner, ok := a.homeDir(home); !ok || owner != os.Geteuid() {
		t.Errorf("a folder of ours: %d %v", owner, ok)
	}
	f := filepath.Join(home, "file")
	os.WriteFile(f, nil, 0o600)
	if _, ok := a.homeDir(f); ok {
		t.Error("a file taken for a home folder")
	}
	defs := filepath.Join(home, "login.defs")
	os.WriteFile(defs, []byte("# UID_MIN 7\nUID_MIN\t\t 500\nUID_MAX 60000\n"), 0o600)
	fh, _ := os.Open(defs)
	defer fh.Close()
	if n := uidMinOf(fh, 1000); n != 500 {
		t.Errorf("UID_MIN %d", n)
	}
}
