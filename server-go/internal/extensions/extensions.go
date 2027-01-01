// Package extensions is extensions.ts's file-based extensions, read from
// INDEX_BASE/extensions (deployment-local) and KB_ROOT/.agents (personas
// shared with the corpus):
//
//	tools/*.json      {name, description, command}: a chat tool that runs the command
//	skills/*.md       instructions the assistant loads on demand (use_skill)
//	agents/default.md the deployment's standing persona
//
// Directory contents are read again at most every five seconds. The chat
// track uses Tools, SkillBody and AgentPrompt; the core routes the rest.
package extensions

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// PersonaLabel labels every corpus persona, so retrieval can tell a
// persona definition from ordinary corpus material.
const PersonaLabel = "agent-persona"

const ttl = 5 * time.Second

// Dirs is where the extensions live.
type Dirs struct {
	Ext     string // INDEX_BASE/extensions
	Starter string // PROJECT_ROOT/extensions-starter
	Corpus  string // KB_ROOT/.agents
}

// New is the extensions of a Studio.
func New(indexBase, projectRoot, kbRoot string) *Set {
	return &Set{Dirs: Dirs{
		Ext:     filepath.Join(indexBase, "extensions"),
		Starter: filepath.Join(projectRoot, "extensions-starter"),
		Corpus:  filepath.Join(kbRoot, ".agents"),
	}}
}

// Set is one Studio's extensions, with the listing caches.
type Set struct {
	Dirs
	// LeaveCorpus, where it answers true, leaves the personas in the
	// shared library (Corpus) out: it follows its folders' permissions,
	// and they are read with the Studio's account.
	LeaveCorpus func() bool
	mu          sync.Mutex
	tools       *cached[[]Tool]
	skills      *cached[[]Doc]
}

type cached[T any] struct {
	at time.Time
	v  T
}

// Tool is a tools/*.json file.
type Tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Command     string `json:"command"`
	File        string `json:"file"`
}

// Doc is a skill or agent file's name, description and file name.
type Doc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	File        string `json:"file"`
}

var (
	nonName  = regexp.MustCompile(`[^a-z0-9_]`)
	edges    = regexp.MustCompile(`^_+|_+$`)
	front    = regexp.MustCompile(`^---\n([\s\S]*?)\n---`)
	frontCut = regexp.MustCompile(`^---\n[\s\S]*?\n---\n?`)
)

func slice(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n]))
}

func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
			return true
		}
		return r >= 0x2000 && r <= 0x200a
	})
}

// NormalizeName is extensions.ts's normalizeName: a safe slug.
func NormalizeName(raw string) string {
	return slice(edges.ReplaceAllString(nonName.ReplaceAllString(strings.ToLower(raw), "_"), ""), 40)
}

// StripFrontmatter is text without its leading --- block.
func StripFrontmatter(text string) string { return frontCut.ReplaceAllString(text, "") }

