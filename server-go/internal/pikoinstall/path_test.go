package pikoinstall

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPathLineForEachShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the user's Path on Windows comes after the Preview")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	bashFile := "~/.bashrc"
	if runtime.GOOS == "darwin" {
		bashFile = "~/.bash_profile"
	}
	for shell, want := range map[string][2]string{
		"/bin/zsh":               {"~/.zshrc", `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark},
		"/bin/bash":              {bashFile, `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark},
		"/opt/homebrew/bin/fish": {"~/.config/fish/conf.d/activate-studio-piko.fish", "fish_add_path -g $HOME/.local/bin  " + PathMark},
	} {
		p := PathFor(home, dir, shell, "/usr/bin:/bin")
		if p.File != want[0] || p.Line != want[1] || p.OnPath || p.Copy {
			t.Errorf("%s: %+v", shell, p)
		}
	}
	if p := PathFor(home, dir, "/bin/zsh", "/usr/bin:"+dir); !p.OnPath {
		t.Error("the folder on the PATH already is not seen")
	}
}

func TestPathLineAddOnceRemoveOnlyIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	rc := filepath.Join(home, ".zshrc")
	mine := "alias ll='ls -l'\nexport PATH=\"/opt/x:$PATH\"" // no newline at its end
	os.WriteFile(rc, []byte(mine), 0o600)
	p := PathFor(home, dir, "/bin/zsh", "")
	for range 2 {
		if err := p.Add(); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(rc)
	if strings.Count(string(b), PathMark) != 1 || !strings.HasPrefix(string(b), mine+"\n") {
		t.Errorf("after two adds:\n%s", b)
	}
	if fi, _ := os.Stat(rc); fi.Mode().Perm() != 0o600 {
		t.Errorf("the file's mode became %v", fi.Mode().Perm())
	}
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	// A file that had no last newline keeps the one Add gave it.
	if b, _ := os.ReadFile(rc); string(b) != mine+"\n" {
		t.Errorf("after Remove:\n%q", b)
	}
	if fi, _ := os.Stat(rc); fi.Mode().Perm() != 0o600 {
		t.Errorf("Remove changed the mode to %v", fi.Mode().Perm())
	}

	fish := PathFor(home, dir, "fish", "")
	if err := fish.Add(); err != nil {
		t.Fatal(err)
	}
	if err := fish.Remove(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "fish", "conf.d", "activate-studio-piko.fish")); !os.IsNotExist(err) {
		t.Errorf("the fish file is still there: %v", err)
	}
}

// A start file that is a link, or that this account cannot write, is left
// alone and its line given to copy.
func TestPathLineLeavesLinksAndLockedFilesAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip()
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	real := filepath.Join(home, "dotfiles-zshrc")
	os.WriteFile(real, []byte("# theirs\n"), 0o644)
	os.Symlink(real, filepath.Join(home, ".zshrc"))
	p := PathFor(home, dir, "/bin/zsh", "")
	if !p.Copy {
		t.Fatal("a linked .zshrc would be written")
	}
	p.Add()
	if b, _ := os.ReadFile(real); string(b) != "# theirs\n" {
		t.Errorf("the linked file became %q", b)
	}
	if os.Geteuid() != 0 {
		home2 := t.TempDir()
		os.WriteFile(filepath.Join(home2, ".bashrc"), []byte("x\n"), 0o444)
		if p := PathFor(home2, dir, "/bin/bash", ""); runtime.GOOS != "darwin" && !p.Copy {
			t.Error("a read-only .bashrc would be written")
		}
	}
}
