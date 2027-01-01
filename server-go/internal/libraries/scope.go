package libraries

import (
	"context"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// All names every library a viewer can read.
const All = "all"

// ScopeIDs is scopeIds: nil for none (the main folder), ["all"] for every
// library, else the ids named, each once, in order.
func ScopeIDs(params []string) (all bool, ids []string) {
	seen := map[string]bool{}
	for _, p := range params {
		for _, s := range strings.Split(p, ",") {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if strings.ToLower(s) == All {
				all = true
			}
			if !seen[s] {
				seen[s] = true
				ids = append(ids, s)
			}
		}
	}
	if all {
		return true, nil
	}
	return false, ids
}

// SeveralLibraries is severalLibraries.
func SeveralLibraries(params []string) bool {
	all, ids := ScopeIDs(params)
	return all || len(ids) > 1
}

// Scope is scopeWithOmitted: the libraries a request means, and those left
// out for having no index to answer from. One library named alone is asked
// anyway; among several, such a library is named instead.
//
// ctx is the request's: where it may not reach the shared library
// (internal/foldergate), a scope that names it is refused (Get, Find).
func (r *Registry) Scope(ctx context.Context, params []string, viewer Viewer, primaryLabel string) ([]Library, []Omission, error) {
	all, ids := ScopeIDs(params)
	if !all && len(ids) == 0 {
		l, err := r.Get(ctx, "", primaryLabel, viewer)
		return []Library{l}, nil, err
	}
	if !all && len(ids) == 1 {
		l, err := r.Find(ctx, ids[0], primaryLabel, viewer)
		return []Library{l}, nil, err
	}
	var named []Library
	var om Omissions
	if all {
		// Every library, listed: a list reads nothing of the shared
		// library, and each reader of it asks (Reachable) before it reads,
		// so a request closed to the shared library still finds its own.
		named = r.List(primaryLabel, viewer)
	} else {
		// Several named: where the request may not reach the shared
		// library, it is left out with the gate's sentence and the others
		// are kept; it is not returned. Named alone, it is refused above.
		closed := foldergate.Require(ctx, r.foldersOn())
		for _, id := range ids {
			l, err := r.Find(ctx, id, primaryLabel, viewer)
			if err != nil {
				if p, ok := r.namesShared(id, primaryLabel, viewer); ok && closed != nil {
					om.Add(Omission{ID: p.ID, Label: p.Label, Reason: closed.Error()})
					continue
				}
				return nil, nil, err
			}
			named = append(named, l)
		}
	}
	var libs []Library
	for _, l := range named {
		if l.Caps.Index || l.Primary {
			libs = append(libs, l)
			continue
		}
		if g := r.Gap(l, false, false); g != nil {
			om.Add(*g)
		} else {
			om.Add(Omission{ID: l.ID, Label: l.Label, Reason: "index not found"})
		}
	}
	return libs, om.Items(), nil
}

// MeaningSearched is meaningSearched.
func (r *Registry) MeaningSearched(l Library) bool {
	// Vectors in its external databases (GUFI's ext_vectors) are searched;
	// a bucket library has them from its text pass, whatever its depth.
	if l.Caps.ExtVectors && (l.Bucket != nil || l.Meaning != "off") {
		return true
	}
	if l.Meaning == "off" {
		return false
	}
	if l.Primary && l.Meaning != "" {
		return true
	}
	return !r.Lacks(l, "vectors")
}

// WordsSearched is wordsSearched.
func (r *Registry) WordsSearched(l Library) bool {
	if l.Caps.FullText {
		return true
	}
	if l.Primary {
		return l.Depth != "names"
	}
	if l.Depth == "names" {
		return l.Caps.FullText
	}
	return !r.Lacks(l, "fullText")
}

// namesShared is the shared library where id names it as Find reads an id
// or a name: a lookup alone, which reads nothing of it.
func (r *Registry) namesShared(id, primaryLabel string, viewer Viewer) (Library, bool) {
	libs := r.List(primaryLabel, viewer)
	want := foldergate.FindID(id)
	for _, l := range libs {
		if l.ID == want {
			return l, l.Primary
		}
	}
	l, ok := byName(libs, strings.TrimSpace(id))
	return l, ok && l.Primary
}
