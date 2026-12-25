package platform

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// Why piko's install from the Studio is off here (PikoOff).
const (
	PikoOffAdministrator = "an administrator turned it off (STUDIO_PIKO_SETUP=off or STUDIO_PIKO_OFFER=off)"
	PikoOffSignIn        = "people sign in to this Studio"
	PikoOffRoot          = "the Studio runs as the system's administrator (root)"
	PikoOffSystem        = "the Studio runs as a system account, not a person's"
	PikoOffHome          = "the Studio's account has no home folder of its own"
	PikoOffContainer     = "the Studio runs in a Docker or Podman container"
)

// PikoOff is why piko's install from the Studio, and the endpoint daemon
// that comes with it, are off here, or "" where they are on. It is the one
// place that decides both. They are on by default on a Studio of one person
// that runs as their own account, on their own computer or their own
// workspace, and off:
//
//   - where an administrator turned them off: STUDIO_PIKO_SETUP=off or
//     STUDIO_PIKO_OFFER=off;
//   - on a Studio people sign in to;
//   - where the server is not a person's own account: it runs as root (a
//     user namespace's root that is a person outside it is that person), or
//     as a system account (a user id below the first person's, UID_MIN of
//     /etc/login.defs, 1000 by default; 500 on macOS), or its account has
//     no home folder of its own (none, not a folder, or not the account's),
//     or it runs in a Docker or Podman container, whose account and home
//     are the image's. An Apptainer container, as the ACTIVATE workflow
//     starts the Studio, runs as the person with their home, and counts as
//     theirs.
//
// On Windows only the first two apply.
func PikoOff(getenv func(string) string, authEnabled bool) string {
	if getenv("STUDIO_PIKO_SETUP") == "off" || getenv("STUDIO_PIKO_OFFER") == "off" {
		return PikoOffAdministrator
	}
	if authEnabled {
		return PikoOffSignIn
	}
	return accountOff()
}

// accountOff is the account check, read once: the account a server runs as
// does not change while it runs.
var accountOff = sync.OnceValue(func() string { return readAccount().off() })

// account is what PikoOff reads of the server's account and computer.
type account struct {
	goos string
	euid int
	// uidMap is /proc/self/uid_map, "" where there is none.
	uidMap string
	// uidMin is the first user id of a person.
	uidMin int
	home   string
	// homeDir: home is a folder, and the user id that owns it.
	homeDir func(string) (owner int, ok bool)
	exists  func(string) bool
}

func readAccount() account {
	a := account{goos: runtime.GOOS, euid: os.Geteuid(), uidMin: 1000, homeDir: homeOwner, exists: pathExists}
	a.home, _ = os.UserHomeDir()
	if b, err := os.ReadFile("/proc/self/uid_map"); err == nil {
		a.uidMap = string(b)
	}
	if a.goos == "darwin" {
		a.uidMin = 500
	} else if f, err := os.Open("/etc/login.defs"); err == nil {
		a.uidMin = uidMinOf(f, a.uidMin)
		f.Close()
	}
	return a
}

func (a account) off() string {
	if a.goos == "windows" {
		return ""
	}
	if a.exists("/.dockerenv") || a.exists("/run/.containerenv") {
		return PikoOffContainer
	}
	host := hostUID(a.euid, a.uidMap)
	if host == 0 {
		return PikoOffRoot
	}
	if host < a.uidMin {
		return PikoOffSystem
	}
	if a.home == "" || !strings.HasPrefix(a.home, "/") || a.home == "/" {
		return PikoOffHome
	}
	if owner, ok := a.homeDir(a.home); !ok || owner != a.euid {
		return PikoOffHome
	}
	return ""
}

// hostUID is the user id uid is outside the user namespace uid_map
// describes, or uid where there is none or it maps nowhere.
func hostUID(uid int, uidMap string) int {
	for _, line := range strings.Split(uidMap, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		in, e1 := strconv.Atoi(f[0])
		out, e2 := strconv.Atoi(f[1])
		n, e3 := strconv.Atoi(f[2])
		if e1 == nil && e2 == nil && e3 == nil && uid >= in && uid < in+n {
			return out + uid - in
		}
	}
	return uid
}

// uidMinOf is UID_MIN in a login.defs, or def.
func uidMinOf(f *os.File, def int) int {
	s := bufio.NewScanner(f)
	for s.Scan() {
		fl := strings.Fields(s.Text())
		if len(fl) >= 2 && fl[0] == "UID_MIN" {
			if n, err := strconv.Atoi(fl[1]); err == nil && n > 0 {
				return n
			}
		}
	}
	return def
}

func pathExists(p string) bool { _, err := os.Lstat(p); return err == nil }
