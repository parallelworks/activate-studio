//go:build !windows

package pwcode

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// Where the Studio's folder and the home folder both have too long a path
// for the endpoint daemon's socket, the start says so, with both lengths,
// and runs nothing.
func TestTheEndpointDaemonsFolderTooLong(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("a-long-folder-name/", 6))
	t.Setenv("HOME", long)
	env := map[string]string{"STUDIO_PIKO_SETUP": "on", "PATH": "/usr/bin:/bin", "HOME": long}
	s := New(platform.New(platform.Options{IndexBase: long, Home: long, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }}))
	_, err := s.EnsureEndpoint(context.Background())
	var pe *EndpointPathError
	if !errors.As(err, &pe) || pe.N != len(filepath.Join(long, "piko", "endpoint")) || pe.Max != maxOwnState() {
		t.Fatalf("%v", err)
	}
	if !strings.HasPrefix(err.Error(), "piko could not start: this Studio's folder has too long a path (") {
		t.Errorf("%q", err)
	}
}
