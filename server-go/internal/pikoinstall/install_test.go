package pikoinstall

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// signed is an envelope over payload by priv.
func signed(t *testing.T, priv ed25519.PrivateKey, payload any) []byte {
	t.Helper()
	p, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	pub := priv.Public().(ed25519.PublicKey)
	b, _ := json.Marshal(Envelope{SchemaVersion: 1, KeyID: keyID(pub), Payload: p, Signature: ed25519.Sign(priv, p)})
	return b
}

func newKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func digest(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func manifestFor(file []byte) Manifest {
	return Manifest{SchemaVersion: 1, ReleaseVersion: "v8.4.0", BuildVersion: "v8.4.0",
		Binaries: map[string]Binary{BinaryName(runtime.GOOS, runtime.GOARCH): {SHA256: digest(file), Size: int64(len(file))}}}
}

// The platform's own v8.3.0 manifest verifies against the release key, and
// against nothing once one byte of it changes.
func TestVerifyReleaseManifest(t *testing.T) {
	raw := []byte(`{"schemaVersion":1,"keyId":"dc7f1681d4a41c8f","payload":"` + releaseManifest + `","signature":"` + releaseSignature + `"}`)
	m, err := Verify(raw, TrustedKeys())
	if err != nil {
		t.Fatalf("the release manifest: %v", err)
	}
	if m.ReleaseVersion != "v8.3.0" {
		t.Errorf("release %q", m.ReleaseVersion)
	}
	b, err := m.For("pw-darwin-arm64")
	if err != nil || b.SHA256 != "717f805045327bae8430721dbb3d0debb34fa570e5d086a819107faf0ea688c6" || b.Size != 115054018 {
		t.Errorf("darwin-arm64: %+v %v", b, err)
	}
	var env Envelope
	json.Unmarshal(raw, &env)
	env.Payload[len(env.Payload)/2] ^= 1
	bad, _ := json.Marshal(env)
	if _, err := Verify(bad, TrustedKeys()); !errors.Is(err, ErrUnsigned) {
		t.Errorf("one byte changed: %v", err)
	}
}

// A release build trusts the release key only, whatever the environment
// says; a test bed's build trusts only the keys it was built with.
func TestTrustedKeysIgnoreTheEnvironment(t *testing.T) {
	pub, priv := newKey(t)
	k := base64.StdEncoding.EncodeToString(pub)
	for _, v := range []string{"STUDIO_PIKO_TRUST_KEY", "PW_SOFTWARE_SIGNING_PUBLIC_KEY", "PIKO_TRUST_KEY", "STUDIO_TRUSTED_KEYS", "PW_RELEASE_KEY"} {
		t.Setenv(v, k)
	}
	keys := TrustedKeys()
	if len(keys) != 1 || base64.StdEncoding.EncodeToString(keys[0]) != releaseKey {
		t.Fatalf("a release build trusts %d keys", len(keys))
	}
	if _, err := Verify(signed(t, priv, manifestFor([]byte("x"))), keys); !errors.Is(err, ErrUnsigned) {
		t.Errorf("a manifest by another key: %v", err)
	}
	old := trustedKeys
	t.Cleanup(func() { trustedKeys = old })
	trustedKeys = k
	if keys := TrustedKeys(); len(keys) != 1 || !keys[0].Equal(pub) {
		t.Fatalf("a bed's build trusts %v", keys)
	}
	if _, err := Verify(signed(t, priv, manifestFor([]byte("x"))), TrustedKeys()); err != nil {
		t.Errorf("the bed's manifest: %v", err)
	}
}

// stand is a stand-in platform over TLS serving one signed release.
type stand struct {
	priv    ed25519.PrivateKey
	binHits atomic.Int32
	srv     *httptest.Server
	src     *Source
	file    []byte
	man     *Manifest
	serve   func(w http.ResponseWriter, r *http.Request) // the binary
	gzipped bool
}

func newStand(t *testing.T, file []byte) *stand {
	t.Helper()
	_, priv := newKey(t)
	s := &stand{file: file, priv: priv}
	m := manifestFor(file)
	s.man = &m
	s.serve = func(w http.ResponseWriter, r *http.Request) {
		if s.gzipped && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			var b bytes.Buffer
			z := gzip.NewWriter(&b)
			z.Write(s.file)
			z.Close()
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
			w.Write(b.Bytes())
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(s.file)))
		w.Write(s.file)
	}
	s.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cli/"+BinaryName(runtime.GOOS, runtime.GOARCH) {
			if r.Method == http.MethodGet {
				s.binHits.Add(1)
			}
			s.serve(w, r)
			return
		}
		if r.URL.Path == "/cli/manifest.json" {
			w.Write(signed(t, s.priv, s.man))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(s.srv.Close)
	u, _ := url.Parse(s.srv.URL)
	src, err := PlatformSource(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	src.Client.Transport.(*http.Transport).TLSClientConfig = s.srv.Client().Transport.(*http.Transport).TLSClientConfig
	s.src = src
	return s
}

// trust makes this test's build trust s's key alone, as a bed's does.
func (s *stand) trust(t *testing.T) {
	t.Helper()
	old := trustedKeys
	t.Cleanup(func() { trustedKeys = old })
	trustedKeys = base64.StdEncoding.EncodeToString(s.priv.Public().(ed25519.PublicKey))
}

// release makes s serve file as version v.
func (s *stand) release(file []byte, v string) {
	m := manifestFor(file)
	m.ReleaseVersion, m.BuildVersion = v, v
	s.file, s.man = file, &m
}

// left is what a failed install left in dir.
func left(t *testing.T, dir string) []string {
	t.Helper()
	es, _ := os.ReadDir(dir)
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	return names
}

func skipWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("installing on Windows comes after the Preview")
	}
}

