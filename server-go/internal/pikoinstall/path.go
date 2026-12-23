package pikoinstall

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// PathMark ends the one line the Studio adds to a shell's start file, so
// that Remove finds it again and nothing else.
const PathMark = "# added by ACTIVATE Studio for piko"

// PathLine is where a new terminal finds piko: which file of the person's
// login shell takes which line, and whether the folder is there already.
type PathLine struct {
	Line string `json:"line"`
	File string `json:"file"`
	// OnPath: the folder is on the PATH the Studio was started with, so
	// nothing is added.
	OnPath bool `json:"onPath"`
	// Copy: the file is a link or cannot be written, so the Studio leaves
	// it alone and gives the line to copy.
	Copy bool `json:"copy,omitempty"`
	// path is File with the home folder spelled out.
	path string
	fish bool
}

// PathFor is the PATH line for dir in home, for the login shell shell
// ("" to find it).
func PathFor(home, dir, shell, pathEnv string) PathLine {
	if shell == "" {
		shell = loginShell()
	}
	rel := dir
	if r, err := filepath.Rel(home, dir); err == nil && !strings.HasPrefix(r, "..") {
		rel = "$HOME/" + filepath.ToSlash(r)
	}
	p := PathLine{OnPath: onPath(dir, pathEnv)}
	switch filepath.Base(shell) {
	case "fish":
		p.fish = true
		p.path = filepath.Join(home, ".config", "fish", "conf.d", "activate-studio-piko.fish")
		p.Line = "fish_add_path -g " + rel + "  " + PathMark
	case "bash":
		p.path = filepath.Join(home, ".bashrc")
		if runtime.GOOS == "darwin" {
			p.path = filepath.Join(home, ".bash_profile")
		}
		p.Line = `export PATH="` + rel + `:$PATH"  ` + PathMark
	default:
		// zsh, macOS's own shell, and any other that reads a .zshrc-like
		// file: zsh's.
		p.path = filepath.Join(home, ".zshrc")
		p.Line = `export PATH="` + rel + `:$PATH"  ` + PathMark
	}
	p.File = "~/" + filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(p.path, home), string(filepath.Separator)))
	p.Copy = !writableFile(p.path)
	return p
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
// yet and its folder can take one. A link is never written through.
func writableFile(f string) bool {
	fi, err := os.Lstat(f)
	if errors.Is(err, os.ErrNotExist) {
		d := filepath.Dir(f)
		for {
			if st, err := os.Stat(d); err == nil {
				return st.IsDir() && access(d)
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
	return access(f)
}

func access(f string) bool {
	if fi, err := os.Stat(f); err == nil && fi.IsDir() {
		t, err := os.CreateTemp(f, ".piko-check-*")
		if err != nil {
			return false
		}
		t.Close()
		os.Remove(t.Name())
		return true
	}
	fh, err := os.OpenFile(f, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	fh.Close()
	return true
}

// Add puts the line in its file, once.
func (p PathLine) Add() error {
	if p.OnPath || p.Copy {
		return nil
	}
	if p.fish {
		if err := os.MkdirAll(filepath.Dir(p.path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(p.path, []byte(p.Line+"\n"), 0o644)
	}
	old, err := os.ReadFile(p.path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if bytes.Contains(old, []byte(PathMark)) {
		return nil
	}
	f, err := os.OpenFile(p.path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	add := p.Line + "\n"
	if len(old) > 0 && !bytes.HasSuffix(old, []byte("\n")) {
		add = "\n" + add
	}
	_, err = f.WriteString(add)
	return err
}

// Remove takes the Studio's line out again, and only it.
func (p PathLine) Remove() error {
	if p.fish {
		b, err := os.ReadFile(p.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && strings.Contains(string(b), PathMark) {
			return os.Remove(p.path)
		}
		return err
	}
	b, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var out bytes.Buffer
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	found := false
	for sc.Scan() {
		if strings.HasSuffix(strings.TrimSpace(sc.Text()), PathMark) {
			found = true
			continue
		}
		out.WriteString(sc.Text() + "\n")
	}
	if !found {
		return nil
	}
	if !bytes.HasSuffix(b, []byte("\n")) {
		out.Truncate(max(out.Len()-1, 0))
	}
	fi, err := os.Stat(p.path)
	if err != nil {
		return err
	}
	tmp := p.path + ".piko-tmp"
	if err := os.WriteFile(tmp, out.Bytes(), fi.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, p.path)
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
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "/usr/bin/dscl", ".", "-read", "/Users/"+u.Username, "UserShell").Output()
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
