package userlibs

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/nearname"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
)

// A folder that does not exist yet (docs/LIBRARIES.md, Folders made for a
// library): the check says in one line that it is made when the person
// confirms, how, and as whom. Where their account cannot write in the
// folder above it and it has passwordless sudo there, the Studio makes it
// with sudo, owned by them and closed to other accounts; under sudo it runs
// only mkdir -p of the missing parts and chown and chmod 700 of the folder,
// and every check after runs as them. Where the first missing part is one
// or two letters off a folder at that level, that folder is offered.

// nearFn defines near, which says, as the person, what is at the nearest
// folder there is above $1, a path that does not exist: near_base, that
// folder as written; near_first, the first missing part; near_dangling=1
// where it is a link to nothing; near_writable=1; near_sudo=1 where the
// account cannot write there and sudo -n works, no other account could
// change it or a folder above it, and it is a folder; and near_dir, the
// folders in it (at most 3000), one a line. It needs transfers.LooseSh.
const nearFn = `near() {
  local p=$1 b r x
  b=$p
  while [ ! -e "$b" ] && [ ! -L "$b" ]; do b=${b%/*}; [ -n "$b" ] || b=/; done
  printf 'near_base=%s\n' "$b"
  x=${p#"$b"}; x=${x#/}; printf 'near_first=%s\n' "${x%%/*}"
  if [ -L "$b" ] && [ ! -e "$b" ]; then echo near_dangling=1; return 0; fi
  [ -d "$b" ] || return 0
  if [ -w "$b" ]; then echo near_writable=1
  elif r=$(cd -P -- "$b" 2>/dev/null && pwd -P); then
    x=$r
    while :; do
      [ -z "$(loose "$x")" ] || break
      if [ "$x" = / ]; then
        if [ "${NEAR_NOSUDO:-}" != 1 ] && command -v sudo >/dev/null 2>&1; then
          if sudo -n true </dev/null >/dev/null 2>&1; then echo near_sudo=1; else echo near_nosudo=1; fi
        fi
        break
      fi
      x=${x%/*}; [ -n "$x" ] || x=/
    done
  fi
  find "$b/" -mindepth 1 -maxdepth 1 \( -type d -o -type l \) 2>/dev/null | head -n 3000 | while IFS= read -r x; do printf 'near_dir=%s\n' "${x##*/}"; done
  return 0
}
`

// noSudo is when sudo was last found to ask for a password, by system and
// key: a failed sudo is logged there, and may be mailed to its
// administrators, so it is not asked again for noSudoFor.
var (
	noSudoMu sync.Mutex
	noSudo   = map[string]time.Time{}
)

const noSudoFor = 15 * time.Minute

func noSudoKey(h probeHost) string { return h.Site + "|" + remote.KeyID(h.Key) }

// sudoAsks is a script with sudo not asked where it asked for a password
// a short while ago.
func sudoAsks(h probeHost, script string) string {
	noSudoMu.Lock()
	defer noSudoMu.Unlock()
	if at, ok := noSudo[noSudoKey(h)]; ok && time.Since(at) < noSudoFor {
		return "NEAR_NOSUDO=1\n" + script
	}
	return script
}

// sawSudo keeps what near said of sudo on h.
func sawSudo(h probeHost, out string) {
	noSudoMu.Lock()
	defer noSudoMu.Unlock()
	switch kv := keyValues(out); {
	case kv["near_nosudo"] == "1":
		noSudo[noSudoKey(h)] = time.Now()
	case kv["near_sudo"] == "1":
		delete(noSudo, noSudoKey(h))
	}
}

// folderNearSh is near alone, for $1.
const folderNearSh = transfers.LooseSh + nearFn + `near "$1"; exit 0`

// sudoMakeSh makes $1, a folder that does not exist, with sudo, as near
// found it could be: mkdir -p of the missing parts, then chown to the
// person and chmod 700 of the folder, and nothing else under sudo. It says
// made, or why not: exists, dangling, loose (another account could change
// a folder above it), nosudo, failed.
const sudoMakeSh = transfers.LooseSh + `p=$1
case "$p" in /*) ;; *) echo failed; exit 0;; esac
if [ -e "$p" ] || [ -L "$p" ]; then echo exists; exit 0; fi
b=$p
while [ ! -e "$b" ] && [ ! -L "$b" ]; do b=${b%/*}; [ -n "$b" ] || b=/; done
if [ -L "$b" ] && [ ! -e "$b" ]; then echo dangling; exit 0; fi
r=$(cd -P -- "$b" 2>/dev/null && pwd -P) || { echo failed; exit 0; }
x=$r
while :; do
  [ -z "$(loose "$x")" ] || { echo loose; exit 0; }
  [ "$x" = / ] && break
  x=${x%/*}; [ -n "$x" ] || x=/
done
sudo -n true </dev/null >/dev/null 2>&1 || { echo nosudo; exit 0; }
sudo -n mkdir -p -- "$p" </dev/null || { echo failed; exit 0; }
if [ ! -d "$p" ] || [ -L "$p" ]; then echo failed; exit 0; fi
sudo -n chown -- "$(id -u):$(id -g)" "$p" </dev/null && sudo -n chmod 700 -- "$p" </dev/null || { echo failed; exit 0; }
echo made
exit 0`

// folderNear is what near says of a missing folder.
type folderNear struct {
	// Base is the nearest folder there is above it, as written.
	Base string
	// Writable: the account can make it. Sudo: it cannot, and sudo can.
	Writable, Sudo, Dangling bool
	// Meant is the path with its first missing part changed to a folder
	// there whose name is one or two letters off; "" for none.
	Meant string
}

