package index

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// How a library's index is built (indexSettings.ts): threads, readers and
// depth, kept per library in INDEX_BASE/indexing.json in Node's format.

// Depth is how far an index goes, each stop adding to the one before.
type Depth string

const (
	DepthNames            Depth = "names"
	DepthText             Depth = "text"
	DepthOCR              Depth = "ocr"
	DepthMeaningDocuments Depth = "meaning-documents"
	DepthMeaningFull      Depth = "meaning-full"
	DepthMeaningWhole     Depth = "meaning-whole"
)

// Depths are the stops in order.
var Depths = []Depth{DepthNames, DepthText, DepthOCR, DepthMeaningDocuments, DepthMeaningFull, DepthMeaningWhole}

// IsDepth reports whether v is a depth.
func IsDepth(v any) bool { s, ok := v.(string); return ok && slices.Contains(Depths, Depth(s)) }

func rank(d Depth) int { return slices.Index(Depths, d) }

// MeaningLevel is how much search by meaning covers: off, documents, full, whole.
type MeaningLevel string

// MeaningLevels are the levels.
var MeaningLevels = []string{"off", "documents", "full", "whole"}

// IsMeaningLevel reports whether v is a level.
func IsMeaningLevel(v any) bool { s, ok := v.(string); return ok && slices.Contains(MeaningLevels, s) }

// NewLibraryDepth is the depth a library newly built on this computer gets.
const NewLibraryDepth = DepthMeaningDocuments

// NewRemoteLibraryDepth is the same for a library built on another system.
const NewRemoteLibraryDepth = DepthMeaningDocuments

// MaxThreads caps the thread setting.
const MaxThreads = 256

// Settings are one library's index settings, in the key order Node's
// JSON has them (INDEX_SETTINGS_DEFAULTS spread first, then the saved
// keys, then the depth's parts).
type Settings struct {
	Threads           *int         `json:"threads"`
	Depth             Depth        `json:"depth"`
	Documents         bool         `json:"documents"`
	OCR               bool         `json:"ocr"`
	Meaning           MeaningLevel `json:"meaning"`
	PDFReader         string       `json:"pdfReader"`
	ImageDescriptions bool         `json:"imageDescriptions"`
	LegacyOffice      bool         `json:"legacyOffice"`
	MeaningSpeed      string       `json:"meaningSpeed"`
	// EmbedModel chooses the embedding model for search by meaning: "" is
	// the Studio's offline MiniLM (the default), and any other name is a
	// model served by the OpenAI-compatible embeddings endpoint the
	// deployment configures. A library's vectors are named by the model
	// that made them, so changing it re-embeds; the search walks the
	// models each library holds.
	EmbedModel string `json:"embedModel,omitempty"`
}

// DepthParts are what a depth reads and makes.
func DepthParts(d Depth) (documents, ocr bool, meaning MeaningLevel) {
	documents = rank(d) >= rank(DepthText)
	ocr = rank(d) >= rank(DepthOCR)
	switch d {
	case DepthMeaningWhole:
		meaning = "whole"
	case DepthMeaningFull:
		meaning = "full"
	case DepthMeaningDocuments:
		meaning = "documents"
	default:
		meaning = "off"
	}
	return
}

func withDepth(s Settings, d Depth) Settings {
	s.Depth = d
	s.Documents, s.OCR, s.Meaning = DepthParts(d)
	return s
}

// Defaults are INDEX_SETTINGS_DEFAULTS.
func Defaults() Settings {
	return withDepth(Settings{PDFReader: "auto", ImageDescriptions: true, LegacyOffice: true, MeaningSpeed: "standard"}, DepthMeaningDocuments)
}

// MiniLMModel is the name a library uses for the Studio's offline model.
// The stored value is "" for it (the default); "minilm" is accepted as a
// way to say so from a client that wants to be explicit.
const MiniLMModel = "minilm"

// IsMiniLM reports whether an embedModel names the offline MiniLM.
func IsMiniLM(v string) bool {
	return v == "" || strings.EqualFold(strings.TrimSpace(v), MiniLMModel)
}

// CheckEmbedModel is what a client may save as a library's embedModel: ""
// or "minilm" for the offline model, else a model name the embedding
// endpoint serves (1 to 200 printable characters). It checks the name's
// shape alone; SettingsStore.Save also requires it to be one the
// deployment's search embeds queries with.
func CheckEmbedModel(v string) (string, error) {
	v = strings.TrimSpace(v)
	if IsMiniLM(v) {
		return "", nil
	}
	if len(v) > 200 {
		return "", apierr.New(400, "embedModel: at most 200 characters")
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return "", apierr.New(400, "embedModel: a model name, without control characters")
		}
	}
	return v, nil
}

