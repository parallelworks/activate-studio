package chat

import (
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	kbpkg "github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// bucketFake is a bucket library's files, written through kb.BucketFiles:
// a spaceFake that copies and deletes too.
type bucketFake struct{ *spaceFake }

func (s bucketFake) Copy(_ *http.Request, lib kbpkg.Library, rels []string, dest string) ([]kbpkg.Moved, []kbpkg.Skipped, error) {
	var out []kbpkg.Moved
	for _, rel := range rels {
		to := path.Join(dest, path.Base(rel))
		if _, ok := s.files[lib.ID+":"+to]; ok {
			ext := path.Ext(to)
			to = strings.TrimSuffix(to, ext) + " copy" + ext
		}
		s.files[lib.ID+":"+to] = s.files[lib.ID+":"+rel]
		out = append(out, kbpkg.Moved{From: rel, To: to})
	}
	return out, nil, nil
}

func (s bucketFake) Delete(_ *http.Request, lib kbpkg.Library, rels []string) ([]string, []kbpkg.Skipped, error) {
	for _, rel := range rels {
		delete(s.files, lib.ID+":"+rel)
	}
	return rels, nil, nil
}

// The chat's file tools in a person's own bucket library: each goes to the
// bucket's files as the person (kb.BucketFiles), never to My library or the
// main library; a delete is asked first and names the files; a bucket that
// refused a write is read only to them too.
func TestChatWritesInABucketLibrary(t *testing.T) {
	b := newWhereBed(t)
	bucket := bucketFake{&spaceFake{files: map[string]string{"papers:notes/a.md": "# A\n"}, dirs: map[string]bool{"papers:notes": true}}}
	b.space.libs = append(b.space.libs,
		kbpkg.Library{ID: "papers", Label: "Papers", Bucket: true, Writable: true},
		kbpkg.Library{ID: "refused", Label: "Refused", Bucket: true, ReadOnlyWhy: "Read only: the bucket refused a change (AccessDenied). List again, in Settings, tries again."})
	prev := kbpkg.BucketFiles
	kbpkg.BucketFiles = bucket
	t.Cleanup(func() { kbpkg.BucketFiles = prev })
	r := b.req(false)

	out := b.call(r, "c-b", "write_kb_file", `{"library":"Papers","path":"notes/new.md","content":"# New\n"}`)
	if out.Failed || bucket.files["papers:notes/new.md"] != "# New\n" || b.space.files["space-ada:notes/new.md"] != "" || b.inMain("notes/new.md") {
		t.Fatalf("write: %+v", out)
	}
	if bucket.dirs["papers:notes"] && len(bucket.handed) > 0 && bucket.handed[0] != "notes/new.md" {
		t.Errorf("folders made for a bucket's object: %v", bucket.handed)
	}
	out = b.call(r, "c-b", "edit_kb_file", `{"library":"Papers","path":"notes/new.md","edits":[{"find":"New","replace":"Newer"}]}`)
	if out.Failed || bucket.files["papers:notes/new.md"] != "# Newer\n" {
		t.Fatalf("edit: %+v %v", out, bucket.files)
	}
	out = b.call(r, "c-b", "copy_kb_files", `{"paths":["Papers/notes/a.md"],"dest":"Papers/notes"}`)
	if out.Failed || bucket.files["papers:notes/a copy.md"] != "# A\n" {
		t.Fatalf("copy: %+v %v", out, bucket.files)
	}
	out = b.call(r, "c-b", "move_kb_files", `{"paths":["Papers/notes/a copy.md"],"dest":"Papers/"}`)
	if out.Failed || bucket.files["papers:a copy.md"] != "# A\n" {
		t.Fatalf("move: %+v %v", out, bucket.files)
	}

	tools := goTools{m: b.m}
	if p, _ := tools.Prepare(r, "delete_kb_files", `{"paths":["Papers/notes"]}`, ""); !strings.HasPrefix(p.Problem, "Only files can be deleted") {
		t.Errorf("a folder: %+v", p)
	}
	if p, _ := tools.Prepare(r, "delete_kb_files", `{"paths":["Papers/gone.md"]}`, ""); !strings.HasPrefix(p.Problem, "Not found in Papers") {
		t.Errorf("missing: %+v", p)
	}
	prep, _ := tools.Prepare(r, "delete_kb_files", `{"paths":["Papers/a copy.md","Papers/notes/new.md"]}`, "")
	if prep.Problem != "" || prep.Canonical != `{"paths":["Papers/a copy.md","Papers/notes/new.md"]}` {
		t.Fatalf("prepare: %+v", prep)
	}
	args, _ := jsonobj.Parse(prep.Args)
	if res, failed := b.m.runKBTool(r, "delete_kb_files", args); failed || !strings.Contains(res, "Deleted Papers/a copy.md") {
		t.Fatalf("delete: %s", res)
	}
	if _, ok := bucket.files["papers:notes/new.md"]; ok || b.space.files["space-ada:notes/idea.md"] == "" || !b.inMain("team/plan.md") {
		t.Fatalf("after the delete: %v", bucket.files)
	}

	// Read only after a refusal: said, and nothing handed to the store.
	n := len(bucket.handed)
	out = b.call(r, "c-b", "write_kb_file", `{"library":"Refused","path":"x.md","content":"x"}`)
	if !out.Failed || !strings.Contains(out.Result+out.Summary, "read only") || len(bucket.handed) != n || b.inMain("x.md") {
		t.Fatalf("refused library: %+v", out)
	}
	if p, _ := tools.Prepare(r, "delete_kb_files", `{"paths":["Refused/x.md"]}`, ""); !strings.Contains(p.Problem, "read only") {
		t.Errorf("a delete in a refused library: %+v", p)
	}
}

// A chat is saved to her own bucket library as to any library she may
// write in, and never to one whose bucket refused her a write.
func TestSaveChatToABucketLibrary(t *testing.T) {
	b := newSaveBed(t)
	b.stand.libs = append(b.stand.libs,
		kbpkg.Library{ID: "papers", Label: "Papers", Bucket: true, Writable: true},
		kbpkg.Library{ID: "refused", Label: "Refused", Bucket: true, ReadOnlyWhy: "Read only: the bucket refused a change (AccessDenied)."})
	bucket := &spaceStandIn{files: map[string]string{}}
	prev := kbpkg.BucketFiles
	kbpkg.BucketFiles = bucket
	t.Cleanup(func() { kbpkg.BucketFiles = prev })
	st, d := b.call(t, "GET", "", "")
	var ids []string
	for _, c := range d["choices"].([]any) {
		m := c.(map[string]any)
		ids = append(ids, m["library"].(string))
		if m["library"] == "papers" && !strings.Contains(m["readers"].(string), "bucket's permissions") {
			t.Errorf("readers %v", m["readers"])
		}
	}
	if st != 200 || !strings.Contains(strings.Join(ids, ","), "papers") || strings.Contains(strings.Join(ids, ","), "refused") {
		t.Fatalf("choices %d %v", st, ids)
	}
	if st, d := b.call(t, "POST", "", `{"library":"Papers"}`); st != 200 || d["library"] != "papers" || !strings.Contains(bucket.files["papers:"+b.rel], "The P-200.") || b.stand.files["papers:"+b.rel] != "" {
		t.Fatalf("saved %d %v %v", st, d, bucket.files)
	}
	if st, _ := b.call(t, "POST", "", `{"library":"Refused"}`); st != 404 {
		t.Errorf("a refused bucket: %d", st)
	}
	out := b.tool(t, `{"library":"Papers"}`)
	if out.Failed {
		t.Errorf("the tool: %+v", out)
	}
}
