package speakrail

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Machine is what this computer has for Speakrail, as far as it shows.
type Machine struct {
	OS, Arch string
	// Memory is the computer's memory, in bytes.
	Memory int64
	// GPU is the NVIDIA GPU with the most memory, or nil; GPUProblem is why
	// nvidia-smi gave none.
	GPU        *GPU
	GPUProblem string
	// Tools is whether a Mac has Apple's command line tools, and Git
	// whether git is there.
	Tools, Git bool
	// DockerProblem is why containers cannot use the GPU here, or "".
	DockerProblem string
	// Disk is what the disk of the install folder has free.
	Disk int64
	// Images are the container images already here.
	Images map[string]bool
	// Contained is whether the Studio itself runs in a container.
	Contained bool
	// Other is another Speakrail running here, in words, or "".
	Other string
}

// GPU is an NVIDIA GPU; memory in bytes.
type GPU struct {
	Name        string
	Total, Free int64
}

// System runs the programs and reads the files the checks ask; tests
// replace it.
type System struct {
	OS, Arch string
	Run      func(ctx context.Context, name string, args ...string) (string, error)
	Look     func(name string) bool
	Memory   func() int64
	Disk     func(dir string) int64
	InBox    func() bool
}

// host is this computer.
func host() System {
	return System{
		OS: runtime.GOOS, Arch: runtime.GOARCH,
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.WaitDelay = time.Second
			var out, errs strings.Builder
			cmd.Stdout, cmd.Stderr = &out, &errs
			err := cmd.Run()
			if err != nil && strings.TrimSpace(errs.String()) != "" {
				err = fmt.Errorf("%s", firstLine(errs.String()))
			}
			return out.String(), err
		},
		Look:   func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		Memory: memory,
		Disk:   diskFree,
		InBox:  contained,
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// contained is whether this process runs in a container.
func contained() bool {
	if os.Getenv("APPTAINER_CONTAINER") != "" || os.Getenv("SINGULARITY_CONTAINER") != "" {
		return true
	}
	for _, f := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(f); err == nil {
			return true
		}
	}
	return false
}

// look reads what this computer has. home is the Studio's own install.
func look(ctx context.Context, sys System, home string) Machine {
	m := Machine{OS: sys.OS, Arch: sys.Arch, Memory: sys.Memory(), Disk: sys.Disk(home), Git: sys.Look("git"), Contained: sys.InBox(), Images: map[string]bool{}}
	switch {
	case sys.OS == "darwin":
		// Running git or clang without the tools opens macOS's own offer to
		// install them, so this asks where they are instead.
		_, err := sys.Run(ctx, "/usr/bin/xcode-select", "-p")
		m.Tools = err == nil
		return m
	case sys.OS != "linux" || sys.Arch != "amd64":
		return m
	}
	m.GPU, m.GPUProblem = gpu(ctx, sys)
	if m.GPU == nil || m.Contained {
		return m
	}
	m.DockerProblem = docker(ctx, sys)
	if m.DockerProblem != "" {
		return m
	}
	for _, i := range []string{vllmImage, audioImage} {
		_, err := sys.Run(ctx, "docker", "image", "inspect", "-f", "{{.Id}}", i)
		m.Images[i] = err == nil
	}
	m.Other = other(ctx, sys, home)
	return m
}

