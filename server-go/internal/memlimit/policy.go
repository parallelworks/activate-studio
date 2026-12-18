package memlimit

// unit is one program the server started, with everything below it: what
// the Governor stops, as a whole.
type unit struct {
	PID, PGID int
	Class     Class
	Name      string
	RSS       uint64
	// Grew is how much it grew since the Governor last looked.
	Grew  int64
	Procs []Proc
	// Also is what stopping it stops beside Procs, uncounted: the
	// programs a Host runs, counted as units of their own.
	Also []Proc
	// GroupShared says its process group holds processes of other units (a
	// pw code daemon a service started): it is stopped process by
	// process, never by group.
	GroupShared bool
}

// minStop is the least a program must hold to be worth stopping: below it
// stopping it frees nothing that matters.
const minStop = 32 << 20

// pick is the unit to stop, -1 for none. Over the limit, it takes an
// indexing program first, then work, and a service only when there is
// nothing else and the server itself is not most of the Studio. With the
// computer low on memory but the Studio within its limit, it stops only
// indexing programs and work, never a service. Within a class it takes
// the one growing fastest, then the biggest.
func pick(units []unit, self, total, limit uint64, low bool) int {
	over := limit > 0 && total > limit
	if !over && !low {
		return -1
	}
	for _, c := range []Class{Index, Work, Service} {
		if c == Service && (!over || self >= total/2) {
			break
		}
		best := -1
		for i, u := range units {
			if u.Class != c || u.RSS < minStop {
				continue
			}
			if best < 0 || u.Grew > units[best].Grew || u.Grew == units[best].Grew && u.RSS > units[best].RSS {
				best = i
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

// largest is the biggest unit of class c worth stopping, -1 for none.
func largest(units []unit, c Class) int {
	best := -1
	for i, u := range units {
		if u.Class == c && u.RSS >= minStop && (best < 0 || u.RSS > units[best].RSS) {
			best = i
		}
	}
	return best
}

// units groups the processes below the server by the child of the server
// each descends from, or by the root in roots it descends from: processes
// a server that died left behind, which this one governs. A Host (pw
// code's daemon), wherever it runs below them, is a Service of itself
// alone, and each program below it a unit of Work.
func units(server int, below []Proc, roots map[int]bool) []unit {
	noteTags(below)
	parent := map[int]int{}
	host := map[int]bool{}
	for _, p := range below {
		parent[p.PID] = p.PPID
		if p.PID != server && isHost(p) {
			host[p.PID] = true
		}
	}
	isTop := func(p Proc) bool { return p.PPID == server || roots[p.PID] || host[p.PID] }
	top := func(pid int) int {
		for parent[pid] != server && !roots[pid] && !host[pid] {
			next, ok := parent[pid]
			if !ok {
				return -1
			}
			pid = next
		}
		return pid
	}
	idx := map[int]int{}
	var out []unit
	for _, p := range below {
		if isTop(p) {
			idx[p.PID] = len(out)
			c := classOf(p)
			if host[p.PID] {
				c = Host
			}
			out = append(out, unit{PID: p.PID, PGID: p.PGID, Name: p.Name, Class: c})
		}
	}
	for _, p := range below {
		if i, ok := idx[top(p.PID)]; ok {
			out[i].RSS += p.RSS
			out[i].Procs = append(out[i].Procs, p)
		}
	}
	var hosts []unit
	kept := out[:0]
	for _, u := range out {
		if u.Class == Host {
			hosts = append(hosts, u)
		} else {
			kept = append(kept, u)
		}
	}
	for _, h := range hosts {
		kept = append(kept, splitHost(h)...)
	}
	// A group a Host was cut out of is not stopped as a group.
	owner := map[int]int{}
	for i, u := range kept {
		for _, p := range u.Procs {
			if j, ok := owner[p.PGID]; ok && j != i {
				kept[i].GroupShared = true
				kept[j].GroupShared = true
			} else {
				owner[p.PGID] = i
			}
		}
	}
	return kept
}

// splitHost is host h as a Service of its own process, stopped with
// everything below it, and a unit of Work for each child of it.
func splitHost(h unit) []unit {
	if len(h.Procs) == 0 {
		return nil
	}
	self := h.Procs[0]
	svc := unit{PID: h.PID, PGID: h.PGID, Name: h.Name, Class: Service, RSS: self.RSS, Procs: []Proc{self}, Also: h.Procs[1:]}
	parent := map[int]int{}
	for _, p := range h.Procs {
		parent[p.PID] = p.PPID
	}
	sub := map[int]int{}
	out := []unit{svc}
	for _, p := range h.Procs[1:] {
		if p.PPID == h.PID {
			sub[p.PID] = len(out)
			out = append(out, unit{PID: p.PID, PGID: p.PGID, Name: p.Name, Class: Work})
		}
	}
	for _, p := range h.Procs[1:] {
		pid := p.PID
		for parent[pid] != h.PID {
			next, ok := parent[pid]
			if !ok {
				break
			}
			pid = next
		}
		if i, ok := sub[pid]; ok {
			out[i].RSS += p.RSS
			out[i].Procs = append(out[i].Procs, p)
		}
	}
	return out
}