// EndpointModels are the deployment's endpoint embedding models: those of
// the endpoint set up in Settings, or, with none, STUDIO_EMBED_MODELS. They
// are the models a search embeds its queries with, and so the only ones a
// library may select.
func EndpointModels(indexBase string) []string {
	return embedendpoint.Of(indexBase).Models()
}

// EndpointModelListed reports whether name is one of EndpointModels.
func EndpointModelListed(indexBase, name string) bool {
	return slices.Contains(EndpointModels(indexBase), name)
}

// endpointModelListed is EndpointModelListed for this store's index base.
func (s *SettingsStore) endpointModelListed(name string) bool {
	return embedendpoint.Of(filepath.Dir(s.file)).Listed(name)
}

// SettingsStore is indexing.json.
type SettingsStore struct {
	file string
	mu   sync.Mutex
	// cache, as Node keeps it: replaced on write, and read again when the
	// file changes on disk (Node writes it too while it runs).
	cache map[string]map[string]any
	stamp string
	// unread: the file is there but cannot be read (unread.go). Reads then
	// answer the defaults, no pass runs, and nothing writes over it.
	unread error
}

func settingsStamp(f string) string { return FileStamp(f, "") }

// SettledFor is how long after a file last changed its size and time are
// taken to tell it apart from any later version. A second write within
// the same tick of the file system's clock can keep both; one in place by
// Node, the same length, would then go unseen.
const SettledFor = 2 * time.Second

var unsettled atomic.Int64

// FileStamp is a file's size and time, with extra appended, to tell when
// the file has changed since it was read. A file changed in the last
// SettledFor stamps as one never seen before, so a copy kept from it is
// read again on the next call.
func FileStamp(f, extra string) string {
	st, err := os.Stat(f)
	if err != nil {
		return "none"
	}
	if time.Since(st.ModTime()) < SettledFor {
		return fmt.Sprintf("unsettled:%d", unsettled.Add(1))
	}
	return fmt.Sprintf("%d:%d%s", st.Size(), st.ModTime().UnixNano(), extra)
}

// NewSettingsStore is the store under indexBase.
func NewSettingsStore(indexBase string) *SettingsStore {
	return &SettingsStore{file: filepath.Join(indexBase, "indexing.json")}
}

func (s *SettingsStore) load() map[string]map[string]any {
	stamp := settingsStamp(s.file)
	if s.cache != nil && stamp == s.stamp {
		return s.cache
	}
	// One read, checked and parsed from the same bytes. A file that cannot
	// be read keeps what was last read of it in this run (unread.go): the
	// passes wait and writes are refused (unread), and a pass under way
	// goes on with what it was let in on, never with the defaults.
	b, err := os.ReadFile(s.file)
	s.unread = unread.Of(s.file, b, err, JSONObject)
	if s.unread != nil {
		// Read again on the next call: making it readable (chmod) does
		// not change the stamp.
		s.stamp = ""
		if s.cache == nil {
			s.cache = map[string]map[string]any{}
		}
		return s.cache
	}
	s.stamp = stamp
	s.cache = map[string]map[string]any{}
	if err != nil {
		return s.cache
	}
	var raw struct {
		Libraries map[string]map[string]any `json:"libraries"`
	}
	if json.Unmarshal(b, &raw) == nil && raw.Libraries != nil {
		for k, v := range raw.Libraries {
			if v == nil {
				v = map[string]any{}
			}
			s.cache[k] = v
		}
	}
	return s.cache
}

// Unread is why indexing.json, there, cannot be read; nil where it can or
// is not there.
func (s *SettingsStore) Unread() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	return s.unread
}

// Forget drops the cache, so the file is read again.
func (s *SettingsStore) Forget() {
	s.mu.Lock()
	s.cache = nil
	s.mu.Unlock()
}

// Get is indexSettings(library).
func (s *SettingsStore) Get(library string) Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(library)
}

func (s *SettingsStore) get(library string) Settings {
	out := Defaults()
	saved := s.load()[library]
	if v, ok := saved["threads"]; ok {
		if v == nil {
			out.Threads = nil
		} else if f, ok := v.(float64); ok {
			n := int(f)
			out.Threads = &n
		}
	}
	if v, ok := saved["pdfReader"].(string); ok {
		out.PDFReader = v
	}
	if v, ok := saved["imageDescriptions"].(bool); ok {
		out.ImageDescriptions = v
	}
	if v, ok := saved["legacyOffice"].(bool); ok {
		out.LegacyOffice = v
	}
	if v, ok := saved["meaningSpeed"].(string); ok {
		out.MeaningSpeed = v
	}
	if v, ok := saved["embedModel"].(string); ok && !IsMiniLM(v) {
		out.EmbedModel = v
	}
	return withDepth(out, s.depthOf(library))
}

