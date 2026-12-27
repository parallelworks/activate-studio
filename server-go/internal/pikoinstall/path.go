package pikoinstall

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// PathMark ends the one line the Studio adds to a shell's start file, so
// that Remove finds it again and nothing else.
const PathMark = "# added by ACTIVATE Studio for piko"

// CommandMark ends the line the Linux install script adds for the Studio's
// own command in ~/.local/bin (desktop/linux/shortcuts.sh): the line piko's
// install writes for that folder, with this mark. Where either line is
// there the other is not added, so the folder is on the PATH once.
const CommandMark = "# added by ACTIVATE Studio for its command"

// PathLine is where a new terminal finds piko: which file of the person's
// login shell takes which line, and whether the folder is there already.
type PathLine struct {
	Line string `json:"line"`
	// File is the start file the line goes in, with ~ for the home folder.
	// Where Copy is set it is the file to add the line to by hand, and ""
	// where which file the shell reads is not certain (ksh, sh and the rest).
	File string `json:"file,omitempty"`
	// Shell is the login shell's name.
	Shell string `json:"shell,omitempty"`
	// OnPath: the folder is on the PATH the Studio was started with, so
	// nothing is added.
	OnPath bool `json:"onPath"`
	// Copy: the Studio writes no file (a link, a file it cannot write, or a
	// shell other than zsh, bash and fish) and gives the line to copy.
	Copy bool `json:"copy,omitempty"`
	// Added: the Studio's line is in File.
	Added bool `json:"added,omitempty"`
	// path is File with the home folder spelled out; dir is the folder the
	// line puts on the PATH.
	path string
	fish bool
	dir  string
	// home is the home folder, where the Studio's command may be.
	home string
}

// Shells is what PathFor needs to know of the account.
type Shells struct {
	Home string
	// Shell is the login shell ("" to find it).
	Shell string
	// ZDotDir is $ZDOTDIR, where zsh reads its start files.
	ZDotDir string
	// PathEnv is the PATH the Studio was started with.
	PathEnv string
	// GOOS stands in for runtime.GOOS in tests.
	GOOS string
}

// PathFor is the PATH line for dir.
func PathFor(s Shells, dir string) PathLine {
	if s.Shell == "" {
		s.Shell = loginShell()
	}
	if s.GOOS == "" {
		s.GOOS = runtime.GOOS
	}
	home := s.Home
	p := PathLine{OnPath: onPath(dir, s.PathEnv), Shell: filepath.Base(s.Shell), dir: dir, home: home}
	posix := `export PATH=` + shellWord(home, dir, `\"$`+"`") + `:$PATH"  ` + PathMark
	switch p.Shell {
	case "fish":
		p.fish = true
		p.path = filepath.Join(home, ".config", "fish", "conf.d", "activate-studio-piko.fish")
		p.Line = "fish_add_path -g " + shellWord(home, dir, `\"$`) + `"  ` + PathMark
	case "zsh":
		zdot := home
		if filepath.IsAbs(s.ZDotDir) {
			zdot = s.ZDotDir
		}
		p.path = filepath.Join(zdot, ".zshrc")
		p.Line = posix
	case "bash":
		p.path = filepath.Join(home, ".bashrc")
		if s.GOOS == "darwin" {
			// A Terminal window on macOS starts a login bash, which reads the
			// first of these that is there and no other: a new .bash_profile
			// would hide the person's .bash_login or .profile.
			p.path = filepath.Join(home, ".bash_profile")
			for _, f := range []string{".bash_profile", ".bash_login", ".profile"} {
				if _, err := os.Lstat(filepath.Join(home, f)); err == nil {
					p.path = filepath.Join(home, f)
					break
				}
			}
		}
		p.Line = posix
	case "tcsh", "csh":
		p.Line = "set path = ( " + cshWord(home, dir) + " $path )  " + PathMark
		p.Copy = true
		// tcsh reads ~/.tcshrc, or ~/.cshrc where there is no ~/.tcshrc;
		// csh reads ~/.cshrc. The Studio writes neither.
		p.File = "~/.cshrc"
		if p.Shell == "tcsh" {
			if _, err := os.Lstat(filepath.Join(home, ".tcshrc")); err == nil {
				p.File = "~/.tcshrc"
			} else if _, err := os.Lstat(filepath.Join(home, ".cshrc")); err != nil {
				p.File = "~/.tcshrc"
			}
		}
	default:
		// sh, ksh, dash and the rest: the line works, but which file each
		// reads is not the Studio's to guess.
		p.Line = posix
		p.Copy = true
	}
	if p.path != "" {
		p.File = "~/" + filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(p.path, home), string(filepath.Separator)))
		if !strings.HasPrefix(p.path, home+string(filepath.Separator)) {
			p.File = p.path
		}
		if !p.Copy {
			p.Copy = !writableFile(p.path)
		}
		if p.Copy && p.fish {
			// conf.d cannot take the Studio's file: fish reads config.fish
			// too, where the person adds the line.
			p.File, p.path = "~/.config/fish/config.fish", ""
		}
	}
	return p
}