func TestInstallPutsPWAndPikoInPlace(t *testing.T) {
	skipWindows(t)
	file := bytes.Repeat([]byte("pw-binary "), 400000)
	for _, gz := range []bool{false, true} {
		s := newStand(t, file)
		s.gzipped = gz
		dir := filepath.Join(t.TempDir(), "bin")
		var last Progress
		var sawTotal int64
		in, err := Install(context.Background(), s.src, s.man, dir, func(p Progress) {
			last = p
			if p.Phase == PhaseDownload && p.Total > 0 {
				sawTotal = p.Total
			}
		})
		if err != nil {
			t.Fatalf("gzip %v: %v", gz, err)
		}
		got, _ := os.ReadFile(filepath.Join(dir, "pw"))
		if !bytes.Equal(got, file) {
			t.Errorf("gzip %v: pw is not the release's file", gz)
		}
		if fi, _ := os.Stat(in.PW); fi.Mode().Perm() != 0o755 {
			t.Errorf("pw's mode is %v", fi.Mode().Perm())
		}
		if l, err := os.Readlink(filepath.Join(dir, "piko")); err != nil || l != "pw" {
			t.Errorf("piko link: %q %v", l, err)
		}
		if names := left(t, dir); len(names) != 2 {
			t.Errorf("gzip %v: the folder holds %v", gz, names)
		}
		// The progress counts what crosses the wire: the compressed size where
		// it is compressed.
		if gz && (sawTotal <= 0 || sawTotal >= int64(len(file))) {
			t.Errorf("gzip: the total is %d of a %d-byte file", sawTotal, len(file))
		}
		if !gz && sawTotal != int64(len(file)) {
			t.Errorf("plain: the total is %d", sawTotal)
		}
		if last.Phase != PhaseInstall {
			t.Errorf("the last step reported was %q", last.Phase)
		}
	}
}

