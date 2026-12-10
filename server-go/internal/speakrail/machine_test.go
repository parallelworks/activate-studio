package speakrail

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

const tb = int64(1_000_000_000_000)

func nvidia(total, free float64) Machine {
	return Machine{OS: "linux", Arch: "amd64", Memory: 64 * gib, GPU: &GPU{"NVIDIA TEST", gibs(total), gibs(free)}, Git: true, Disk: tb,
		Images: map[string]bool{vllmImage: true, audioImage: true}}
}

func TestFit(t *testing.T) {
	mac := func(mem int64, change func(*Machine)) Machine {
		m := Machine{OS: "darwin", Arch: "arm64", Memory: mem * gib, Tools: true, Git: true, Disk: tb}
		if change != nil {
			change(&m)
		}
		return m
	}
	with := func(m Machine, change func(*Machine)) Machine { change(&m); return m }
	for _, c := range []struct {
		name    string
		m       Machine
		options []string
		says    string // in the reasons or the note
	}{
		{"Mac of 16 GB", mac(16, nil), []string{"mac-e4b"}, ""},
		{"Mac of 8 GB", mac(8, nil), nil, "16 GB of memory, and this Mac has 8 GB"},
		{"Intel Mac", mac(32, func(m *Machine) { m.Arch = "amd64" }), nil, "Apple silicon"},
		{"Mac without the tools", mac(16, func(m *Machine) { m.Tools = false }), nil, "xcode-select --install"},
		{"Mac with a full disk", mac(16, func(m *Machine) { m.Disk = 10_000_000_000 }), nil, "15 GB of disk, and 10 GB is free"},
		{"24 GB GPU", nvidia(24, 23.6), []string{"nvidia-12b-24gb-highctx", "nvidia-e4b-16gb", "nvidia-e4b-12gb"}, ""},
		{"24 GB GPU a desktop uses", nvidia(24, 22), []string{"nvidia-e4b-16gb", "nvidia-e4b-12gb", "nvidia-12b-24gb-highctx"}, ""},
		{"24 GB GPU in use", nvidia(24, 2), []string{"nvidia-12b-24gb-highctx", "nvidia-e4b-16gb", "nvidia-e4b-12gb"}, "2 GB of 24 GB is free"},
		{"23 GB GPU", nvidia(22.5, 22.3), []string{"nvidia-e4b-16gb", "nvidia-e4b-12gb"}, ""},
		{"12 GB GPU", nvidia(12, 11.5), []string{"nvidia-e4b-12gb"}, ""},
		{"8 GB GPU", nvidia(8, 8), nil, "12 GB of memory, and the NVIDIA TEST has 8 GB"},
		{"no GPU", with(nvidia(24, 24), func(m *Machine) { m.GPU = nil }), nil, "NVIDIA GPU with 12 GB of memory or more, and none was found"},
		{"broken driver", with(nvidia(24, 24), func(m *Machine) { m.GPU, m.GPUProblem = nil, "version mismatch" }), nil, "does not answer: version mismatch"},
		{"no Docker", with(nvidia(24, 24), func(m *Machine) { m.DockerProblem = "Docker is not installed." }), nil, "Docker is not installed."},
		{"little memory", with(nvidia(24, 24), func(m *Machine) { m.Memory = 8 * gib }), nil, "16 GB of memory beside the GPU's"},
		{"another Speakrail", with(nvidia(24, 24), func(m *Machine) { m.Other = "a Speakrail service" }), nil, "one at a time"},
		{"in a container", with(nvidia(24, 24), func(m *Machine) { m.Contained = true }), nil, "in a container"},
		{"ARM Linux", with(nvidia(24, 24), func(m *Machine) { m.Arch = "arm64" }), nil, "64-bit Intel or AMD Linux"},
		{"Windows", Machine{OS: "windows", Arch: "amd64"}, nil, "Apple silicon"},
		{"images to come, small disk", with(nvidia(16, 15.5), func(m *Machine) { m.Images, m.Disk = nil, 30_000_000_000 }), nil, "40 GB of disk, and 30 GB is free"},
	} {
		f := fit(c.m)
		var got []string
		for _, o := range f.Options {
			got = append(got, o.ID)
		}
		if !slices.Equal(got, c.options) {
			t.Errorf("%s: options %v, want %v (%v)", c.name, got, c.options, f.Reasons)
		}
		if said := strings.Join(append(f.Reasons, f.Note), " "); !strings.Contains(said, c.says) || (c.says == "") != (strings.TrimSpace(said) == "") {
			t.Errorf("%s: says %q, want %q", c.name, said, c.says)
		}
	}
	o := fit(with(nvidia(16, 15.5), func(m *Machine) { m.Images = nil })).Options[0]
	if !o.Images || o.Disk < o.Download+20_000_000_000 {
		t.Errorf("the images are not counted: %+v", o)
	}
}