// Built is builtLibrarySettings: the main folder's settings with the
// library's own depth.
func (s *SettingsStore) Built(library string) Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return withDepth(s.get("kb"), s.depthOf(library))
}

func (s *SettingsStore) depthOf(library string) Depth {
	all := s.load()
	saved := all[library]
	if IsDepth(saved["depth"]) {
		return Depth(saved["depth"].(string))
	}
	var meaning string
	switch {
	case IsMeaningLevel(saved["meaning"]):
		meaning = saved["meaning"].(string)
	case saved["embeddings"] == false:
		meaning = "off"
	case library == "kb":
		meaning = "documents"
	default:
		meaning = "off"
	}
	if meaning != "off" {
		return Depth("meaning-" + meaning)
	}
	main := all["kb"]
	switch {
	case main["documents"] == false:
		return DepthNames
	case main["ocr"] == false:
		return DepthText
	}
	return DepthOCR
}

// CPUCount is the cores this process may use.
func CPUCount() int { return max(1, runtime.NumCPU()) }

// Threads is threadsFor(library).
func (s *SettingsStore) Threads(library string) int {
	t := s.Get(library).Threads
	if t != nil && *t > 0 {
		return min(*t, MaxThreads)
	}
	return CPUCount()
}

// ForgetLibrary is forgetIndexSettings: a removed library's settings.
func (s *SettingsStore) ForgetLibrary(library string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	if library == "kb" {
		return nil
	}
	if s.unread != nil {
		return NotWrittenOver(s.unread)
	}
	if _, ok := all[library]; !ok {
		return nil
	}
	next := map[string]map[string]any{}
	for k, v := range all {
		if k != library {
			next[k] = v
		}
	}
	if err := s.write(next); err != nil {
		return err
	}
	s.cache = next
	s.stamp = settingsStamp(s.file)
	return nil
}

// write writes the file as Node's JSON.stringify(all, null, 1): one
// space of indent, keys in their insertion order. Go maps have none, so
// the libraries and their keys are written in a stable order: the order
// they had in the file, then new ones.
func (s *SettingsStore) write(all map[string]map[string]any) error {
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(s.file, orderedJSON(all, s.keyOrder()), 0o644)
}

// keyOrder is the libraries and their keys in the order the file holds
// them, for writing the file back in the same order.
func (s *SettingsStore) keyOrder() [][]string {
	b, err := os.ReadFile(s.file)
	if err != nil {
		return nil
	}
	return fileKeyOrder(b)
}