func TestInstallKeepsNothingThatDoesNotMatch(t *testing.T) {
	skipWindows(t)
	file := []byte(strings.Repeat("the real pw ", 10000))
	cases := map[string]func(s *stand){
		"a wrong digest": func(s *stand) { s.file = append([]byte("X"), file[1:]...) },
		"a longer file":  func(s *stand) { s.file = append(append([]byte{}, file...), '!') },
		"a shorter file": func(s *stand) { s.file = file[:len(file)-1] },
		"the network gone half way": func(s *stand) {
			s.serve = func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(file)))
				w.Write(file[:len(file)/2])
				panic(http.ErrAbortHandler)
			}
		},
		"a redirect to another host": func(s *stand) {
			s.serve = func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://elsewhere.example/pw", http.StatusFound)
			}
		},
		"an error page": func(s *stand) {
			s.serve = func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", http.StatusInternalServerError) }
		},
	}
	for name, change := range cases {
		s := newStand(t, file)
		change(s)
		dir := filepath.Join(t.TempDir(), "bin")
		if _, err := Install(context.Background(), s.src, s.man, dir, func(Progress) {}); err == nil {
			t.Errorf("%s: installed", name)
		}
		if names := left(t, dir); len(names) != 0 {
			t.Errorf("%s: left %v", name, names)
		}
	}
}

// A pw already there is used as it is and never replaced; another program
// called piko is left alone.
func TestInstallReplacesNothing(t *testing.T) {
	skipWindows(t)
	file := []byte("new pw")
	s := newStand(t, file)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pw"), []byte("their pw"), 0o755)
	if _, err := Install(context.Background(), s.src, s.man, dir, func(Progress) {}); !errors.Is(err, ErrPresent) {
		t.Errorf("over a pw: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "pw")); string(b) != "their pw" {
		t.Errorf("their pw became %q", b)
	}
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "piko"), []byte("another piko"), 0o755)
	in, err := Install(context.Background(), s.src, s.man, dir, func(Progress) {})
	if err != nil {
		t.Fatal(err)
	}
	if in.Piko != "" || !strings.Contains(in.PikoNote, "pw piko") {
		t.Errorf("beside another piko: %+v", in)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "piko")); string(b) != "another piko" {
		t.Errorf("their piko became %q", b)
	}
}

// A folder that cannot be written fails before the download and leaves
// nothing.
func TestInstallIntoAnUnwritableFolder(t *testing.T) {
	skipWindows(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes anywhere")
	}
	s := newStand(t, []byte("pw"))
	var asked atomic.Int32
	inner := s.serve
	s.serve = func(w http.ResponseWriter, r *http.Request) { asked.Add(1); inner(w, r) }
	dir := t.TempDir()
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if _, err := Install(context.Background(), s.src, s.man, dir, func(Progress) {}); err == nil {
		t.Fatal("installed into a folder it cannot write")
	}
	if asked.Load() != 0 {
		t.Errorf("downloaded %d times first", asked.Load())
	}
}

func TestOldest(t *testing.T) {
	if Oldest.PW != "v8.3.0" || Oldest.Piko != "0.9.0" {
		t.Errorf("the oldest piko is %+v; the chat was run against pw v8.3.0 with piko 0.9.0", Oldest)
	}
	for v, older := range map[string]bool{"v8.2.9": true, "pw version v8.2.0": true, "v8.3.0": false, "pw version v8.3.0": false, "v8.10.0": false, "v9.0.0": false, "": false, "dev": false} {
		if OlderThan(v, Oldest.PW) != older {
			t.Errorf("OlderThan(%q) = %v", v, !older)
		}
	}
}

func TestBinaryName(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"darwin", "arm64"}: "pw-darwin-arm64", {"darwin", "amd64"}: "pw-darwin-amd64", {"linux", "amd64"}: "pw-linux-amd64",
		{"linux", "arm64"}: "pw-linux-arm64", {"windows", "amd64"}: "pw-windows-amd64.exe", {"linux", "386"}: "", {"freebsd", "amd64"}: "",
	} {
		if got := BinaryName(in[0], in[1]); got != want {
			t.Errorf("%v: %q", in, got)
		}
	}
}

