package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

// The listing counts the front's own routes (/api/whoami) and the tracks'
// as served, and finds nothing of the inventory missing.
func TestRoutesListing(t *testing.T) {
	t.Setenv("INDEX_BASE", t.TempDir())
	t.Setenv("KB_ROOT", t.TempDir())
	var out, errb bytes.Buffer
	if code := subcommands["routes"].Run(nil, nil, &out, &errb); code != 0 {
		t.Fatalf("%d %s", code, errb.String())
	}
	var got struct{ Served, Missing []string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"GET /api/whoami", "GET /api/updates", "GET /api/tasks/{id}"} {
		if !slices.Contains(got.Served, r) {
			t.Errorf("%s not served", r)
		}
	}
	if len(got.Missing) != 0 {
		t.Errorf("missing: %v", got.Missing)
	}
}
