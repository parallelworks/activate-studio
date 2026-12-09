package speakrail

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Progress is how far a setup is. Done and Total are bytes of the models
// while those come down, and zero otherwise.
type Progress struct {
	Label   string    `json:"label"`
	Done    int64     `json:"done,omitempty"`
	Total   int64     `json:"total,omitempty"`
	Started time.Time `json:"started"`
}

// job is a setup under way.
type job struct {
	cancel context.CancelFunc
	done   chan struct{}
	log    *os.File

	mu sync.Mutex
	p  Progress
}

func (j *job) progress() *Progress {
	j.mu.Lock()
	defer j.mu.Unlock()
	p := j.p
	return &p
}

func (j *job) label(s string) {
	j.mu.Lock()
	j.p.Label, j.p.Done, j.p.Total = s, 0, 0
	j.mu.Unlock()
	fmt.Fprintf(j.log, "\n=== %s %s\n", time.Now().Format(time.DateTime), s)
}

func (j *job) bytes(done, total int64) {
	j.mu.Lock()
	j.p.Done, j.p.Total = done, total
	j.mu.Unlock()
}

// Refusal is why an action cannot be taken now, in words for the person.
type Refusal struct{ Message string }

func (r *Refusal) Error() string { return r.Message }

func refuse(format string, a ...any) error { return &Refusal{fmt.Sprintf(format, a...)} }

// Setup sets Speakrail up with the setup id, or the one that fits best
// when id is "", and starts it; it returns once that is under way. Run
// again it goes on from where the last one stopped, and it brings an
// install to this release's pins.
func (m *Manager) Setup(ctx context.Context, id string) error {
	if m.opts.Elsewhere != "" {
		return refuse("%s", m.opts.Elsewhere)
	}
	if rec := m.record(); rec != nil {
		if id != "" && id != rec.Setup {
			return refuse("Voice is set up another way on this computer. Remove it first.")
		}
		id = rec.Setup
	} else {
		f := fit(m.machine(ctx, true))
		if len(f.Options) == 0 {
			return refuse("%s", strings.Join(f.Reasons, " "))
		}
		if id == "" {
			id = f.Options[0].ID
		}
		if !slices.ContainsFunc(f.Options, func(o Option) bool { return o.ID == id }) {
			return refuse("This computer cannot run that setup.")
		}
	}
	s, ok := setup(id)
	if !ok {
		return refuse("This Studio does not know the setup voice was made with. Remove it, then set it up again.")
	}
	m.mu.Lock()
	if m.job != nil {
		m.mu.Unlock()
		return refuse("Voice is being set up already.")
	}
	jctx, cancel := context.WithCancel(context.Background())
	j := &job{cancel: cancel, done: make(chan struct{}), p: Progress{Label: "Starting", Started: time.Now()}}
	m.job, m.fail = j, ""
	m.mu.Unlock()
	if err := m.openLog(j); err != nil {
		cancel()
		m.mu.Lock()
		m.job = nil
		m.mu.Unlock()
		close(j.done)
		return err
	}
	go func() {
		defer cancel()
		err := m.install(jctx, j, s)
		if err == nil {
			err = m.finish(jctx, j)
		}
		if err != nil {
			fmt.Fprintf(j.log, "\n=== %s stopped: %v\n", time.Now().Format(time.DateTime), err)
			m.opts.Log.Warn("voice: setup stopped", "err", err.Error())
		}
		j.log.Close()
		m.mu.Lock()
		m.job = nil
		if err != nil && jctx.Err() == nil {
			m.fail = err.Error()
		}
		m.mu.Unlock()
		close(j.done)
	}()
	return nil
}

// Cancel stops the setup under way. What came down stays, for the next.
func (m *Manager) Cancel() {
	m.mu.Lock()
	j := m.job
	m.mu.Unlock()
	if j != nil {
		j.cancel()
		within(j.done, 20*time.Second)
	}
}

func (m *Manager) openLog(j *job) error {
	if err := os.MkdirAll(m.opts.Home, 0o755); err != nil {
		return fmt.Errorf("the folder for voice cannot be made: %w", err)
	}
	dir := filepath.Join(m.opts.Home, "logs")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("the folder for voice cannot be made: %w", err)
	}
	f, err := os.Create(filepath.Join(dir, "studio-setup.log"))
	j.log = f
	return err
}

