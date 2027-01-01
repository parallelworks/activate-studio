package pwcode_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/tryagain"
)

// TestRealDaemonNoSignIn starts a real pw's code daemon as the Studio
// starts the account's (start: `pw code daemon start`), with no sign-in and
// no key, and has the Studio's own client reach it and read its session
// list. The pw is the one PIKO_REAL_PW names, or this computer's file from
// the platform PIKO_REAL_PLATFORM names, kept only where its SHA-256 is the
// signed manifest's. Its home and folders are the test's own; on Linux, run
// it in a network of its own. The windows-app workflow runs it on Windows,
// where the Studio's piko row says an ACTIVATE sign-in answers: what it
// leaves unproven is a whole reply with a sign-in.
func TestRealDaemonNoSignIn(t *testing.T) {
	pw := os.Getenv("PIKO_REAL_PW")
	if host := os.Getenv("PIKO_REAL_PLATFORM"); pw == "" && host != "" {
		pw = fetchRealFile(t, host)
	}
	if pw == "" {
		t.Skip("neither PIKO_REAL_PW nor PIKO_REAL_PLATFORM is set")
	}
	// Short paths: the daemon's socket must fit in 104 bytes.
	base, err := os.MkdirTemp("", "pd")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "h")
	for k, d := range map[string]string{
		"HOME": home, "USERPROFILE": home, "APPDATA": filepath.Join(home, "ap"), "LOCALAPPDATA": filepath.Join(home, "la"),
		"XDG_CONFIG_HOME": filepath.Join(home, "c"), "XDG_STATE_HOME": filepath.Join(home, "s"), "XDG_DATA_HOME": filepath.Join(home, "d"), "XDG_CACHE_HOME": filepath.Join(home, "k"),
	} {
		os.MkdirAll(d, 0o700)
		t.Setenv(k, d)
	}
	for _, k := range []string{"PW_API_KEY", "PW_CONTEXT", "PW_PLATFORM_HOST", "PW_CODE_SOCKET", "PW_CREDENTIALS_DIR", "PW_PLATFORM_URL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("PW_CLI", pw)
	out, err := exec.Command(pw, "--version").CombinedOutput()
	t.Logf("pw --version: %s", strings.TrimSpace(string(out)))
	if err != nil || !strings.Contains(string(out), "v") {
		t.Fatalf("pw --version: %v", err)
	}

	s := pwcode.New(platform.New(platform.Options{IndexBase: filepath.Join(base, "ix"), Home: home}))
	t.Logf("sockets the Studio reaches: %v", s.SocketPaths())
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := s.StartAccountAsTheStudio(ctx)
	if err != nil || st == nil {
		t.Fatalf("the daemon as the Studio starts it: %v (status %v)", err, st)
	}
	pidV, _ := st.Get("pid")
	pidF, _ := jsonv.Num(pidV)
	pid := int(pidF)
	t.Cleanup(func() {
		s.Account().Call(context.Background(), http.MethodPost, "/v1/shutdown", nil, 10*time.Second)
		for i := 0; i < 40 && s.Status(context.Background(), s.Account()) != nil; i++ {
			time.Sleep(250 * time.Millisecond)
		}
		if p, err := os.FindProcess(pid); err == nil && pid > 0 && s.Status(context.Background(), s.Account()) != nil {
			p.Kill()
		}
		os.RemoveAll(base)
	})
	t.Logf("status: pid %d, %s", pid, jsonv.MustMarshal(st))
	if why := pwcode.UnusableReason(st); why != "" {
		t.Fatalf("the Studio cannot use it: %s", why)
	}
	list, err := pwcode.ListSessions(ctx, s.Account())
	if err != nil {
		t.Fatalf("the session list: %v", err)
	}
	if _, ok := list.([]any); !ok {
		t.Fatalf("the session list is %T: %v", list, list)
	}
	t.Logf("session list: %d sessions", len(list.([]any)))
	// What the Studio's own check says of it with no sign-in: logged, since
	// a chat with piko needs the sign-in this test does not have.
	t.Logf("the Studio's check of it, with no sign-in: %v", s.AllowedAsTheStudio(ctx, st))
}

// fetchRealFile is this computer's pw from host's CLI folder, kept only where
// its SHA-256 is the one the signed manifest gives.
func fetchRealFile(t *testing.T, host string) string {
	t.Helper()
	src, err := pikoinstall.PlatformSource(host)
	if err != nil {
		t.Fatal(err)
	}
	// Each read tried again where the platform fails for a moment
	// (internal/tryagain).
	m := tryagain.Read(t, "the manifest", func() (*pikoinstall.Manifest, error) { return src.Manifest(context.Background()) })
	name := pikoinstall.BinaryName(runtime.GOOS, runtime.GOARCH)
	b, err := m.For(name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("pw %s from %s: %s, SHA-256 %s", m.ReleaseVersion, host, name, b.SHA256)
	resp := tryagain.Read(t, name, func() (*http.Response, error) {
		resp, err := src.Client.Get(src.Base + "/" + name)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("the platform answered %s", resp.Status)
		}
		return resp, nil
	})
	defer resp.Body.Close()
	dir := t.TempDir()
	part := filepath.Join(dir, "pw.download")
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o700)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, pikoinstall.MaxBinary+1))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != b.SHA256 {
		os.Remove(part)
		t.Fatalf("%s is %s, not the signed %s: deleted", name, got, b.SHA256)
	}
	pw := filepath.Join(dir, "pw")
	if runtime.GOOS == "windows" {
		pw += ".exe"
	}
	if err := os.Rename(part, pw); err != nil {
		t.Fatal(err)
	}
	return pw
}