// shellWord is dir as the start of a double-quoted word: "$HOME/..." where
// it is in home, each character in special escaped with a backslash. The
// caller closes the quote.
func shellWord(home, dir, special string) string {
	esc := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if strings.ContainsRune(special, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	if r, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(r, "..") && r != "." {
		return `"$HOME/` + esc(filepath.ToSlash(r))
	}
	return `"` + esc(dir)
}

// cshWord is dir for csh's set path: single quotes, since csh expands $
// and ! inside double ones; ~ for the home folder, outside the quotes.
func cshWord(home, dir string) string {
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	if r, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(r, "..") && r != "." {
		return "~/" + q(filepath.ToSlash(r))
	}
	return q(dir)
}

func onPath(dir, pathEnv string) bool {
	for _, d := range filepath.SplitList(pathEnv) {
		if d != "" && filepath.Clean(d) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

// writableFile: f is a plain file this account can write, or there is none
// yet and the nearest folder there can take one. A link is never written
// through. It writes nothing to find out.
func writableFile(f string) bool {
	fi, err := os.Lstat(f)
	if errors.Is(err, os.ErrNotExist) {
		d := filepath.Dir(f)
		for {
			if st, err := os.Lstat(d); err == nil {
				return st.IsDir() && canWrite(d)
			}
			up := filepath.Dir(d)
			if up == d {
				return false
			}
			d = up
		}
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	return canWrite(f)
}

// has is whether the Studio's line for this folder is in the file, or the
// install script's for the same folder: a line for another folder is not.
func (p PathLine) has() bool {
	if p.path == "" || p.Line == "" {
		return false
	}
	b, err := os.ReadFile(p.path)
	return err == nil && bytes.Contains(b, []byte(p.Line)) || p.hasCommandLine()
}

// commandFile is the file the install script's line goes in: fish's file
// of its own beside piko's, else the same file.
func (p PathLine) commandFile() string {
	if p.fish {
		return filepath.Join(filepath.Dir(p.path), "activate-studio.fish")
	}
	return p.path
}

// hasCommandLine is whether the install script's line for this folder is
// there.
func (p PathLine) hasCommandLine() bool {
	if p.path == "" || p.Line == "" {
		return false
	}
	b, err := os.ReadFile(p.commandFile())
	return err == nil && bytes.Contains(b, []byte(strings.TrimSuffix(p.Line, PathMark)+CommandMark))
}

// commandLines are piko's lines for ~/.local/bin, the folder of the
// Studio's command, without the mark.
var commandLines = [][]byte{[]byte(`export PATH="$HOME/.local/bin:$PATH"  `), []byte(`fish_add_path -g "$HOME/.local/bin"  `)}

// commandUses is whether the Studio's own command, written by the Linux
// install script, is in ~/.local/bin and no line of the script's puts it on
// the PATH: piko's line for that folder then stays, as the script's.
func (p PathLine) commandUses() bool {
	if p.home == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(p.home, ".local", "bin", "activate-studio"))
	if err != nil || !bytes.Contains(b, []byte("# ACTIVATE Studio command")) {
		return false
	}
	theirs, _ := os.ReadFile(p.commandFile())
	return !bytes.Contains(theirs, []byte(CommandMark))
}

// Add puts the line in its file, once.
func (p PathLine) Add() error {
	if p.OnPath || p.Copy || p.path == "" {
		return nil
	}
	if fi, err := os.Lstat(p.path); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file, so it was left as it is", p.File)
	}
	old, err := os.ReadFile(p.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Contains(old, []byte(PathMark)) || p.hasCommandLine() {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	nl := "\n"
	if bytes.Contains(old, []byte("\r\n")) {
		nl = "\r\n"
	}
	add := p.Line + nl
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		add = nl + add
	}
	if _, err := f.WriteString(add); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Remove takes the Studio's line out again: only that line changes, its
// ending included, and a file that is no longer a plain file is left as it
// is.
func (p PathLine) Remove() error {
	_, err := p.remove()
	return err
}

// remove is Remove, and whether the line for ~/.local/bin stayed for the
// Studio's own command (commandUses), with the install script's mark.
func (p PathLine) remove() (kept bool, err error) {
	if p.path == "" {
		return false, nil
	}
	fi, err := os.Lstat(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if !fi.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a plain file now, so the line was left in it", p.File)
	}
	b, err := os.ReadFile(p.path)
	if err != nil {
		return false, err
	}
	keep := p.commandUses()
	var out, handed []byte
	found := false
	for rest := b; len(rest) > 0; {
		line := rest
		if i := bytes.IndexByte(rest, '\n'); i >= 0 {
			line, rest = rest[:i+1], rest[i+1:]
		} else {
			rest = nil
		}
		trimmed := bytes.TrimRight(line, "\r\n \t")
		if bytes.HasSuffix(trimmed, []byte(PathMark)) {
			found = true
			body := bytes.TrimSuffix(trimmed, []byte(PathMark))
			if keep && handed == nil && (bytes.Equal(body, commandLines[0]) || bytes.Equal(body, commandLines[1])) {
				handed = append(append(append([]byte{}, body...), CommandMark...), line[len(trimmed):]...)
				if !p.fish {
					out = append(out, handed...)
				}
			}
			continue
		}
		out = append(out, line...)
	}
	if !found {
		return false, nil
	}
	if p.fish && handed != nil {
		// fish's line moves to the script's file of its own.
		if err := os.WriteFile(p.commandFile(), handed, 0o644); err != nil {
			return false, err
		}
	}
	if p.fish && len(bytes.TrimSpace(out)) == 0 {
		// Nothing of the person's was in the file.
		return handed != nil, os.Remove(p.path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p.path), ".piko-path-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	// The file may have become a link meanwhile: then it is left as it is.
	if now, err := os.Lstat(p.path); err != nil || !now.Mode().IsRegular() || !os.SameFile(fi, now) {
		return false, fmt.Errorf("%s changed while the line was taken out, so it was left as it is", p.File)
	}
	return handed != nil, os.Rename(tmp.Name(), p.path)
}

// loginShell is the person's login shell: $SHELL, else the account's.
func loginShell() string {
	if s := os.Getenv("SHELL"); s != "" {
		return s
	}
	u, err := user.Current()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "darwin" {
		out, err := bounded(3*time.Second, "", "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell")
		if err == nil {
			if _, s, ok := strings.Cut(strings.TrimSpace(string(out)), ":"); ok {
				return strings.TrimSpace(s)
			}
		}
		return "/bin/zsh"
	}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) == 7 && f[0] == u.Username {
			return f[6]
		}
	}
	return ""
}
