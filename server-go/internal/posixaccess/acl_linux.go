package posixaccess

import (
	"encoding/binary"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	aclAccess  = "system.posix_acl_access"
	aclDefault = "system.posix_acl_default"
	aclNFS4    = "system.nfs4_acl"
)

// ErrUnread is an access control list of a kind the Studio does not read:
// who it lets in is not known.
var ErrUnread = errors.New("its access control list cannot be read here")

func getxattr(p, name string) ([]byte, error) { return readxattr(unix.Lgetxattr, p, name) }

func readxattr(get func(p, name string, buf []byte) (int, error), p, name string) ([]byte, error) {
	buf := make([]byte, 1024)
	for {
		n, err := get(p, name, buf)
		if errors.Is(err, unix.ERANGE) && len(buf) < 1<<20 {
			buf = make([]byte, 4*len(buf))
			continue
		}
		if err != nil {
			return nil, err
		}
		return buf[:n], nil
	}
}

func idsOf(st os.FileInfo) (uid, gid, mode uint32, ok bool) {
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, 0, false
	}
	return s.Uid, s.Gid, s.Mode, true
}

func noSuch(err error) bool {
	return errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP) || errors.Is(err, unix.ENOSYS)
}

// Of is the access of a folder or file, and its mode; a symbolic link is
// not followed.
func Of(p string) (Access, os.FileMode, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return Access{}, 0, err
	}
	a, err := OfStat(p, st)
	return a, st.Mode(), err
}

// OfStat is Of for a file stat'ed already.
func OfStat(p string, st os.FileInfo) (Access, error) {
	return ofStat(st, func(name string) ([]byte, error) { return getxattr(p, name) })
}

// errUnlisted is a folder this account cannot list and enter: what is in it
// cannot be read again.
var errUnlisted = errors.New("the Studio's account cannot open it")

// ofFolder is OfOpened of a folder this account can list and enter, and an
// error for anything else.
func ofFolder(p string) (a Access, f Folder, err error) {
	err = opened(p, func(fd int) error {
		var st os.FileInfo
		if a, f, st, err = ofFD(fd); err != nil {
			return err
		}
		if !st.IsDir() {
			return unix.ENOTDIR
		}
		// "." in it is found by one who may enter it, and opened by one who
		// may list it.
		in, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
			return errUnlisted
		}
		if err == nil {
			unix.Close(in)
		}
		return err
	})
	return a, f, err
}

// OfOpened is the access of what is at p, which it is, and its mode, all of
// the one file or folder it opens, whatever is put at p meanwhile. It reads
// nothing of it. A symbolic link is not followed.
func OfOpened(p string) (a Access, f Folder, mode os.FileMode, err error) {
	a, f, st, err := Opened(p)
	if st != nil {
		mode = st.Mode()
	}
	return a, f, mode, err
}

// Opened is OfOpened with the whole stat of what it opened.
func Opened(p string) (a Access, f Folder, st os.FileInfo, err error) {
	err = opened(p, func(fd int) error {
		a, f, st, err = ofFD(fd)
		return err
	})
	return a, f, st, err
}

// OfFile is the access of the file or folder f has open.
func OfFile(f *os.File) (Access, error) {
	a, _, _, err := ofFD(int(f.Fd()))
	return a, err
}

// opened calls then with p opened to be named alone.
func opened(p string, then func(fd int) error) error {
	fd, err := unix.Open(p, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return then(fd)
}

func ofFD(fd int) (Access, Folder, os.FileInfo, error) {
	// By /proc, as attributes are not read by fd of what is opened to be
	// named alone.
	at := "/proc/self/fd/" + strconv.Itoa(fd)
	st, err := os.Stat(at)
	if err != nil {
		return Access{}, Folder{}, nil, err
	}
	s, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return Access{}, Folder{}, nil, ErrUnread
	}
	f := Folder{Dev: uint64(s.Dev), Ino: s.Ino}
	var x unix.Statx_t
	if unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &x) == nil && x.Mask&unix.STATX_BTIME != 0 {
		f.Born = x.Btime.Sec
	}
	a, err := ofStat(st, func(name string) ([]byte, error) { return listAt(at, name) })
	return a, f, st, err
}

