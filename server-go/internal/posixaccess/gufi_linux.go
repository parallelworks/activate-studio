package posixaccess

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// GufiPrograms are the GUFI programs people run themselves on the index:
// gufi_query always, gufi_sqlite3 where the GUFI has it.
var GufiPrograms = []string{"gufi_query", "gufi_sqlite3"}

// RunnableByAll is why not every account on this system may run the GUFI
// programs in dir; "" where each can. Each must be readable and runnable by
// all, every library it loads readable by all, and each folder on the way
// to them, as named and with links followed, passable by all.
func RunnableByAll(dir string) string {
	for i, name := range GufiPrograms {
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) && i > 0 {
			continue
		}
		if why := forAll(p, permR|permX); why != "" {
			return why
		}
		libs, err := Loads(p)
		if err != nil {
			return err.Error()
		}
		for _, l := range libs {
			if why := forAll(l.Path, permR); why != "" {
				return why
			}
		}
	}
	return ""
}

// A Lib is a library a program loads: the name it asks for, and the file
// the system's loader finds for it.
type Lib struct{ Name, Path string }

// Loads is the libraries the program at p loads, as the system's loader
// finds them for it, its own loader first; none for a program linked
// statically. A library it cannot find is an error.
func Loads(p string) ([]Lib, error) {
	interp, err := interpOf(p)
	if err != nil {
		return nil, err
	}
	if interp == "" {
		return nil, nil
	}
	// The loader is run as the Studio's account, and the program names it:
	// neither may be one another account could change.
	for _, q := range []string{p, interp} {
		if why := othersMayChange(q); why != "" {
			return nil, fmt.Errorf("%s, so the Studio does not run it", why)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// The loader lists what it would load and runs nothing of the program;
	// with an empty environment, as it would for another account.
	cmd := exec.CommandContext(ctx, interp, "--list", p)
	cmd.Env = []string{}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		why := strings.TrimSpace(errb.String())
		if why == "" {
			why = err.Error()
		}
		return nil, fmt.Errorf("the libraries %s loads cannot be listed: %s", p, why)
	}
	libs := []Lib{{Name: filepath.Base(interp), Path: interp}}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		name, path, found := strings.Cut(line, " => ")
		if !found {
			continue // the loader itself and the kernel's vdso
		}
		if strings.HasPrefix(path, "not found") {
			return nil, fmt.Errorf("%s needs %s, which is not found", p, name)
		}
		if i := strings.LastIndex(path, " ("); i >= 0 {
			path = path[:i]
		}
		if path == "" || !filepath.IsAbs(path) {
			continue
		}
		libs = append(libs, Lib{Name: name, Path: path})
	}
	return libs, nil
}

// interpOf is the loader the program at p names, "" for one linked
// statically.
func interpOf(p string) (string, error) {
	f, err := elf.Open(p)
	if err != nil {
		return "", fmt.Errorf("%s is not a program this system runs", p)
	}
	defer f.Close()
	for _, ph := range f.Progs {
		if ph.Type == elf.PT_INTERP {
			b := make([]byte, ph.Filesz)
			if _, err := ph.ReadAt(b, 0); err == nil {
				return string(bytes.TrimRight(b, "\x00")), nil
			}
		}
	}
	return "", nil
}

// GufiChangeable is why the GUFI programs in dir, the folders on the way
// to them, or the loader each names, could be changed by an account other
// than the Studio's and root: "" where none could. The Studio runs the
// loader to list what a program loads, so the setting is not turned on
// with one another account could change. A program not there is passed
// by; RunnableByAll says so.
func GufiChangeable(dir string) string {
	for _, name := range GufiPrograms {
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if why := othersMayChange(p); why != "" {
			return why
		}
		// A program that names no loader, or is no program of this
		// system's kind, has no loader run for it.
		interp, err := interpOf(p)
		if err != nil || interp == "" {
			continue
		}
		if why := othersMayChange(interp); why != "" {
			return why
		}
	}
	return ""
}