// corpusOf is the library a personas folder or a file in one belongs to,
// "" for the deployment's own.
func corpusOf(p string) string {
	for dir := p; ; dir = filepath.Dir(dir) {
		if filepath.Base(dir) == ".agents" {
			return filepath.Dir(dir)
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// ReadDir is the names in a folder of extensions, the library's opened as
// the library's files are (internal/reach).
func ReadDir(dir string) ([]fs.DirEntry, error) {
	if root := corpusOf(dir); root != "" {
		return reach.ReadDir(root, dir)
	}
	return os.ReadDir(dir)
}

// Read is the text of a file in one.
func Read(file string) ([]byte, error) {
	if root := corpusOf(file); root != "" {
		return reach.ReadFile(root, file)
	}
	return os.ReadFile(file)
}

// Write writes a file in one, making its folder.
func Write(file string, data []byte) error {
	if root := corpusOf(file); root != "" {
		if err := reach.MkdirAll(root, filepath.Dir(file), 0o755); err != nil {
			return err
		}
		return reach.WriteFile(root, file, data, 0o644)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, data, 0o644)
}

// Remove removes a file in one.
func Remove(file string) error {
	if root := corpusOf(file); root != "" {
		return reach.Change(root, file, os.Remove)
	}
	return os.Remove(file)
}

func listFiles(dir, ext string) []string {
	entries, err := ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ext) && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func fmField(fm, k string) (string, bool) {
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(k) + `:\s*(.+)$`).FindStringSubmatch(fm)
	if m == nil {
		return "", false
	}
	return jsTrim(m[1]), true
}

// DocMeta is docMeta: name and description from --- frontmatter, else the
// file name and the first line of prose.
func DocMeta(file string) Doc {
	fallback := NormalizeName(strings.TrimSuffix(filepath.Base(file), ".md"))
	name, description := fallback, ""
	if b, err := Read(file); err == nil {
		text := string(b)
		fm := front.FindStringSubmatch(text)
		if fm != nil {
			n, ok := fmField(fm[1], "name")
			if !ok {
				n = fallback
			}
			if name = NormalizeName(n); name == "" {
				name = fallback
			}
			description, _ = fmField(fm[1], "description")
		}
		if description == "" {
			body := text
			if fm != nil {
				body = text[len(fm[0]):]
			}
			for _, l := range strings.Split(body, "\n") {
				if l = jsTrim(l); l != "" && !strings.HasPrefix(l, "#") {
					description = l
					break
				}
			}
		}
	}
	return Doc{Name: name, Description: slice(description, 200), File: filepath.Base(file)}
}

// Tools is extTools.
func (s *Set) Tools() []Tool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tools != nil && time.Since(s.tools.at) < ttl {
		return s.tools.v
	}
	tools := []Tool{}
	for _, file := range listFiles(filepath.Join(s.Ext, "tools"), ".json") {
		b, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var raw map[string]any
		if json.Unmarshal(b, &raw) != nil {
			continue
		}
		str := func(k, d string) string {
			v, ok := raw[k]
			if !ok || v == nil {
				return d
			}
			switch x := v.(type) {
			case string:
				return x
			default:
				bb, _ := json.Marshal(x)
				return string(bb)
			}
		}
		name := NormalizeName(str("name", strings.TrimSuffix(filepath.Base(file), ".json")))
		command := slice(str("command", ""), 500)
		if name != "" && command != "" {
			tools = append(tools, Tool{Name: name, Description: slice(str("description", ""), 300), Command: command, File: filepath.Base(file)})
		}
	}
	s.tools = &cached[[]Tool]{time.Now(), tools}
	return tools
}

// Skills is extSkills.
func (s *Set) Skills() []Doc {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.skills != nil && time.Since(s.skills.at) < ttl {
		return s.skills.v
	}
	docs := []Doc{}
	for _, f := range listFiles(filepath.Join(s.Ext, "skills"), ".md") {
		docs = append(docs, DocMeta(f))
	}
	s.skills = &cached[[]Doc]{time.Now(), docs}
	return docs
}

// SkillBody is skillBody: a skill's text, or "" and false.
func (s *Set) SkillBody(name string) (string, bool) {
	want := NormalizeName(name)
	for _, k := range s.Skills() {
		if k.Name == want {
			b, err := os.ReadFile(filepath.Join(s.Ext, "skills", k.File))
			return string(b), err == nil
		}
	}
	return "", false
}

// Agents is extAgents: the deployment's agents/*.md.
func (s *Set) Agents() []Doc {
	docs := []Doc{}
	for _, f := range listFiles(filepath.Join(s.Ext, "agents"), ".md") {
		docs = append(docs, DocMeta(f))
	}
	return docs
}

// AgentFile is one persona's file.
type AgentFile struct {
	Name   string
	File   string
	Shared bool
}

// AgentFiles is agentFiles: the corpus personas, then the deployment's,
// which win on a name collision; in first-seen order.
func (s *Set) AgentFiles() []AgentFile {
	var order []string
	found := map[string]AgentFile{}
	for _, d := range []struct {
		dir    string
		shared bool
	}{{s.Corpus, true}, {filepath.Join(s.Ext, "agents"), false}} {
		if d.shared && s.LeaveCorpus != nil && s.LeaveCorpus() {
			continue
		}
		for _, f := range listFiles(d.dir, ".md") {
			meta := DocMeta(f)
			if _, ok := found[meta.Name]; !ok {
				order = append(order, meta.Name)
			}
			found[meta.Name] = AgentFile{meta.Name, f, d.shared}
		}
	}
	out := make([]AgentFile, 0, len(order))
	for _, n := range order {
		out = append(out, found[n])
	}
	return out
}

// IconOf is iconOf: the icon field, an emoji or a corpus-relative image path.
func IconOf(file string) string {
	b, err := Read(file)
	if err != nil {
		return ""
	}
	fm := front.FindStringSubmatch(string(b))
	if fm == nil {
		return ""
	}
	v, _ := fmField(fm[1], "icon")
	return v
}

// Persona is personas()'s entry.
type Persona struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	File        string `json:"file"`
	Shared      bool   `json:"shared"`
	Icon        string `json:"icon"`
}

// Personas is personas(): the persona library.
func (s *Set) Personas() []Persona {
	out := []Persona{}
	for _, a := range s.AgentFiles() {
		m := DocMeta(a.File)
		out = append(out, Persona{m.Name, m.Description, filepath.Base(a.File), a.Shared, IconOf(a.File)})
	}
	return out
}

// AgentPrompt is agentPrompt: the named persona's text, else the standing
// default.
func (s *Set) AgentPrompt(name string) string {
	if want := NormalizeName(name); want != "" {
		for _, a := range s.AgentFiles() {
			if a.Name == want {
				if b, err := Read(a.File); err == nil {
					return jsTrim(StripFrontmatter(string(b)))
				}
			}
		}
	}
	b, err := os.ReadFile(filepath.Join(s.Ext, "agents", "default.md"))
	if err != nil {
		return ""
	}
	return jsTrim(string(b))
}

