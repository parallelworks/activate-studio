package kb

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// A folder of a library downloads as a zip of what the Library shows in
// it: entries hidden by name (a dot first) and the machinery it leaves out
// are left out of the zip too, and a symbolic link is not followed, so the
// zip holds only files under the folder. Its size is checked before the
// first byte is sent, so a folder over the limits is refused with a status
// and not cut off partway.

const (
	// zipMaxFiles and zipMaxBytes bound a folder on this host.
	zipMaxFiles = 50000
	zipMaxBytes = 8 << 30
	// zipMaxRemoteFiles and zipMaxRemoteBytes bound a folder of a library
	// on another system, each of whose files is fetched in turn.
	zipMaxRemoteFiles = 500
	zipMaxRemoteBytes = 1 << 30
)

// zipFile is a file going into a folder's zip: its name inside the zip,
// and where it is read from.
type zipFile struct {
	name string
	abs  string   // a file on this host
	root string   // the folder of the library it is in
	rel  string   // a file of a library elsewhere, by its path in the library
	lib  *Library // that library, where a zip holds files of several
	size int64
	mod  time.Time
}

// zipName is the zip's name for the folder at rel: the folder's name, or
// the library's for its top.
func zipName(lib Library, rel string) string {
	base := path.Base(strings.Trim(filepath.ToSlash(rel), "/"))
	if base == "." || base == "/" || base == "" {
		base = lib.Label
	}
	if base == "" {
		base = "library"
	}
	return base
}

// localFolderFiles is what goes into the zip of the folder abs on this
// host, under name; root is the library's folder.
func localFolderFiles(root, abs, name string) ([]zipFile, error) {
	var out []zipFile
	var total int64
	err := filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// A folder that cannot be read is left out, as the Library
			// leaves out what it cannot list.
			if d != nil && d.IsDir() && p != abs {
				return fs.SkipDir
			}
			return nil
		}
		if p == abs {
			return nil
		}
		if d.IsDir() && reach.Check(root, p) != nil {
			return fs.SkipDir
		}
		if HiddenName(d.Name()) || Excluded(d.Name(), d.IsDir()) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() || ownfile.At(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(abs, p)
		total += info.Size()
		out = append(out, zipFile{name: name + "/" + filepath.ToSlash(rel), abs: p, root: root, size: info.Size(), mod: info.ModTime()})
		if len(out) > zipMaxFiles || total > zipMaxBytes {
			return errTooBig
		}
		return nil
	})
	return out, err
}

var errTooBig = Error(413, "this folder is over %s files or %d GB, too large to download as a zip; download the folders inside it one at a time", apierr.Count(zipMaxFiles), zipMaxBytes>>30)

// remoteFolderFiles is what goes into the zip of the folder rel of a
// library on another system, from its index.
func (m *Module) remoteFolderFiles(r *http.Request, lib Library, rel, name string) ([]zipFile, error) {
	var out []zipFile
	var total int64
	var walk func(dir string) error
	walk = func(dir string) error {
		list, err := m.remoteTree(r, lib, dir, false)
		if err != nil {
			return err
		}
		for _, e := range list {
			isDir := e.Type == "dir"
			if HiddenName(e.Name) || Excluded(e.Name, isDir) {
				continue
			}
			child := strings.TrimPrefix(path.Join(dir, e.Name), "/")
			if isDir {
				if err := walk(child); err != nil {
					return err
				}
				continue
			}
			total += e.Size
			inside := strings.TrimPrefix(strings.TrimPrefix(child, strings.Trim(rel, "/")), "/")
			f := zipFile{name: name + "/" + inside, rel: child, size: e.Size}
			if e.Mtime > 0 {
				f.mod = time.Unix(e.Mtime, 0)
			}
			out = append(out, f)
			if len(out) > zipMaxRemoteFiles || total > zipMaxRemoteBytes {
				return Error(413, "this folder is over %s files or %d GB, too large to download as a zip from %s; download the folders inside it one at a time", apierr.Count(zipMaxRemoteFiles), zipMaxRemoteBytes>>30, lib.Label)
			}
		}
		return nil
	}
	if err := walk(strings.Trim(rel, "/")); err != nil {
		return nil, err
	}
	return out, nil
}

// zipOrSize answers what a folder's zip would hold, for check=1, which the
// Library asks before it starts the download, so a folder over the limits
// is refused with a notice and not saved as a file holding the error; and
// otherwise sends the zip.
func (m *Module) zipOrSize(w http.ResponseWriter, r *http.Request, lib Library, name string, files []zipFile) error {
	if qs(r, "check") != "1" {
		return m.sendZip(w, r, lib, name, files)
	}
	var bytes int64
	for _, f := range files {
		bytes += f.size
	}
	writeJSON(w, 200, map[string]any{"name": name + ".zip", "files": len(files), "bytes": bytes})
	return nil
}