// finish turns voice on and starts the service for the first time, which
// measures the computer and prepares the voice, so the first conversation
// need not wait for it.
func (m *Manager) finish(ctx context.Context, j *job) error {
	if err := m.opts.Installed(true); err != nil {
		return fmt.Errorf("the settings could not be saved: %w", err)
	}
	j.label("Starting voice for the first time")
	_, _, err := m.Ready(ctx, func(s string) { j.mu.Lock(); j.p.Label = s; j.mu.Unlock() })
	return err
}

// install is the setup's steps. Each leaves alone what it finds done.
func (m *Manager) install(ctx context.Context, j *job, s Setup) error {
	home := m.opts.Home
	rec := record{Pin: pin, Commit: Commit, Setup: s.ID}
	if old := m.record(); old != nil {
		rec.Pulled = old.Pulled
	}
	if err := m.writeRecord(rec); err != nil {
		return err
	}
	if err := m.Stop(ctx); err != nil {
		return err
	}
	env := m.env(map[string]string{
		"UV_CACHE_DIR": filepath.Join(home, "cache", "uv"), "UV_PYTHON_INSTALL_DIR": filepath.Join(home, "python"),
		"UV_NO_MODIFY_PATH": "1", "UV_PYTHON_PREFERENCE": "only-managed", "UV_EXCLUDE_NEWER": packagesBefore, "UV_NO_PROGRESS": "1",
		"GIT_TERMINAL_PROMPT": "0", "PYTHONUNBUFFERED": "1",
	})
	app, uv, python := filepath.Join(home, "app"), filepath.Join(home, "bin", "uv"), m.python()

	j.label("Getting Speakrail")
	if err := m.source(ctx, j, env, app); err != nil {
		return err
	}
	if err := m.uv(ctx, uv); err != nil {
		return err
	}
	for _, c := range [][]string{
		{uv, "python", "install", "--no-bin", "3.12"},
		{uv, "-q", "venv", "--allow-existing", "--python", "3.12", filepath.Join(home, "venv")},
		{uv, "pip", "install", "--python", python, "-e", app + "[install]"},
	} {
		if err := m.exec(ctx, j, home, env, nil, c[0], c[1:]...); err != nil {
			return fmt.Errorf("Python could not be set up: %w", err)
		}
	}

	if s.OS == "linux" {
		for _, i := range s.images() {
			if m.have(ctx, i) {
				continue
			}
			j.label("Downloading the container images")
			n, of := 0, 0
			err := m.exec(ctx, j, home, env, func(l string) {
				switch {
				case strings.Contains(l, "Pulling fs layer"):
					of++
				case strings.Contains(l, "Pull complete"), strings.Contains(l, "Already exists"):
					n++
				}
				if of > 0 {
					j.mu.Lock()
					j.p.Label = fmt.Sprintf("Downloading the container images (%d of %d parts of one)", min(n, of), of)
					j.mu.Unlock()
				}
			}, "docker", "pull", i)
			if err != nil {
				return fmt.Errorf("the container images could not be downloaded: %w", err)
			}
			rec.Pulled = append(rec.Pulled, i)
			if err := m.writeRecord(rec); err != nil {
				return err
			}
		}
		if err := m.engines(ctx, j, env, s); err != nil {
			return err
		}
	}

	j.label("Downloading the models")
	stop := m.watchModels(j, s)
	err := m.exec(ctx, j, app, env, func(l string) {
		switch {
		case strings.HasPrefix(l, "Setting up "), strings.HasPrefix(l, "Building audio.cpp"):
			j.mu.Lock()
			j.p.Label = "Building the speech engine"
			j.mu.Unlock()
		case strings.HasPrefix(l, "Fetching the models"):
			j.mu.Lock()
			j.p.Label = "Downloading the models"
			j.mu.Unlock()
		}
	}, python, "-m", "speakrail", "install", "--yes", "--no-modify-path", "--config", s.ID)
	stop()
	if err != nil {
		return err
	}

	j.label("Checking the files")
	if err := m.verify(s); err != nil {
		return err
	}
	rec.Done = true
	return m.writeRecord(rec)
}

func (m *Manager) python() string { return filepath.Join(m.opts.Home, "venv", "bin", "python") }

