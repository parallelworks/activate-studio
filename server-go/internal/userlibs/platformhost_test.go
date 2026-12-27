package userlibs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestThePwCLINamesThePlatformWithItsPort: the index workflow's pw runs
// name the Studio's platform with its port where it is https and not on
// 443, and by its host name alone where it is not https, as before.
func TestThePwCLINamesThePlatformWithItsPort(t *testing.T) {
	for _, c := range []struct{ base, want string }{
		{"https://platform.test:8443/api/openai/v1", "--platform-host platform.test:8443"},
		{"https://platform.test/api/openai/v1", "--platform-host platform.test"},
		{"http://platform.test:8080/api/openai/v1", "--platform-host platform.test"},
	} {
		bin := t.TempDir()
		log := filepath.Join(bin, "pw.log")
		pwBin := filepath.Join(bin, "pw")
		exe(t, pwBin, "#!/bin/sh\necho \"$*\" >> "+log+"\necho '[]'\n")
		// The stand-in is named before the Studio finds its CLI.
		h := newHarness(t, map[string]string{"PW_GATEWAY_URL": c.base, "PW_CLI": pwBin})
		if _, err := h.m.pw(context.Background(), []string{"clusters", "ls"}, "cli-key", 10*time.Second); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(log)
		if got := strings.TrimSpace(string(b)); got != "clusters ls "+c.want {
			t.Errorf("%s: pw ran with %q, want %q", c.base, got, "clusters ls "+c.want)
		}
	}
}
