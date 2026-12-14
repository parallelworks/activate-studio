package index

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
)

// A build of a big folder scans it twice before gufi_dir2index starts:
// ScanLatest, then surveyDirs as the names phase starts. These two tests
// make a synthetic tree and time each scan over it, one per process, so
// the OS threads a scan made are its own; scripts/bigtree_bench.sh runs
// them.

// TestBigTreeMake makes STUDIO_BIGTREE_SIZE ("folders,files") under
// STUDIO_BIGTREE: folders eight to a parent, and one folder in 200 holding
// 200 times the share of files the others do.
func TestBigTreeMake(t *testing.T) {
	root, size := os.Getenv("STUDIO_BIGTREE"), os.Getenv("STUDIO_BIGTREE_SIZE")
	if root == "" || size == "" {
		t.Skip("STUDIO_BIGTREE or STUDIO_BIGTREE_SIZE unset")
	}
	var folders, files int
	if _, err := fmt.Sscanf(size, "%d,%d", &folders, &files); err != nil || folders < 1 || files < 0 {
		t.Fatalf("STUDIO_BIGTREE_SIZE %q: want folders,files", size)
	}
	const fan, bigEvery, bigWeight = 8, 200, 200
	dirs := make([]string, folders)
	dirs[0] = root
	for i := 1; i < folders; i++ {
		dirs[i] = filepath.Join(dirs[(i-1)/fan], fmt.Sprintf("d%d", (i-1)%fan))
	}
	weight := func(i int) int {
		if i%bigEvery == bigEvery/2 {
			return bigWeight
		}
		return 1
	}
	total := 0
	for i := range folders {
		total += weight(i)
	}
	counts, placed := make([]int, folders), 0
	for i := range folders {
		counts[i] = files * weight(i) / total
		placed += counts[i]
	}
	for i := 0; placed < files; i = (i + 1) % folders {
		counts[i]++
		placed++
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	errs := make(chan error, 1)
	for range 4 * runtime.NumCPU() {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < folders; i = int(next.Add(1)) - 1 {
				for f := range counts[i] {
					if err := os.WriteFile(filepath.Join(dirs[i], fmt.Sprintf("f%05d.txt", f)), nil, 0o644); err != nil {
						select {
						case errs <- err:
						default:
						}
						return
					}
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
}

// TestBigTreeScan runs STUDIO_BIGTREE_STEP over STUDIO_BIGTREE, "scan"
// (ScanLatest, as a build or sync takes it), "survey" (surveyDirs, as the
// names phase counts the folders) or "pre" (the two in turn, as a build
// runs them before gufi_dir2index), and prints a BIGTREE line of JSON: its
// wall and CPU seconds, the folders it found, and the OS threads and
// goroutines it ran at most.
func TestBigTreeScan(t *testing.T) {
	root, step := os.Getenv("STUDIO_BIGTREE"), os.Getenv("STUDIO_BIGTREE_STEP")
	if root == "" {
		t.Skip("STUDIO_BIGTREE unset")
	}
	parts := map[string]float64{}
	scan := func() int {
		t0 := time.Now()
		defer func() { parts["scanSeconds"] = time.Since(t0).Seconds() }()
		return len(ScanLatest(root, skipfile.Default).Order)
	}
	survey := func() int {
		t0 := time.Now()
		defer func() { parts["surveySeconds"] = time.Since(t0).Seconds() }()
		n, _ := surveyDirs(root, false, skipfile.Default)
		return n
	}
	steps := map[string]func() int{
		"scan":   scan,
		"survey": survey,
		"pre": func() int {
			scan()
			return survey()
		},
	}
	run, ok := steps[step]
	if !ok {
		t.Fatalf("STUDIO_BIGTREE_STEP %q: want scan, survey or pre", step)
	}
	threads := pprof.Lookup("threadcreate")
	threads0, cpu0 := threads.Count(), cpuSeconds()
	// STUDIO_BIGTREE_STACKS names a file for the goroutines, written the
	// first time there are more than the scans' slots and a few.
	stacks := os.Getenv("STUDIO_BIGTREE_STACKS")
	var peak atomic.Int64
	stop := make(chan struct{})
	var sampled sync.WaitGroup
	sampled.Go(func() {
		tick := time.NewTicker(500 * time.Microsecond)
		defer tick.Stop()
		for {
			n := int64(runtime.NumGoroutine())
			if n > peak.Load() {
				peak.Store(n)
			}
			if stacks != "" && n > int64(scanWorkers()+8) {
				if f, err := os.Create(stacks); err == nil {
					fmt.Fprintf(f, "NumGoroutine %d\n", n)
					pprof.Lookup("goroutine").WriteTo(f, 1)
					f.Close()
				}
				stacks = ""
			}
			select {
			case <-stop:
				return
			case <-tick.C:
			}
		}
	})
	t0 := time.Now()
	folders := run()
	wall := time.Since(t0)
	close(stop)
	sampled.Wait()
	out := map[string]any{
		"step": step, "seconds": wall.Seconds(), "cpuSeconds": cpuSeconds() - cpu0, "folders": folders,
		"threadsMade": threads.Count() - threads0, "threads": threads.Count(), "peakGoroutines": peak.Load(),
		"maxRSSMB": procStatusKB("VmHWM") / 1024, "gomaxprocs": runtime.GOMAXPROCS(0), "uid": os.Getuid(),
	}
	if step == "pre" {
		for k, v := range parts {
			out[k] = v
		}
	}
	b, _ := json.Marshal(out)
	fmt.Printf("BIGTREE %s\n", b)
}

// cpuSeconds is the user and system CPU time this process used, from
// /proc (Linux); 0 elsewhere.
func cpuSeconds() float64 {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+2:])
	if len(f) < 13 {
		return 0
	}
	utime, _ := strconv.ParseFloat(f[11], 64)
	stime, _ := strconv.ParseFloat(f[12], 64)
	return (utime + stime) / 100
}

// procStatusKB is a kB field of /proc/self/status (Linux); 0 elsewhere.
func procStatusKB(field string) int {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, field+":"); ok {
			n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(v), " kB"))
			return n
		}
	}
	return 0
}