// gpu is the NVIDIA GPU with the most memory, or why there is none.
func gpu(ctx context.Context, sys System) (*GPU, string) {
	if !sys.Look("nvidia-smi") {
		return nil, ""
	}
	out, err := sys.Run(ctx, "nvidia-smi", "--query-gpu=name,memory.total,memory.free", "--format=csv,noheader,nounits")
	if err != nil {
		why := firstLine(out)
		if why == "" {
			why = err.Error()
		}
		return nil, why
	}
	var best *GPU
	for _, l := range strings.Split(out, "\n") {
		p := strings.Split(l, ",")
		if len(p) != 3 {
			continue
		}
		total, e1 := strconv.ParseInt(strings.TrimSpace(p[1]), 10, 64)
		free, e2 := strconv.ParseInt(strings.TrimSpace(p[2]), 10, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		if g := (GPU{strings.TrimSpace(p[0]), total << 20, free << 20}); best == nil || g.Total > best.Total {
			best = &g
		}
	}
	return best, ""
}

// docker is why Docker cannot run a container on the GPU, or "".
func docker(ctx context.Context, sys System) string {
	if !sys.Look("docker") {
		return "Docker is not installed."
	}
	out, err := sys.Run(ctx, "docker", "info", "--format", "{{json .Runtimes}}")
	if err != nil {
		if s := strings.ToLower(err.Error()); strings.Contains(s, "permission denied") {
			return "Docker is installed, but this account may not use it. Add the account to the docker group, sign in again, then check again."
		}
		return "Docker is installed, but it does not answer. Start it, then check again."
	}
	if !strings.Contains(out, "nvidia") {
		return "Docker cannot use the GPU: the NVIDIA Container Toolkit is not set up."
	}
	return ""
}

// other is a Speakrail running here outside home, or "". Speakrail's
// containers have fixed names, and one that starts removes those of
// another, so a computer runs one at a time.
func other(ctx context.Context, sys System, home string) string {
	if out, err := sys.Run(ctx, "ps", "-axww", "-o", "args="); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if speakrailProcess(l) && !strings.HasPrefix(l, home+"/") {
				return "a Speakrail service"
			}
		}
	}
	names, _ := containers(ctx, sys, home)
	for n, ours := range names {
		if !ours {
			return "the container " + n
		}
	}
	return ""
}

// speakrailProcess is whether a command line is a Speakrail host or its
// conversation server.
func speakrailProcess(args string) bool {
	if strings.Contains(args, " -m speakrail.harness.server") {
		return true
	}
	_, rest, ok := strings.Cut(args, " -m speakrail ")
	return ok && strings.HasPrefix(rest, "run")
}

// containers are the running containers with Speakrail's names, and
// whether each is of the install at home (it mounts its folders).
func containers(ctx context.Context, sys System, home string) (map[string]bool, error) {
	out, err := sys.Run(ctx, "docker", "ps", "--filter", "name=^speakrail-", "--format", "{{.Names}}")
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, n := range strings.Fields(out) {
		mounts, err := sys.Run(ctx, "docker", "inspect", "-f", `{{range .Mounts}}{{println .Source}}{{end}}`, n)
		if err != nil {
			continue
		}
		for _, s := range strings.Split(mounts, "\n") {
			names[n] = names[n] || strings.HasPrefix(s, home+"/")
		}
	}
	return names, nil
}

// Option is a setup this computer can run.
type Option struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Download is the models' size, and Disk all it takes on disk, the
	// container images not here yet included.
	Download int64 `json:"download"`
	Disk     int64 `json:"disk"`
	// Images is whether container images come down as well.
	Images bool `json:"images,omitempty"`
}

// HostFit is what fits on the host of a Studio ACTIVATE started, where the
// speakrail workflow installs Speakrail in home. In a container the Studio
// cannot see the host, and offers every setup.
func HostFit(ctx context.Context, home string) Fit { return hostFit(look(ctx, host(), home)) }

func hostFit(m Machine) Fit {
	if !m.Contained {
		return fit(m)
	}
	f := Fit{Options: []Option{}, Reasons: []string{}, Note: "This Studio runs in a container and cannot see its host's GPU. Choose the models that fit it."}
	for _, s := range Setups {
		if s.OS == m.OS && m.Arch == "amd64" {
			f.Options = append(f.Options, Option{ID: s.ID, Label: s.Label, Download: s.ModelBytes(), Images: true})
		}
	}
	if len(f.Options) == 0 {
		f.Reasons = append(f.Reasons, "Voice needs a 64-bit Intel or AMD Linux host with an NVIDIA GPU.")
	}
	return f
}

// Fit is what this computer can run: the setups, the one to take first,
// or why none.
type Fit struct {
	Computer string   `json:"computer"`
	Options  []Option `json:"options"`
	Reasons  []string `json:"reasons"`
	// Note is something to know before setting up: the GPU is in use.
	Note string `json:"note,omitempty"`
}