// have is whether a container image is here.
func (m *Manager) have(ctx context.Context, image string) bool {
	_, err := m.sys.Run(ctx, "docker", "image", "inspect", "-f", "{{.Id}}", image)
	return err == nil
}

// source puts Speakrail's source at Commit, with the Studio's patch, in app.
func (m *Manager) source(ctx context.Context, j *job, env []string, app string) error {
	git := func(args ...string) error {
		return m.exec(ctx, j, m.opts.Home, env, nil, "git", append([]string{"-C", app}, args...)...)
	}
	if err := os.MkdirAll(app, 0o755); err != nil {
		return err
	}
	patch := filepath.Join(m.opts.Home, "background-client-tools.patch")
	if err := os.WriteFile(patch, asyncPatch, 0o600); err != nil {
		return err
	}
	if err := git("init", "-q"); err != nil {
		return fmt.Errorf("git: %w", err)
	}
	if git("cat-file", "-e", Commit+"^{commit}") != nil {
		// A commit's name is the checksum of all it holds.
		if err := git("fetch", "-q", "--depth", "1", sourceURL, Commit); err != nil {
			return fmt.Errorf("Speakrail could not be fetched from GitHub: %w", err)
		}
	}
	if err := git("checkout", "-q", "-f", "--detach", Commit); err != nil {
		return fmt.Errorf("git: %w", err)
	}
	if err := git("apply", patch); err != nil {
		return fmt.Errorf("the Studio's change to Speakrail does not apply: %w", err)
	}
	return nil
}

// uv puts the pinned uv at path.
func (m *Manager) uv(ctx context.Context, path string) error {
	b, ok := uvBuilds[m.sys.OS+"/"+m.sys.Arch]
	if !ok {
		return refuse("Voice cannot be set up on this kind of computer.")
	}
	mark := path + ".version"
	if v, _ := os.ReadFile(mark); string(v) == uvVersion {
		if _, err := os.Stat(path); err == nil {
			return nil
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://github.com/astral-sh/uv/releases/download/"+uvVersion+"/uv-"+b.target+".tar.gz", nil)
	req.Header.Set("User-Agent", "activate-studio")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("uv, which sets up Python, could not be downloaded: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("uv, which sets up Python, could not be downloaded: HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 200<<20))
	if err != nil {
		return fmt.Errorf("uv, which sets up Python, could not be downloaded: %w", err)
	}
	bin, err := unpackUV(body, b.sha256)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, bin, 0o755); err != nil {
		return err
	}
	return os.WriteFile(mark, []byte(uvVersion), 0o644)
}

// unpackUV is the uv program in a release archive of the given checksum.
func unpackUV(archive []byte, sum string) ([]byte, error) {
	if h := sha256.Sum256(archive); hex.EncodeToString(h[:]) != sum {
		return nil, errors.New("uv, which sets up Python, came down changed: its checksum does not match")
	}
	z, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	t := tar.NewReader(z)
	for {
		h, err := t.Next()
		if err != nil {
			return nil, fmt.Errorf("uv is not in its archive: %w", err)
		}
		if filepath.Base(h.Name) == "uv" && h.Typeflag == tar.TypeReg {
			return io.ReadAll(io.LimitReader(t, 500<<20))
		}
	}
}