// Breeze's license does not allow commercial use.
func TestNeverOffersTheBreezeVoice(t *testing.T) {
	for _, s := range Setups {
		if s.ID == "nvidia-12b-24gb" || strings.Contains(strings.ToLower(s.Label), "breeze") {
			t.Errorf("offers %s", s.ID)
		}
		if len(models()[s.ID]) == 0 {
			t.Errorf("%s has no pinned files", s.ID)
		}
		for _, f := range models()[s.ID] {
			if strings.Contains(strings.ToLower(f.Repo+f.Path), "breeze") {
				t.Errorf("%s downloads %s", s.ID, f.Path)
			}
			if len(f.Revision) != 40 || len(f.SHA256) != 64 && len(f.Git) != 40 {
				t.Errorf("%s: %s is not pinned", s.ID, f.Dest)
			}
		}
	}
}

// fakeSystem answers commands by the start of their line.
func fakeSystem(answers map[string]string, fails map[string]string) System {
	return System{OS: "linux", Arch: "amd64", Memory: func() int64 { return 64 * gib }, Disk: func(string) int64 { return tb }, InBox: func() bool { return false },
		Look: func(string) bool { return true },
		Run: func(_ context.Context, name string, args ...string) (string, error) {
			line := strings.Join(append([]string{name}, args...), " ")
			for k, v := range fails {
				if strings.HasPrefix(line, k) {
					return "", errors.New(v)
				}
			}
			for k, v := range answers {
				if strings.HasPrefix(line, k) {
					return v, nil
				}
			}
			return "", nil
		}}
}

func TestLook(t *testing.T) {
	smi := "NVIDIA T4, 15360, 15000\nNVIDIA A30, 24576, 24000\n"
	answers := map[string]string{"nvidia-smi": smi, "docker info": `{"nvidia":{},"runc":{}}`, "docker ps": ""}
	m := look(t.Context(), fakeSystem(answers, nil), "/data/speakrail")
	if m.GPU == nil || m.GPU.Name != "NVIDIA A30" || m.GPU.Total != 24<<30 || m.DockerProblem != "" || m.Other != "" || !m.Images[vllmImage] {
		t.Errorf("%+v", m)
	}
	for want, c := range map[string]struct{ answers, fails map[string]string }{
		"may not use it":           {answers, map[string]string{"docker info": "permission denied while trying to connect"}},
		"does not answer":          {answers, map[string]string{"docker info": "Cannot connect to the Docker daemon"}},
		"NVIDIA Container Toolkit": {map[string]string{"nvidia-smi": smi, "docker info": `{"runc":{}}`}, nil},
	} {
		if got := look(t.Context(), fakeSystem(c.answers, c.fails), "/data/speakrail").DockerProblem; !strings.Contains(got, want) {
			t.Errorf("%q, want %q", got, want)
		}
	}
	m = look(t.Context(), fakeSystem(answers, map[string]string{"docker image inspect -f {{.Id}} " + vllmImage: "No such image"}), "/data/speakrail")
	if m.Images[vllmImage] || !m.Images[audioImage] {
		t.Errorf("images: %v", m.Images)
	}
}

// A Speakrail that starts removes the containers of another by name, so
// one that is not this Studio's is found in every form it shows.
func TestAnotherSpeakrail(t *testing.T) {
	const home = "/data/speakrail"
	for name, c := range map[string]struct {
		answers map[string]string
		want    string
	}{
		"none":                 {map[string]string{"ps": "bash\npython train.py\n"}, ""},
		"ours":                 {map[string]string{"ps": home + "/venv/bin/python -u -m speakrail run --config x\n", "docker ps": "speakrail-llm\n", "docker inspect": home + "/models\n"}, ""},
		"theirs, started":      {map[string]string{"ps": "/home/ann/sr/venv/bin/python -m speakrail run --config x\n"}, "a Speakrail service"},
		"theirs, its server":   {map[string]string{"ps": "/home/ann/sr/venv/bin/python -u -m speakrail.harness.server\n"}, "a Speakrail service"},
		"theirs, a container":  {map[string]string{"docker ps": "speakrail-llm\n", "docker inspect": "/home/ann/sr/models\n"}, "the container speakrail-llm"},
		"only its installer":   {map[string]string{"ps": "/home/ann/sr/venv/bin/python -m speakrail install --yes\n"}, ""},
		"a folder named alike": {map[string]string{"docker ps": "speakrail-llm\n", "docker inspect": home + "2/models\n"}, "the container speakrail-llm"},
	} {
		if got := other(t.Context(), fakeSystem(c.answers, nil), home); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A configuration's share of the GPU is for the card it is written for; on
// a larger one it is the same memory.
func TestGPUShare(t *testing.T) {
	config := "[params.\"llm/vllm-docker\"]\ncpu_offload_gb = \"6\"\ngpu_share = \"0.48\"       # about 5.6 GiB\n"
	for _, c := range []struct {
		card, total int64
		want        string
	}{
		{gibs(12), 12282 << 20, ""},
		{gibs(16), 16376 << 20, ""},
		{gibs(24), 24576 << 20, ""},
		{gibs(12), 24576 << 20, "0.240"},
		{gibs(24), 81559 << 20, "0.145"},
	} {
		if got := gpuShare(config, "llm/vllm-docker", c.card, c.total); got != c.want {
			t.Errorf("%d of %d: %q, not %q", c.card, c.total, got, c.want)
		}
	}
	if got := gpuShare("[engines]\n", "llm/vllm-docker", gibs(12), gibs(24)); got != "" {
		t.Errorf("no share: %q", got)
	}
}