// listAt is the attribute name of what at, a path in /proc/self/fd, names:
// apart for the tests, which give lists the kernel would not keep.
var listAt = func(at, name string) ([]byte, error) { return readxattr(unix.Getxattr, at, name) }

func ofStat(st os.FileInfo, get func(name string) ([]byte, error)) (Access, error) {
	uid, gid, mode, ok := idsOf(st)
	if !ok {
		return Access{}, ErrUnread
	}
	b, err := get(aclAccess)
	switch {
	case err == nil:
		es, err := decode(b)
		if err != nil {
			return Access{}, err
		}
		return ofEntries(uid, gid, es), nil
	case !noSuch(err):
		return Access{}, err
	}
	// NFSv4 keeps lists of its own kind. One that names only the owner, the
	// group and everyone says what the mode says.
	if b, err := get(aclNFS4); err == nil {
		if !trivialNFS4(b) {
			return Access{}, ErrUnread
		}
	} else if !noSuch(err) {
		return Access{}, err
	}
	return ofMode(uid, gid, mode), nil
}

// trivialNFS4 reports whether an NFSv4 list (XDR: a count, then type,
// flags, mask and a name for each entry) names nobody in particular.
func trivialNFS4(b []byte) bool {
	word := func() (uint32, bool) {
		if len(b) < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(b)
		b = b[4:]
		return v, true
	}
	n, ok := word()
	for i := uint32(0); ok && i < n; i++ {
		for range 3 {
			if _, ok = word(); !ok {
				return false
			}
		}
		var l uint32
		if l, ok = word(); !ok || uint64(l) > uint64(len(b)) {
			return false
		}
		switch string(b[:l]) {
		case "OWNER@", "GROUP@", "EVERYONE@":
		default:
			return false
		}
		b = b[min(int((l+3)&^3), len(b)):]
	}
	return ok
}

// putter gives index folders and files their access.
type putter struct {
	// noLists: a file system without access lists, for tests.
	noLists bool
	// dry changes nothing.
	dry bool
}

// errShut is an access list the file system did not take, as one with more
// entries than it has room for: what it was for is closed to other accounts.
var errShut = errors.New("its access list cannot be kept here")

// put gives p, which this process owns, the access a and nothing else, and
// reports whether that changed it, and whether a file system without lists
// made it narrower than a. own is what the Studio's account keeps. With
// errShut, p is left to that account alone.
func (w putter) put(p string, st os.FileInfo, a Access, own uint16) (changed, narrowed bool, err error) {
	uid, gid, mode, ok := idsOf(st)
	if !ok {
		return false, false, ErrUnread
	}
	me := uint32(os.Geteuid())
	has, lists, err := listOf(p)
	if err != nil {
		return false, false, err
	}
	lists = lists && !w.noLists
	es, plain := a.list(me, own)
	if plain || lists {
		want, bits := encode(es), modeOf(es)
		same := string(has) == string(want)
		if plain {
			want, same = nil, has == nil
		}
		if uid == me && same && mode&0o7777 == bits {
			return false, false, nil
		}
		if w.dry {
			return true, false, nil
		}
		if err := w.own(p, uid, me); err != nil {
			return true, false, err
		}
		if plain {
			return true, false, bare(p, has, own, bits)
		}
		// Closed until the list is whole: the group bits are its mask.
		if err := chmodHere(p, uint32(own)<<6); err != nil {
			return true, false, err
		}
		err := unix.Lsetxattr(p, aclAccess, want, 0)
		if err == nil || errors.Is(err, unix.ENOENT) {
			return true, false, err
		}
		if err := bare(p, has, own, uint32(own)<<6); err != nil {
			return true, false, err
		}
		return true, false, errShut
	}
	// No lists here: the source's group where this account may give it, or
	// closed as far as that takes.
	var best *uint32
	group, other := a.modes(me, nil)
	for _, id := range slices.Sorted(maps.Keys(a.Groups)) {
		if g, o := a.modes(me, &id); g&^group != 0 && inGroup(id) {
			best, group, other = &id, g, o
		}
	}
	to := uint32(os.Getegid())
	got := Access{Users: map[uint32]uint16{}, Groups: map[uint32]uint16{}, Other: other}
	if best != nil {
		to, got.Groups[*best] = *best, group
	}
	narrowed = a.wider(got, me)
	bits := uint32(own)<<6 | uint32(group)<<3 | uint32(other)
	if uid == me && gid == to && has == nil && mode&0o7777 == bits {
		return false, narrowed, nil
	}
	if w.dry {
		return true, narrowed, nil
	}
	if err := w.own(p, uid, me); err != nil {
		return true, narrowed, err
	}
	if err := chmodHere(p, uint32(own)<<6); err != nil {
		return true, narrowed, err
	}
	if err := unix.Lchown(p, -1, int(to)); err != nil {
		// Left closed to everyone else.
		return true, true, nil
	}
	return true, narrowed, bare(p, has, own, bits)
}

