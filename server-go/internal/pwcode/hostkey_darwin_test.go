package pwcode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"regexp"
	"testing"
	"time"
)

// cliHardwareHostKey is the pw CLI's own function (host_key_darwin.go,
// v8.1.2), as it is there.
func cliHardwareHostKey() (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return "", false
	}
	_, rest, ok := bytes.Cut(out, []byte(`"IOPlatformUUID" = "`))
	if !ok {
		return "", false
	}
	uuid, _, ok := bytes.Cut(rest, []byte(`"`))
	if !ok || len(uuid) == 0 {
		return "", false
	}
	sum := sha256.Sum256(uuid)
	return "mac-" + hex.EncodeToString(sum[:6]), true
}

// On a Mac, the key is the one the CLI there makes, from the real ioreg.
func TestHostKeyIsTheCLIs(t *testing.T) {
	want, ok := cliHardwareHostKey()
	if !ok {
		t.Fatal("ioreg names no hardware UUID on this Mac")
	}
	if got := HostKey(); got != want || !regexp.MustCompile(`^mac-[0-9a-f]{12}$`).MatchString(got) {
		t.Fatalf("%q, want the CLI's %q", got, want)
	}
}
