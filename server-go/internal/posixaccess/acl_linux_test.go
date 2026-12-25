package posixaccess

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// kernel is what acl_permission_check(9) and posix_acl_permission give an
// account, in the groups gs, on something of uid and gid with the list es:
// whether all of want is granted.
func kernel(uid, gid uint32, es []entry, who uint32, gs []uint32, want uint16) bool {
	mask := uint16(7)
	get := func(tag uint16) (uint16, bool) {
		for _, e := range es {
			if e.tag == tag {
				return e.perm, true
			}
		}
		return 0, false
	}
	if m, ok := get(tagMask); ok {
		mask = m
	}
	if who == uid {
		p, _ := get(tagUserObj)
		return p&want == want
	}
	for _, e := range es {
		if e.tag == tagUser && e.id == who {
			return e.perm&mask&want == want
		}
	}
	matched := false
	for _, e := range es {
		g := e.id
		if e.tag == tagGroupObj {
			g = gid
		} else if e.tag != tagGroup {
			continue
		}
		if slices.Contains(gs, g) {
			matched = true
			if e.perm&mask&want == want {
				return true
			}
		}
	}
	if matched {
		return false
	}
	p, _ := get(tagOther)
	return p&want == want
}

type made struct {
	uid, gid uint32
	es       []entry
}

const (
	accounts = 5
	teams    = 4
)

func random(r *rand.Rand) made {
	m := made{uid: 1 + r.Uint32N(accounts), gid: 100 + r.Uint32N(teams)}
	perm := func() uint16 { return []uint16{0, 1, 4, 5, 5, 7, 7, 0}[r.IntN(8)] }
	m.es = []entry{{tagUserObj, perm(), noID}, {tagGroupObj, perm(), noID}, {tagOther, perm(), noID}}
	if r.IntN(2) == 0 {
		return m
	}
	for id := uint32(1); id <= accounts; id++ {
		if r.IntN(3) == 0 {
			m.es = append(m.es, entry{tagUser, perm(), id})
		}
	}
	for id := uint32(100); id < 100+teams; id++ {
		if r.IntN(3) == 0 {
			m.es = append(m.es, entry{tagGroup, perm(), id})
		}
	}
	m.es = append(m.es, entry{tagMask, perm(), noID})
	return m
}

// No list, account or set of groups lets anyone do in the index what they
// cannot in the library, whoever owns the index and whatever its group is.
func TestNobodyGainsByTheIndex(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	// The Studio's account is one of the accounts, or another.
	opened, shut, files := 0, 0, 0
	for range 60000 {
		up, dir, file := random(r), random(r), random(r)
		member := map[uint32][]uint32{}
		for id := uint32(1); id <= accounts; id++ {
			for g := uint32(100); g < 100+teams; g++ {
				if r.IntN(2) == 0 {
					member[id] = append(member[id], g)
				}
			}
		}
		groups := func(id uint32) []uint32 { return member[id] }
		if r.IntN(2) == 0 {
			groups = nil
		}
		me, mine := 1+r.Uint32N(accounts+1), 100+r.Uint32N(teams)
		a := ofEntries(dir.uid, dir.gid, dir.es).through(ofEntries(up.uid, up.gid, up.es), groups)
		folder, _ := a.folder().list(me, 7)
		db, _ := a.database().list(me, 6)
		covered := ofEntries(dir.uid, dir.gid, dir.es).Covers(ofEntries(file.uid, file.gid, file.es), me, groups)
		for who := uint32(1); who <= accounts; who++ {
			if who == me {
				continue
			}
			gs := member[who]
			src := func(want uint16) bool {
				return kernel(up.uid, up.gid, up.es, who, gs, permX) && kernel(dir.uid, dir.gid, dir.es, who, gs, want)
			}
			for _, want := range []uint16{1, 2, 4, 5} {
				got := kernel(me, mine, folder, who, gs, want)
				if got && (want == 2 || !src(want)) {
					t.Fatalf("account %d in %v has %d on the index folder\nabove %+v\nsource %+v\nindex %+v", who, gs, want, up, dir, folder)
				}
				if want == 5 && src(5) {
					if got {
						opened++
					} else {
						shut++
					}
				}
			}
			if kernel(me, mine, db, who, gs, 2) || kernel(me, mine, db, who, gs, 4) && !src(permRX) {
				t.Fatalf("account %d in %v reads db.db\nabove %+v\nsource %+v\ndb.db %+v", who, gs, up, dir, db)
			}
			if covered && kernel(dir.uid, dir.gid, dir.es, who, gs, permRX) && !kernel(file.uid, file.gid, file.es, who, gs, permR) {
				t.Fatalf("account %d in %v can read the folder's index, and not the file\nfolder %+v\nfile %+v", who, gs, dir, file)
			}
		}
		if covered {
			files++
		}
		// A file system without lists.
		for g := uint32(100); g <= 100+teams; g++ {
			in, gid := &g, g
			if g == 100+teams {
				in, gid = nil, mine
			}
			group, other := a.folder().modes(me, in)
			es := []entry{{tagUserObj, 7, noID}, {tagGroupObj, group, noID}, {tagOther, other, noID}}
			for who := uint32(1); who <= accounts; who++ {
				for _, want := range []uint16{1, 2, 4, 5} {
					if who != me && kernel(me, gid, es, who, member[who], want) &&
						!(kernel(up.uid, up.gid, up.es, who, member[who], permX) && kernel(dir.uid, dir.gid, dir.es, who, member[who], want)) {
						t.Fatalf("account %d in %v has %d by mode %d%d, group %d\nabove %+v\nsource %+v", who, member[who], want, group, other, gid, up, dir)
					}
				}
			}
		}
	}
	if files < 1000 {
		t.Errorf("files covered: %d", files)
	}
	t.Logf("opened %d, shut %d, covered %d", opened, shut, files)
}

