package pikoinstall

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// TestRealPlatform installs from a real platform, as a person's click
// would: only where PIKO_REAL_PLATFORM names its host (the Mac job in CI;
// by hand on Linux), with the release key built in, into a home of its
// own. The pw and piko it installs then run there, with nothing of the
// computer's own: no sign-in, no daemon, no settings.
func TestRealPlatform(t *testing.T) {
	host := os.Getenv("PIKO_REAL_PLATFORM")
	if host == "" {
		t.Skip("PIKO_REAL_PLATFORM names no platform")
	}
	skipWindows(t)
	if trustedKeys != "" {
		t.Fatal("this build trusts a key of its own, not the release key")
	}
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on", "STUDIO_PIKO_PLATFORM_URL": "https://" + host})
	mux := http.NewServeMux()
	m.Routes(mux)
	src, err := m.source()
	if err != nil {
		t.Fatal(err)
	}

	var o Offer
	untilRead(t, src, "the dialog", func() error {
		o = Offer{}
		w := call(mux, "GET", "/api/piko/offer?install=1", "")
		if err := json.Unmarshal(w.Body.Bytes(), &o); err != nil || o.Install == nil {
			return dialogError{w.Code, w.Body.String(), o.Again}
		}
		return nil
	})
	t.Logf("the dialog: pw %s from %s, %d bytes on the wire, SHA-256 %s", o.Install.Version, o.Install.From, o.Install.Size, o.Install.SHA256)
	man := tryagain.Read(t, "the manifest", func() (*Manifest, error) { return src.Manifest(t.Context()) })
	b, err := man.For(BinaryName(runtime.GOOS, runtime.GOARCH))
	if err != nil {
		t.Fatal(err)
	}
	if o.Install.SHA256 != b.SHA256 || o.Install.Version != man.ReleaseVersion {
		t.Errorf("the dialog shows %s %s, the manifest has %s %s", o.Install.Version, o.Install.SHA256, man.ReleaseVersion, b.SHA256)
	}

	untilRead(t, src, "the press", func() error {
		if w := call(mux, "POST", "/api/piko/install", `{"install":true,"addPath":true}`); w.Code != http.StatusAccepted {
			// Refused before it began: the platform not read (422), or anything else.
			return dialogError{w.Code, w.Body.String(), w.Code == http.StatusUnprocessableEntity}
		}
		return nil
	})
	deadline := time.Now().Add(10 * time.Minute)
	for p := m.Progress(); p.Phase != PhaseDone; p = m.Progress() {
		if p.Phase == PhaseFailed || time.Now().After(deadline) {
			t.Fatalf("the install: %+v", p)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if p := m.Progress(); len(p.Notes) != 0 {
		t.Errorf("notes: %+v", p.Notes)
	}
	pw, piko := filepath.Join(m.Dir(), "pw"), filepath.Join(m.Dir(), "piko")
	if fi, err := os.Stat(pw); err != nil || fi.Size() != b.Size {
		t.Fatalf("pw: %v %v", fi, err)
	}
	if l, err := os.Readlink(piko); err != nil || l != "pw" {
		t.Errorf("piko: %q %v", l, err)
	}
	if rc := string(mustRead(t, filepath.Join(m.Home, ".zshrc"))); !strings.Contains(rc, PathMark) {
		t.Errorf(".zshrc: %q", rc)
	}

	env := []string{"HOME=" + m.Home, "PATH=" + m.Dir() + ":/usr/bin:/bin",
		"XDG_CONFIG_HOME=" + filepath.Join(m.Home, ".config"), "XDG_DATA_HOME=" + filepath.Join(m.Home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(m.Home, ".local", "state"), "XDG_CACHE_HOME=" + filepath.Join(m.Home, ".cache"), "TMPDIR=" + t.TempDir()}
	run := func(name, arg string) string {
		cmd := exec.Command(name, arg)
		cmd.Env, cmd.Dir = env, m.Home
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %s: %v\n%s", name, arg, err, out)
		}
		t.Logf("%s %s: %.200s", filepath.Base(name), arg, strings.TrimSpace(string(out)))
		return string(out)
	}
	v := regexp.MustCompile(`v?\d+\.\d+\.\d+`).FindString(run(pw, "--version"))
	if v = "v" + strings.TrimPrefix(v, "v"); v != man.ReleaseVersion || OlderThan(v, Oldest.PW) {
		t.Errorf("pw says %q, the manifest %s, the oldest taken %s", v, man.ReleaseVersion, Oldest.PW)
	}
	// piko gives pw's version for --version; its own (Oldest.Piko) comes
	// from its daemon, which this test does not start. Run as piko, pw is
	// piko.
	if h := run(piko, "--help"); !strings.Contains(h, "piko [flags]") {
		t.Errorf("piko --help: %.300s", h)
	}
	if runtime.GOOS == "darwin" {
		if out, _ := exec.Command("/usr/bin/xattr", pw).CombinedOutput(); strings.Contains(string(out), "com.apple.quarantine") {
			t.Errorf("pw is quarantined: %s", out)
		}
		if out, err := exec.Command("/usr/sbin/spctl", "--assess", "--type", "execute", pw).CombinedOutput(); err != nil {
			t.Logf("spctl (pw is not signed by a developer certificate yet): %s", strings.TrimSpace(string(out)))
		}
	}
	// An endpoint handed to this pw, its token in the Keychain on macOS:
	// read by piko and its daemon, again after pw is replaced, then
	// removed.
	if os.Getenv("PIKO_REAL_KEYCHAIN") == "1" {
		m.Base = t.TempDir()
		m.FindPW = func() string { return pw }
		if runtime.GOOS == "darwin" {
			// The Keychain is the account's: macOS finds it under the real
			// home (~/Library/Keychains), as a person's Studio runs. The
			// runner's account has no sign-in or daemon; piko's settings,
			// state and cache stay in folders of the test's own.
			get, home := m.Getenv, os.Getenv("HOME")
			own := map[string]string{"HOME": home, "XDG_CONFIG_HOME": filepath.Join(m.Home, ".config"),
				"XDG_DATA_HOME": filepath.Join(m.Home, ".local", "share"), "XDG_CACHE_HOME": filepath.Join(m.Home, ".cache")}
			m.Getenv = func(k string) string {
				if v, ok := own[k]; ok {
					return v
				}
				return get(k)
			}
		}
		endpointTrial(t, m, pw, runtime.GOOS == "darwin")
	}
}

// dialogError is the dialog or the press without what a read of the
// platform gives: its status and body, and whether it says the platform
// was not read now (Again).
type dialogError struct {
	code   int
	body   string
	unread bool
}

func (e dialogError) Error() string { return fmt.Sprintf("%d %s", e.code, e.body) }

// untilRead is step, a dialog or a press that reads the platform through
// the Studio, as CI's downloads are tried (internal/tryagain): where it
// says the platform was not read now, the job's own read of the manifest
// says whether that is a failure of the moment, tried again after the
// next wait, or the platform answering now, and step is asked once more.
// The Studio's own read is not changed.
func untilRead(t testing.TB, src *Source, what string, step func() error) {
	t.Helper()
	tryagain.Do(t, what, func() error {
		err := step()
		var d dialogError
		if err == nil || !errors.As(err, &d) || !d.unread {
			return err
		}
		if _, err := src.Manifest(t.Context()); err != nil {
			// The job's own read decides; what the Studio said comes after.
			return fmt.Errorf("the platform, read again: %w (%s: %v)", err, what, d)
		}
		return step()
	})
}
