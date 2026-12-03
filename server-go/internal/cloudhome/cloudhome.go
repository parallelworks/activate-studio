// Package cloudhome says when a folder under home is at risk: on a cloud
// cluster the platform provisions (aws-slurm, google-slurm, azure-slurm and
// so on), home is on the controller's disks, which stopping the cluster
// keeps and destroying it deletes. A system the platform only connects to
// ("existing") keeps its home as its owners keep it.
//
// It also reads the mounts of a host for storage that outlives the
// cluster: NFS, Lustre and other shared file systems, and buckets mounted
// with FUSE. Storage attached to the cluster on the platform is mounted so.
package cloudhome

import (
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
)

// cloudRe is a platform type or cloud provider of a provisioned cluster.
var cloudRe = regexp.MustCompile(`^(aws|google|gcp|azure|oci|openstack)(\b|-|_|$)`)

// IsCloud says whether a cluster of the platform's type typ (pw clusters
// ls: "aws-slurm", "existing") or cloud csp ("aws") is a cloud cluster.
func IsCloud(typ, csp string) bool {
	t, c := strings.ToLower(strings.TrimSpace(typ)), strings.ToLower(strings.TrimSpace(csp))
	if t == "existing" || strings.HasPrefix(t, "managed") {
		return false
	}
	return cloudRe.MatchString(t) || cloudRe.MatchString(c)
}

// StudioProvider is the platform's provider of the resource the Studio was
// started on (deploy/workflow.yaml sets STUDIO_CLUSTER_PROVIDER from the
// resource input), or "" where it was not started so.
func StudioProvider() string { return strings.TrimSpace(os.Getenv("STUDIO_CLUSTER_PROVIDER")) }

// Mount is one file system a host has mounted.
type Mount struct {
	Path   string `json:"path"`
	FSType string `json:"fs"`
	// Kind is how the note names it: NFS, Lustre, a bucket, or its type.
	Kind string `json:"kind"`
}

// fuseBuckets are the FUSE file systems that mount an object store.
var fuseBuckets = map[string]bool{
	"gcsfuse": true, "s3fs": true, "blobfuse": true, "blobfuse2": true, "mountpoint-s3": true,
	"goofys": true, "rclone": true, "geesefs": true, "juicefs": true, "s3backer": true,
}

// shared is the kind of a network or shared file system of type fstype
// mounted from source, or "" for one that is not.
func shared(fstype, source string) string {
	t := strings.ToLower(fstype)
	switch {
	case strings.HasPrefix(t, "nfs"):
		return "NFS"
	case t == "lustre":
		return "Lustre"
	case t == "beegfs", t == "gpfs", t == "cifs", t == "smb3", t == "panfs", t == "wekafs", strings.HasPrefix(t, "ceph"):
		return fstype
	case strings.HasPrefix(t, "fuse."):
		if fuseBuckets[strings.TrimPrefix(t, "fuse.")] {
			return "bucket"
		}
	case t == "fuse":
		// mountpoint-s3 mounts as plain fuse, naming itself as the source.
		if s := strings.ToLower(source); fuseBuckets[s] || strings.HasPrefix(s, "mountpoint-s3") {
			return "bucket"
		}
	}
	return ""
}

// unescape is a /proc/mounts field, whose spaces, tabs and backslashes are
// written as octal.
func unescape(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

// Parse reads /proc/mounts text: every mount, in order.
func Parse(text string) []Mount {
	var out []Mount
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || !strings.HasPrefix(f[1], "/") {
			continue
		}
		out = append(out, Mount{Path: unescape(f[1]), FSType: f[2], Kind: shared(f[2], f[0])})
	}
	return out
}

// Shared is the mounts among all that are shared storage, outside home and
// outside the system's own folders, NFS and Lustre before buckets.
func Shared(all []Mount, home string) []Mount {
	var out []Mount
	seen := map[string]bool{}
	for _, m := range all {
		if m.Kind == "" || seen[m.Path] || m.Path == "/" || Under(m.Path, home) || system(m.Path) {
			continue
		}
		seen[m.Path] = true
		out = append(out, m)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Kind != "bucket" && out[j].Kind == "bucket" })
	return out
}

// system is a folder of the system's own, never offered for a library.
func system(p string) bool {
	for _, s := range []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc", "/usr", "/var/lib", "/snap"} {
		if Under(p, s) {
			return true
		}
	}
	return false
}

// HomeShared says whether home is itself on shared storage: the mount it
// is on is one, so it outlives the cluster.
func HomeShared(all []Mount, home string) bool {
	if home == "" {
		return false
	}
	best, kind := "", ""
	for _, m := range all {
		if Under(home, m.Path) && len(m.Path) >= len(best) {
			best, kind = m.Path, m.Kind
		}
	}
	return kind != ""
}

// Under says whether p is dir or inside it. Both are absolute paths.
func Under(p, dir string) bool {
	if p == "" || dir == "" {
		return false
	}
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

// InHome says whether p, as written (~, ~/x, $HOME/x or absolute), is under
// home.
func InHome(p, home string) bool {
	p = strings.TrimSpace(p)
	switch {
	case p == "~" || p == "$HOME" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "$HOME/"):
		return true
	case home == "":
		return false
	}
	return Under(p, home)
}

// StudioNote is where the Studio keeps its settings, chats and libraries
// (dir, INDEX_BASE) when that is under home on the cloud cluster it was
// started on, with the shared storage mounted there; nil where it is not,
// or home there is itself on shared storage.
func StudioNote(dir string) map[string]any {
	if !IsCloud(StudioProvider(), "") || dir == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || !Under(dir, home) {
		return nil
	}
	b, _ := os.ReadFile("/proc/mounts")
	all := Parse(string(b))
	if HomeShared(all, home) {
		return nil
	}
	storage := []string{}
	for _, m := range Shared(all, home) {
		storage = append(storage, m.Path)
	}
	return map[string]any{"path": dir, "storage": storage}
}
