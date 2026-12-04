package search

import "slices"

// recent is a map that keeps its keptMax most recently set keys, the
// oldest dropped first.
type recent[V any] struct {
	m     map[string]V
	order []string
}

func (r *recent[V]) get(k string) (V, bool) {
	v, ok := r.m[k]
	return v, ok
}

func (r *recent[V]) set(k string, v V) {
	if r.m == nil {
		r.m = map[string]V{}
	}
	if _, had := r.m[k]; had {
		r.order = slices.DeleteFunc(r.order, func(o string) bool { return o == k })
	} else if len(r.order) >= keptMax {
		delete(r.m, r.order[0])
		r.order = r.order[1:]
	}
	r.order = append(r.order, k)
	r.m[k] = v
}

func (r *recent[V]) del(k string) {
	if _, had := r.m[k]; had {
		delete(r.m, k)
		r.order = slices.DeleteFunc(r.order, func(o string) bool { return o == k })
	}
}
