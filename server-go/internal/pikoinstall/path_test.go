package pikoinstall

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func skipNoShellFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the user's Path on Windows comes after the Preview")
	}
}

func shells(home, shell string) Shells {
	return Shells{Home: home, Shell: shell, PathEnv: "/usr/bin:/bin", GOOS: "linux"}
}

func TestPathLineForEachShell(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	posix := `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark
	for shell, want := range map[string][2]string{
		"/bin/zsh":               {"~/.zshrc", posix},
		"/bin/bash":              {"~/.bashrc", posix},
		"/opt/homebrew/bin/fish": {"~/.config/fish/conf.d/activate-studio-piko.fish", `fish_add_path -g "$HOME/.local/bin"  ` + PathMark},
	} {
		p := PathFor(shells(home, shell), dir)
		if p.File != want[0] || p.Line != want[1] || p.OnPath || p.Copy {
			t.Errorf("%s: %+v", shell, p)
		}
	}
	s := shells(home, "/bin/zsh")
	s.PathEnv = "/usr/bin:" + dir
	if p := PathFor(s, dir); !p.OnPath {
		t.Error("the folder on the PATH already is not seen")
	}
	// zsh reads its start files from ZDOTDIR where that is set.
	s = shells(home, "/bin/zsh")
	s.ZDotDir = filepath.Join(home, ".config", "zsh")
	if p := PathFor(s, dir); p.File != "~/.config/zsh/.zshrc" {
		t.Errorf("with ZDOTDIR: %+v", p)
	}
}

// A login bash on macOS reads the first of .bash_profile, .bash_login and
// .profile: a new .bash_profile would hide the others.
func TestPathLineForBashOnAMac(t *testing.T) {
	skipNoShellFiles(t)
	dir := "/x/.local/bin"
	for _, c := range []struct {
		has  []string
		want string
	}{
		{nil, "~/.bash_profile"},
		{[]string{".profile"}, "~/.profile"},
		{[]string{".bash_login", ".profile"}, "~/.bash_login"},
		{[]string{".bash_profile", ".profile"}, "~/.bash_profile"},
	} {
		home := t.TempDir()
		for _, f := range c.has {
			os.WriteFile(filepath.Join(home, f), []byte("# theirs\n"), 0o644)
		}
		s := shells(home, "/bin/bash")
		s.GOOS = "darwin"
		if p := PathFor(s, dir); p.File != c.want {
			t.Errorf("with %v: %s", c.has, p.File)
		}
	}
}

// A shell other than zsh, bash and fish gets the line to copy, and the file
// to add it to only where which one the shell reads is certain.
func TestPathLineForOtherShells(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	for shell, want := range map[string][2]string{
		"/bin/tcsh": {"~/.tcshrc", "set path = ( ~/'.local/bin' $path )  " + PathMark},
		"/bin/csh":  {"~/.cshrc", "set path = ( ~/'.local/bin' $path )  " + PathMark},
		"/bin/ksh":  {"", `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark},
		"/bin/dash": {"", `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark},
		"":          {"", `export PATH="$HOME/.local/bin:$PATH"  ` + PathMark},
	} {
		s := shells(home, shell)
		if shell == "" {
			s.Shell = "/nonexistent/unknown"
		}
		p := PathFor(s, dir)
		if !p.Copy || p.File != want[0] || p.Line != want[1] {
			t.Errorf("%q: %+v", shell, p)
		}
		if err := p.Add(); err != nil {
			t.Error(err)
		}
	}
	if es, _ := os.ReadDir(home); len(es) != 0 {
		t.Errorf("files were written: %v", es)
	}
}

// A folder with a quote, a dollar sign, a backtick or a space stays one
// word in the shell, which reads it back as it is.
func TestPathLineQuotesTheFolder(t *testing.T) {
	skipNoShellFiles(t)
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	home := t.TempDir()
	dir := filepath.Join(home, `my "bin" $HOME `+"`x`"+` \ here`)
	p := PathFor(shells(home, "/bin/bash"), dir)
	line := strings.TrimSuffix(p.Line, "  "+PathMark)
	cmd := exec.Command(sh, "-c", line+`; printf %s "${PATH%%:*}"`)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v", line, err)
	}
	if string(out) != dir {
		t.Errorf("the shell read %q for %q", out, dir)
	}
	csh := PathFor(shells(home, "/bin/tcsh"), filepath.Join(home, "it's"))
	if !strings.Contains(csh.Line, `~/'it'\''s'`) {
		t.Errorf("csh: %s", csh.Line)
	}
}

