package platform

import (
	"context"
	"runtime"
	"strings"
	"testing"
)

// A location that is not a full path is refused with an example of the
// system the Studio runs on: a Mac's home folder only on a Mac.
func TestTheFullPathExampleIsThisSystems(t *testing.T) {
	want := map[string]string{"linux": "/home/me/bin/pw", "darwin": "/Users/me/bin/pw", "windows": `C:\Users\me\bin\pw.exe`}[runtime.GOOS]
	if want == "" {
		t.Skip("no example for " + runtime.GOOS)
	}
	p := New(Options{IndexBase: t.TempDir(), Home: t.TempDir(), LookupEnv: func(string) (string, bool) { return "", false }})
	_, err := p.ProbeCLI(context.Background(), "bin/pw")
	if err == nil || !strings.Contains(err.Error(), "such as "+want+".") {
		t.Fatalf("probe: %v", err)
	}
	if _, _, err := p.ChooseCLI("bin/pw"); err == nil || err.Error() != NotFullPath() || !strings.Contains(NotFullPath(), want) {
		t.Fatalf("choose: %v", err)
	}
}
