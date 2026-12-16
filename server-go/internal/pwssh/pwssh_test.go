package pwssh

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

const stampE = "2026-12-15T18:02:11Z [ERROR] "

func TestDropped(t *testing.T) {
	for said, want := range map[string]string{
		stampE + "failed to start SSH connection: ssh: handshake failed: EOF":                                                 "failed to start SSH connection: ssh: handshake failed: EOF",
		"2026-12-15T18:02:09Z [WARN] resuming: handshake failed\n" + stampE + "failed to start SSH connection: read: reset\n": "failed to start SSH connection: read: reset",
		// Over the warning, it went on and the command failed.
		"2026-12-15T18:02:09Z [WARN] failed to start SSH connection: handshake failed\nmkdir: cannot create directory": "",
		// The machine refused the login: another try is refused too.
		stampE + "failed to start SSH connection: ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey]":                                                 "",
		stampE + "failed to start SSH connection: ssh: no common algorithm for key exchange":                                                                                              "",
		stampE + "failed to start SSH connection: ssh: handshake failed: host key for cluster-a does not match the recorded key: the server presented SHA256:x but SHA256:y is recorded.": "",
		stampE + "failed to start SSH connection: ssh: handshake failed: no trusted host key is recorded for cluster-a (the server presented SHA256:x)":                                   "",
		"pw: command not found": "",
		"":                      "",
	} {
		d := Dropped("pw://me/cluster-a", said)
		if d == nil && want == "" {
			continue
		}
		if d == nil || d.Said != want {
			t.Errorf("%q: %+v", said, d)
			continue
		}
		var ae *apierr.Error
		if !errors.As(d, &ae) || ae.Status != http.StatusBadGateway || d.Error() != "cluster-a is not accepting connections now. Try again in a minute." {
			t.Errorf("%q: %v", said, d)
		}
	}
}

func TestDo(t *testing.T) {
	was := Waits
	Waits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	t.Cleanup(func() { Waits = was })
	drop := func() error { return fmt.Errorf("asking: %w", &DroppedError{Site: "cluster-a"}) }
	n := 0
	err := Do(context.Background(), func() error {
		if n++; n < 4 {
			return drop()
		}
		return nil
	})
	if err != nil || n != 4 {
		t.Fatal(n, err)
	}
	// Anything else may have run there, and is not tried again.
	other := errors.New("exit status 1")
	n = 0
	if err := Do(context.Background(), func() error { n++; return other }); err != other || n != 1 {
		t.Fatal(n, err)
	}
	// One Do in another does not multiply the tries.
	n = 0
	err = Do(context.Background(), func() error {
		return Do(context.Background(), func() error { n++; return drop() })
	})
	if Of(err) == nil || n != 4 {
		t.Fatal(n, err)
	}
	// It ends with its caller.
	Waits = []time.Duration{time.Hour}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := Do(ctx, drop); Of(err) == nil {
		t.Fatal(err)
	}
}
