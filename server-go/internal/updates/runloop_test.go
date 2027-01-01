package updates

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The payload's run loop (deploy/linux/studio-run.sh) tells the server it
// starts that the server's own parent restarts it, whatever the environment
// the loop was started in or studio.env says.
func TestTheRunLoopSaysItIsThere(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the Linux payload's")
	}
	script, err := os.ReadFile("../../../deploy/linux/studio-run.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"the loop", nil, "loop"},
		{"the desktop window", []string{"--once"}, "window"},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			res, data, said := filepath.Join(root, "activate-studio"), filepath.Join(root, "data"), filepath.Join(root, "said")
			write(t, filepath.Join(res, "studio-run.sh"), string(script), 0o755)
			write(t, filepath.Join(res, "manifest.json"), `{"server": "go"}`, 0o644)
			write(t, filepath.Join(data, "studio.env"), "STUDIO_RUN_LOOP='1'\n", 0o600)
			write(t, filepath.Join(res, "app", "bin", "studio-server"),
				"#!/bin/bash\nprintf '%s\\n%s\\n' \"$STUDIO_RUN_LOOP\" \"$PPID\" >"+said+".part\nmv "+said+".part "+said+"\nexec sleep 30\n", 0o755)
			cmd := exec.Command("/bin/bash", append(append([]string{filepath.Join(res, "studio-run.sh")}, c.args...), data)...)
			cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin", "SHELL=/bin/sh", "STUDIO_RUN_LOOP=999999"}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			t.Cleanup(func() {
				cmd.Process.Signal(os.Interrupt)
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					cmd.Process.Kill()
				}
			})
			var lines []string
			for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if b, err := os.ReadFile(said); err == nil {
					lines = strings.Split(strings.TrimSpace(string(b)), "\n")
					break
				}
			}
			if len(lines) != 2 {
				t.Fatalf("the server did not start: %q", lines)
			}
			ppid, _ := strconv.Atoi(lines[1])
			u := New(Options{Getenv: func(k string) string {
				return map[string]string{"STUDIO_RUN_LOOP": lines[0]}[k]
			}, Getppid: func() int { return ppid }})
			if got := u.runLoop(); got != c.want {
				t.Fatalf("STUDIO_RUN_LOOP %q from parent %d: %q, want %q", lines[0], ppid, got, c.want)
			}
		})
	}
}

// With --piko, each payload's run loop (Linux and macOS) runs the server's
// piko subcommand in place of itself, with the rest of the line, in the
// environment it gives the server: studio.env read, INDEX_BASE in the data
// folder. It only reads: no folder of the data, the logs or the documents
// is made, and nothing is started in the background.
func TestTheRunLoopRunsPikoAndOnlyReads(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the payloads' scripts, run here")
	}
	for _, c := range []struct{ name, script, res string }{
		{"linux", "../../../deploy/linux/studio-run.sh", "activate-studio"},
		{"macos", "../../../deploy/mac/studio-run.sh", "ACTIVATE Studio.app/Contents/Resources"},
	} {
		t.Run(c.name, func(t *testing.T) {
			script, err := os.ReadFile(c.script)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			res, data, said := filepath.Join(root, c.res), filepath.Join(root, "data"), filepath.Join(root, "said")
			write(t, filepath.Join(res, "studio-run.sh"), string(script), 0o755)
			write(t, filepath.Join(data, "studio.env"), "STUDIO_PIKO_SETUP='on'\n", 0o600)
			write(t, filepath.Join(res, "app", "bin", "studio-server"), "#!/bin/bash\n{ printf '%s|' \"$@\"; echo; echo \"$INDEX_BASE\"; echo \"$STUDIO_PIKO_SETUP\"; echo \"$STUDIO_PROJECT_ROOT\"; echo \"$KB_ROOT\"; } >"+said+"\nexit 3\n", 0o755)
			before := pathsUnder(t, root)
			// A run loop that took --piko for its data folder would not end.
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/bash", filepath.Join(res, "studio-run.sh"), "--piko", data, "-r", "s1", "-p", "two words")
			cmd.WaitDelay = time.Second
			cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin", "SHELL=/bin/sh"}
			cmd.Dir = root
			out, err := cmd.CombinedOutput()
			if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 3 {
				t.Fatalf("exit %v, want the subcommand's 3: %s", err, out)
			}
			b, _ := os.ReadFile(said)
			want := "piko|-r|s1|-p|two words|\n" + filepath.Join(data, "index") + "\non\n" + filepath.Join(res, "app") + "\n" + filepath.Join(root, "Documents", "ACTIVATE Studio") + "\n"
			if string(b) != want {
				t.Errorf("the server was run with\n%s\nwant\n%s", b, want)
			}
			os.Remove(said)
			if after := pathsUnder(t, root); after != before {
				t.Errorf("it wrote:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// pathsUnder is every path under root.
func pathsUnder(t *testing.T, root string) string {
	t.Helper()
	var all []string
	filepath.WalkDir(root, func(p string, _ os.DirEntry, err error) error {
		if err == nil {
			all = append(all, strings.TrimPrefix(p, root))
		}
		return nil
	})
	return strings.Join(all, " ")
}
