package transfers

import (
	"context"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A place is named by its label. Where another place has the same one (a
// saved location and the copy library made of it), it is said with what it
// is and its computer: "Lab seals (saved location on ada@storage-lab1)".
// Settings, Transfers says the same (web/src/transferApi.ts, placesReady).

// kindWords is what a location of each kind is called.
var kindWords = map[string]string{
	KindLibrary: "library", KindComputer: "folder", KindCluster: "cluster", KindSaved: "saved location",
	KindHost: "home folder", KindConduit: "CONDUIT mount", KindRclone: "rclone remote",
}

// which is what a location is and where, from its id and its detail.
func which(id, detail string) string {
	kind, _, _ := strings.Cut(id, ":")
	is := kindWords[kind]
	if is == "" {
		is = "location"
	}
	if at, _, more := strings.Cut(detail, ", "); more && (kind == KindLibrary || kind == KindSaved || kind == KindHost || kind == KindComputer) {
		is += " on " + strings.TrimPrefix(at, "on ")
	}
	return is
}

// Named says of the viewer's locations which is meant, where two have one
// name: known by id, without asking any computer.
type Named struct {
	detail map[string]string
	ids    map[string]map[string]bool // by label, folded
}

func fold(label string) string { return strings.ToLower(strings.TrimSpace(label)) }

func (n *Named) add(id, label, detail string) {
	if n.ids[fold(label)] == nil {
		n.ids[fold(label)] = map[string]bool{}
	}
	n.ids[fold(label)][id] = true
	if detail != "" {
		n.detail[id] = detail
	}
}

// Named is the viewer's libraries, saved locations and folders by name.
func (s *Service) Named(ctx context.Context, v Viewer) *Named {
	n := &Named{detail: map[string]string{}, ids: map[string]map[string]bool{}}
	for _, l := range append(s.all(ctx, v, KindLibrary), s.computer(v)...) {
		n.add(l.ID, l.Label, l.Detail)
	}
	if !v.AuthOn {
		for _, sl := range s.settingsFor(v).SavedLocations {
			detail := ""
			if site, err := sl.site(); err == nil {
				detail = remote.SiteName(site) + ", " + sl.Root
			}
			n.add(KindSaved+":"+sl.ID, sl.Label, detail)
		}
	}
	return n
}

// Which is what the location id, named label, is and where, "" where no
// other place has that name.
func (n *Named) Which(id, label string) string {
	for other := range n.ids[fold(label)] {
		if other != id {
			return which(id, n.detail[id])
		}
	}
	return ""
}

// Label is label, with Which after it where another place has it too.
func (n *Named) Label(id, label string) string {
	if w := n.Which(id, label); w != "" {
		return label + " (" + w + ")"
	}
	return label
}

// ends says of a transfer's two ends which place each is, where its name
// is another's too.
func (n *Named) ends(from, to *End) {
	from.Which, to.Which = n.Which(from.Location, from.Label), n.Which(to.Location, to.Label)
	if from.Location != to.Location && fold(from.Label) == fold(to.Label) {
		// One of them may be gone from the list since.
		from.Which, to.Which = which(from.Location, n.detail[from.Location]), which(to.Location, n.detail[to.Location])
	}
}
