// Package embedendpoint stores the embedding endpoint a person sets up
// under Settings, Indexing, Embedding model: an OpenAI-compatible API root,
// its key, and the models it offers for search by meaning.
//
// The key is sealed with INDEX_BASE/.credentials-secret, the secret the
// model keys use (internal/keycookie), and the file is written 0600. It is
// never logged, never sent back to a page (only its last four characters
// are), and never kept in a library's settings.
//
// An endpoint set here replaces the deployment's environment variables
// (STUDIO_EMBED_ENDPOINT, STUDIO_EMBED_API_KEY, STUDIO_EMBED_MODELS) for
// every embedding the Studio makes. With none set, those variables work
// exactly as before.
package embedendpoint

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/keycookie"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// FileName is the file beside indexing.json.
const FileName = "embed-endpoint.json"

// Enabled reports whether the embedding endpoint preview is on (Settings,
// Feature previews; EMBED_ENDPOINT_PREVIEW=1). Off, the store answers as if
// no endpoint were set up, so every embedding and search uses the Studio's
// own model; a saved endpoint is kept for when it is on again. The server
// sets it from its settings at start; on by default so the package works
// alone.
var Enabled = func() bool { return true }

// Source says where the endpoint in force comes from.
type Source string

const (
	SourceStored Source = "stored"
	SourceEnv    Source = "env"
	SourceNone   Source = "none"
)

// Config is the endpoint in force: a base URL, its key, the models
// libraries may choose, and the input limit one of them reads when its
// server reports none (0 is unset).
type Config struct {
	BaseURL  string
	Key      string
	Models   []string
	MaxChars int
	Source   Source
}

// Summary is what a page may see: no key, only its last four characters.
type Summary struct {
	BaseURL  string   `json:"baseUrl"`
	Models   []string `json:"models"`
	MaxChars int      `json:"maxChars,omitempty"`
	Last4    string   `json:"last4,omitempty"`
	HasKey   bool     `json:"hasKey"`
	Source   Source   `json:"source"`
	AddedAt  string   `json:"addedAt,omitempty"`
	// Preview is whether the embedding endpoint preview is on.
	Preview bool `json:"preview"`
}

type stored struct {
	BaseURL  string   `json:"baseUrl"`
	Models   []string `json:"models"`
	MaxChars int      `json:"maxChars,omitempty"`
	Key      string   `json:"key"`
	Last4    string   `json:"last4,omitempty"`
	AddedAt  string   `json:"addedAt,omitempty"`
}

// Store is one index base's endpoint.
type Store struct {
	indexBase string
	file      string
	sealer    *keycookie.Sealer
	mu        sync.Mutex
	// last, under mu: the endpoint last read from the file in this run,
	// which a file that cannot be read now answers (read).
	last *stored
}

var (
	storesMu sync.Mutex
	stores   = map[string]*Store{}
)

// Of is the store under indexBase, one per server.
func Of(indexBase string) *Store {
	storesMu.Lock()
	defer storesMu.Unlock()
	if s := stores[indexBase]; s != nil {
		return s
	}
	s := &Store{indexBase: indexBase, file: filepath.Join(indexBase, FileName), sealer: keycookie.New(indexBase)}
	stores[indexBase] = s
	return s
}

// File is the store's file.
func (s *Store) File() string { return s.file }

// read returns the stored endpoint, nil when there is none or it does not
// parse.
//
// A file that is there but cannot be read (Unread) answers the endpoint
// last read from it in this run, never none: read as none, the
// deployment's endpoint would be in force, and a pass let in on this one
// would send text to another. The passes wait meanwhile (index/unread.go).
func (s *Store) read() *stored {
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) || err == nil && len(bytes.TrimSpace(b)) == 0 {
		s.last = nil
		return nil
	}
	if err != nil {
		return s.last
	}
	var v stored
	if json.Unmarshal(b, &v) != nil || strings.TrimSpace(v.BaseURL) == "" {
		return s.last
	}
	s.last = &v
	return &v
}

// Unread is why the stored endpoint's file, there, cannot be read (its
// mode, its owner, or what it holds); nil where it can, is empty, or is
// not there. Read as no endpoint, the deployment's would be in force and
// text sent where the person did not choose, so the index passes wait
// (index/unread.go) and Save does not write over it. Clear removes it.
func (s *Store) Unread() error {
	if !Enabled() {
		return nil
	}
	return s.unreadFile()
}

