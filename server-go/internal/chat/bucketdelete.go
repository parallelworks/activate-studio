package chat

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// delete_kb_files in a person's own bucket library: its paths name the
// library first ("<library>/notes/a.md"), every one of them in that one
// library, and as in the main library only files, each checked before the
// card lists it. The objects are deleted in the bucket as the person.

// bucketDeletePlace is the bucket library a delete's paths name, with each
// path in it; ok is false when the first names none.
func (m *Module) bucketDeletePlace(r *http.Request, paths []string) (p place, rels []string, ok bool, problem string) {
	if len(paths) == 0 {
		return place{}, nil, false, ""
	}
	first, _, found := m.splitNamed(r, paths[0])
	if !found {
		// A Read only library named at the front: refused with its
		// reason, not looked for in the main library.
		if q, err := m.readOnlyAt(r, paths[0], false); err != nil {
			return q, nil, true, err.Error()
		}
	}
	// A bucket library, or a library of a folder on this computer that
	// the person writes in: the same files-only delete through its own
	// operations.
	if !found || !first.lib.Bucket && !(first.lib.Local && first.space) {
		return place{}, nil, false, ""
	}
	if !first.space {
		if err := first.writable(); err != nil {
			return first, nil, true, err.Error()
		}
	}
	for _, raw := range paths {
		q, rel, found := m.splitNamed(r, raw)
		if !found || q.id() != first.id() {
			return first, nil, true, "One call deletes in one library: " + paths[0] + " and " + raw + " are in different ones."
		}
		rels = append(rels, rel)
	}
	return first, rels, true, ""
}

// deleteNamesReadOnly is the refusal for a delete whose library argument,
// one the tool does not take, names a library the person may only read:
// its paths are not then looked for in the main library.
func (m *Module) deleteNamesReadOnly(r *http.Request, args string) string {
	var v map[string]any
	if json.Unmarshal([]byte(args), &v) != nil {
		return ""
	}
	name, _ := v["library"].(string)
	if strings.TrimSpace(name) == "" {
		return ""
	}
	q, ok := m.placeNamed(r, name)
	if !ok || q.lib.Primary {
		return ""
	}
	if err := q.writable(); err != nil {
		return err.Error()
	}
	return ""
}

// prepareBucketDelete is a delete's arguments for its card when they name
// a bucket library; ok is false when they do not.
func (m *Module) prepareBucketDelete(r *http.Request, args string) (prep *Prepared, ok bool) {
	var v map[string]any
	if json.Unmarshal([]byte(args), &v) != nil {
		return nil, false
	}
	paths := pathArgs(v["paths"])
	p, rels, ok, problem := m.bucketDeletePlace(r, paths)
	if !ok {
		return nil, false
	}
	if problem == "" && len(paths) > maxFileOps {
		problem = "At most " + itoaInt(maxFileOps) + " files per call."
	}
	if problem == "" {
		var missing, folders []string
		for i, rel := range rels {
			if p.check(rel) != nil {
				missing = append(missing, paths[i])
				continue
			}
			_, err := p.read(rel, 1)
			switch {
			case errors.Is(err, errIsFolder):
				folders = append(folders, paths[i])
			case errors.Is(err, os.ErrNotExist):
				missing = append(missing, paths[i])
			case err != nil && !errors.Is(err, errTooLarge):
				problem = paths[i] + ": " + err.Error()
			}
		}
		switch {
		case problem != "":
		case len(missing) > 0:
			problem = "Not found in " + p.label() + ": " + strings.Join(missing, ", ") + ". Check the paths with list_kb_dir; nothing was asked."
		case len(folders) > 0:
			problem = "Only files can be deleted, and these are folders: " + strings.Join(folders, ", ") + ". Name the files in them instead."
		}
	}
	if problem != "" {
		return &Prepared{Problem: problem + " Nothing ran."}, true
	}
	list := make([]any, len(paths))
	for i, s := range paths {
		list[i] = s
	}
	obj := jsonobj.New()
	obj.SetValue("paths", list)
	b, _ := jsonobj.Marshal(obj)
	return &Prepared{Args: b, Canonical: string(b)}, true
}

// deleteInBucket runs an approved delete in a bucket library.
func (m *Module) deleteInBucket(r *http.Request, p place, rels []string) (*Outcome, error) {
	deleted, skipped, err := kb.FilesOf(p.lib).Delete(r, p.lib, rels)
	if p.lib.Local && len(deleted) > 0 {
		kb.FilesOf(p.lib).Changed(r, p.lib, deleted)
	}
	lines := make([]string, 0, len(deleted)+len(skipped)+1)
	for _, d := range deleted {
		lines = append(lines, "Deleted "+p.shown(d))
	}
	for _, s := range skipped {
		lines = append(lines, "Skipped "+p.shown(s.Path)+": "+s.Reason)
	}
	if err != nil {
		lines = append(lines, err.Error())
	}
	summary := "deleted " + countOf(len(deleted), "file", "files")
	if len(skipped) > 0 {
		summary += ", skipped " + itoaInt(len(skipped))
	}
	return &Outcome{Result: strings.Join(lines, "\n"), Summary: summary, Failed: len(deleted) == 0}, nil
}