// othersMayChange is why an account other than the Studio's and root could
// change the file at p, or put another in its place; "" where none could.
// The path is walked one part at a time as the kernel does, each link
// followed where it comes (a relative one from its own folder, and ".."
// taken after the links before it), up to maxLinks links. Every folder on
// the way, every link and the file itself must be the Studio's account's
// or root's, and written by no one else: neither by everyone, nor by
// another account or group its access list names. The Studio's own group
// and root's may write, as the Studio writes its own files for its group.
// A folder that is sticky keeps what is in it to who owns it, so others'
// writing there is let be.
func othersMayChange(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return fmt.Sprintf("%s cannot be read: %v", p, err)
	}
	if why := mayChange("/"); why != "" {
		return why
	}
	at, rest, links := "/", parts(abs), 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		if name == ".." {
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, name)
		if why := mayChange(next); why != "" {
			return why
		}
		st, err := os.Lstat(next)
		if err != nil {
			return fmt.Sprintf("who may change %s cannot be read: %v", next, err)
		}
		if st.Mode()&os.ModeSymlink == 0 {
			if len(rest) > 0 && !st.IsDir() {
				return fmt.Sprintf("%s is not a folder", next)
			}
			at = next
			continue
		}
		if links++; links > maxLinks {
			return fmt.Sprintf("%s passes through more than %d links", p, maxLinks)
		}
		to, err := os.Readlink(next)
		if err != nil {
			return fmt.Sprintf("who may change %s cannot be read: %v", next, err)
		}
		if filepath.IsAbs(to) {
			at = "/"
		}
		rest = append(parts(to), rest...)
	}
	return ""
}

// maxLinks is how many links a path may pass through, as the kernel's
// limit.
const maxLinks = 40

// parts is the names of p, without empty ones and ".".
func parts(p string) []string {
	var out []string
	for _, n := range strings.Split(p, "/") {
		if n != "" && n != "." {
			out = append(out, n)
		}
	}
	return out
}

// mayChange is why an account other than the Studio's and root could change
// the folder, link or file at p itself; "" where none could.
func mayChange(p string) string {
	me, myGroup := uint32(os.Geteuid()), uint32(os.Getegid())
	st, err := os.Lstat(p)
	if err != nil {
		return fmt.Sprintf("who may change %s cannot be read: %v", p, err)
	}
	uid, _, _, ok := idsOf(st)
	if !ok {
		return fmt.Sprintf("who may change %s cannot be read", p)
	}
	// Where the user namespace does not map root, a file of an account it
	// does not map shows as the overflow account, whichever account this
	// process is: its owner is not known.
	if overflow := overflowUID(); (uid != me && uid != 0) || (uid == overflow && !rootMapped()) {
		return ownerWhy(p, uid, overflow, rootMapped())
	}
	if st.Mode()&os.ModeSymlink != 0 || (st.IsDir() && st.Mode()&os.ModeSticky != 0) {
		return ""
	}
	a, err := OfStat(p, st)
	if err != nil {
		return fmt.Sprintf("who may change %s cannot be read: %v", p, err)
	}
	write := a.Other
	for id, perm := range a.Users {
		if id != me && id != 0 {
			write |= perm
		}
	}
	for id, perm := range a.Groups {
		if id != myGroup && id != 0 {
			write |= perm
		}
	}
	if write&2 != 0 {
		return fmt.Sprintf("other accounts can change %s", p)
	}
	return ""
}

// ownerWhy is why p, owned by uid, which is neither the Studio's account
// nor root, is refused. In a user namespace that does not map root, as in
// a container with accounts of its own, every file of an account it does
// not map shows as the overflow account: who owns it is not known.
func ownerWhy(p string, uid, overflow uint32, rootMapped bool) string {
	if uid == overflow && !rootMapped {
		return fmt.Sprintf("the account that owns %s is not known here, as in a container with accounts of its own", p)
	}
	return fmt.Sprintf("%s belongs to another account", p)
}

// overflowUID is the account a file shows as whose owner the user
// namespace does not map.
func overflowUID() uint32 {
	b, err := os.ReadFile("/proc/sys/kernel/overflowuid")
	if err != nil {
		return 65534
	}
	var n uint32
	if _, err := fmt.Sscan(string(b), &n); err != nil {
		return 65534
	}
	return n
}