// sendZip writes files as a zip named name.zip. Once the first byte is
// sent the status stands, so a file that cannot be read then is left out
// and the zip is finished without it. Read as the person (AsPerson), the
// files are first checked as them in one call on their system, within
// FirstFileLimit; the zip is refused with the first file's reason where
// none may be read, and otherwise holds those that open, with a note at
// its end naming each file left out and why. A failure of the system or
// the connection, where the file's own failure would say it may not be
// read or is not there, stops the download there: the files after it are
// not tried.
func (m *Module) sendZip(w http.ResponseWriter, r *http.Request, lib Library, name string, files []zipFile) error {
	open := func(f zipFile) (io.ReadCloser, Library, error) {
		from := lib
		if f.lib != nil {
			from = *f.lib
		}
		if f.abs != "" {
			fh, err := reach.Open(f.root, f.abs)
			if err != nil {
				return nil, from, err
			}
			return fh, from, nil
		}
		_, data, err := LibraryResolver.Download(r, from, f.rel)
		if err != nil {
			return nil, from, err
		}
		return io.NopCloser(bytes.NewReader(data)), from, nil
	}
	personal := lib.AsPerson
	for _, f := range files {
		personal = personal || f.lib != nil && f.lib.AsPerson
	}
	var first io.ReadCloser
	var left []string
	if personal && len(files) > 0 {
		// firstSaid is what a folder none of whose files open is refused
		// with: its first file's reason.
		var firstSaid error
		said, err := m.filesAsPerson(r, lib, name, files)
		if err != nil {
			return err
		}
		keep := files[:0:0]
		for i, f := range files {
			if said[i] == nil {
				keep = append(keep, f)
				continue
			}
			if firstSaid == nil {
				firstSaid = said[i]
			}
			left = append(left, f.name+": "+leftOutWhy(said[i]))
		}
		files = keep
		for first == nil && len(files) > 0 {
			src, from, err := open(files[0])
			if err == nil {
				first = src
				break
			}
			if r.Context().Err() != nil {
				return r.Context().Err()
			}
			said := asPersonErr(r, from, notFound(err))
			if !fileFailure(said) {
				return said // the system, not the file
			}
			if firstSaid == nil {
				firstSaid = said
			}
			left = append(left, files[0].name+": "+leftOutWhy(said))
			files = files[1:]
		}
		if first == nil {
			return firstSaid
		}
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition(name+".zip"))
	w.WriteHeader(200)
	z := zip.NewWriter(w)
	for i, f := range files {
		if r.Context().Err() != nil {
			break
		}
		src := first
		if i > 0 || src == nil {
			var from Library
			var err error
			if src, from, err = open(f); err != nil {
				if !personal {
					continue
				}
				said := asPersonErr(r, from, notFound(err))
				left = append(left, f.name+": "+leftOutWhy(said))
				if !fileFailure(said) {
					// The system, not the file: the rest are not tried.
					for _, g := range files[i+1:] {
						left = append(left, g.name+": not tried, as the system stopped answering")
					}
					break
				}
				continue
			}
		}
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		if !f.mod.IsZero() {
			hdr.Modified = f.mod
		}
		dst, err := z.CreateHeader(hdr)
		if err == nil {
			_, err = io.Copy(dst, src)
		}
		src.Close()
		if err != nil {
			break
		}
	}
	if len(left) > 0 {
		if dst, err := z.Create(leftOutName); err == nil {
			io.WriteString(dst, "These files are in the folder but could not be read as you, so they are not in this download:\n\n"+strings.Join(left, "\n")+"\n")
		}
	}
	return z.Close()
}

// FirstFileLimit is how long the check of a download's files as the
// person may take before the download is refused.
var FirstFileLimit = 30 * time.Second

// filesAsPerson is, for each of files, why it is left out of a download
// read as the person before any is tried: nil where it may be read, or
// is not checked (a file of this server, a library read as the Studio).
// The files of each library read as the person are checked in one call
// on their system (FilesAsPerson) within FirstFileLimit; an error is a
// check that failed, which refuses the download.
func (m *Module) filesAsPerson(r *http.Request, lib Library, name string, files []zipFile) ([]error, error) {
	said := make([]error, len(files))
	if FilesAsPerson == nil {
		return said, nil
	}
	type group struct {
		lib  Library
		at   []int
		rels []string
	}
	var groups []*group
	byRoot := map[string]*group{}
	for i, f := range files {
		from := lib
		if f.lib != nil {
			from = *f.lib
		}
		if f.abs != "" || !from.AsPerson {
			continue
		}
		g := byRoot[from.IndexRoot]
		if g == nil {
			g = &group{lib: from}
			byRoot[from.IndexRoot] = g
			groups = append(groups, g)
		}
		g.at = append(g.at, i)
		g.rels = append(g.rels, f.rel)
	}
	ctx, cancel := context.WithTimeout(r.Context(), FirstFileLimit)
	defer cancel()
	in := r.WithContext(ctx)
	for _, g := range groups {
		got, err := FilesAsPerson(in, g.lib, g.rels)
		switch {
		case err == nil && len(got) != len(g.rels):
			return nil, apierr.New(http.StatusBadGateway, "The files of %s could not be checked as you, so nothing was sent. Try again in a moment.", name)
		case err == nil:
		case r.Context().Err() != nil:
			return nil, r.Context().Err()
		case ctx.Err() != nil:
			return nil, apierr.New(http.StatusGatewayTimeout, "The files of %s could not be checked as you within %d seconds, so nothing was sent. Try again in a moment.", name, int(FirstFileLimit/time.Second))
		default:
			return nil, err
		}
		for j, i := range g.at {
			switch got[j] {
			case 'r':
			case 'd':
				said[i] = asPersonErr(r, g.lib, Error(http.StatusForbidden, "permission denied"))
			default:
				said[i] = asPersonErr(r, g.lib, Error(http.StatusNotFound, "no such file"))
			}
		}
	}
	return said, nil
}

// fileFailure is whether said, a reading as the person's sentence, is the
// file's (it may not be read, it is not there) and not the system's or
// the connection's.
func fileFailure(said error) bool {
	var ae *apierr.Error
	return errors.As(said, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusNotFound)
}

// leftOutName is the note at the end of a zip read as the person that
// names the files left out of it.
const leftOutName = "Left out of this download.txt"

// leftOutWhy is why a file was left out of a zip read as the person, from
// asPersonErr's sentence for it.
func leftOutWhy(err error) string {
	var ae *apierr.Error
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusNotFound:
			return "it is no longer there"
		case http.StatusForbidden:
			return "you may not read it"
		}
	}
	return err.Error()
}
