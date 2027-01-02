package app

import "testing"

// A Studio that restarts itself says nothing of restarting it by hand; one
// a workflow run started without its run loop is restarted there; any
// other is stopped and started again.
func TestRestartBy(t *testing.T) {
	for _, c := range []struct{ restartable, slug, want string }{
		{"1", "", ""},
		{"1", "studio-00042", ""},
		{"", "studio-00042", "workflow"},
		{"", "", "server"},
	} {
		t.Setenv("STUDIO_RESTARTABLE", c.restartable)
		t.Setenv("PW_RUN_SLUG", c.slug)
		if got := RestartBy(); got != c.want {
			t.Errorf("restartable %q, run %q: %q, want %q", c.restartable, c.slug, got, c.want)
		}
	}
}