// engines writes the NVIDIA setups' engines as the Studio runs them, in
// <home>/engines, which Speakrail reads over its own: their images by
// digest, and vLLM's internal listeners, which would otherwise take
// connections from other computers, on the loopback address.
func (m *Manager) engines(ctx context.Context, j *job, env []string, s Setup) error {
	home := m.opts.Home
	shim := filepath.Join(home, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		return err
	}
	src, so, mark := filepath.Join(shim, "loopback_listen.c"), filepath.Join(shim, "loopback_listen.so"), filepath.Join(shim, "built")
	want := pinOf(loopbackShim)
	if b, _ := os.ReadFile(mark); string(b) != want || !exists(so) {
		if err := os.WriteFile(src, loopbackShim, 0o644); err != nil {
			return err
		}
		uid, gid := userIDs()
		// Built in the image it runs in, for that image's C library.
		if err := m.exec(ctx, j, home, env, nil, "docker", "run", "--rm", "--user", fmt.Sprintf("%d:%d", uid, gid), "--network", "none", "--entrypoint", "gcc",
			"-v", shim+":/shim", vllmImage, "-shared", "-fPIC", "-O2", "-o", "/shim/loopback_listen.so", "/shim/loopback_listen.c", "-ldl"); err != nil {
			return fmt.Errorf("the container image could not be prepared: %w", err)
		}
		if err := os.WriteFile(mark, []byte(want), 0o644); err != nil {
			return err
		}
	}
	config, err := os.ReadFile(filepath.Join(home, "app", "configs", s.ID+".toml"))
	if err != nil {
		return err
	}
	out := filepath.Join(home, "engines")
	if err := os.RemoveAll(out); err != nil {
		return err
	}
	for _, id := range tomlTable(string(config), "engines") {
		from, to := filepath.Join(home, "app", "engines", id), filepath.Join(out, id)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		if err := os.CopyFS(to, os.DirFS(from)); err != nil {
			return err
		}
		f := filepath.Join(to, "engine.toml")
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		text, err := engineTOML(id, string(b), shim)
		if err != nil {
			return err
		}
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

var (
	imageLine = regexp.MustCompile(`(?m)^image = "(speakrail/[^"]+)"`)
	envLine   = regexp.MustCompile(`(?m)^env = \{(.*)\}$`)
	mountLine = regexp.MustCompile(`(?m)^mounts = \[(.*)\]$`)
)

// engineTOML is an engine's manifest as the Studio runs it.
func engineTOML(id, text, shim string) (string, error) {
	changed := fmt.Errorf("Speakrail's %s engine is not as this Studio expects it", id)
	at := imageLine.FindAllStringSubmatch(text, -1)
	if len(at) != 1 || images[at[0][1]] == "" {
		return "", changed
	}
	text = imageLine.ReplaceAllLiteralString(text, `image = "`+images[at[0][1]]+`"`)
	if id != "llm/vllm-docker" {
		return text, nil
	}
	if len(envLine.FindAllString(text, -1)) != 1 || len(mountLine.FindAllString(text, -1)) != 1 {
		return "", changed
	}
	text = envLine.ReplaceAllStringFunc(text, func(l string) string {
		return strings.TrimRight(strings.TrimSuffix(l, "}"), " ") +
			`, VLLM_HOST_IP = "127.0.0.1", GLOO_SOCKET_IFNAME = "lo", NCCL_SOCKET_IFNAME = "lo", LD_PRELOAD = "/shim/loopback_listen.so" }`
	})
	return mountLine.ReplaceAllStringFunc(text, func(l string) string {
		return strings.TrimSuffix(l, "]") + `, "` + shim + `:/shim:ro"]`
	}), nil
}

// tomlTable is one table of a TOML file whose values are plain strings or
// numbers, as Speakrail's [engines] and [ports] are.
func tomlTable(text, name string) map[string]string {
	out, in := map[string]string{}, false
	for _, l := range strings.Split(text, "\n") {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "[") {
			in = l == "["+name+"]"
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !in || !ok || strings.HasPrefix(l, "#") {
			continue
		}
		v, _, _ = strings.Cut(v, "#")
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return out
}

// watchModels tells j how much of the setup's models is here, until the
// function it returns is called.
func (m *Manager) watchModels(j *job, s Setup) func() {
	quit := make(chan struct{})
	total := s.ModelBytes()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			j.bytes(m.modelsHere(s), total)
			select {
			case <-quit:
				return
			case <-t.C:
			}
		}
	}()
	return func() { close(quit) }
}

// modelsHere is how much of the setup's models is on disk.
func (m *Manager) modelsHere(s Setup) int64 {
	var n int64
	for _, f := range models()[s.ID] {
		p := filepath.Join(m.opts.Home, "models", f.Dest)
		fi, err := os.Stat(p)
		if err != nil {
			fi, err = os.Stat(p + ".part")
		}
		if err == nil {
			n += min(allocated(fi), f.Size)
		}
	}
	return n
}

// verify checks that what Speakrail's installer downloaded is what this
// release pins: by the checksums it checked each file against, and by the
// file itself for the small ones, which come without one.
func (m *Manager) verify(s Setup) error {
	b, err := os.ReadFile(filepath.Join(m.opts.Home, "state.json"))
	if err != nil {
		return fmt.Errorf("Speakrail's installer left no record of the models: %w", err)
	}
	var st struct {
		Current struct {
			Files []modelFile `json:"files"`
		} `json:"current"`
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return err
	}
	got := map[string]modelFile{}
	for _, f := range st.Current.Files {
		got[f.Dest] = f
	}
	for _, f := range models()[s.ID] {
		g, ok := got[f.Dest]
		same := ok && g.Repo == f.Repo && g.Revision == f.Revision && g.Path == f.Path && g.Size == f.Size && g.SHA256 == f.SHA256
		if same && f.Git != "" {
			content, err := os.ReadFile(filepath.Join(m.opts.Home, "models", f.Dest))
			same = err == nil && blob(content) == f.Git
		}
		if !same {
			return fmt.Errorf("a model file is not the one this Studio expects: %s", f.Dest)
		}
	}
	return nil
}

// blob is the id git gives a file.
func blob(b []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(b))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// keptEnv are the variables Speakrail's programs get from the Studio's:
// none of its keys or settings.
var keptEnv = regexp.MustCompile(`^(HOME|USER|LOGNAME|PATH|SHELL|LANG|LC_.*|TZ|TMPDIR|XDG_RUNTIME_DIR|DOCKER_HOST|DOCKER_CONTEXT|DOCKER_CONFIG|DEVELOPER_DIR|(?i:https?_proxy|no_proxy|all_proxy)|SSL_CERT_FILE|SSL_CERT_DIR|REQUESTS_CA_BUNDLE|CURL_CA_BUNDLE|GIT_SSL_CAINFO)$`)

// env is the environment of Speakrail's programs, with more added.
func (m *Manager) env(more map[string]string) []string {
	out := []string{"SPEAKRAIL_HOME=" + m.opts.Home, "SPEAKRAIL_UPDATE_CHECK=0", "NO_COLOR=1"}
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); keptEnv.MatchString(k) {
			out = append(out, kv)
		}
	}
	for k, v := range more {
		out = append(out, k+"="+v)
	}
	return out
}