func TestPlatformSourceIsHTTPSOnly(t *testing.T) {
	for _, h := range []string{"a.example/evil", "user@a.example", "a.example?x", ""} {
		if _, err := PlatformSource(h); err == nil {
			t.Errorf("%q was taken", h)
		}
	}
	s, err := PlatformSource("activate.parallel.works")
	if err != nil || s.Base != "https://activate.parallel.works/cli" {
		t.Errorf("%+v %v", s, err)
	}
}

// A platform this computer cannot verify is said in plain words.
func TestUntrustedPlatformIsSaidPlainly(t *testing.T) {
	s := newStand(t, []byte("pw"))
	s.src.Client.Transport.(*http.Transport).TLSClientConfig = nil
	_, err := s.src.Manifest(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "its certificate is not one this computer trusts") {
		t.Errorf("%v", err)
	}
}

// A piko link that leads to pw, however it is spelled, is kept as pw's, as
// install.sh's -ef keeps it; one that leads elsewhere, or nowhere, is
// another program's.
func TestPikoLinkLeadsToPW(t *testing.T) {
	skipWindows(t)
	for name, c := range map[string]struct {
		target string
		ours   bool
	}{
		"pw":                   {"pw", true},
		"its whole path":       {"", true},
		"by another way there": {"./sub/../pw", true},
		"another file":         {"other", false},
		"nothing":              {"gone", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			os.WriteFile(filepath.Join(dir, "pw"), []byte("pw"), 0o755)
			os.WriteFile(filepath.Join(dir, "other"), []byte("other"), 0o755)
			os.Mkdir(filepath.Join(dir, "sub"), 0o755)
			target := c.target
			if target == "" {
				target = filepath.Join(dir, "pw")
			}
			os.Symlink(target, filepath.Join(dir, "piko"))
			piko, note := linkPiko(dir)
			if c.ours && (piko == "" || note != "") || !c.ours && (piko != "" || note == "") {
				t.Fatalf("%q: %q %q", target, piko, note)
			}
			if l, _ := os.Readlink(filepath.Join(dir, "piko")); l != target {
				t.Errorf("the link became %q", l)
			}
		})
	}
}

// Another program called piko that comes first on the PATH is named, as
// install.sh notes it; one after the install's folder, a link to its pw, or
// a file that is not a program is not.
func TestAnotherPikoFirst(t *testing.T) {
	skipWindows(t)
	dir, other, late, plain := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, d := range []string{other, late} {
		os.WriteFile(filepath.Join(d, "piko"), []byte("#!/bin/sh\n"), 0o755)
	}
	os.WriteFile(filepath.Join(plain, "piko"), []byte("notes"), 0o644)
	os.WriteFile(filepath.Join(dir, "pw"), []byte("pw"), 0o755)
	linked := t.TempDir()
	os.Symlink(filepath.Join(dir, "pw"), filepath.Join(linked, "piko"))
	list := func(ds ...string) string { return strings.Join(ds, string(os.PathListSeparator)) }
	for want, path := range map[string]string{
		filepath.Join(other, "piko"): list(plain, "relative", other, dir, late),
		"":                           list(plain, linked, dir, other),
	} {
		if got := otherPikoFirst(path, dir); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	m := testModule(t, map[string]string{"STUDIO_PIKO_SETUP": "on"})
	m.Getenv = func(k string) string {
		return map[string]string{"STUDIO_PIKO_SETUP": "on", "PATH": list(other, "/usr/bin", "/bin"), "SHELL": "/bin/zsh"}[k]
	}
	if o := m.State(httptest.NewRequest("GET", "/api/piko/offer", nil)); o.State != StateMissing || o.OtherPiko != filepath.Join(other, "piko") {
		t.Fatalf("the offer: %+v", o)
	}
}
