package memlimit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The control group's limit is the least of its own and every group above
// it, read as v2 or v1 gives it, inside a container or not.
func TestCgroupLimit(t *testing.T) {
	for _, c := range []struct {
		name   string
		cgroup string
		files  map[string]string
		want   uint64
	}{
		{"v2 nested, the job's limit above the step's", "0::/job/step\n",
			map[string]string{"job/memory.max": "4096\n", "job/step/memory.max": "max\n"}, 4096},
		{"v2 none", "0::/user.slice\n", map[string]string{"user.slice/memory.max": "max\n"}, 0},
		{"v1 the job's limit, the task's unlimited", "4:memory:/slurm/uid_1/job_2/step_0/task_0\n",
			map[string]string{
				"memory/slurm/uid_1/job_2/step_0/task_0/memory.limit_in_bytes": "9223372036854771712\n",
				"memory/slurm/uid_1/job_2/step_0/task_0/memory.stat":           "cache 0\nhierarchical_memory_limit 8192\n",
			}, 8192},
		{"v1 in a container with the host's path", "11:memory,other:/kubepods/pod1/abc\n",
			map[string]string{"memory/memory.limit_in_bytes": "2048\n"}, 2048},
	} {
		t.Run(c.name, func(t *testing.T) {
			proc, cg := t.TempDir(), t.TempDir()
			os.MkdirAll(filepath.Join(proc, "self"), 0o755)
			os.WriteFile(filepath.Join(proc, "self", "cgroup"), []byte(c.cgroup), 0o644)
			for f, v := range c.files {
				os.MkdirAll(filepath.Dir(filepath.Join(cg, f)), 0o755)
				os.WriteFile(filepath.Join(cg, f), []byte(v), 0o644)
			}
			oldP, oldC := procRoot, cgroupRoot
			procRoot, cgroupRoot = proc, cg
			defer func() { procRoot, cgroupRoot = oldP, oldC }()
			if got := cgroupLimit(); got != c.want {
				t.Fatalf("cgroupLimit = %d, want %d", got, c.want)
			}
		})
	}
}

// The process tree read from the kernel's lists of children is the one
// read from the whole process table.
func TestSnapshotChildrenMatchesAll(t *testing.T) {
	h := hog(t, 1, false)
	defer syscall.Kill(h, syscall.SIGKILL)
	_, viaKids, ok := Snapshot(os.Getpid())
	if !ok {
		t.Fatal("no snapshot")
	}
	_, viaAll, _ := snapshotAll(os.Getpid())
	has := func(ps []Proc) bool {
		for _, p := range ps {
			if p.PID == h && p.Start != 0 {
				return true
			}
		}
		return false
	}
	if !has(viaKids) || !has(viaAll) {
		t.Fatalf("hog %d missing: children %v, all %v", h, viaKids, viaAll)
	}
}

// A stopped subcommand of the server is named by its subcommand, read
// from its command line; anything else keeps its process name.
func TestShownName(t *testing.T) {
	// sleep, started as "studio-server.next 5": a server binary renamed
	// for an update, running a subcommand.
	cmd := exec.Command("bash", "-c", "exec -a studio-server.next sleep 5")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	deadline := time.Now().Add(2 * time.Second)
	for len(cmdline(cmd.Process.Pid)) < 2 || filepath.Base(cmdline(cmd.Process.Pid)[0]) != "studio-server.next" {
		if time.Now().After(deadline) {
			t.Fatalf("command line: %q", cmdline(cmd.Process.Pid))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := shownName(cmd.Process.Pid, "studio-server.n"); got != "studio-server 5" {
		t.Fatalf("server subcommand named %q", got)
	}
	if got := shownName(os.Getpid(), "memlimit.test"); got != "memlimit.test" {
		t.Fatalf("another program named %q", got)
	}
}

// A server started under a Studio that ended (from its terminal, or by pw
// code) carries that Studio's id, as do the shells it runs under: none of
// them is a leftover of it, and the server never governs itself.
func TestLeftoversSkipThisServer(t *testing.T) {
	if os.Getenv("MEMLIMIT_LEFTOVER_CHILD") == "1" {
		found := leftovers("me.1", os.Getuid())
		for _, l := range found {
			for pid := os.Getpid(); pid > 1; {
				if l.pid == pid {
					fmt.Printf("LEFTOVER %d\n", pid)
					os.Exit(3)
				}
				s, ok := readStat(pid)
				if !ok {
					break
				}
				pid = s.ppid
			}
		}
		fmt.Printf("CLEAN %d\n", len(found))
		os.Exit(0)
	}
	// A pid no process has: a Studio that is gone. The sleep beside the
	// test is what it left, and is found.
	cmd := exec.Command("bash", "-c", `sleep 30 & s=$!; "$0" -test.run '^TestLeftoversSkipThisServer$'; r=$?; kill $s; exit $r`, os.Args[0])
	cmd.Env = append(os.Environ(), "MEMLIMIT_LEFTOVER_CHILD=1", ServerEnv+"=4194000.7")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "CLEAN 1") {
		t.Fatalf("%v: %s", err, out)
	}
}