// Save is saveIndexSettings: checks body and saves; returns the settings
// in force.
func (s *SettingsStore) Save(library string, body map[string]any) (Settings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := s.load()
	if s.unread != nil {
		return Settings{}, NotWrittenOver(s.unread)
	}
	next := map[string]any{}
	for k, v := range all[library] {
		next[k] = v
	}
	order := keysInOrder(s.keyOrder(), library, all[library])
	set := func(k string, v any) {
		if _, ok := next[k]; !ok {
			order = append(order, k)
		}
		next[k] = v
	}
	del := func(k string) {
		delete(next, k)
		order = slices.DeleteFunc(order, func(x string) bool { return x == k })
	}
	if v, ok := body["threads"]; ok {
		switch {
		case v == nil || v == "" || v == float64(0):
			set("threads", nil)
		default:
			n, isNum := jsNumber(v)
			if !isNum || n != float64(int(n)) || n < 1 || n > MaxThreads {
				return Settings{}, apierr.New(400, "threads: a whole number from 1 to %d, or empty for one per core", MaxThreads)
			}
			set("threads", float64(int(n)))
		}
	}
	depth := s.depthOf(library)
	_, hasDepth := body["depth"]
	if hasDepth {
		if !IsDepth(body["depth"]) {
			return Settings{}, apierr.New(400, "depth: names, text, ocr, meaning-documents, meaning-full, meaning-whole")
		}
		depth = Depth(body["depth"].(string))
	}
	for _, k := range []string{"documents", "ocr", "embeddings"} {
		if v, ok := body[k]; ok {
			if _, isBool := v.(bool); !isBool {
				return Settings{}, apierr.New(400, "%s: true or false", k)
			}
		}
	}
	if v, ok := body["meaning"]; ok && !IsMeaningLevel(v) {
		return Settings{}, apierr.New(400, "meaning: off, documents, full or whole")
	}
	if !hasDepth {
		if v, ok := body["documents"].(bool); ok {
			if v {
				depth = atLeast(depth, DepthText)
			} else {
				depth = DepthNames
			}
		}
		if v, ok := body["ocr"].(bool); ok {
			if v {
				depth = atLeast(depth, DepthOCR)
			} else {
				depth = atMost(depth, DepthText)
			}
		}
		meaning, has := body["meaning"].(string)
		if !has {
			if e, ok := body["embeddings"].(bool); ok {
				has = true
				meaning = "off"
				if e {
					meaning = "documents"
				}
			}
		}
		if has {
			if meaning == "off" {
				depth = atMost(depth, DepthOCR)
			} else {
				depth = Depth("meaning-" + meaning)
			}
		}
	}
	if depth != s.depthOf(library) || hasDepth {
		set("depth", string(depth))
		del("meaning")
		del("embeddings")
		if depth == DepthMeaningWhole {
			// A version before meaning-whole skips a depth it does not know
			// and reads "meaning": full is the nearest stop it has.
			set("meaning", "full")
		}
	}
	for _, k := range []string{"imageDescriptions", "legacyOffice"} {
		if v, ok := body[k]; ok {
			b, isBool := v.(bool)
			if !isBool {
				return Settings{}, apierr.New(400, "%s: true or false", k)
			}
			set(k, b)
		}
	}
	if v, ok := body["pdfReader"]; ok {
		str := fmt.Sprint(v)
		if !slices.Contains([]string{"auto", "pdftotext", "pypdf"}, str) {
			return Settings{}, apierr.New(400, "pdfReader: auto, pdftotext or pypdf")
		}
		set("pdfReader", str)
	}
	if v, ok := body["meaningSpeed"]; ok {
		if v != "standard" && v != "faster" {
			return Settings{}, apierr.New(400, "meaningSpeed: standard or faster")
		}
		set("meaningSpeed", v)
	}
	if v, ok := body["embedModel"]; ok {
		if v == nil {
			del("embedModel")
		} else {
			name, err := CheckEmbedModel(fmt.Sprint(v))
			if err != nil {
				return Settings{}, err
			}
			if name == "" {
				del("embedModel")
			} else {
				if !s.endpointModelListed(name) {
					return Settings{}, apierr.New(400, "embedModel: %q is not one of this Studio's embedding models", name)
				}
				set("embedModel", name)
			}
		}
	}
	nextAll := map[string]map[string]any{}
	for k, v := range all {
		nextAll[k] = v
	}
	nextAll[library] = next
	ko := s.keyOrder()
	ko = setLibraryOrder(ko, library, order)
	if err := os.MkdirAll(filepath.Dir(s.file), 0o755); err != nil {
		return Settings{}, err
	}
	if err := os.WriteFile(s.file, orderedJSON(nextAll, ko), 0o644); err != nil {
		return Settings{}, err
	}
	s.cache = nextAll
	s.stamp = settingsStamp(s.file)
	return s.get(library), nil
}

// ReconcileEmbedModels clears the endpoint model of every library whose
// model offered no longer lists (nil: every library), so a removed endpoint
// or model falls back to the offline one and the next sync clears the
// vectors nothing can match. It returns how many libraries changed.
func (s *SettingsStore) ReconcileEmbedModels(offered []string) int {
	keep := map[string]bool{}
	for _, m := range offered {
		keep[m] = true
	}
	s.mu.Lock()
	var drop []string
	for lib, saved := range s.load() {
		if v, ok := saved["embedModel"].(string); ok && v != "" && !keep[v] {
			drop = append(drop, lib)
		}
	}
	s.mu.Unlock()
	for _, lib := range drop {
		_, _ = s.Save(lib, map[string]any{"embedModel": nil})
	}
	return len(drop)
}

func atLeast(d, floor Depth) Depth {
	if rank(d) < rank(floor) {
		return floor
	}
	return d
}

func atMost(d, ceiling Depth) Depth {
	if rank(d) > rank(ceiling) {
		return ceiling
	}
	return d
}

// jsNumber is Number(v) for the values a JSON body holds.
func jsNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
		return 0, true
	case string:
		var f float64
		if _, err := fmt.Sscan(x, &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// WholeChunks is the passage limit of meaning on whole files: more than a
// file's indexed text (500,000 characters) makes, so every passage.
const WholeChunks = "1000"

// MeaningArgs are what embed.py is told for a level and speed, as flags
// of the embed pass; nil when nothing is embedded.
func MeaningArgs(level MeaningLevel, speed string) []string {
	if level == "off" || level == "" {
		return nil
	}
	out := []string{}
	switch level {
	case "documents":
		out = append(out, "--max-chunks", "4", "--documents-only")
	case "whole":
		out = append(out, "--max-chunks", WholeChunks)
	}
	if speed == "faster" {
		out = append(out, "--max-tokens", "128")
	}
	return out
}
