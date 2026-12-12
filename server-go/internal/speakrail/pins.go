package speakrail

import (
	_ "embed"
	"encoding/json"
	"sync"
)

// What an install holds is fixed here: Speakrail's source by commit, its
// models by revision and checksum (files/models.json, which pin.py writes),
// its container images by digest, uv by checksum, and the Python packages
// by the day they are resolved at. A Studio release that moves one of these
// offers the people who set voice up an update (pinned, Manager.State).

// Commit is the Speakrail commit installed (version 0.2.0).
const Commit = "aba4e7d130e7f34cccf375523186401307f797b0"

// sourceURL is where the commit is fetched from.
const sourceURL = "https://github.com/speakrail/speakrail.git"

// packagesBefore is the day Python packages are resolved at: none
// published after it is used.
const packagesBefore = "2026-12-09T00:00:00Z"

// uvVersion is the uv that sets up Python, as Speakrail's installer uses.
const uvVersion = "0.11.8"

// uvBuilds are uv's release builds and their checksums, by GOOS/GOARCH.
var uvBuilds = map[string]struct{ target, sha256 string }{
	"darwin/arm64": {"aarch64-apple-darwin", "c729adb365114e844dd7f9316313a7ed6443b89bb5681d409eebac78b0bd06c8"},
	"linux/amd64":  {"x86_64-unknown-linux-gnu", "56dd1b66701ecb62fe896abb919444e4b83c5e8645cca953e6ddd496ff8a0feb"},
}

// images are the container images the NVIDIA setups run, by the name
// Speakrail's engines give them.
var images = map[string]string{
	"speakrail/vllm-openai:0.26.0-ple": vllmImage,
	"speakrail/audiocpp-server:0.2.0":  audioImage,
}

const (
	vllmImage  = "speakrail/vllm-openai@sha256:f6c90074e14041c5130b46da56f5750cbe956ef2e41d1883361ec3a2bb4f1361"
	audioImage = "speakrail/audiocpp-server@sha256:02a731108bf310178a9bf35da8327c1b39f8505337853409fdaaf6b44c2deccf"
)

// imageBytes is the disk the images take once unpacked.
var imageBytes = map[string]int64{vllmImage: 19_000_000_000, audioImage: 4_200_000_000}

// asyncPatch adds background client tools to Speakrail's live API, which
// voice mode's one tool runs as (web/src/voice/session.ts). Speakrail at
// Commit does not have them.
//
//go:embed files/background-client-tools.patch
var asyncPatch []byte

// loopbackShim keeps vLLM's internal listeners on the loopback address.
//
//go:embed files/loopback_listen.c
var loopbackShim []byte

//go:embed files/models.json
var modelsJSON []byte

// modelFile is one file of a setup's models.
type modelFile struct {
	Dest     string `json:"dest"`
	Repo     string `json:"repo"`
	Revision string `json:"revision"`
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	SHA256   string `json:"sha256,omitempty"`
	// Git is the git blob id of a file kept in git, which has no SHA256.
	Git string `json:"git,omitempty"`
}

// models are the files of each setup.
var models = sync.OnceValue(func() map[string][]modelFile {
	var m map[string][]modelFile
	if err := json.Unmarshal(modelsJSON, &m); err != nil {
		panic("speakrail: files/models.json: " + err.Error())
	}
	return m
})

const gib = int64(1) << 30

// Setup is one of Speakrail's configurations this Studio offers. Its
// nvidia-12b-24gb is never offered: the license of its voice, Breeze, does
// not allow commercial use.
type Setup struct {
	ID    string
	Label string
	OS    string // runtime.GOOS it runs on
	// Memory is the least unified or GPU memory it fits in: its measured
	// peak and the reserve Speakrail keeps (4 GiB on a Mac, 1 GiB on an
	// NVIDIA GPU).
	Memory int64
	// Peak is the memory its engines take while loaded.
	Peak int64
	// Card is the GPU memory its configuration is written for: it gives
	// vLLM a share of the card, which takes more on a larger one
	// (gpuShare). 0 on a Mac.
	Card int64
}

// Setups are the ones offered, the preferred first: a later one is taken
// where an earlier one does not fit.
var Setups = []Setup{
	{"mac-e4b", "Gemma 4 E4B on this Mac", "darwin", gibs(14.7), gibs(10.7), 0},
	{"nvidia-12b-24gb-highctx", "Gemma 4 12B (24 GB GPU)", "linux", gibs(23.7), gibs(22.7), gibs(24)},
	{"nvidia-e4b-16gb", "Gemma 4 E4B (16 GB GPU)", "linux", gibs(14.8), gibs(13.8), gibs(16)},
	{"nvidia-e4b-12gb", "Gemma 4 E4B, smaller recognizer (12 GB GPU)", "linux", gibs(11.6), gibs(10.6), gibs(12)},
}

func gibs(n float64) int64 { return int64(n * float64(gib)) }

// setup is the setup named id.
func setup(id string) (Setup, bool) {
	for _, s := range Setups {
		if s.ID == id {
			return s, true
		}
	}
	return Setup{}, false
}

// ModelBytes is the size of the setup's models.
func (s Setup) ModelBytes() int64 {
	var n int64
	for _, f := range models()[s.ID] {
		n += f.Size
	}
	return n
}

// images are the container images the setup runs.
func (s Setup) images() []string {
	if s.OS != "linux" {
		return nil
	}
	return []string{audioImage, vllmImage}
}

// softwareBytes is the room Python, Speakrail and its libraries take.
const softwareBytes = 2 * 1_000_000_000

// Pin names what this release installs, so an install made by another
// release is known by it.
func Pin() string { return pin }

var pin = pinOf(asyncPatch, loopbackShim, modelsJSON)

// Label names the setup id.
func Label(id string) string { s, _ := setup(id); return s.Label }
