package codesessions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// TestASessionElsewhereHasNoStudioWords: the preview of a session on
// another machine, as the platform lists it, comes without the words the
// Studio added for the session: in the Code page's list, in the title the
// Studio gives the session, and in the list a chat is made from. What a
// person wrote of the same words stays, and so does everything else.
func TestASessionElsewhereHasNoStudioWords(t *testing.T) {
	// Cut inside the opening of the Studio's words, at 80 characters.
	line := "Count the meshes of the wing and of the two tail parts then"
	short := (line + " " + pwcode.StudioHead)[:80] + "..."
	// Two characters into it: " F" goes too.
	long := "Count the meshes of the wing and of the two tail parts, then the fuselage more"
	shortest := (long + " " + pwcode.StudioHead)[:80] + "..."
	const quote = "What does From ACTIVATE Studio, for this session mean?"
	plat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/code/sessions" {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"machines": []any{map[string]any{"id": "m1", "name": "box", "status": "connected"}},
			"sessions": []any{
				map[string]any{"id": "s1", "machineId": "m1", "status": "idle", "messages": 5, "preview": "Count the meshes From ACTIVATE Studio, for this session (the person did not type thi..."},
				map[string]any{"id": "s2", "machineId": "m1", "status": "idle", "messages": 5, "preview": quote},
				map[string]any{"id": "s3", "machineId": "m1", "status": "idle", "messages": 5, "preview": short},
				map[string]any{"id": "s4", "machineId": "m1", "status": "idle", "messages": 5, "preview": shortest},
			}})
	}))
	t.Cleanup(plat.Close)
	env := map[string]string{"PW_GATEWAY_URL": plat.URL + "/api/openai/v1", "PW_API_KEY": "k"}
	want := []string{"Count the meshes", quote, line, long}
	base := codeServer(t, env, false).URL
	for path, key := range map[string]string{pagePrefix + "/sessions": "preview", "/api/code-sessions": "title"} {
		code, got := getCode(t, base+path)
		rows, _ := got["sessions"].([]any)
		if code != 200 || len(rows) != len(want) {
			t.Fatalf("%s: %d %v", path, code, got)
		}
		for i, x := range rows {
			row := x.(map[string]any)
			if row[key] != want[i] || row["messages"] != float64(5) {
				t.Errorf("%s: %v, want %s %q", path, row, key, want[i])
			}
		}
	}

	p := platform.New(platform.Options{IndexBase: filepath.Join(t.TempDir(), "ix"), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	_, v, err := Find(httptest.NewRequest("GET", "/", nil), p, "m1", "s1")
	if err != nil || v.Title != want[0] {
		t.Errorf("found %+v %v, want the title %q", v, err, want[0])
	}
	_, rows, err := PlatformListing(httptest.NewRequest("GET", "/", nil), p)
	if err != nil || len(rows) != len(want) {
		t.Fatalf("%v %v", rows, err)
	}
	for i, x := range rows {
		if got := jsonv.Path(x, "preview"); got != want[i] {
			t.Errorf("listed %q, want %q", got, want[i])
		}
	}
}