func TestPathLineAddOnceRemoveOnlyIt(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	rc := filepath.Join(home, ".zshrc")
	mine := "alias ll='ls -l'\nexport PATH=\"/opt/x:$PATH\"" // no newline at its end
	os.WriteFile(rc, []byte(mine), 0o600)
	p := PathFor(shells(home, "/bin/zsh"), dir)
	for range 2 {
		if err := p.Add(); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(rc)
	if strings.Count(string(b), PathMark) != 1 || !strings.HasPrefix(string(b), mine+"\n") {
		t.Errorf("after two adds:\n%s", b)
	}
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	// A file that had no last newline keeps the one Add gave it.
	if b, _ := os.ReadFile(rc); string(b) != mine+"\n" {
		t.Errorf("after Remove:\n%q", b)
	}
	if fi, _ := os.Stat(rc); fi.Mode().Perm() != 0o600 {
		t.Errorf("the file's mode became %v", fi.Mode().Perm())
	}

	fish := PathFor(shells(home, "fish"), dir)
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

// Remove changes its own line alone: CRLF lines stay CRLF, and a file that
// became a link is left as it is.
func TestPathLineRemoveTouchesNothingElse(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	rc := filepath.Join(home, ".zshrc")
	theirs := "one\r\ntwo\r\n"
	os.WriteFile(rc, []byte(theirs), 0o644)
	p := PathFor(shells(home, "/bin/zsh"), dir)
	if err := p.Add(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(rc, append(mustRead(t, rc), []byte("three\r\n")...), 0o644)
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	if b := mustRead(t, rc); string(b) != theirs+"three\r\n" {
		t.Errorf("after Remove: %q", b)
	}
	p.Add()
	real := filepath.Join(home, "dotfiles-zshrc")
	os.Rename(rc, real)
	os.Symlink(real, rc)
	before := mustRead(t, real)
	if err := p.Remove(); err == nil {
		t.Error("Remove went through a link")
	}
	if b := mustRead(t, real); string(b) != string(before) {
		t.Errorf("the linked file became %q", b)
	}
}

func mustRead(t *testing.T, f string) []byte {
	t.Helper()
	b, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A start file that is a link, or that this account cannot write, is left
// alone and its line given to copy; finding that out writes nothing.
func TestPathLineLeavesLinksAndLockedFilesAlone(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	real := filepath.Join(home, "dotfiles-zshrc")
	os.WriteFile(real, []byte("# theirs\n"), 0o644)
	os.Symlink(real, filepath.Join(home, ".zshrc"))
	p := PathFor(shells(home, "/bin/zsh"), dir)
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
		if p := PathFor(shells(home2, "/bin/bash"), dir); !p.Copy {
			t.Error("a read-only .bashrc would be written")
		}
		locked := t.TempDir()
		os.Chmod(locked, 0o555)
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		if p := PathFor(shells(locked, "/bin/zsh"), dir); !p.Copy {
			t.Error("a home that cannot be written would get a .zshrc")
		}
	}
	es, _ := os.ReadDir(home)
	if len(es) != 2 {
		t.Errorf("reading the offer wrote in the home folder: %v", es)
	}
}

// fish's file is the person's too once they add to it: a second Add puts
// the line back after their lines, and a link is left alone.
func TestPathLineFishKeepsTheirLines(t *testing.T) {
	skipNoShellFiles(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".local", "bin")
	p := PathFor(shells(home, "/usr/bin/fish"), dir)
	file := filepath.Join(home, ".config", "fish", "conf.d", "activate-studio-piko.fish")
	if err := p.Add(); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, append(mustRead(t, file), []byte("set -gx EDITOR vim\n")...), 0o644)
	if err := p.Remove(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.Add(); err != nil {
			t.Fatal(err)
		}
	}
	if b := string(mustRead(t, file)); b != "set -gx EDITOR vim\n"+p.Line+"\n" {
		t.Errorf("after Remove and two Adds: %q", b)
	}
	real := filepath.Join(home, "dotfiles.fish")
	os.WriteFile(real, []byte("# theirs\n"), 0o644)
	os.Remove(file)
	os.Symlink(real, file)
	if err := PathFor(shells(home, "fish"), dir).Add(); err != nil {
		t.Fatal(err)
	}
	if b := string(mustRead(t, real)); b != "# theirs\n" {
		t.Errorf("the linked file became %q", b)
	}
}

// tcsh reads ~/.tcshrc, else ~/.cshrc: the file named is the one it reads.
func TestPathLineTcshNamesTheFileItReads(t *testing.T) {
	skipNoShellFiles(t)
	for _, c := range []struct {
		has  []string
		want string
	}{
		{nil, "~/.tcshrc"},
		{[]string{".cshrc"}, "~/.cshrc"},
		{[]string{".cshrc", ".tcshrc"}, "~/.tcshrc"},
	} {
		home := t.TempDir()
		for _, f := range c.has {
			os.WriteFile(filepath.Join(home, f), []byte("# theirs\n"), 0o644)
		}
		if p := PathFor(shells(home, "/bin/tcsh"), "/x/bin"); p.File != c.want || !p.Copy {
			t.Errorf("with %v: %+v", c.has, p)
		}
	}
}

// fish's conf.d that this account cannot write is as any file it cannot
// write: the line to copy, into config.fish, which fish reads too; nothing
// is written.
func TestPathLineFishFolderNotWritable(t *testing.T) {
	skipNoShellFiles(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes any folder")
	}
	home := t.TempDir()
	conf := filepath.Join(home, ".config", "fish", "conf.d")
	os.MkdirAll(conf, 0o755)
	os.Chmod(conf, 0o555)
	t.Cleanup(func() { os.Chmod(conf, 0o755) })
	p := PathFor(shells(home, "/usr/bin/fish"), filepath.Join(home, ".local", "bin"))
	if !p.Copy || p.File != "~/.config/fish/config.fish" || !strings.HasPrefix(p.Line, "fish_add_path") {
		t.Fatalf("%+v", p)
	}
	if err := p.Add(); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(conf); len(es) != 0 {
		t.Errorf("written in conf.d: %v", es)
	}
	if fileExists(filepath.Join(home, ".config", "fish", "config.fish")) {
		t.Error("config.fish was written")
	}
}
