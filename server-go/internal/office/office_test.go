package office

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// install stands for a LibreOffice whose registry holds schema.
func install(t *testing.T, schema string) string {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "program", "soffice")
	reg := filepath.Join(dir, "share", "registry")
	if runtime.GOOS == "darwin" {
		bin, reg = filepath.Join(dir, "MacOS", "soffice"), filepath.Join(dir, "Resources", "registry")
	}
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	for p, b := range map[string]string{bin: "#!/bin/sh\n", filepath.Join(reg, "main.xcd"): schema} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

const schema = `<prop oor:name="BlockUntrustedRefererLinks"/><prop oor:name="DisableActiveContent"/>`

// Each run has a folder of its own that only this account opens, with the
// settings in it, and it goes with the run.
func TestARunHasAProfileOfItsOwn(t *testing.T) {
	alone(t)
	bin := install(t, schema)
	doc, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for range 2 {
		r, err := Prepare(t.Context(), bin, "folder/my file.xls", bytes.NewReader(doc), int64(len(doc)), "pdf")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Done()
		dirs = append(dirs, r.dir)
		if st, _ := os.Stat(r.dir); runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
			t.Errorf("the folder is %v", st.Mode())
		}
		x, err := os.ReadFile(filepath.Join(r.dir, "profile", "user", "registrymodifications.xcu"))
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range []string{"BlockUntrustedRefererLinks", "DisableActiveContent", "ooInetProxyType"} {
			if !strings.Contains(string(x), `oor:name="`+p+`"`) {
				t.Errorf("%s is not set", p)
			}
		}
		if want := "-env:UserInstallation=" + fileURL(filepath.Join(r.dir, "profile")); r.Args[0] != want {
			t.Errorf("the profile is %s", r.Args[0])
		}
		if r.Out() != "" {
			t.Error("made something already")
		}
		if err := os.WriteFile(filepath.Join(r.dir, "out", "my file.pdf"), []byte("x"), 0o600); err != nil || filepath.Base(r.Out()) != "my file.pdf" {
			t.Errorf("made %q %v", r.Out(), err)
		}
	}
	if dirs[0] == dirs[1] {
		t.Error("two runs share a folder")
	}
}

func TestWhatIsHandedOver(t *testing.T) {
	old, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	alone(t)
	doc := odt(t, "<text:p>hello</text:p>")
	knows, not := install(t, schema), install(t, `<prop oor:name="BlockUntrustedRefererLinks"/>`)
	for _, c := range []struct {
		what, name, bin string
		data            []byte
		want            error
	}{
		{"a package", "a.odt", knows, doc, nil},
		{"a package where the settings are not known", "a.odt", not, doc, nil},
		{"an old workbook", "a.xls", knows, old, nil},
		{"an old workbook without the settings", "a.xls", not, old, errOld},
		{"an old workbook and no LibreOffice", "a.xls", filepath.Join(t.TempDir(), "soffice"), old, errOld},
		{"RTF", "a.doc", knows, []byte(`{\rtf1 {\field{\*\fldinst INCLUDEPICTURE "x"}}}`), errRTF},
		{"RTF after a mark", "a.docx", knows, []byte("\xef\xbb\xbf \n{\\rtf1}"), errRTF},
		{"a web page", "a.doc", knows, []byte(`<html><img src="x"></html>`), errNotDoc},
		{"XML", "a.xls", knows, []byte(`<?xml version="1.0"?><Workbook/>`), errNotDoc},
		{"text", "a.xls", knows, []byte(`=WEBSERVICE("x")`), errNotDoc},
		{"a compound file of something else", "a.doc", knows, append([]byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1"), make([]byte, 2000)...), errDamaged},
		{"nothing", "a.doc", knows, nil, errNotDoc},
	} {
		r, err := Prepare(t.Context(), c.bin, c.name, bytes.NewReader(c.data), int64(len(c.data)), "pdf")
		if err != c.want && !(c.want != nil && errors.Is(err, c.want)) {
			t.Errorf("%s: %v", c.what, err)
		}
		if err == nil {
			r.Done()
			if _, err := os.Stat(r.dir); !os.IsNotExist(err) {
				t.Errorf("%s: its folder stays", c.what)
			}
		}
	}
}

// A deployment's soffice is a script that starts the one it unpacked.
func TestTheSettingsAreLookedUpThroughAScript(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	bin := filepath.Join(t.TempDir(), "soffice-wrapper.sh")
	for _, c := range []struct {
		script string
		want   bool
	}{
		{"#!/bin/bash\nexec \"" + install(t, schema) + "\" \"$@\"\n", true},
		{"#!/bin/bash\nexec \"" + install(t, "") + "\" \"$@\"\n", false},
		{"#!/bin/bash\nexec \"" + bin + "\" \"$@\"\n", false},
		{"#!/bin/bash\nrun something\n", false},
	} {
		if err := os.WriteFile(bin, []byte(c.script), 0o755); err != nil {
			t.Fatal(err)
		}
		if got := hasSettings(bin); got != c.want {
			t.Errorf("%s: %v", c.script, got)
		}
	}
}

func TestFileURL(t *testing.T) {
	for p, want := range map[string]string{"/tmp/a b#c": "file:///tmp/a%20b%23c", "C:/Users/a": "file:///C:/Users/a"} {
		if got := fileURL(p); got != want {
			t.Errorf("%s: %s", p, got)
		}
	}
}

// LibreOffice itself, with the settings alone and with the cleaned copy
// alone, draws a document and asks for none of what it names.
func TestLibreOfficeReachesNothing(t *testing.T) {
	bin, err := exec.LookPath("soffice")
	if err != nil {
		t.Skip("no LibreOffice")
	}
	if !hasSettings(bin) {
		t.Skip("a LibreOffice without the settings")
	}
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	doc := odt(t, `<text:p>hello<draw:frame><draw:image xlink:href="`+srv.URL+`/a.png" xlink:type="simple" xlink:show="embed" xlink:actuate="onLoad"/></draw:frame></text:p>`)
	convert := func(settled, clean bool) int32 {
		t.Helper()
		asked.Store(0)
		r, err := Prepare(t.Context(), bin, "a.odt", bytes.NewReader(doc), int64(len(doc)), "pdf")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Done()
		if !settled {
			os.Remove(filepath.Join(r.dir, "profile", "user", "registrymodifications.xcu"))
		}
		if !clean {
			os.WriteFile(filepath.Join(r.dir, "in", "a.odt"), doc, 0o600)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, r.Args...)
		cmd.Env = append(os.Environ(), r.Env...)
		if b, err := cmd.CombinedOutput(); err != nil || r.Out() == "" {
			t.Fatalf("not converted: %v %s", err, b)
		}
		return asked.Load()
	}
	for _, c := range []struct{ settled, clean bool }{{true, true}, {true, false}, {false, true}} {
		if n := convert(c.settled, c.clean); n != 0 {
			t.Errorf("%+v: %d requests", c, n)
		}
	}
	if convert(false, false) == 0 {
		t.Log("this LibreOffice asks for nothing on its own")
	}
}
