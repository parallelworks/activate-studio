package office

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func contextFor(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(t.Context(), d)
}

// alone says that nobody signs in to the Studio of this test.
func alone(t *testing.T) { t.Setenv(AloneEnv, "1") }

// Where people sign in, or where it is not known, the formats from before
// 2007 are not given to LibreOffice; and nothing is where an administrator
// turned it off there.
func TestWherePeopleSignIn(t *testing.T) {
	old, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", "budget.xls"))
	if err != nil {
		t.Fatal(err)
	}
	bin, doc := install(t, schema), odt(t, "<text:p>hello</text:p>")
	for _, c := range []struct {
		alone, pages string
		old, pkg     error
	}{
		{"1", "", nil, nil}, {"1", "off", nil, nil},
		{"", "", errShared, nil}, {"0", "", errShared, nil}, {"", "on", errShared, nil},
		{"", "off", errOff, errOff}, {"", "OFF", errOff, errOff}, {"", "0", errOff, errOff}, {"", "false", errOff, errOff}, {"", "no", errOff, errOff},
	} {
		t.Setenv(AloneEnv, c.alone)
		t.Setenv(PagesEnv, c.pages)
		for name, d := range map[string]struct {
			data []byte
			want error
		}{"a.xls": {old, c.old}, "a.odt": {doc, c.pkg}, "a.doc": {doc, c.pkg}} {
			r, err := Prepare(t.Context(), bin, name, bytes.NewReader(d.data), int64(len(d.data)), "pdf")
			if err == nil {
				r.Done()
			}
			if err != d.want {
				t.Errorf("%+v %s: %v", c, name, err)
			}
			if err := Closed(Head(bytes.NewReader(d.data))); err != d.want {
				t.Errorf("%+v %s before it is read: %v", c, name, err)
			}
		}
	}
	for _, no := range []*Refused{errShared, errOff} {
		if strings.Contains(no.Why, "—") || !strings.HasSuffix(no.Why, ".") || no.Reason == "" {
			t.Errorf("%+v", no)
		}
	}
	if !strings.Contains(errShared.Why, ".docx, .xlsx or .pptx") || !strings.Contains(errShared.Reason, ".docx, .xlsx or .pptx") {
		t.Errorf("what to do is not said: %+v", errShared)
	}
}

// Charts and equations are objects to LibreOffice, and stay in the pages.
func TestChartsAndEquationsAreDrawn(t *testing.T) {
	bin, lookErr := exec.LookPath("soffice")
	_, textErr := exec.LookPath("pdftotext")
	for _, name := range []string{"chart.docx", "chart.xlsx", "chart.pptx", "chart.ods", "chart.odt"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "office", name))
		if err != nil {
			t.Fatal(err)
		}
		parts, _ := cleaned(t, b)
		all := ""
		for _, p := range parts {
			all += p
		}
		for _, w := range []string{"Walrus", "qfox"} {
			if !strings.Contains(all, w) {
				t.Errorf("%s: %s is not in the copy", name, w)
			}
		}
		use := bin
		if lookErr != nil {
			use = install(t, schema)
		}
		r, err := Prepare(t.Context(), use, name, bytes.NewReader(b), int64(len(b)), "pdf")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Done()
		if x, _ := os.ReadFile(filepath.Join(r.dir, "profile", "user", "registrymodifications.xcu")); strings.Contains(string(x), "DisableActiveContent") || !strings.Contains(string(x), "BlockUntrustedRefererLinks") {
			t.Errorf("%s: the settings: %s", name, x)
		}
		if lookErr != nil || textErr != nil {
			continue
		}
		cmd := exec.CommandContext(t.Context(), bin, r.Args...)
		cmd.Env = append(os.Environ(), r.Env...)
		if out, err := cmd.CombinedOutput(); err != nil || r.Out() == "" {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		text, err := exec.Command("pdftotext", r.Out(), "-").Output()
		for _, w := range []string{"Walrus chart", "north", "qfox", "zebu"} {
			if !strings.Contains(string(text), w) {
				t.Errorf("%s: %q is not in its pages: %v %q", name, w, err, text)
			}
		}
	}
}

// What a Studio that was ended left behind goes when one starts.
func TestLeftoversAreRemoved(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	old := time.Now().Add(-2 * time.Hour)
	for name, c := range map[string]struct{ old, stays bool }{"studio-office-1": {true, false}, "studio-office-2": {false, true}, "studio-other-1": {true, true}, "studio-office-link": {true, true}, "studio-office-file": {true, true}} {
		p := filepath.Join(tmp, name)
		switch {
		case strings.HasSuffix(name, "link"):
			if runtime.GOOS == "windows" {
				continue
			}
			os.Mkdir(filepath.Join(tmp, "elsewhere"), 0o700)
			if err := os.Symlink(filepath.Join(tmp, "elsewhere"), p); err != nil {
				t.Fatal(err)
			}
			os.Chtimes(filepath.Join(tmp, "elsewhere"), old, old)
		case strings.HasSuffix(name, "file"):
			os.WriteFile(p, nil, 0o600)
		default:
			os.MkdirAll(filepath.Join(p, "in"), 0o700)
		}
		if c.old {
			os.Chtimes(p, old, old)
		}
		defer func() {
			if _, err := os.Lstat(p); (err == nil) != c.stays {
				t.Errorf("%s: there %v", name, err == nil)
			}
		}()
	}
	RemoveLeftovers()
	if _, err := os.Stat(filepath.Join(tmp, "elsewhere")); runtime.GOOS != "windows" && err != nil {
		t.Error("what a link leads to was removed")
	}
}

// A document that takes long to read keeps no other from being drawn.
func TestConversionsAreOneAtATime(t *testing.T) {
	done, err := Turn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b := odt(t, "<text:p>hello</text:p>")
	r, err := Prepare(t.Context(), install(t, schema), "a.odt", bytes.NewReader(b), int64(len(b)), "pdf")
	if err != nil {
		t.Fatal("a document waits to be read while another is drawn:", err)
	}
	r.Done()
	ctx, cancel := contextFor(t, 50*time.Millisecond)
	defer cancel()
	if _, err := Turn(ctx); !errors.Is(err, ctx.Err()) || err == nil {
		t.Errorf("a second turn: %v", err)
	}
	done()
	if done, err = Turn(t.Context()); err != nil {
		t.Fatal(err)
	}
	done()
}