// What wider says is not wider gives nobody more, as it is written on the
// Studio's own file: the rule by which a database in use is never opened
// before it is read again.
func TestNotWiderGivesNobodyMore(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	narrower := 0
	for range 200000 {
		a, b := random(r), random(r)
		me := 1 + r.Uint32N(accounts+1)
		to := ofEntries(a.uid, a.gid, a.es)
		if to.wider(ofEntries(b.uid, b.gid, b.es), me) {
			continue
		}
		narrower++
		es, _ := to.list(me, 6)
		gid := 100 + r.Uint32N(teams)
		for who := uint32(1); who <= accounts; who++ {
			var gs []uint32
			for g := uint32(100); g < 100+teams; g++ {
				if r.IntN(2) == 0 {
					gs = append(gs, g)
				}
			}
			for _, want := range []uint16{1, 2, 4} {
				if who != me && kernel(me, gid, es, who, gs, want) && !kernel(b.uid, b.gid, b.es, who, gs, want) {
					t.Fatalf("account %d in %v has %d of the first alone\n%+v\n%+v", who, gs, want, es, b)
				}
			}
		}
	}
	if narrower < 1000 {
		t.Errorf("only %d pairs to judge", narrower)
	}
}

// The folders people have: each opens in the index to whom it opens to, and
// to the same on a file system without lists where one group can say it.
func TestUsualFoldersOpenToTheirs(t *testing.T) {
	const me, svc, pi, ada, team, staff = 900, 901, 10, 11, 100, 101
	mode := func(uid, gid, m uint32) Access { return ofMode(uid, gid, m) }
	open := mode(0, 0, 0o755)
	named := ofEntries(pi, team, []entry{{tagUserObj, 7, noID}, {tagGroupObj, 0, noID}, {tagUser, 5, ada}, {tagMask, 5, noID}, {tagOther, 0, noID}})
	for _, c := range []struct {
		name       string
		above, src Access
		in         map[uint32][]uint32 // who reads it, by the groups they are in
		out        map[uint32][]uint32
		plain      bool
	}{
		{"open to everyone", open, mode(me, svc, 0o755), map[uint32][]uint32{pi: nil, ada: {team}}, nil, true},
		{"a team's", open, mode(pi, team, 0o2770), map[uint32][]uint32{pi: nil, ada: {team, staff}}, map[uint32][]uint32{12: {svc}, 13: {staff}}, false},
		{"one person's", open, mode(pi, svc, 0o700), map[uint32][]uint32{pi: {svc}}, map[uint32][]uint32{ada: {svc}}, false},
		{"one person's, lent to another", open, named, map[uint32][]uint32{pi: nil, ada: nil}, map[uint32][]uint32{12: {svc}, 13: {team}}, false},
		{"everyone's, below a team's", mode(0, team, 0o750), mode(me, svc, 0o755), map[uint32][]uint32{ada: {team}}, map[uint32][]uint32{12: {svc}, 13: nil}, false},
		{"a member's, below a team's", mode(0, team, 0o750), mode(pi, staff, 0o755), map[uint32][]uint32{pi: {team}, ada: {team}}, map[uint32][]uint32{12: {staff}}, false},
		{"passed through", open, mode(me, team, 0o711), nil, map[uint32][]uint32{ada: {team}, 12: {svc}}, true},
	} {
		groups := func(id uint32) []uint32 { return c.in[id] }
		a := c.src.through(c.above, groups)
		es, plain := a.folder().list(me, 7)
		db, _ := a.database().list(me, 6)
		if plain != c.plain {
			t.Errorf("%s: a mode alone %v, %+v", c.name, plain, es)
		}
		for who, gs := range c.in {
			if !kernel(me, svc, es, who, gs, permRX) || !kernel(me, svc, db, who, gs, permR) {
				t.Errorf("%s: %d in %v is shut out: %+v, db.db %+v", c.name, who, gs, es, db)
			}
		}
		for who, gs := range c.out {
			if kernel(me, svc, es, who, gs, permR) || kernel(me, svc, db, who, gs, permR) {
				t.Errorf("%s: %d in %v is let in: %+v, db.db %+v", c.name, who, gs, es, db)
			}
		}
	}
}

func TestNFS4Lists(t *testing.T) {
	ace := func(who string) []byte {
		b := append(make([]byte, 12), 0, 0, 0, byte(len(who)))
		b = append(b, who...)
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		return b
	}
	list := func(n byte, whos ...string) []byte {
		b := []byte{0, 0, 0, n}
		for _, w := range whos {
			b = append(b, ace(w)...)
		}
		return b
	}
	for _, c := range []struct {
		name string
		b    []byte
		want bool
	}{
		{"the mode as a list", list(3, "OWNER@", "GROUP@", "EVERYONE@"), true},
		{"a named account", list(4, "OWNER@", "ada@example.org", "GROUP@", "EVERYONE@"), false},
		{"cut short", list(3, "OWNER@", "GROUP@"), false},
		{"empty", nil, false},
	} {
		if got := trivialNFS4(c.b); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