// own makes p this account's: a build run as root leaves each folder to its
// source's owner, who could write in it.
func (putter) own(p string, uid, me uint32) error {
	if uid == me {
		return nil
	}
	return unix.Lchown(p, int(me), os.Getegid())
}

// bare gives p the mode bits alone, its list, has, taken off. The group
// bits are the mask while there is a list, and the group's own once it is
// gone: closed between the two.
func bare(p string, has []byte, own uint16, bits uint32) error {
	if has != nil {
		if err := chmodHere(p, uint32(own)<<6); err != nil {
			return err
		}
		if err := unix.Lremovexattr(p, aclAccess); err != nil && !noSuch(err) {
			return err
		}
	}
	return chmodHere(p, bits)
}

// chmodHere changes the mode of p itself, through a descriptor opened on p
// without following a link: where a link has taken p's place it is refused,
// and what it points at is left as it is.
func chmodHere(p string, mode uint32) error {
	fd, err := unix.Open(p, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return &os.PathError{Op: "chmod", Path: p, Err: err}
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return &os.PathError{Op: "chmod", Path: p, Err: err}
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return &os.PathError{Op: "chmod", Path: p, Err: unix.ELOOP}
	}
	if err := unix.Chmod("/proc/self/fd/"+strconv.Itoa(fd), mode); err != nil {
		return &os.PathError{Op: "chmod", Path: p, Err: err}
	}
	return nil
}

// listOf is p's access list, nil for none, and whether its file system
// keeps them.
func listOf(p string) (has []byte, lists bool, err error) {
	has, err = getxattr(p, aclAccess)
	switch {
	case err == nil:
		return has, true, nil
	case errors.Is(err, unix.ENODATA):
		return nil, true, nil
	case noSuch(err):
		return nil, false, nil
	}
	return nil, false, err
}

func inGroup(id uint32) bool {
	if id == uint32(os.Getegid()) || os.Geteuid() == 0 {
		return true
	}
	gs, err := os.Getgroups()
	return err == nil && slices.Contains(gs, int(id))
}

// noDefault takes a folder's default list off, which what is made in it
// would inherit.
func noDefault(p string) error {
	if err := unix.Lremovexattr(p, aclDefault); err != nil && !noSuch(err) {
		return err
	}
	return nil
}

func modeOf(es []entry) uint32 {
	var m uint32
	var mask, group *uint16
	for i, e := range es {
		switch e.tag {
		case tagUserObj:
			m |= uint32(e.perm) << 6
		case tagGroupObj:
			group = &es[i].perm
		case tagMask:
			mask = &es[i].perm
		case tagOther:
			m |= uint32(e.perm)
		}
	}
	if mask != nil {
		group = mask
	}
	return m | uint32(*group)<<3
}

// above are the folders above p, each with who may pass it.
func above(p string) ([]Access, error) {
	var out []Access
	for d := filepath.Dir(p); ; d = filepath.Dir(d) {
		a, _, err := Of(d)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
		if d == filepath.Dir(d) {
			return out, nil
		}
	}
}