func (s *Store) unreadFile() error {
	return unread.File(s.file, func(b []byte) bool {
		var v stored
		return json.Unmarshal(b, &v) == nil && strings.TrimSpace(v.BaseURL) != ""
	})
}

func (s *Store) keyOf(v *stored) string {
	if v == nil || v.Key == "" {
		return ""
	}
	plain, err := s.sealer.Decrypt(v.Key)
	if err != nil {
		return ""
	}
	return string(plain)
}

// Resolve is the endpoint in force: the stored one when there is one, else
// the deployment's environment.
func (s *Store) Resolve() Config {
	if !Enabled() {
		return Config{Source: SourceNone}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.read(); v != nil {
		return Config{BaseURL: v.BaseURL, Key: s.keyOf(v), Models: clean(v.Models), MaxChars: v.MaxChars, Source: SourceStored}
	}
	base := strings.TrimSpace(os.Getenv("STUDIO_EMBED_ENDPOINT"))
	if base == "" {
		return Config{Source: SourceNone}
	}
	return Config{
		BaseURL:  strings.TrimRight(base, "/"),
		Key:      os.Getenv("STUDIO_EMBED_API_KEY"),
		Models:   clean(strings.Split(os.Getenv("STUDIO_EMBED_MODELS"), ",")),
		MaxChars: envChars(),
		Source:   SourceEnv,
	}
}

// Summary is what a page may see of the endpoint in force.
func (s *Store) Summary() Summary {
	if !Enabled() {
		return Summary{Models: []string{}, Source: SourceNone}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.read(); v != nil {
		key := s.keyOf(v)
		return Summary{BaseURL: v.BaseURL, Models: clean(v.Models), MaxChars: v.MaxChars, Last4: v.Last4, HasKey: key != "", Source: SourceStored, AddedAt: v.AddedAt, Preview: true}
	}
	base := strings.TrimSpace(os.Getenv("STUDIO_EMBED_ENDPOINT"))
	if base == "" {
		return Summary{Models: []string{}, Source: SourceNone, Preview: true}
	}
	key := os.Getenv("STUDIO_EMBED_API_KEY")
	return Summary{BaseURL: strings.TrimRight(base, "/"), Models: clean(strings.Split(os.Getenv("STUDIO_EMBED_MODELS"), ",")), MaxChars: envChars(), Last4: last4(key), HasKey: key != "", Source: SourceEnv, Preview: true}
}

// Models are the models libraries may choose: the stored endpoint's when
// one is set, else STUDIO_EMBED_MODELS. The list is there even with no
// endpoint configured, so a library's saved model can be checked against
// what the deployment offers.
func (s *Store) Models() []string {
	if !Enabled() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.read(); v != nil {
		return clean(v.Models)
	}
	return clean(strings.Split(os.Getenv("STUDIO_EMBED_MODELS"), ","))
}

// Listed reports whether name is one of Models.
func (s *Store) Listed(name string) bool {
	for _, m := range s.Models() {
		if m == name {
			return true
		}
	}
	return false
}

// Save stores an endpoint. An empty key keeps the stored one when the base
// URL is the same; a local endpoint may have no key.
func (s *Store) Save(baseURL, key string, models []string, maxChars int) (Summary, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return Summary{}, errors.New("an endpoint needs a base URL")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Summary{}, fmt.Errorf("%q is not an http(s) URL", baseURL)
	}
	list := clean(models)
	if len(list) == 0 {
		return Summary{}, errors.New("choose at least one model the endpoint serves")
	}
	if maxChars != 0 && (maxChars < embed.MinEndpointChars || maxChars > maxInputChars) {
		return Summary{}, fmt.Errorf("the input limit must be between %d and %d characters, or empty", embed.MinEndpointChars, maxInputChars)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.unreadFile(); err != nil {
		return Summary{}, &unwritten{err}
	}
	prev := s.read()
	key = strings.TrimSpace(key)
	if key == "" && prev != nil && prev.BaseURL == baseURL {
		key = s.keyOf(prev)
	}
	if key == "" && !isLocal(baseURL) {
		return Summary{}, errors.New("the endpoint needs an API key")
	}
	blob := ""
	if key != "" {
		blob, err = s.sealer.Encrypt([]byte(key))
		if err != nil {
			return Summary{}, err
		}
	}
	v := stored{BaseURL: baseURL, Models: list, MaxChars: maxChars, Key: blob, Last4: last4(key), AddedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z")}
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return Summary{}, err
	}
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return Summary{}, err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return Summary{}, err
	}
	if err := os.Rename(tmp, s.file); err != nil {
		os.Remove(tmp)
		return Summary{}, err
	}
	return s.summaryLocked(), nil
}

// unwritten is Save's refusal over a file that cannot be read.
type unwritten struct{ err error }

func (u *unwritten) Error() string {
	return u.err.Error() + ", so it is not written over. " + unread.Fix(u.err) + ", or remove the endpoint, then try again."
}

// Unwritten reports whether err is Save's refusal over a file that cannot
// be read.
func Unwritten(err error) bool { var u *unwritten; return errors.As(err, &u) }

// Clear removes the stored endpoint; the environment, if any, is in force
// again.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(s.file); err != nil && !os.IsNotExist(err) {
		return err
	}
	s.last = nil
	return nil
}