// rootMapped reports whether this process's user namespace maps root of
// the system: true where it cannot be read.
func rootMapped() bool {
	b, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return true
	}
	for _, line := range strings.Split(string(b), "\n") {
		var inside, outside, count uint64
		if n, _ := fmt.Sscan(line, &inside, &outside, &count); n == 3 && outside == 0 && count > 0 {
			return true
		}
	}
	return false
}

// forAll is why not every account may have want of the file at p; "" where
// each may. Each folder on the way to it, as named and with links followed,
// must be passable by all.
func forAll(p string, want uint16) string {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Sprintf("%s cannot be read: %v", p, err)
	}
	a, _, err := Of(real)
	if err != nil {
		return fmt.Sprintf("who may read %s cannot be read: %v", real, err)
	}
	if a.everyone()&want != want {
		what := "read"
		if want&permX != 0 {
			what = "run"
		}
		return fmt.Sprintf("not every account may %s %s", what, real)
	}
	seen := map[string]bool{}
	for _, q := range []string{p, real} {
		for d := filepath.Dir(q); !seen[d]; d = filepath.Dir(d) {
			seen[d] = true
			a, _, err := Of(d)
			if err != nil {
				return fmt.Sprintf("who may pass %s cannot be read: %v", d, err)
			}
			if a.everyone()&permX == 0 {
				return fmt.Sprintf("not every account may pass %s", d)
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	return ""
}

// GufiCopyName is the folder, beside the index in its place, of the copy of
// the GUFI programs people run where the system's own cannot be run by
// every account.
const GufiCopyName = "gufi-bin"

// gufiStampName is written last into a copy, with what it was made from;
// a copy without it was not finished.
const gufiStampName = ".studio-gufi.json"

type gufiStamp struct {
	From  string            `json:"from"`
	Files map[string]string `json:"files"` // bin/… and lib/…: sha256
	// Seen is, by the same names, the file each was copied from and its
	// size and time then (seenOf), for GufiCopyCurrent.
	Seen map[string]string `json:"seen,omitempty"`
}

// gufiKeepOld is how long a copy that another took the place of is kept
// beside it: a reading that started from it ends well within that.
const gufiKeepOld = time.Hour

// seenOf is the file at p as GufiCopyCurrent compares it: its size, its
// time and its path, "" where it cannot be read.
func seenOf(p string) string {
	st, err := os.Stat(p)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d %d %s", st.Size(), st.ModTime().UnixNano(), p)
}

// seenPath is the path seenOf put last.
func seenPath(seen string) string {
	f := strings.SplitN(seen, " ", 3)
	if len(f) < 3 {
		return ""
	}
	return f[2]
}

// GufiCopyCurrent is whether the finished copy at to, closed to others'
// writing, was made from the GUFI in from as it is now, as far as a look
// at the files tells without reading them: the same programs, and each
// file it was made of at the same path, of the same size and time. It
// runs nothing; CopyGufi reads every file.
func GufiCopyCurrent(from, to string) bool {
	b, err := os.ReadFile(filepath.Join(to, gufiStampName))
	if err != nil {
		return false
	}
	var had gufiStamp
	if json.Unmarshal(b, &had) != nil || had.From != from || len(had.Seen) == 0 || len(had.Seen) != len(had.Files) {
		return false
	}
	if _, why := Loose(to); why != "" {
		return false
	}
	for _, name := range GufiPrograms {
		seen, has := had.Seen["bin/"+name]
		p, err := filepath.EvalSymlinks(filepath.Join(from, name))
		if errors.Is(err, fs.ErrNotExist) && !has {
			continue
		}
		if err != nil || !has || seenPath(seen) != p {
			return false
		}
	}
	for _, seen := range had.Seen {
		if seenOf(seenPath(seen)) != seen {
			return false
		}
	}
	return true
}

// GufiCopySize is the bytes a copy of the GUFI in from takes, 0 where
// what it would hold cannot be read.
func GufiCopySize(from string) int64 {
	files, err := gufiFiles(from)
	if err != nil {
		return 0
	}
	var n int64
	for _, p := range files {
		if st, err := os.Stat(p); err == nil {
			n += st.Size()
		}
	}
	return n
}

// RemoveGufiCopy removes the copy at to, those it took the place of and
// what a CopyGufi stopped part way left beside it.
func RemoveGufiCopy(to string) error {
	removeHalfMade(to)
	removeOld(to, 0)
	return os.RemoveAll(to)
}

// verifyCopy is RunnableByAll, apart for the tests.
var verifyCopy = RunnableByAll

// CopyGufi makes at to a copy of the GUFI programs in from that every
// account may run: bin/ with the programs, and lib/ with what of GUFI's
// own libraries folder they may load and each other library they load that
// not every account may read. GUFI's programs find their libraries in
// ../lib. A copy of the same files that every account may still run is
// left as it is, and changed is false. Otherwise the copy is made beside
// to, checked with RunnableByAll, and only then put at to in one rename,
// the one there before removed after; a copy that fails the check is
// removed and to stays as it was. The folder to is in must be the
// Studio's account's and closed to others' writing, as Loose has it.
func CopyGufi(ctx context.Context, from, to string) (changed bool, err error) {
	if _, why := Loose(filepath.Dir(to)); why != "" {
		return false, fmt.Errorf("%s: %s", filepath.Dir(to), why)
	}
	files, err := gufiFiles(from)
	if err != nil {
		return false, err
	}
	stamp := gufiStamp{From: from, Files: map[string]string{}, Seen: map[string]string{}}
	for rel, src := range files {
		stamp.Seen[rel] = seenOf(src)
		if stamp.Files[rel], err = sumOf(src); err != nil {
			return false, err
		}
	}
	removeHalfMade(to)
	removeOld(to, gufiKeepOld)
	if GufiCopied(to) == "" && sameStamp(to, stamp) {
		if !maps.Equal(stampOf(to).Seen, stamp.Seen) {
			// The same files, touched: noted, so that the quick look
			// finds it as it is.
			rewriteStamp(to, stamp)
		}
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(to), filepath.Base(to)+".new-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(stage)
	if err := writeCopy(stage, files, stamp); err != nil {
		return false, err
	}
	if why := verifyCopy(filepath.Join(stage, "bin")); why != "" {
		return false, fmt.Errorf("the copy of GUFI made for everyone cannot be run by everyone: %s", why)
	}
	if err := swapIn(stage, to); err != nil {
		return false, err
	}
	return true, nil
}

// GufiCopied is why the copy at to may not be run by people: "" where it
// is a finished copy, closed to others' writing, that every account may
// run.
func GufiCopied(to string) string {
	if _, err := os.Lstat(filepath.Join(to, gufiStampName)); err != nil {
		return "there is no copy of GUFI for everyone at " + to
	}
	if at, why := Loose(to); why != "" {
		return fmt.Sprintf("the copy of GUFI at %s cannot be trusted: %s: %s", to, at, why)
	}
	return RunnableByAll(filepath.Join(to, "bin"))
}

// gufiFiles is what a copy of the GUFI in from holds, by its path in the
// copy: the programs, and the libraries as CopyGufi says.
func gufiFiles(from string) (map[string]string, error) {
	files := map[string]string{}
	for i, name := range GufiPrograms {
		p, err := filepath.EvalSymlinks(filepath.Join(from, name))
		if errors.Is(err, fs.ErrNotExist) && i > 0 {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s cannot be read: %w", filepath.Join(from, name), err)
		}
		files["bin/"+name] = p
		libs, err := Loads(p)
		if err != nil {
			return nil, err
		}
		for j, l := range libs {
			if forAll(l.Path, permR) == "" {
				continue
			}
			if j == 0 {
				// The loader is named by its path in the program.
				return nil, fmt.Errorf("the system's program loader %s cannot be read by every account", l.Path)
			}
			files["lib/"+filepath.Base(l.Name)] = l.Path
		}
		// GUFI's own, which its programs may load as they run.
		own := filepath.Join(filepath.Dir(filepath.Dir(p)), "lib")
		entries, _ := os.ReadDir(own)
		for _, e := range entries {
			if strings.Contains(e.Name(), ".so") && !e.IsDir() {
				files["lib/"+e.Name()] = filepath.Join(own, e.Name())
			}
		}
	}
	return files, nil
}

func sumOf(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sameStamp(to string, want gufiStamp) bool {
	b, err := os.ReadFile(filepath.Join(to, gufiStampName))
	if err != nil {
		return false
	}
	var had gufiStamp
	return json.Unmarshal(b, &had) == nil && had.From == want.From && maps.Equal(had.Files, want.Files)
}

func stampOf(to string) gufiStamp {
	var had gufiStamp
	if b, err := os.ReadFile(filepath.Join(to, gufiStampName)); err == nil {
		json.Unmarshal(b, &had)
	}
	return had
}

// rewriteStamp puts stamp in the copy at to, written beside and renamed
// over the one there.
func rewriteStamp(to string, stamp gufiStamp) {
	b, err := json.MarshalIndent(stamp, "", "  ")
	if err != nil {
		return
	}
	tmp := filepath.Join(to, gufiStampName+".new")
	os.Remove(tmp)
	if writeSynced(tmp, b, 0o644) == nil {
		os.Rename(tmp, filepath.Join(to, gufiStampName))
	}
	os.Remove(tmp)
}

// writeCopy writes files into stage, programs 0755 and libraries 0644 in
// folders 0755, then the stamp.
func writeCopy(stage string, files map[string]string, stamp gufiStamp) error {
	for _, d := range []string{stage, filepath.Join(stage, "bin"), filepath.Join(stage, "lib")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
		if err := os.Chmod(d, 0o755); err != nil {
			return err
		}
	}
	for rel, src := range files {
		mode := os.FileMode(0o644)
		if strings.HasPrefix(rel, "bin/") {
			mode = 0o755
		}
		if err := copyFile(src, filepath.Join(stage, rel), mode); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(stamp, "", "  ")
	if err != nil {
		return err
	}
	return writeSynced(filepath.Join(stage, gufiStampName), b, 0o644)
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func writeSynced(p string, b []byte, mode os.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// swapIn puts stage at to: in one exchange where there is a copy there
// already, else a rename. A file system without the exchange has no copy
// at to between two renames. The copy that was there is kept beside it
// (oldName) for gufiKeepOld, as a reading may have started from it, and
// removed by a later CopyGufi.
func swapIn(stage, to string) error {
	if _, err := os.Lstat(to); errors.Is(err, fs.ErrNotExist) {
		return os.Rename(stage, to)
	}
	err := unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, to, unix.RENAME_EXCHANGE)
	if err != nil {
		old := oldName(to)
		if err := os.Rename(to, old); err != nil {
			return err
		}
		if err := os.Rename(stage, to); err != nil {
			os.Rename(old, to)
			return err
		}
		return nil
	}
	// stage now holds the old copy.
	return os.Rename(stage, oldName(to))
}

// oldName is the name a copy at to is kept under once another has taken
// its place: when that was, in nanoseconds.
func oldName(to string) string {
	return to + ".was-" + strconv.FormatInt(time.Now().UnixNano(), 10)
}

// removeOld removes the copies kept beside to (oldName) longer than keep.
func removeOld(to string, keep time.Duration) {
	left, _ := filepath.Glob(to + ".was-*")
	for _, p := range left {
		ns, err := strconv.ParseInt(strings.TrimPrefix(p, to+".was-"), 10, 64)
		if err == nil && time.Since(time.Unix(0, ns)) < keep {
			continue
		}
		os.RemoveAll(p)
	}
}

// removeHalfMade removes what a CopyGufi stopped part way left beside to.
func removeHalfMade(to string) {
	for _, kind := range []string{".new-", ".old-"} {
		left, _ := filepath.Glob(filepath.Join(filepath.Dir(to), filepath.Base(to)+kind+"*"))
		for _, p := range left {
			os.RemoveAll(p)
		}
	}
}
