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

// units groups the processes below the server by the child of the server
// each descends from.
func units(server int, below []Proc) []unit {
	parent := map[int]int{}
	for _, p := range below {
		parent[p.PID] = p.PPID
	}
	top := func(pid int) int {
		for parent[pid] != server {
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
		if p.PPID == server {
			idx[p.PID] = len(out)
			out = append(out, unit{PID: p.PID, PGID: p.PGID, Name: p.Name, Class: classOf(p)})
		}
	}
	for _, p := range below {
		if i, ok := idx[top(p.PID)]; ok {
			out[i].RSS += p.RSS
			out[i].Procs = append(out[i].Procs, p)
		}
	}
	return out
}
