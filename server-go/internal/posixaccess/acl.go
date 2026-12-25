package posixaccess

import (
	"encoding/binary"
	"errors"
	"maps"
	"sort"
)

// Who may do what with a folder or a file, from its owner, group, mode and
// POSIX access control list, and the same carried onto an index folder of
// another owner. Nothing here asks the disk; acl_linux.go does.

const (
	permR uint16 = 4
	permX uint16 = 1
	// permRX is what reading an index folder takes: to list it and enter it.
	permRX = permR | permX
)

// Access is who may do what with one folder or file. Users holds its owner
// and the accounts its list names, Groups its group and the groups its list
// names, each with what the list's mask leaves them; Other is everyone else.
type Access struct {
	Users, Groups map[uint32]uint16
	Other         uint16
}

// Shut is a folder of the library that not everyone may list and enter, by
// its path in the library, with the accounts and groups that may: its owner,
// its group and those its access list names, by name where the system knows
// it, else by number.
type Shut struct {
	Path   string   `json:"path"`
	Users  []string `json:"users,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

// Folder is which folder, or file, a path led to: its file system, its inode, and
// when it was made, in seconds, 0 where that is not known.
type Folder struct {
	Dev, Ino uint64
	Born     int64
}

// Same reports whether f and g, read in one go, are one file or folder.
func (f Folder) Same(g Folder) bool { return f.is(g, true) }

// is reports whether f and g are one folder. Once a file system was mounted
// again its number can be another: here says they were read in one go.
func (f Folder) is(g Folder, here bool) bool {
	return f.Ino == g.Ino && (f.Born == g.Born || f.Born == 0 || g.Born == 0) && (f.Dev == g.Dev || !here)
}

// entries of a list as the kernel stores it.
const (
	tagUserObj  = 0x01
	tagUser     = 0x02
	tagGroupObj = 0x04
	tagGroup    = 0x08
	tagMask     = 0x10
	tagOther    = 0x20

	noID = 0xffffffff
)

type entry struct {
	tag, perm uint16
	id        uint32
}

var errACL = errors.New("an access control list that cannot be read")

func decode(b []byte) ([]entry, error) {
	if len(b) < 4 || binary.LittleEndian.Uint32(b) != 2 || (len(b)-4)%8 != 0 {
		return nil, errACL
	}
	var out []entry
	for b = b[4:]; len(b) > 0; b = b[8:] {
		e := entry{binary.LittleEndian.Uint16(b), binary.LittleEndian.Uint16(b[2:]), binary.LittleEndian.Uint32(b[4:])}
		switch e.tag {
		case tagUserObj, tagUser, tagGroupObj, tagGroup, tagMask, tagOther:
		default:
			// An entry of a kind not known says who else it lets in in a
			// way not read here: the list is not read, and what it is on
			// stays closed, as for any list that cannot be read.
			return nil, errACL
		}
		out = append(out, e)
	}
	return out, nil
}

func encode(es []entry) []byte {
	sort.Slice(es, func(i, j int) bool {
		if es[i].tag != es[j].tag {
			return es[i].tag < es[j].tag
		}
		return es[i].id < es[j].id
	})
	b := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range es {
		b = binary.LittleEndian.AppendUint16(b, e.tag)
		b = binary.LittleEndian.AppendUint16(b, e.perm)
		b = binary.LittleEndian.AppendUint32(b, e.id)
	}
	return b
}

// ofMode is the access a mode alone gives.
func ofMode(uid, gid, mode uint32) Access {
	return Access{
		Users:  map[uint32]uint16{uid: uint16(mode >> 6 & 7)},
		Groups: map[uint32]uint16{gid: uint16(mode >> 3 & 7)},
		Other:  uint16(mode & 7),
	}
}

// ofEntries is the access a list gives.
func ofEntries(uid, gid uint32, es []entry) Access {
	mask := uint16(7)
	for _, e := range es {
		if e.tag == tagMask {
			mask = e.perm
		}
	}
	a := Access{Users: map[uint32]uint16{}, Groups: map[uint32]uint16{}}
	for _, e := range es {
		switch e.tag {
		case tagUser:
			a.Users[e.id] = e.perm & mask
		case tagGroupObj:
			a.addGroup(gid, e.perm&mask)
		case tagGroup:
			a.addGroup(e.id, e.perm&mask)
		case tagOther:
			a.Other = e.perm
		}
	}
	// The owner is judged by the owner's entry, a named one for them or not.
	for _, e := range es {
		if e.tag == tagUserObj {
			a.Users[uid] = e.perm
		}
	}
	return a
}

// addGroup adds an entry for a group that may have one already: the owning
// group named again. Either entry grants, but not half of each.
func (a Access) addGroup(id uint32, p uint16) {
	was, ok := a.Groups[id]
	switch {
	case !ok || was&p == was:
		a.Groups[id] = p
	case was&p != p:
		a.Groups[id] = was & p
	}
}

// floor is what an account this says nothing about is sure to have: it may
// be in any of the groups, and one that matches is judged by its group.
func (a Access) floor() uint16 {
	p := a.Other
	for _, g := range a.Groups {
		p &= g
	}
	return p
}

// everyone is what every account is sure to have: the owner, each account
// named, each group and everyone else.
func (a Access) everyone() uint16 {
	p := a.floor()
	for _, u := range a.Users {
		p &= u
	}
	return p
}

// group is what a group's members are sure to have, those named apart.
func (a Access) group(id uint32) uint16 {
	if p, ok := a.Groups[id]; ok {
		return p
	}
	return a.floor()
}

// grouped reports whether some group has more than everyone is sure to: only
// then does it matter which groups an account is in.
func (a Access) grouped() bool {
	for _, p := range a.Groups {
		if p&^a.floor() != 0 {
			return true
		}
	}
	return false
}

// user is what an account is sure to have; in are groups it is known to be in.
func (a Access) user(id uint32, in []uint32) uint16 {
	if p, ok := a.Users[id]; ok {
		return p
	}
	best := a.floor()
	for _, g := range in {
		if p, ok := a.Groups[g]; ok && p&best == best {
			best = p
		}
	}
	return best
}

// through is a narrowed to those who may also pass the folder above:
// nobody has more than both give them. groupsOf names an account's groups,
// nil where they are not known.
func (a Access) through(above Access, groupsOf func(uint32) []uint32) Access {
	return a.with(above, groupsOf, func(p, by uint16) uint16 {
		if by&permX == 0 {
			return 0
		}
		return p
	})
}

// both is what a and b each allow, and nothing that either does not.
func (a Access) both(b Access, groupsOf func(uint32) []uint32) Access {
	return a.with(b, groupsOf, func(p, q uint16) uint16 { return p & q })
}

// with is f of what a and b are sure to give each account and group that
// either names, and everyone else.
func (a Access) with(b Access, groupsOf func(uint32) []uint32, f func(p, q uint16) uint16) Access {
	out := Access{Users: map[uint32]uint16{}, Groups: map[uint32]uint16{}}
	if !a.grouped() && !b.grouped() {
		groupsOf = nil
	}
	in := func(id uint32) []uint32 {
		_, here := a.Users[id]
		_, there := b.Users[id]
		if groupsOf == nil || here && there {
			return nil
		}
		return groupsOf(id)
	}
	for _, m := range []map[uint32]uint16{a.Users, b.Users} {
		for id := range m {
			if _, done := out.Users[id]; !done {
				gs := in(id)
				out.Users[id] = f(a.user(id, gs), b.user(id, gs))
			}
		}
	}
	for _, m := range []map[uint32]uint16{a.Groups, b.Groups} {
		for id := range m {
			out.Groups[id] = f(a.group(id), b.group(id))
		}
	}
	out.Other = f(a.Other, b.Other)
	return out
}

// each is a with f applied to every entry.
func (a Access) each(f func(uint16) uint16) Access {
	out := Access{Users: map[uint32]uint16{}, Groups: map[uint32]uint16{}, Other: f(a.Other)}
	for id, p := range a.Users {
		out.Users[id] = f(p)
	}
	for id, p := range a.Groups {
		out.Groups[id] = f(p)
	}
	return out
}

// folder is the access of the index folder of a source folder of access a:
// to list it and enter it, never to write in it.
func (a Access) folder() Access { return a.each(func(p uint16) uint16 { return p & permRX }) }

// database is the access of the db.db in that folder. It names what the
// folder holds, so it is read by those who may both list and enter the
// source, and not by those who may only pass through it.
func (a Access) database() Access {
	return a.each(func(p uint16) uint16 {
		if p&permRX == permRX {
			return permR
		}
		return 0
	})
}

// same reports whether a and b name the same accounts and groups, and give
// each the same.
func (a Access) same(b Access) bool {
	return a.Other == b.Other && maps.Equal(a.Users, b.Users) && maps.Equal(a.Groups, b.Groups)
}

// nobody is the access of a folder kept to the Studio's account.
func nobody() Access { return Access{} }

// list is a as a list on something uid owns, who keeps own. plain is the
// mode that says the same without a list, where one does.
func (a Access) list(uid uint32, own uint16) (es []entry, plain bool) {
	// The group of the thing itself is the Studio's account's: no more than
	// anyone else has, whatever group that is.
	group := a.floor()
	mask := group
	plain = group == a.Other
	for id, p := range a.Users {
		if id == uid {
			continue
		}
		es = append(es, entry{tagUser, p, id})
		mask |= p
		plain = plain && p == a.Other
	}
	for id, p := range a.Groups {
		es = append(es, entry{tagGroup, p, id})
		mask |= p
		plain = plain && p == a.Other
	}
	base := []entry{{tagUserObj, own, noID}, {tagGroupObj, group, noID}, {tagOther, a.Other, noID}}
	if plain {
		return base, true
	}
	return append(append(es, entry{tagMask, mask, noID}), base...), false
}

// modes is a as a mode alone, for a file system that keeps no lists, on
// something the Studio's account owns: nobody gets more than a gives them.
// inGroup is the group to give it, whose members get the group bits; nil
// where it keeps the Studio's account's, whose members then get no more
// than anyone.
func (a Access) modes(uid uint32, inGroup *uint32) (group, other uint16) {
	named := uint16(7)
	for id, p := range a.Users {
		if id != uid {
			named &= p
		}
	}
	other = a.floor() & named
	if inGroup == nil {
		return other, other
	}
	return a.Groups[*inGroup] & named, other
}

// wider reports whether a may let anyone do with a folder or file what b
// does not. False is certain; true may be where the two name different
// accounts and who is in which group is not known. me, the Studio's own
// account, is passed over. a is taken as list writes it; b may be read from
// anywhere.
func (a Access) wider(b Access, me uint32) bool {
	if a.Other&^b.Other != 0 {
		return true
	}
	// An account a does not name has at most what one of its groups, or
	// everyone, has.
	most := a.Other
	for _, p := range a.Groups {
		most |= p
	}
	for _, m := range []map[uint32]uint16{a.Users, b.Users} {
		for id := range m {
			p, named := a.Users[id]
			if !named {
				p = most
			}
			if id != me && p&^b.user(id, nil) != 0 {
				return true
			}
		}
	}
	for _, m := range []map[uint32]uint16{a.Groups, b.Groups} {
		for id := range m {
			// Its members in another of a's groups are judged with that one.
			p, named := a.Groups[id]
			if !named {
				p = a.Other
			}
			if p&^b.group(id) != 0 {
				return true
			}
		}
	}
	return false
}

// Covers reports whether everyone who can read the index folder of dir can
// read file: the check Shared makes, lists included. The folders above only
// narrow who gets in. Where it cannot be sure it says no. me is the
// Studio's own account, which reads the index whatever this says, and
// groupsOf names an account's groups, nil where they are not known.
func (dir Access) Covers(file Access, me uint32, groupsOf func(uint32) []uint32) bool {
	in := func(p uint16) bool { return p&permRX == permRX }
	if in(dir.Other) && file.Other&permR == 0 {
		return false
	}
	// An account dir does not name gets in by one of its groups, or as
	// anyone does.
	some := in(dir.Other)
	for _, p := range dir.Groups {
		some = some || in(p)
	}
	for _, m := range []map[uint32]uint16{dir.Users, file.Users} {
		for id := range m {
			enters := some
			if p, named := dir.Users[id]; named {
				enters = in(p)
			}
			if !enters || id == me || id == 0 || file.user(id, nil)&permR != 0 {
				continue
			}
			if _, named := file.Users[id]; named || groupsOf == nil || file.user(id, groupsOf(id))&permR == 0 {
				return false
			}
		}
	}
	for _, m := range []map[uint32]uint16{dir.Groups, file.Groups} {
		for id := range m {
			p, named := dir.Groups[id]
			if !named {
				p = dir.Other
			}
			if in(p) && file.group(id)&permR == 0 {
				return false
			}
		}
	}
	return true
}