// fit says what m can run.
func fit(m Machine) Fit {
	f := Fit{Options: []Option{}, Reasons: []string{}}
	no := func(format string, a ...any) Fit {
		f.Reasons = append(f.Reasons, fmt.Sprintf(format, a...))
		return f
	}
	var room, free int64
	switch {
	case m.OS == "darwin":
		f.Computer = "Mac with " + gb(m.Memory) + " of memory"
		if m.Arch != "arm64" {
			return no("Voice needs a Mac with Apple silicon.")
		}
		room = m.Memory
		if room < gibs(14.7) {
			return no("Voice needs 16 GB of memory, and this Mac has %s.", gb(room))
		}
		if !m.Tools {
			no("Voice needs Apple's command line tools. Run xcode-select --install in Terminal, then check again.")
		}
	case m.OS == "linux" && m.Arch == "amd64":
		if m.Contained {
			return no("This Studio runs in a container, where it cannot start the voice service's own containers.")
		}
		if m.GPU == nil {
			if m.GPUProblem != "" {
				return no("The NVIDIA driver does not answer: %s", m.GPUProblem)
			}
			return no("Voice needs an NVIDIA GPU with 12 GB of memory or more, and none was found.")
		}
		f.Computer = m.GPU.Name + ", " + gb(m.GPU.Total)
		room, free = m.GPU.Total, m.GPU.Free
		if room < gibs(11.6) {
			return no("Voice needs a GPU with 12 GB of memory, and the %s has %s.", m.GPU.Name, gb(room))
		}
		if m.Memory < gibs(14.5) {
			no("Voice needs 16 GB of memory beside the GPU's, and this computer has %s.", gb(m.Memory))
		}
		if m.DockerProblem != "" {
			no("%s", m.DockerProblem)
		}
		if m.Other != "" {
			no("Another Speakrail already runs on this computer (%s), and a computer runs one at a time. Use it by its address, or stop it and check again.", m.Other)
		}
	default:
		return no("Voice runs on a Mac with Apple silicon, or on 64-bit Intel or AMD Linux with an NVIDIA GPU.")
	}
	if !m.Git {
		no("Voice needs git to fetch Speakrail. Install it, then check again.")
	}
	if len(f.Reasons) > 0 {
		return f
	}
	var all, held []Option
	var least int64
	for _, s := range Setups {
		if s.OS != m.OS || s.Memory > room {
			continue
		}
		o := Option{ID: s.ID, Label: s.Label, Download: s.ModelBytes(), Disk: s.ModelBytes() + softwareBytes}
		for _, i := range s.images() {
			if !m.Images[i] {
				o.Images = true
				o.Disk += imageBytes[i]
			}
		}
		if least == 0 || o.Disk < least {
			least = o.Disk
		}
		switch {
		case o.Disk > m.Disk:
		case free > 0 && s.Peak > free:
			held = append(held, o)
		default:
			all = append(all, o)
		}
	}
	// A setup whose memory is taken now comes after those it would start
	// with.
	f.Options = append(f.Options, append(all, held...)...)
	if len(f.Options) == 0 {
		return no("Voice needs %s of disk, and %s is free.", gb10(least), gb10(m.Disk))
	}
	if len(all) == 0 && len(held) > 0 {
		f.Note = fmt.Sprintf("Other programs hold the GPU's memory now: %s of %s is free. Voice starts once they let it go.", gb(free), gb(room))
	}
	return f
}

// gb is memory as a computer's is named, in powers of two: "16 GB".
func gb(n int64) string {
	v := float64(n) / float64(gib)
	if v >= 10 || v == float64(int64(v)) {
		return strconv.Itoa(int(v+0.5)) + " GB"
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " GB"
}

// gb10 is disk space, in powers of ten: "35 GB".
func gb10(n int64) string {
	v := float64(n) / 1e9
	if v >= 10 {
		return strconv.Itoa(int(v+0.5)) + " GB"
	}
	return strconv.FormatFloat(v, 'f', 1, 64) + " GB"
}