// readNear reads near's lines for the path p.
func readNear(p, out string) folderNear {
	kv := keyValues(out)
	n := folderNear{Base: kv["near_base"], Writable: kv["near_writable"] == "1", Sudo: kv["near_sudo"] == "1", Dangling: kv["near_dangling"] == "1"}
	var dirs []string
	for _, line := range strings.Split(out, "\n") {
		if d, ok := strings.CutPrefix(line, "near_dir="); ok {
			dirs = append(dirs, d)
		}
	}
	if first := kv["near_first"]; first != "" && n.Base != "" {
		if name := nearname.Near(first, dirs); name != "" {
			n.Meant = nearname.Suggest(p, n.Base, first, name)
		}
	}
	return n
}

// nearOf runs near for p, a missing folder on h, over run; nil where it
// could not.
func nearOf(h probeHost, run runFn, p string) *folderNear {
	r := run([]string{"bash", "-c", sudoAsks(h, folderNearSh), "_", p}, 0)
	if r.Stdout == "" {
		return nil
	}
	sawSudo(h, r.Stdout)
	n := readNear(p, r.Stdout)
	return &n
}

// madeLine is the line for a folder that does not exist yet and is made
// when the person confirms: by their account, or with sudo where it cannot
// write in the folder above. account names them.
func madeLine(target, at, account string, sudo bool) string {
	if account == "" {
		account = "you"
	}
	if sudo {
		return fmt.Sprintf("%s does not exist yet, and your account cannot write in %s. When you confirm, the Studio makes it with sudo, owned by %s and closed to other accounts.", target, at, account)
	}
	return target + " does not exist yet. It is made, closed to other accounts, when you confirm."
}

// cannotMakeLine is the line for a folder that does not exist and cannot be
// made: the account cannot write in the folder above, and has no sudo there.
func cannotMakeLine(target, at string, n *folderNear) string {
	if n != nil && n.Dangling {
		return fmt.Sprintf("%s does not exist, and it cannot be made: %s is a link to a folder that is not there.", target, at)
	}
	return fmt.Sprintf("%s does not exist, and your account cannot make it: it cannot write in %s.", target, at)
}

// meantLine is "Did you mean ...?" for n, or "".
func meantLine(n *folderNear) string {
	if n == nil || n.Meant == "" {
		return ""
	}
	return " Did you mean " + n.Meant + "?"
}

// choice is a folder offered in place of the one typed, as one click:
// field is which (source or index).
type choice struct{ Field, Path string }

func strsJSON(ss []string) []any {
	out := []any{}
	for _, s := range ss {
		out = append(out, s)
	}
	return out
}

func choicesJSON(cs []choice) []any {
	out := []any{}
	for _, c := range cs {
		out = append(out, jsonv.NewObject("field", c.Field, "path", c.Path))
	}
	return out
}

// sudoMake makes each folder in paths with sudo, as the person confirmed.
func (m *Module) sudoMake(ctx context.Context, h probeHost, paths []string) error {
	for _, p := range paths {
		r, err := m.Pool.Run(ctx, h.Site, h.Key, []string{"bash", "-c", sudoMakeSh, "_", p}, 60*time.Second)
		if err != nil {
			return apierr.New(502, "%s could not be made on %s: %s", p, h.Name, err.Error())
		}
		if lastLine(r.Stdout) == "nosudo" {
			sawSudo(h, "near_nosudo=1")
		}
		if err := sudoSaid(p, h.Name, lastLine(r.Stdout), r.Stderr); err != nil {
			return err
		}
	}
	return nil
}

// sudoSaid is what sudoMakeSh said of p on name, as an error; nil where it
// was made.
func sudoSaid(p, name, out, stderr string) error {
	switch out {
	case "made", "exists":
		return nil
	case "loose":
		return apierr.New(409, "%s was not made: another account could change a folder above it, so the Studio does not use sudo there.", p)
	case "nosudo":
		return apierr.New(409, "%s was not made: sudo asks your account for a password on %s now, and the Studio uses it only where it does not.", p, name)
	case "dangling":
		return apierr.New(409, "%s was not made: a folder above it is a link to a folder that is not there.", p)
	}
	return apierr.New(502, "%s could not be made with sudo on %s.%s", p, name, strings.TrimRight(" "+strings.TrimSpace(stderr), " "))
}

// FolderNear is what is near a folder that does not exist on this computer,
// for the build of a folder here (libapi); nil on Windows, which has no
// sudo, or where it could not be read.
type FolderNear = folderNear

// NearHere is near for p on this computer, as the account the Studio runs as.
func NearHere(ctx context.Context, p string) *FolderNear {
	if runtime.GOOS == "windows" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "bash", "-c", folderNearSh, "_", p).Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	n := readNear(p, string(out))
	return &n
}

// SudoMakeHere makes p on this computer with sudo, as sudoMakeSh does.
func SudoMakeHere(ctx context.Context, p string) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-c", sudoMakeSh, "_", p)
	var errb strings.Builder
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return apierr.New(502, "%s could not be made: %s", p, err.Error())
	}
	return sudoSaid(p, "this computer", lastLine(string(out)), errb.String())
}

// MadeLine, CannotMakeLine and MeantLine are the lines of the check for a
// folder that does not exist (madeLine, cannotMakeLine, meantLine).
func MadeLine(target, at, account string, sudo bool) string {
	return madeLine(target, at, account, sudo)
}
func CannotMakeLine(target, at string, n *FolderNear) string { return cannotMakeLine(target, at, n) }
func MeantLine(n *FolderNear) string                         { return meantLine(n) }