// WriteDoc is writeDoc: frontmatter rewritten from the fields, the name
// normalized to a slug joined to a fixed directory.
func WriteDoc(dir, rawName, body, description, icon string) (string, string, error) {
	name := NormalizeName(rawName)
	if name == "" {
		return "", "", errText("a name is required")
	}
	text := jsTrim(slice(body, 100_000))
	if text == "" {
		return "", "", errText("the document is empty")
	}
	desc := jsTrim(slice(strings.ReplaceAll(description, "\n", " "), 200))
	without := jsTrim(StripFrontmatter(text))
	iconLine := ""
	if icon != "" {
		iconLine = "icon: " + strings.ReplaceAll(slice(icon, 200), "\n", "") + "\n"
	}
	doc := "---\nname: " + name + "\ndescription: " + desc + "\n" + iconLine + "---\n\n" + without + "\n"
	file := filepath.Join(dir, name+".md")
	if err := Write(file, []byte(doc)); err != nil {
		return "", "", err
	}
	return name, file, nil
}

type errText string

func (e errText) Error() string { return string(e) }

// Seed is seedExtensions: the starter set copied where no extensions
// directory exists, and starter files added since copied when absent and
// not on the ledger (.seeded.json), so a deleted file stays deleted.
//
// A ledger that is there but cannot be read seeds nothing and is not
// written over: it is read again at the next start. One that is empty or
// not JSON, which no longer says what was deleted, is kept aside
// (unread.MakeWay) and a new one written of every starter file, none of
// them copied: a deleted file does not come back.
func (s *Set) Seed(log func(string)) {
	if _, err := os.Stat(s.Starter); err != nil {
		return
	}
	if _, err := os.Stat(s.Ext); err != nil {
		if copyTree(s.Starter, s.Ext) == nil && log != nil {
			log("seeded starter extensions into " + s.Ext)
		}
	}
	ledgerFile := filepath.Join(s.Ext, ".seeded.json")
	ledger, lost, ok := readLedger(filepath.Dir(s.Ext), ledgerFile)
	if !ok {
		return
	}
	if lost && log != nil {
		log(ledgerFile + " did not say which starter files were deleted, so none is added this time")
	}
	seen := map[string]bool{}
	for _, l := range ledger {
		seen[l] = true
	}
	var added []string
	var walk func(dir, rel string)
	walk = func(dir, rel string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			r := e.Name()
			if rel != "" {
				r = rel + "/" + e.Name()
			}
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), r)
				continue
			}
			dest := filepath.Join(s.Ext, filepath.FromSlash(r))
			if _, err := os.Stat(dest); err == nil {
				seen[r] = true
				continue
			}
			if seen[r] {
				continue
			}
			if lost {
				seen[r] = true
				continue
			}
			if os.MkdirAll(filepath.Dir(dest), 0o755) == nil && copyFile(filepath.Join(dir, e.Name()), dest) == nil {
				seen[r] = true
				added = append(added, r)
			}
		}
	}
	walk(s.Starter, "")
	if len(added) > 0 || len(seen) != len(ledger) || lost {
		all := make([]string, 0, len(seen))
		for k := range seen {
			all = append(all, k)
		}
		sort.Strings(all)
		b, _ := json.MarshalIndent(all, "", " ")
		// Whole or not at all: one cut short would no longer say what
		// was deleted.
		tmp := ledgerFile + ".tmp"
		if os.WriteFile(tmp, b, 0o644) == nil && os.Rename(tmp, ledgerFile) != nil {
			os.Remove(tmp)
		}
	}
	if len(added) > 0 && log != nil {
		log("seeded " + itoa(len(added)) + " new starter file(s): " + strings.Join(added, ", "))
	}
}

// readLedger is what the ledger at file holds. lost: it is empty or not
// JSON, so it no longer says which starter files were deleted; it is kept
// aside first. ok false: it cannot be read, or kept aside, and nothing is
// seeded (unread.Read says so in the log and to administrators).
func readLedger(indexBase, file string) (ledger []string, lost, ok bool) {
	b, err := unread.Read(indexBase, file, false, isLedger)
	if unread.Refuses(err) {
		return nil, false, false
	}
	if err == nil && b == nil {
		// There but empty: nothing to keep aside.
		_, serr := os.Stat(file)
		return nil, serr == nil, true
	}
	if err != nil {
		if unread.MakeWay(indexBase, file, isLedger, err) != nil {
			return nil, false, false
		}
		return nil, true, true
	}
	_ = json.Unmarshal(b, &ledger)
	return ledger, false, true
}

// isLedger is whether b is a ledger: a JSON list of names.
func isLedger(b []byte) bool {
	var v []string
	return json.Unmarshal(b, &v) == nil
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func copyFile(from, to string) error {
	b, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	st, _ := os.Stat(from)
	return os.WriteFile(to, b, st.Mode().Perm())
}

func copyTree(from, to string) error {
	return filepath.Walk(from, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dest := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		return copyFile(p, dest)
	})
}
