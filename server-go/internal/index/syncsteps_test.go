package index

import (
	"fmt"
	"testing"
)

func TestMergeSyncSteps(t *testing.T) {
	// top/g0..g3, each with f0..f9 of 3 files, and top/g1/new; big/ holds
	// 10,000 files.
	tree := func(denied ...string) Scan {
		s := Scan{Files: map[string]int{}, Denied: denied}
		add := func(rel string, files int) {
			s.Order = append(s.Order, rel)
			s.Files[rel] = files
		}
		add("", 2)
		add("big", 10_000)
		add("top", 0)
		for g := range 4 {
			add(fmt.Sprintf("top/g%d", g), 0)
			for f := range 10 {
				add(fmt.Sprintf("top/g%d/f%d", g, f), 3)
			}
			if g == 1 {
				add("top/g1/new", 1)
			}
		}
		return s
	}
	alone := func(rels ...string) []SyncStep {
		var out []SyncStep
		for _, r := range rels {
			out = append(out, SyncStep{Rel: r, Alone: true})
		}
		return out
	}
	leaves := func(gs ...int) []string {
		var out []string
		for _, g := range gs {
			for f := range 10 {
				out = append(out, fmt.Sprintf("top/g%d/f%d", g, f))
			}
		}
		return out
	}
	str := func(st []SyncStep) string { return fmt.Sprint(st) }

	// Every folder below top changed: one job over top.
	all := append([]string{"top", "top/g0"}, leaves(0)...)
	for _, g := range []int{1, 2, 3} {
		all = append(all, fmt.Sprintf("top/g%d", g))
		all = append(all, leaves(g)...)
	}
	got := MergeSyncSteps(alone(all...), tree())
	if want := str([]SyncStep{{Rel: "top", Covers: all}}); str(got) != want {
		t.Fatalf("whole tree:\n got %v\nwant %v", got, want)
	}

	// The leaves of one group changed: one job over that group.
	got = MergeSyncSteps(alone(leaves(2)...), tree())
	if want := str([]SyncStep{{Rel: "top/g2", Covers: leaves(2)}}); str(got) != want {
		t.Fatalf("one group:\n got %v\nwant %v", got, want)
	}

	// A folder and a new one in it: each on its own, as F2a does.
	steps := []SyncStep{{Rel: "top/g1", Alone: true}, {Rel: "top/g1/new"}}
	got = MergeSyncSteps(steps, tree())
	if want := str([]SyncStep{{Rel: "top/g1", Alone: true, Covers: []string{"top/g1"}}, {Rel: "top/g1/new", Covers: []string{"top/g1/new"}}}); str(got) != want {
		t.Fatalf("lone change:\n got %v\nwant %v", got, want)
	}

	// A folder of 10,000 files beside the changes keeps them out of a job over the top.
	got = MergeSyncSteps(alone(append([]string{"big"}, leaves(0)...)...), tree())
	if want := str([]SyncStep{{Rel: "big", Alone: true, Covers: []string{"big"}}, {Rel: "top/g0", Covers: leaves(0)}}); str(got) != want {
		t.Fatalf("big folder:\n got %v\nwant %v", got, want)
	}

	// A folder the scan could not read: nothing over it is merged.
	got = MergeSyncSteps(alone(append(leaves(0), leaves(1)...)...), tree("top/g1/f4/secret"))
	want := []SyncStep{{Rel: "top/g0", Covers: leaves(0)}}
	for _, r := range leaves(1) {
		want = append(want, SyncStep{Rel: r, Alone: true, Covers: []string{r}})
	}
	if str(got) != str(want) {
		t.Fatalf("denied:\n got %v\nwant %v", got, want)
	}

	// One step: as it was.
	got = MergeSyncSteps(alone("top/g3/f1"), tree())
	if want := str([]SyncStep{{Rel: "top/g3/f1", Alone: true, Covers: []string{"top/g3/f1"}}}); str(got) != want {
		t.Fatalf("one step: %v", got)
	}
}