func (s *Store) summaryLocked() Summary {
	if v := s.read(); v != nil {
		return Summary{BaseURL: v.BaseURL, Models: clean(v.Models), MaxChars: v.MaxChars, Last4: v.Last4, HasKey: s.keyOf(v) != "", Source: SourceStored, AddedAt: v.AddedAt}
	}
	return Summary{Models: []string{}, Source: SourceNone}
}

// ListModels asks an endpoint for its models (GET <base>/models). A typed
// key is used; with none, the stored key for the same base URL.
func (s *Store) ListModels(ctx context.Context, baseURL, key string) ([]string, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, errors.New("a base URL is needed to list models")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an http(s) URL", baseURL)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		s.mu.Lock()
		if v := s.read(); v != nil && v.BaseURL == baseURL {
			key = s.keyOf(v)
		}
		s.mu.Unlock()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/models", nil)
	if err != nil {
		return nil, err
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach %s: %s", baseURL, err)
	}
	defer resp.Body.Close()
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("%s did not answer a model list (HTTP %d)", baseURL, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		if body.Error != nil && body.Error.Message != "" {
			return nil, fmt.Errorf("%s answered %d: %s", baseURL, resp.StatusCode, body.Error.Message)
		}
		return nil, fmt.Errorf("%s answered %d", baseURL, resp.StatusCode)
	}
	out := make([]string, 0, len(body.Data))
	for _, m := range body.Data {
		if id := strings.TrimSpace(m.ID); id != "" {
			out = append(out, id)
		}
	}
	return out, nil
}

// Test embeds one short string with model and returns its dimensions, and
// the input limit the server reports for the model, if it reports one.
func (s *Store) Test(ctx context.Context, baseURL, key, model string) (int, embed.InputLimit, bool, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return 0, embed.InputLimit{}, false, fmt.Errorf("%q is not an http(s) URL", baseURL)
	}
	key = strings.TrimSpace(key)
	if key == "" {
		s.mu.Lock()
		if v := s.read(); v != nil && v.BaseURL == baseURL {
			key = s.keyOf(v)
		}
		s.mu.Unlock()
	}
	if model == "" {
		if cfg := s.Resolve(); len(cfg.Models) > 0 {
			model = cfg.Models[0]
		}
	}
	if model == "" {
		return 0, embed.InputLimit{}, false, errors.New("a model is needed to test the endpoint")
	}
	c := &embed.OpenAI{BaseURL: baseURL, APIKey: key, Model: model, Client: &http.Client{Timeout: 30 * time.Second}, Retries: 0}
	res, err := c.EmbedTexts(ctx, []string{"The Studio can search by meaning."})
	if err != nil {
		return 0, embed.InputLimit{}, false, err
	}
	lim, reported := embed.ProbeInputLimit(ctx, c)
	return res.Dims, lim, reported, nil
}

func isLocal(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func last4(key string) string {
	r := []rune(strings.TrimSpace(key))
	if len(r) <= 4 {
		// A short key is not partly shown: four characters or fewer would
		// be the whole key.
		return ""
	}
	return string(r[len(r)-4:])
}

// clean trims, drops empties and duplicates, and keeps the order.
func clean(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, m := range in {
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// maxInputChars bounds the input limit a person may set: a passage is at
// most a few thousand characters, and a larger limit would only hide a
// mistake.
const maxInputChars = 1_000_000

// envChars is the input limit the deployment's environment sets
// (STUDIO_EMBED_MAX_CHARS), or 0.
func envChars() int {
	n, _ := strconv.Atoi(strings.TrimSpace(os.Getenv("STUDIO_EMBED_MAX_CHARS")))
	if n < embed.MinEndpointChars {
		return 0
	}
	return n
}
