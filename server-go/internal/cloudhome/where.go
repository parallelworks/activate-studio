package cloudhome

import (
	"path"
	"strconv"
	"strings"
)

// Where is what is known of one cluster for a person: whether it is a cloud
// cluster, their home there, whether home is on shared storage, and a
// folder of their own on storage that outlives the cluster ("" for none).
type Where struct {
	Cluster    string
	Cloud      bool
	Home       string
	HomeShared bool
	// Storage is <mount>/<account> on the first shared storage mounted
	// there that is theirs to write in; Kind and Mount name that storage.
	Storage, Kind, Mount string
}

// AtRisk is whether a folder there, as written (~/x, $HOME/x or absolute),
// can be lost: under home on a cloud cluster whose home is
// not itself on shared storage.
func (w *Where) AtRisk(p string) bool {
	if w == nil || !w.Cloud || w.HomeShared || p == "" {
		return false
	}
	if p == "~" || strings.HasPrefix(p, "~/") || p == "$HOME" || strings.HasPrefix(p, "$HOME/") {
		return true
	}
	return w.Home != "" && Under(path.Clean(p), w.Home)
}

// Lasting is the folder name under storage that outlives the cluster, for
// a default the Studio would otherwise put under home; "" where home is
// as lasting, or there is no such storage.
func (w *Where) Lasting(name string) string {
	if w == nil || !w.Cloud || w.HomeShared || w.Storage == "" {
		return ""
	}
	return strings.TrimRight(w.Storage, "/") + "/" + name
}

// lost is when what is on a cloud cluster's own disks can be lost.
const lost = "and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed."

// Fate is what can happen to home on a cloud cluster, in one sentence.
func Fate(cluster string) string {
	return cluster + " is a cloud cluster: home there is on its own disks " + lost
}

// StoreFate is Fate for pw code's sessions, which it keeps under home.
func StoreFate(cluster string) string {
	return cluster + " is a cloud cluster: home there, where pw code keeps its sessions, is on its own disks " + lost
}

// StorageName is how a note names the storage: "NFS at /shared".
func (w *Where) StorageName() string {
	k := w.Kind
	if k == "bucket" {
		k = "a bucket"
	}
	if k == "" {
		k = "storage"
	}
	return k + " at " + w.Mount
}

// Gone is one line for a folder on machine that is not there: "is gone"
// where the Studio knew it (it made or opened it), else "does not exist";
// with why, where it was under home on a cloud cluster.
func Gone(folder, machine string, known bool, w *Where) string {
	s := folder + " on " + machine
	if known {
		s += " is gone."
	} else {
		s += " does not exist."
	}
	if w.AtRisk(folder) {
		s += " " + Fate(machine)
	}
	return s
}

// StoreGone is one line for pw code sessions the Studio opened on machine
// that its pw code no longer has, n of them ("This session" for one that is
// asked for), with why on a cloud cluster: pw code keeps them under home.
func StoreGone(n int, machine string, w *Where) string {
	s := "This pw code session is no longer on " + machine + "."
	if n > 1 {
		s = strconv.Itoa(n) + " pw code sessions this Studio opened are no longer on " + machine + "."
	} else if n == 1 {
		s = "A pw code session this Studio opened is no longer on " + machine + "."
	}
	if w != nil && w.Cloud && !w.HomeShared {
		s += " " + StoreFate(machine)
	}
	return s
}
