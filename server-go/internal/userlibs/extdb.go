package userlibs

import (
	"context"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The GUFI common external database preview (docs/EXTDB-PREVIEW.md) for a
// library the Studio builds on another system. With the preview on, or
// once the library was written so, its build there writes the index with
// gufi_dir2index as always and then moves the text, and the vectors, out
// of the Studio's tables in each db.db into shards beside it, with the
// spread tree, artifact and record in <index folder>/.extdb on that system
// (studio-remote extdb, build_run.sh). An index built before converts in
// place with Write now (extdb_run.sh), from what it holds: no file is read
// again. Where the system's GUFI cannot read the shards, the index keeps
// the Studio's tables and its build says why.

// ExtdbVectorsEnv, read as the GUFI preview's own (libapi.ExtdbVectorsEnv),
// set to 0, leaves a library's vectors out of a conversion: they stay in
// the Studio's tables (gvec) beside its text in the shards.
const ExtdbVectorsEnv = "EXTDB_VECTORS"

func extVectors() bool { return os.Getenv(ExtdbVectorsEnv) != "0" }

// extDirName is the library's folder for the preview there, in its index
// folder beside the tree gufi_dir2index writes.
const extDirName = ".extdb"

// extRequest is what a build there is asked to write.
type extRequest struct {
	On   bool
	Fsid string
}

// extFor is what a library's next build writes: GUFI's format with the
// preview on or once it was written so, under the file system id it was
// first written with.
func (m *Module) extFor(d *libraries.UserDef) extRequest {
	r := extRequest{On: m.ExtPreview != nil && m.ExtPreview()}
	if d != nil && d.Ext != nil {
		r.On = r.On || d.Ext.Converted
		r.Fsid = d.Ext.Fsid
	}
	return r
}

// extArgs are build_run.sh's ext, extvec and fsid.
func (r extRequest) args() []string {
	on, vec := "", ""
	if r.On {
		on = "1"
		if extVectors() {
			vec = "1"
		}
	}
	return []string{on, vec, r.Fsid}
}

// extOf is the library's record after a build or conversion whose
// manifest says what it wrote ("extdb"); old where it says nothing.
func extOf(mf *jsonv.Object, old *libraries.RemoteExt, indexDir string) *libraries.RemoteExt {
	e := jsonv.Obj(get(mf, "extdb"))
	format := jsonv.Str(get(e, "format"))
	if format != "ext" && format != "studio" {
		return old
	}
	n := libraries.RemoteExt{Format: format, Dir: jsonv.Str(get(e, "dir")), Fsid: jsonv.Str(get(e, "fsid")), WrittenAt: jsonv.Str(get(e, "writtenAt")),
		Files: int(orZero(get(e, "files"))), Shards: int(orZero(get(e, "shards"))), Vectors: int(orZero(get(e, "vectors"))), Chunks: int(orZero(get(e, "chunks"))),
		VectorsKept: get(e, "vectorsKept") == true, Why: jsonv.Str(get(e, "why"))}
	if n.Why == "" {
		n.Why = jsonv.Str(get(e, "error"))
	}
	if old != nil {
		n.Converted = old.Converted
		if n.Fsid == "" {
			n.Fsid = old.Fsid
		}
		if format == "studio" {
			n.WrittenAt = old.WrittenAt
		}
	}
	if n.Dir == "" && indexDir != "" {
		n.Dir = strings.TrimRight(indexDir, "/") + "/" + extDirName
	}
	n.Converted = n.Converted || format == "ext"
	return &n
}

// extGap is the line a build's row shows when it kept the Studio's format
// though GUFI's was asked for.
func extGap(mf *jsonv.Object) string {
	e := jsonv.Obj(get(mf, "extdb"))
	if jsonv.Str(get(e, "format")) != "studio" {
		return ""
	}
	why := jsonv.Str(get(e, "why"))
	if why == "" {
		why = "the conversion did not finish"
	}
	return "Kept in the Studio's format, not GUFI's: " + why
}

// ExtRemote is one of the viewer's libraries built on another system, as
// Feature previews lists it.
type ExtRemote struct {
	ID, Label, Host string
	// Index is its GUFI index there, Dir its spread tree's folder,
	// artifact and record there.
	Index, Dir string
	Ext        *libraries.RemoteExt
	// Writing: its Write now runs; Building: it is being built.
	Writing, Building bool
}

// ExtRemotes are the viewer's libraries built on other systems.
func (m *Module) ExtRemotes(r *http.Request) []ExtRemote {
	w, err := m.whoOf(r)
	if err != nil {
		return nil
	}
	owner := w.owner()
	if owner == "" {
		return nil
	}
	var out []ExtRemote
	for _, d := range m.load(owner) {
		// Built by the viewer, not shared with them.
		if d.Build == nil || deref(d.IndexRoot) == "" || d.Shared != nil {
			continue
		}
		busy := d.State == "building" || d.State == "updating"
		host := remote.SiteName(d.Site)
		if d.IsSSH() && d.Destination != nil {
			host = *d.Destination
		}
		e := ExtRemote{ID: d.ID, Label: d.ShownLabel(m.Users.AuthEnabled), Host: host, Index: *d.IndexRoot,
			Dir: path.Join(d.Build.IndexDir, extDirName), Ext: d.Ext, Writing: busy && d.Build.Convert, Building: busy && !d.Build.Convert}
		if d.Ext != nil && d.Ext.Dir != "" {
			e.Dir = d.Ext.Dir
		}
		out = append(out, e)
	}
	return out
}

// HasExtRemote says whether id is one of the viewer's libraries built on
// another system.
func (m *Module) HasExtRemote(r *http.Request, id string) bool {
	for _, e := range m.ExtRemotes(r) {
		if e.ID == id {
			return true
		}
	}
	return false
}

// ConvertRemote is Write now for one of the viewer's libraries built on
// another system: its index there is written in GUFI's format in place,
// with the viewer's own session and key, followed as an index job.
func (m *Module) ConvertRemote(r *http.Request, id string) error {
	w, err := m.whoOf(r)
	if err != nil {
		return err
	}
	owner := w.owner()
	d := find(m.load(owner), id)
	if d == nil || d.Build == nil || deref(d.IndexRoot) == "" {
		return apierr.New(404, "no library %s is built on another system for you", id)
	}
	if !m.extFor(d).On {
		return apierr.New(409, "Turn on the GUFI common external database preview first.")
	}
	if d.State == "building" || d.State == "updating" {
		return apierr.New(409, "%s is being built; it is written when its build ends.", d.ShownLabel(m.Users.AuthEnabled))
	}
	if d.Ext.ExtText() {
		// Its next build writes it again, vectors and all.
		return apierr.New(409, "%s is already in GUFI's format there; Rebuild writes it again.", d.ShownLabel(m.Users.AuthEnabled))
	}
	if d.IsSSH() && !w.sshAllowed() {
		return errSSHSingle()
	}
	ctx := r.Context()
	site, key, err := m.sessionOf(w, owner, d)
	if err != nil {
		return err
	}
	build := *d.Build
	build.ID, build.StartedAt, build.Convert = newBuildID(d.ID), isoNow(), true
	build.Progress = &libraries.BuildProgress{Phase: phaseLabel["extdb"]}
	if err := m.startConvert(ctx, site, key, d, &build); err != nil {
		return err
	}
	if m.update(owner, id, func(x *libraries.UserDef) { x.State, x.Build = "updating", &build }) == nil {
		return apierr.New(404, "no such library")
	}
	m.follow(w, owner, id)
	return nil
}

// startConvert starts extdb_run.sh there, sending the helper first where
// the system does not have this version of it.
func (m *Module) startConvert(ctx context.Context, site, key string, d *libraries.UserDef, b *libraries.RemoteBuild) error {
	out := ""
	if probe, err := m.Pool.Run(ctx, site, key, []string{"sh", "-c", embedProbe}, 60*time.Second); err == nil {
		out = probe.Stdout
	}
	kv := keyValues(out)
	platform := helperPlatform(kv["platform"])
	tools := m.toolsVersion(platform)
	send := tools != "" && !fieldsHave(kv["tools"], tools)
	sending := ""
	if send {
		sending = tools
	}
	bin := deref(d.GufiBin)
	if bin == "" {
		bin = b.GufiBin
	}
	src := deref(d.SourceRoot)
	if src == "" {
		src = b.SourceRoot
	}
	ext := m.extFor(d).args()
	// The endpoint the conversion embeds with, where the library's model is
	// one: written 0600 there, never on a command line. Without one the
	// file is emptied, so no earlier run's key is sourced.
	model, cfg, ok := m.buildEndpoint()
	if err := m.sendEmbedEnv(ctx, site, key, b.ID, model, cfg, ok); err != nil {
		return apierr.New(502, "The embedding endpoint could not be set up on %s: %s", remote.SiteName(site), err.Error())
	}
	res, err := m.Pool.Run(ctx, site, key, []string{"bash", "-c", buildStart, "_", b.ID, extdbRun, sending, "",
		bin, b.IndexDir, *d.IndexRoot, tools, src, ext[1], ext[2]}, 60*time.Second)
	if err != nil {
		return err
	}
	if res.Code != 0 || !strings.Contains(res.Stdout, "started") {
		return apierr.New(502, "Writing GUFI's format could not be started on %s: %s", remote.SiteName(site), lastOrExit(res.Stderr, res.Code))
	}
	if send {
		go m.sendTools(remote.Carry(context.Background(), ctx), site, key, platform, tools)
	}
	return nil
}
