package main

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// shortPath is p's short (8.3) name, or p where the volume keeps none.
func shortPath(p string) string {
	in, _ := windows.UTF16FromString(p)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(&in[0], &buf[0], uint32(len(buf)))
	if err != nil || n == 0 {
		return p
	}
	return windows.UTF16ToString(buf[:n])
}

// --stop's command line: Setup names the installed program, since it runs
// this one from its temporary folder; the uninstaller runs the installed one.
func TestStopArgs(t *testing.T) {
	self, _ := os.Executable()
	for _, c := range []struct {
		args     []string
		why, app string
	}{
		{nil, "", self},
		{[]string{"install", "--app", `C:\Users\a\AppData\Local\Programs\ACTIVATE Studio\ACTIVATE Studio.exe`}, "install", `C:\Users\a\AppData\Local\Programs\ACTIVATE Studio\ACTIVATE Studio.exe`},
		{[]string{"uninstall"}, "uninstall", self},
		{[]string{"--app"}, "", self},
		{[]string{"other"}, "", self},
	} {
		why, app := stopArgs(c.args)
		if why != c.why || app != c.app {
			t.Errorf("%q: %q %q, want %q %q", c.args, why, app, c.why, c.app)
		}
	}
}

// A short (8.3) path and its long one name the same program.
func TestSameProgramShortName(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !sameProgram(self, self) {
		t.Fatal("a program is not itself")
	}
	if short := shortPath(self); short != self && !sameProgram(short, self) {
		t.Fatalf("%s and %s", short, self)
	}
}
