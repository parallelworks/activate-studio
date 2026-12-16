package memlimit

import "sort"

func sortBiggest(p []Proc) { sort.Slice(p, func(i, j int) bool { return p[i].RSS > p[j].RSS }) }