// exec runs one program of the setup, its output in the log, line by line
// to each. A failure says what the program said last.
func (m *Manager) exec(ctx context.Context, j *job, dir string, env []string, each func(string), name string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fmt.Fprintf(j.log, "$ %s %s\n", name, strings.Join(args, " "))
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, env
	ownGroup(cmd)
	cmd.Cancel = func() error { killGroup(cmd); return nil }
	cmd.WaitDelay = 3 * time.Second
	w := &lines{log: j.log, each: each}
	cmd.Stdout, cmd.Stderr = w, w
	// The kernel ends the program with the thread that started it
	// (parentDeath), so this one is kept until then.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	err := cmd.Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if why := w.why(); why != "" {
			return errors.New(why)
		}
	}
	return err
}

// lines passes a program's output on by line and keeps the last ones.
type lines struct {
	log  io.Writer
	each func(string)
	part string
	last []string
}

func (w *lines) Write(b []byte) (int, error) {
	w.log.Write(b)
	w.part += string(b)
	for {
		l, rest, ok := strings.Cut(w.part, "\n")
		if !ok {
			return len(b), nil
		}
		w.part = rest
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if w.last = append(w.last, l); len(w.last) > 60 {
			w.last = w.last[1:]
		}
		if w.each != nil {
			w.each(l)
		}
	}
}

func (w *lines) why() string { return reason(append(w.last, strings.TrimSpace(w.part))) }

// reason is why a program failed, from its output: Speakrail's own error
// line and what it adds under it, else the last line.
func reason(out []string) string {
	var keep []string
	for _, l := range out {
		l = strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(l, "Error "):
			keep = []string{strings.TrimSpace(strings.TrimPrefix(l, "Error "))}
		case len(keep) > 0 && len(keep) < 4 && l != "" && !strings.HasPrefix(l, "Stopped") && !strings.HasPrefix(l, "Run the installer again"):
			keep = append(keep, l)
		}
	}
	if len(keep) == 0 {
		for i := len(out) - 1; i >= 0 && len(keep) == 0; i-- {
			if l := strings.TrimSpace(out[i]); l != "" {
				keep = []string{l}
			}
		}
	}
	s := []rune(strings.Join(keep, " "))
	if len(s) > 400 {
		s = append(s[:400], '…')
	}
	return string(s)
}
