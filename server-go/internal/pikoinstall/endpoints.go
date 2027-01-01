package pikoinstall

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// Endpoint is one entry of piko's own list (pw's
// $XDG_CONFIG_HOME/pw/inference-servers.json), those made in a terminal
// too. Its token is never read, only where it is kept.
type Endpoint struct {
	Name   string   `json:"name"`
	URL    string   `json:"url"`
	Host   string   `json:"host"`
	Models []string `json:"models,omitempty"`
	// Token is where its token is kept: "file", "keychain", "env", or ""
	// for none, or a way the Studio does not know.
	Token string `json:"token,omitempty"`
	// Ours: the Studio made it, so the Studio may change or remove it; it
	// changes no other.
	Ours bool `json:"ours,omitempty"`
	// Sizes is each model's context size the entry gives piko (its
	// modelOverrides' contextWindow), with who set it. A model not in it
	// is taken by piko as DefaultWindow.
	Sizes map[string]Size `json:"sizes,omitempty"`
	// Overrides is every model the entry's modelOverrides names, whatever
	// it sets for it, by name as the file has it.
	Overrides []string `json:"overrides,omitempty"`
	// raw is URL as the list has it, a name and password in it included;
	// URL leaves those out.
	raw string
	// keyFile and keyEnv are where piko reads its key: a file's path, an
	// environment variable's name; keychain, the account of a key piko
	// keeps in the OS credential store (pw's --api-key). Never the key.
	keyFile, keyEnv, keychain string
}

// StudioEndpoint is the Studio's own endpoint as piko can take it.
type StudioEndpoint struct {
	URL    string
	Token  string
	Models []string
	// Why is the setting piko cannot take, "" where it takes them all.
	Why string
	// Kept: the Studio keeps the key itself, on this computer; a key it
	// holds only for now is kept on this computer by handing it to piko.
	Kept bool
}

// Host is e's address without its path.
func (e StudioEndpoint) Host() string { return hostOf(e.URL) }

// handed is what the Studio keeps of an entry it made.
type handed struct {
	URL string `json:"url"`
	// Token is "file" (File holds it), "keychain", or "" for none.
	Token string `json:"token,omitempty"`
	File  string `json:"file,omitempty"`
	// Studio: it is the Studio's own endpoint, which changes with it.
	Studio bool      `json:"studio,omitempty"`
	At     time.Time `json:"at"`
	// Remove: the person removed the Studio's endpoint and piko's entry is
	// still to go, which the next start does if this one did not.
	Remove bool `json:"remove,omitempty"`
	// Pending: a change of the Studio's endpoint (a save in Settings,
	// Accounts) is still to reach piko's entry. No key and no sum: only
	// that it is pending, so the next start gives it if this one did not
	// (FollowAtStart), and a refused key is known as an older one.
	Pending bool `json:"pending,omitempty"`
	// Chat is the model the Studio's assistant uses, as Install and use
	// said it (SetChatModel): HandedModel picks it where the entry has it,
	// after a restart too.
	Chat string `json:"chat,omitempty"`
	// Remaking: the Studio itself is making this entry again (remake), at
	// URL once piko's remove is done; Pid is the piko command running for
	// it, 0 for none. The add writes the row again without them, so a stop
	// before then leaves them for the next start, which finishes the add.
	Remaking bool `json:"remaking,omitempty"`
	Pid      int  `json:"pid,omitempty"`
	// Sizes is the context sizes the Studio put in the entry (SyncSizes,
	// SetSize), by model: written again after piko's add makes the entry
	// again, and gone with the row when the entry is removed.
	Sizes map[string]Size `json:"sizes,omitempty"`
}

// TokenService is the credential-store service piko keeps an endpoint's
// token under, each under an account of piko's own choosing (an id, not the
// entry's name). piko's own commands read, rotate and remove it.
const TokenService = "pw-code-inference"

var (
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)
	listMu sync.Mutex
)

// configHome is where pw keeps its settings.
func (m *Module) configHome() string {
	if d := m.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(d) {
		return d
	}
	return filepath.Join(m.Home, ".config")
}

// ListFile is piko's list of endpoints for pw's piko.
func (m *Module) ListFile() string {
	return filepath.Join(m.configHome(), "pw", "inference-servers.json")
}

// pikoDir is the Studio's own folder for piko: its token files and what it
// handed over.
func (m *Module) pikoDir() string {
	base := ""
	if m.A != nil {
		base = m.A.Cfg.IndexBase
	}
	if m.Base != "" {
		base = m.Base
	}
	if base == "" {
		return ""
	}
	if b, err := filepath.Abs(base); err == nil {
		base = b
	}
	return filepath.Join(base, "piko")
}

func (m *Module) receiptFile() string { return filepath.Join(m.pikoDir(), "endpoints.json") }

func (m *Module) readHanded() map[string]handed {
	out := map[string]handed{}
	if m.pikoDir() == "" {
		return out
	}
	if b, err := os.ReadFile(m.receiptFile()); err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// editHanded reads the receipt, lets edit change it, and writes it again
// where edit says it changed, all under receiptMu.
func (m *Module) editHanded(edit func(all map[string]handed) bool) error {
	m.receiptMu.Lock()
	defer m.receiptMu.Unlock()
	all := m.readHanded()
	if !edit(all) {
		return nil
	}
	return m.writeHanded(all)
}

func (m *Module) writeHanded(h map[string]handed) error {
	b, _ := json.MarshalIndent(h, "", "  ")
	return writeFileAtomic(m.receiptFile(), append(b, '\n'), 0o700, 0o600)
}

// Endpoints is piko's list, with the Studio's marked. A list that is not
// there is empty.
func (m *Module) Endpoints() ([]Endpoint, error) {
	b, err := os.ReadFile(m.ListFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		URL        string `json:"url"`
		APIKeyFile string `json:"apiKeyFile"`
		APIKeyEnv  string `json:"apiKeyEnv"`
		Keychain   string `json:"keychainAccount"`
		Models     []struct {
			ID string `json:"id"`
		} `json:"models"`
		ModelOverrides map[string]struct {
			ContextWindow *int64 `json:"contextWindow"`
		} `json:"modelOverrides"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("%s could not be read: %v", m.ListFile(), err)
	}
	ours := m.readHanded()
	out := make([]Endpoint, 0, len(raw))
	for name, r := range raw {
		e := Endpoint{Name: name, URL: withoutUser(r.URL), Host: hostOf(r.URL), raw: r.URL, keyFile: r.APIKeyFile, keyEnv: r.APIKeyEnv, keychain: r.Keychain}
		for _, md := range r.Models {
			if md.ID != "" {
				e.Models = append(e.Models, md.ID)
			}
		}
		switch {
		case r.APIKeyFile != "":
			e.Token = "file"
		case r.APIKeyEnv != "":
			e.Token = "env"
		}
		h, mine := ours[name]
		if mine && h.URL == e.raw {
			e.Ours = true
			if h.Token == "keychain" {
				e.Token = "keychain"
			}
		}
		e.Sizes = whose(sizesOf(r.ModelOverrides), h.Sizes, e.Ours)
		for id := range r.ModelOverrides {
			e.Overrides = append(e.Overrides, id)
		}
		slices.Sort(e.Overrides)
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Endpoint) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Handed is the entry the Studio made of its own endpoint, "" for none.
func (m *Module) Handed() string {
	e, _, _ := m.handedNow()
	return e.Name
}

// HandedEntry is the entry of piko's list the Studio handed it (Handed),
// and whether there is one. An entry the person made in a terminal is
// never it.
func (m *Module) HandedEntry() (Endpoint, bool) {
	e, _, ok := m.handedNow()
	return e, ok
}

// handedNow is the Studio's entry in piko's list with what the receipt
// keeps of it, from one read of each, so the two are of the same moment:
// ok is false where piko's list has none (removed in a terminal, a list
// written again without it, no list).
func (m *Module) handedNow() (Endpoint, handed, bool) {
	list, _ := m.Endpoints()
	all := m.readHanded()
	for _, e := range list {
		if e.Ours && all[e.Name].Studio {
			return e, all[e.Name], true
		}
	}
	return Endpoint{}, handed{}, false
}

// HandedModel is the model a piko chat starts on where nothing else is
// picked, on a Studio with no ACTIVATE sign-in: a model of the entry the
// Studio handed piko (inference-server/<name>/<model>), "" where there is
// none. Of the entry's fixed models, else of those piko found at its
// address (LearnHandedModel, read again in the background once older than
// handedKeep; until then ""), it is the one the Studio's assistant uses
// (SetChatModel), else the first that is not plainly an embedding or a
// reranker by its name (handedPick). An entry the person made in a
// terminal is offered in the picker, never picked for them.
func (m *Module) HandedModel() string {
	e, h, ok := m.handedNow()
	if !ok {
		return ""
	}
	m.handedMu.Lock()
	defer m.handedMu.Unlock()
	want := h.Chat
	if len(e.Models) > 0 {
		return handedID(e.Name, handedPick(e.Models, want))
	}
	seen := m.handed
	same := seen.name == e.Name && seen.url == e.raw
	if (!same || time.Since(seen.at) > handedKeep) && !m.handedReading {
		m.handedReading = true
		m.background("piko: the models of the Studio's entry", func(ctx context.Context) { m.LearnHandedModel(ctx) })
	}
	if same {
		return handedID(e.Name, handedPick(seen.models, want))
	}
	return ""
}

// background runs fn until the Studio stops (app.Go: its context ends at
// the stop, which waits for it), or on its own where there is no Studio
// (tests).
func (m *Module) background(name string, fn func(ctx context.Context)) {
	if m.A != nil {
		m.A.Go(name, fn)
		return
	}
	go fn(context.Background())
}

// SetChatModel keeps the model the Studio's assistant uses, as the
// dialog's Install and use says it, in the record of the entry the Studio
// handed piko (Chat), for HandedModel to pick where that entry has it: on
// the entry there now, and on the one Install and use makes (add). ""
// changes nothing kept.
func (m *Module) SetChatModel(id string) {
	id = strings.TrimSpace(id)
	if len(id) > 256 {
		id = ""
	}
	m.handedMu.Lock()
	m.chatModel = id
	m.handedMu.Unlock()
	if id == "" || m.pikoDir() == "" {
		return
	}
	// The receipt's own lock: no piko command is waited for.
	err := m.editHanded(func(all map[string]handed) bool {
		changed := false
		for name, h := range all {
			if h.Studio && h.Chat != id {
				h.Chat = id
				all[name], changed = h, true
			}
		}
		return changed
	})
	if err != nil {
		m.log("piko: the Studio's model was not kept", "err", err.Error())
	}
}

// chatModelFor is the model a Studio entry add makes keeps (Chat): the
// one Install and use said, else the one kept with the Studio's entry
// before.
func (m *Module) chatModelFor(all map[string]handed) string {
	m.handedMu.Lock()
	id := m.chatModel
	m.handedMu.Unlock()
	for _, h := range all {
		if id == "" && h.Studio {
			id = h.Chat
		}
	}
	return id
}

// notChat is a model id that names an embedding or a reranker plainly,
// which no chat can answer with.
var notChat = regexp.MustCompile(`(?i)embed|rerank|(^|[/_.-])(bge|e5|gte)([_.-]|$)`)

// handedPick is, of the models ids, want where it is one, else the first
// that is not plainly an embedding or a reranker (notChat), else "".
func handedPick(ids []string, want string) string {
	if want != "" && slices.Contains(ids, want) {
		return want
	}
	for _, id := range ids {
		if !notChat.MatchString(id) {
			return id
		}
	}
	return ""
}

// handedID is model's id in piko's list under the entry name, "" for none.
func handedID(name, model string) string {
	if model == "" {
		return ""
	}
	return "inference-server/" + name + "/" + model
}

// handedSeen is the models piko found for an entry, at its address.
type handedSeen struct {
	name, url string
	models    []string
	at        time.Time
}

// handedKeep is how long the models piko found for the handed entry are
// used before they are read again.
var handedKeep = 10 * time.Minute

// LearnHandedModel reads the models piko finds for the entry the Studio
// handed it (piko's list, within ListLimit), keeps them, and returns
// HandedModel's answer.
func (m *Module) LearnHandedModel(ctx context.Context) string {
	model, _ := m.learnHanded(ctx)
	return model
}

// learnHanded is LearnHandedModel, with what piko's list said of the entry
// where it gave none of its models (its key refused, say, or an endpoint
// that lists none), nil where it gave one or the entry has fixed models.
func (m *Module) learnHanded(ctx context.Context) (string, *EndpointError) {
	defer func() {
		m.handedMu.Lock()
		m.handedReading = false
		m.handedMu.Unlock()
	}()
	e, h, ok := m.handedNow()
	if !ok {
		return "", nil
	}
	want := h.Chat
	if len(e.Models) > 0 {
		return handedID(e.Name, handedPick(e.Models, want)), nil
	}
	ctx, cancel := context.WithTimeout(ctx, ListLimit+5*time.Second)
	defer cancel()
	models, failed, _ := m.Models(ctx)
	var ids []string
	for _, md := range models {
		if md.Endpoint == e.Name {
			ids = append(ids, md.Model)
		}
	}
	var said *EndpointError
	for i := range failed {
		if failed[i].Endpoint == e.Name && len(ids) == 0 {
			said = &failed[i]
		}
	}
	if said == nil && len(ids) == 0 {
		said = &EndpointError{Endpoint: e.Name, Host: e.Host, Error: e.Host + " lists no model"}
	}
	m.handedMu.Lock()
	defer m.handedMu.Unlock()
	m.handed = handedSeen{name: e.Name, url: e.raw, models: ids, at: time.Now()}
	// The sizes its endpoint gives its models, read again with them: an
	// entry handed over before the Studio gave piko sizes gets them here.
	m.SyncSizesLater()
	return handedID(e.Name, handedPick(ids, want)), said
}

// keychain is whether a token goes in the credential store: on macOS,
// unless STUDIO_PIKO_TOKEN=file. Elsewhere a file, since a Linux desktop
// often has no store a daemon can reach.
func (m *Module) keychain() bool {
	if m.Getenv("STUDIO_PIKO_TOKEN") == "file" {
		return false
	}
	return runtime.GOOS == "darwin" || m.keychainHere
}

// Hand gives the Studio's endpoint to piko, as a new entry named after its
// host (or name): a name already in the list is never overwritten. It
// returns the entry's name.
//
// e is the caller's: the count of changes noted is taken here. The Studio's
// own routes read the endpoint after the count (studioReading, hand).
func (m *Module) Hand(ctx context.Context, e StudioEndpoint, name string) (string, error) {
	return m.hand(ctx, reading{e: &e, since: m.pendingSince()}, name)
}

func (m *Module) hand(ctx context.Context, r reading, name string) (string, error) {
	e := *r.e
	if e.Why != "" {
		return "", fmt.Errorf("piko cannot take this endpoint: %s", e.Why)
	}
	if hostOf(e.URL) == "" {
		return "", errors.New("the Studio has no endpoint address to give piko")
	}
	if p, _ := url.Parse(e.URL); p.User != nil {
		return "", errors.New("piko cannot take this endpoint: its address has a name and password in it")
	}
	listMu.Lock()
	defer listMu.Unlock()
	if have := m.Handed(); have != "" {
		// Handed again: what piko has is made what the endpoint is now, and
		// a removal still waiting is replaced by it.
		m.followMu.Lock()
		if m.followRemoving {
			m.followNext, m.followRemoving = nil, false
		}
		m.followMu.Unlock()
		// Handed again, the key is given again whatever piko is thought to
		// hold: an item removed by hand in Keychain Access, say.
		m.setSum(have, "")
		m.editHanded(func(all map[string]handed) bool {
			h, ok := all[have]
			if !ok || !h.Remove {
				return false
			}
			h.Remove = false
			all[have] = h
			return true
		})
		err := m.follow(ctx, reading{e: &e, since: r.since})
		if errors.Is(err, errEndpointBusy) {
			// After the chats on it end, in the background. Its own note
			// goes with it, unless a save was noted since e was read.
			since := r.since
			if n := m.notePending(); n == r.since+1 {
				since = n
			}
			m.followLater(func() reading { c := e; return reading{e: &c, since: since} })
			return have, nil
		}
		m.followed(err, "piko still has this endpoint as it was before")
		return have, err
	}
	list, err := m.Endpoints()
	if err != nil {
		return "", err
	}
	taken := map[string]bool{}
	for _, x := range list {
		taken[x.Name] = true
	}
	if name != "" {
		if !nameRe.MatchString(name) {
			return "", fmt.Errorf("%q cannot name an endpoint: lower-case letters, digits, dots, dashes and underscores, at most 40", name)
		}
		if taken[name] {
			return "", fmt.Errorf("piko has an endpoint called %s already, so it was left as it is; choose another name", name)
		}
	} else {
		name = freeName(nameFor(e.URL), taken)
	}
	m.takeOut("")
	defer m.endOut()
	err = m.add(ctx, name, e, true)
	m.followed(err, "piko was not given this endpoint")
	return name, err
}

// add makes entry name of e, keeping its token as this computer does.
func (m *Module) add(ctx context.Context, name string, e StudioEndpoint, studio bool) error {
	if m.pikoDir() == "" {
		return errors.New("this Studio has no folder of its own (INDEX_BASE) to keep what it gives piko")
	}
	args := []string{"add", "--url", e.URL}
	for _, md := range e.Models {
		args = append(args, "--model", md)
	}
	h := handed{URL: e.URL, Studio: studio, At: time.Now().UTC()}
	stdin := ""
	switch {
	case e.Token == "":
	case m.keychain():
		args = append(args, "--api-key")
		h.Token, stdin = "keychain", e.Token+"\n"
	default:
		f, err := m.writeToken(name, e.Token)
		if err != nil {
			return err
		}
		args = append(args, "--api-key-file", f)
		h.Token, h.File = "file", f
	}
	args = append(args, name)
	if err := m.inference(ctx, stdin, args...); err != nil {
		if h.File != "" {
			os.Remove(h.File)
		}
		return err
	}
	if stopping("added") {
		return errStopped
	}
	err := m.editHanded(func(all map[string]handed) bool {
		// The sizes the Studio gave the entry before it was made again
		// (a new address, a remake): piko's add made it without them.
		h.Sizes = all[name].Sizes
		if studio {
			h.Chat = m.chatModelFor(all)
			// The Studio has one entry of its endpoint: a remake of another
			// name, left by a stop, is not finished after this one.
			for other, o := range all {
				if other != name && o.Studio && o.Remaking {
					delete(all, other)
				}
			}
		}
		if studio && m.out {
			// What was noted while the entry was out goes into it.
			h.Pending, h.Remove = m.outPending, m.outRemove
			m.out, m.outPending, m.outRemove = false, false, false
		}
		all[name] = h
		return true
	})
	if err != nil {
		return err
	}
	m.setSum(name, sumOf(e))
	if studio {
		if err := m.syncSizes(ctx); err != nil {
			m.log("piko: the context sizes of its entry could not be given", "error", err)
		}
	}
	return nil
}

// Remove takes entry name out of piko's list, with its token: only an
// entry the Studio made.
func (m *Module) Remove(ctx context.Context, name string) error {
	listMu.Lock()
	defer listMu.Unlock()
	return m.remove(ctx, name, false)
}

// remove is Remove under listMu; keep leaves the receipt's row of name, as
// remake does while it makes the entry again.
func (m *Module) remove(ctx context.Context, name string, keep bool) error {
	all := m.readHanded()
	h, ok := all[name]
	list, err := m.Endpoints()
	if err != nil {
		return err
	}
	in := slices.IndexFunc(list, func(e Endpoint) bool { return e.Name == name })
	if !ok || (in >= 0 && !list[in].Ours) {
		return fmt.Errorf("the Studio did not make piko's endpoint %s, so it leaves it as it is: remove it in a terminal with `pw piko inference-servers remove %s`", name, name)
	}
	if in >= 0 {
		if err := m.inference(ctx, "", "remove", name); err != nil {
			return err
		}
	}
	// A token in the Keychain is piko's own item, which its remove takes
	// away with the entry.
	if h.File != "" && filepath.Dir(h.File) == m.tokenDir() {
		if err := os.Remove(h.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	m.setSum(name, "")
	if keep {
		return nil
	}
	return m.editHanded(func(all map[string]handed) bool {
		delete(all, name)
		return true
	})
}

// Follow makes the entry of the Studio's endpoint what the endpoint is now:
// a new token replaces piko's, a new address or models make the entry
// again under its name. With no endpoint left, the entry goes.
//
// An endpoint the Studio cannot read now (nil: a vault that does not open,
// a key expired) is not one the person removed: the entry stays as it is.
// Only RemoveHanded, on the person's own removal, takes it away.
//
// e comes with no count of the changes noted before it was read, so it
// takes no note away: a background change does (followReading).
func (m *Module) Follow(ctx context.Context, e *StudioEndpoint) error {
	return m.followReading(ctx, reading{e: e, since: noCount})
}

// reading is the Studio's endpoint with the count of changes noted before
// it was read (pendingSince): a change made of it takes away only a note
// counted by then, one whose save it holds.
type reading struct {
	e     *StudioEndpoint
	since uint64
}

// noCount is a reading's count where none was taken: no note matches it.
const noCount = ^uint64(0)

// read is get's endpoint now, the count taken first: a save noted after
// the count may have come before get, never the other way.
func (m *Module) read(get func() *StudioEndpoint) reading {
	since := m.pendingSince()
	return reading{e: get(), since: since}
}

// studioReading is read of the Studio's endpoint, nil where there is none.
func (m *Module) studioReading() reading {
	return m.read(func() *StudioEndpoint {
		if m.StudioEndpoint == nil {
			return nil
		}
		return m.StudioEndpoint()
	})
}

func (m *Module) followReading(ctx context.Context, r reading) error {
	listMu.Lock()
	defer listMu.Unlock()
	err := m.follow(ctx, r)
	if err == nil {
		m.changed()
	}
	return err
}

func (m *Module) follow(ctx context.Context, r reading) error {
	e, since := r.e, r.since
	// The entry and its row as one read: one gone from piko's list since
	// is not the Studio's to follow, and nothing is done.
	cur, h, ok := m.handedNow()
	name := cur.Name
	if !ok {
		// The Studio's own remake of its entry that a stop, or a failed add,
		// left between piko's remove and its add: finished.
		name, h, ok = m.remakingGone()
	}
	if !ok || e == nil {
		return nil
	}
	if e.Why != "" {
		return fmt.Errorf("piko cannot take the endpoint as it is now: %s", e.Why)
	}
	if hostOf(e.URL) == "" {
		return nil
	}
	if cur.Name == "" {
		if h.Token != "" && e.Token == "" {
			// The key it had is not one the Studio can read now (one not
			// kept on disk, after a restart): left for a hand-over.
			return nil
		}
		m.takeOut(name)
		defer m.endOut()
		return m.remake(ctx, name, *e, since, false)
	}
	if m.sumOf(name) == sumOf(*e) {
		m.doneRemaking(name)
		m.clearPending(since)
		return nil
	}
	sameModels := slices.Equal(cur.Models, e.Models) || (len(e.Models) == 0 && cur.Models == nil)
	if cur.raw == e.URL && sameModels && (h.Token == "") == (e.Token == "") {
		if err := m.rotate(ctx, name, h, e.Token); err != nil {
			return fmt.Errorf("piko still has the key from before: %w", err)
		}
		m.setSum(name, sumOf(*e))
		m.doneRemaking(name)
		m.clearPending(since)
		return nil
	}
	// piko reads the address at each call to the model: a turn running on
	// the endpoint would go on at the new one unasked, or find none while
	// the entry is made again. So only with no session of the endpoint
	// daemon running.
	if m.EndpointIdle != nil && !m.EndpointIdle(ctx) {
		return errEndpointBusy
	}
	m.takeOut(name)
	defer m.endOut()
	return m.remake(ctx, name, *e, since, true)
}

// remake makes the Studio's entry name again as e: piko's remove, where
// piko's list has it (there), then piko's add. Before the remove, the
// receipt's row says that the Studio itself is making the entry again
// (Remaking), and keeps the piko command running for it (Pid); after the
// remove, the address it is made at. The row stays through the remove,
// and add writes it again without them. So a stop between the two, or a
// piko command that ends after the Studio has stopped, leaves the row for
// the next start, which finishes the add (FollowAtStart). An entry gone
// from piko's list with no such row (removed in a terminal) is never made
// again by itself.
func (m *Module) remake(ctx context.Context, name string, e StudioEndpoint, since uint64, there bool) error {
	if err := m.editRow(name, func(h *handed) { h.Remaking = true }); err != nil {
		return fmt.Errorf("piko still has this endpoint as it was before: %w", err)
	}
	if stopping("remake") {
		return errStopped
	}
	running := whenStarted(ctx, func(pid int) { m.editRow(name, func(h *handed) { h.Pid = pid }) })
	if there {
		if err := m.remove(running, name, true); err != nil {
			// piko's list still has the entry: nothing is being made again,
			// so an entry taken out in a terminal from here on stays out.
			// Pending stays, and the change is followed later.
			still := slices.ContainsFunc(m.listNow(), func(l Endpoint) bool { return l.Name == name })
			m.editRow(name, func(h *handed) { h.Pid, h.Remaking = 0, h.Remaking && !still })
			return fmt.Errorf("piko still has this endpoint as it was before: %w", err)
		}
	}
	if err := m.editRow(name, func(h *handed) { h.URL, h.Pid = e.URL, 0 }); err != nil {
		return fmt.Errorf("piko no longer has this endpoint: %w", err)
	}
	if stopping("removed") {
		return errStopped
	}
	if err := m.add(running, name, e, true); err != nil {
		m.editRow(name, func(h *handed) { h.Pid = 0 })
		return fmt.Errorf("piko no longer has this endpoint: %w", err)
	}
	m.clearPending(since)
	return nil
}

// editRow changes the receipt's row of name, where there is one.
func (m *Module) editRow(name string, edit func(h *handed)) error {
	return m.editHanded(func(all map[string]handed) bool {
		h, ok := all[name]
		if !ok {
			return false
		}
		edit(&h)
		all[name] = h
		return true
	})
}

// doneRemaking takes the remake's mark off the row of name, whose entry in
// piko's list is the endpoint now: a stop came after piko's add and before
// add wrote the row again.
func (m *Module) doneRemaking(name string) {
	if !m.readHanded()[name].Remaking {
		return
	}
	if err := m.editRow(name, func(h *handed) { h.Remaking, h.Pid = false, 0 }); err != nil {
		m.log("piko: the end of a change of its entry could not be noted", "error", err)
	}
}

// remakingGone is the receipt's row of the Studio's entry that a remake
// left with no entry of its name in piko's list, a removal not noted on it.
// An entry of that name that the Studio did not make (one made in a
// terminal since) is left as it is.
func (m *Module) remakingGone() (string, handed, bool) {
	list, err := m.Endpoints()
	if err != nil {
		return "", handed{}, false
	}
	for name, h := range m.readHanded() {
		if !h.Studio || !h.Remaking || h.Remove {
			continue
		}
		if slices.ContainsFunc(list, func(e Endpoint) bool { return e.Name == name }) {
			continue
		}
		return name, h, true
	}
	return "", handed{}, false
}

// studioRow is the receipt's row of the Studio's entry, whether or not
// piko's list has the entry.
func (m *Module) studioRow() (string, handed, bool) {
	for name, h := range m.readHanded() {
		if h.Studio {
			return name, h, true
		}
	}
	return "", handed{}, false
}

// LeftoverWait is how long a start waits for a piko command that a stop
// came during and that runs on (Pid), before it changes piko's entry.
var LeftoverWait = 2 * time.Minute

// waitLeftover waits while the piko command a stop came during still
// runs: what it does to piko's list is done before the start reads it.
// One still running after LeftoverWait is an error, and the row is left
// for the next start.
func (m *Module) waitLeftover(ctx context.Context) error {
	name, h, ok := m.studioRow()
	if !ok || h.Pid == 0 {
		return nil
	}
	limit := time.Now().Add(LeftoverWait)
	for stillRunning(h.Pid) {
		if time.Now().After(limit) {
			return fmt.Errorf("piko still has its entry as it was: a piko command from before the Studio stopped is still running (process %d)", h.Pid)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(leftoverPoll):
		}
	}
	return m.editRow(name, func(x *handed) {
		if x.Pid == h.Pid {
			x.Pid = 0
		}
	})
}

// leftoverPoll is how often waitLeftover looks again.
var leftoverPoll = 250 * time.Millisecond

// stopAt, in tests, is a stop of the Studio at a point of a remake: true
// ends the change there, as a stop would, writing nothing more.
var stopAt func(point string) bool

func stopping(point string) bool { return stopAt != nil && stopAt(point) }

// errStopped ends a change at a test's stop (stopAt).
var errStopped = errors.New("stopped here by the test")

// RemoveHanded takes away the entry the Studio made of its own endpoint:
// on the person's removal of that endpoint, and nothing else.
func (m *Module) RemoveHanded(ctx context.Context) error {
	listMu.Lock()
	defer listMu.Unlock()
	name := m.Handed()
	if name == "" {
		return nil
	}
	if err := m.remove(ctx, name, false); err != nil {
		return fmt.Errorf("piko still has this endpoint: %w", err)
	}
	return nil
}

// FollowLater is Follow after the change that calls it, in the background:
// one at a time, each reading the endpoint as it is when it runs, so the
// newest state wins and a save waits for no piko command.
//
// A removal still waiting is replaced only by an endpoint there to follow
// (one saved after it), never by the change that the removal itself
// brings, which finds none.
//
// The change is noted beside the receipt as pending until piko's entry
// holds it, so a Studio stopped before then gives it at its next start.
func (m *Module) FollowLater(get func() *StudioEndpoint) {
	if m.removingLater(get) {
		return
	}
	m.notePending()
	m.followLater(func() reading { return m.read(get) })
}

// removingLater: a removal waits, and get has no endpoint to replace it.
func (m *Module) removingLater(get func() *StudioEndpoint) bool {
	m.followMu.Lock()
	removing := m.followRemoving
	m.followMu.Unlock()
	return removing && get() == nil
}

// followLater queues the change read gives, read again when it runs: the
// endpoint with the count of changes noted before it, carried together to
// its end, so the note of a save that came after the read stays.
func (m *Module) followLater(read func() reading) {
	there := read().e != nil
	m.followMu.Lock()
	removing := m.followRemoving
	m.followMu.Unlock()
	if removing && !there {
		return
	}
	m.later(false, func(ctx context.Context) error {
		r := read()
		if removing && r.e != nil {
			m.noteRemove(false)
		}
		if heldRead != nil {
			heldRead()
		}
		return m.followWhenIdle(ctx, r)
	})
}

// heldRead, in tests, holds a background change between its read of the
// endpoint and piko's entry.
var heldRead func()

// errEndpointBusy: a session of the endpoint daemon is running.
var errEndpointBusy = errors.New("a chat on piko's endpoint is answering")

// IdlePoll is how often a change waiting for the endpoint's chats looks
// again; IdleLimit how long it waits before it says it did not happen.
var (
	IdlePoll  = 2 * time.Second
	IdleLimit = 30 * time.Minute
)

// followWhenIdle is Follow, waiting while a chat on the endpoint answers
// (said in the offer as waiting); a newer change, there meanwhile, goes
// instead.
func (m *Module) followWhenIdle(ctx context.Context, r reading) error {
	defer m.setWaiting("")
	start := time.Now()
	for {
		step, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := m.followReading(step, r)
		cancel()
		if !errors.Is(err, errEndpointBusy) {
			return err
		}
		m.setWaiting("piko's entry of your endpoint changes when the chats on it finish their turns.")
		if time.Since(start) > IdleLimit {
			return fmt.Errorf("piko still has this endpoint as it was before: chats on it were answering for %s; hand it over again to try once they end", IdleLimit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(IdlePoll):
		}
		m.followMu.Lock()
		newer := m.followNext != nil
		m.followMu.Unlock()
		if newer {
			return nil
		}
	}
}

func (m *Module) setWaiting(s string) {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	m.followWaiting = s
}

// FollowWaiting is the change of piko's entry that waits for the chats on
// the endpoint, "" for none.
func (m *Module) FollowWaiting() string {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	return m.followWaiting
}

// RemoveHandedLater is RemoveHanded in the background, as FollowLater. It
// is noted beside the receipt first, so a Studio stopped before it ran
// does it at its next start (RemoveNoted).
func (m *Module) RemoveHandedLater() {
	m.noteRemove(true)
	m.later(true, m.removeIfNoted)
}

// removeIfNoted is the removal in the background: only while it is still
// noted, so a hand-over made since keeps its entry.
func (m *Module) removeIfNoted(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := m.waitLeftover(ctx); err != nil {
		return err
	}
	listMu.Lock()
	defer listMu.Unlock()
	cur, h, ok := m.handedNow()
	if !ok {
		// A remake a stop left with the entry out of piko's list: the
		// removal noted on it wins, and nothing is made again.
		if name, r, ok := m.studioRow(); ok && r.Remaking && r.Remove && !slices.ContainsFunc(m.listNow(), func(e Endpoint) bool { return e.Name == name }) {
			return m.remove(ctx, name, false)
		}
		return nil
	}
	if !h.Remove {
		return nil
	}
	if err := m.remove(ctx, cur.Name, false); err != nil {
		return fmt.Errorf("piko still has this endpoint: %w", err)
	}
	return nil
}

// RemoveNoted does a removal a Studio stopped before it was done.
func (m *Module) RemoveNoted() {
	for _, h := range m.readHanded() {
		if h.Studio && h.Remove {
			m.later(true, m.removeIfNoted)
			return
		}
	}
}

// notePending marks a change of the Studio's endpoint as still to reach
// piko's entry, under receiptMu alone: a save that calls it waits for no
// piko command. Each note counts, so the end of an older change does not
// take a newer one's note away (clearPending).
func (m *Module) notePending() uint64 {
	var n uint64
	err := m.editHanded(func(all map[string]handed) bool {
		m.pendingGen++
		n = m.pendingGen
		if m.out {
			m.outPending = true
		}
		for name, h := range all {
			if h.Studio {
				if h.Pending {
					return false
				}
				h.Pending = true
				all[name] = h
				return true
			}
		}
		return false
	})
	if err != nil {
		m.log("piko: a change of its entry could not be noted", "error", err)
	}
	return n
}

// pendingSince is the count of changes noted so far, for clearPending.
func (m *Module) pendingSince() uint64 {
	m.receiptMu.Lock()
	defer m.receiptMu.Unlock()
	return m.pendingGen
}

// clearPending takes the note away once piko's entry holds a change that
// began when the count was since: only where no change was noted after.
func (m *Module) clearPending(since uint64) {
	err := m.editHanded(func(all map[string]handed) bool {
		if m.pendingGen != since {
			return false
		}
		for name, h := range all {
			if h.Studio && h.Pending {
				h.Pending = false
				all[name] = h
				return true
			}
		}
		return false
	})
	if err != nil {
		m.log("piko: a change of its entry could not be noted as done", "error", err)
	}
}

// takeOut begins a change that has the Studio's entry out of the receipt,
// under listMu: entry name's own wishes (pending, to be removed) go with
// the change ("" for a first hand-over, which has none), and what is noted until the entry is written again waits on
// the Module (notePending, noteRemove), so it lives through the entry
// being made again, or made the first time.
func (m *Module) takeOut(name string) {
	m.receiptMu.Lock()
	defer m.receiptMu.Unlock()
	m.out, m.outPending, m.outRemove = true, false, false
	if h, ok := m.readHanded()[name]; ok && name != "" {
		m.outPending, m.outRemove = h.Pending, h.Remove
	}
}

// endOut ends a change that did not write the entry again (add does when
// it does): an entry still there keeps its own wishes, and where piko has
// none there is nothing left to give or take away.
func (m *Module) endOut() {
	m.receiptMu.Lock()
	defer m.receiptMu.Unlock()
	m.out, m.outPending, m.outRemove = false, false, false
}

// noteRemove marks the Studio's entry as to be removed, or not, under
// receiptMu alone: the removal that calls it waits for no piko command.
func (m *Module) noteRemove(on bool) {
	err := m.editHanded(func(all map[string]handed) bool {
		if m.out {
			m.outRemove = on
		}
		for name, h := range all {
			if h.Studio && h.Remove != on {
				h.Remove = on
				all[name] = h
				return true
			}
		}
		return false
	})
	if err != nil {
		m.log("piko: the removal of its entry could not be noted", "error", err)
	}
}

// holdFollow, in tests, holds each background change at its start.
var holdFollow func()

func (m *Module) later(removing bool, op func(context.Context) error) {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	m.followNext, m.followRemoving = op, removing
	if m.following {
		return
	}
	m.following = true
	m.followIdle = make(chan struct{})
	go func() {
		for {
			m.followMu.Lock()
			op := m.followNext
			m.followNext, m.followRemoving = nil, false
			if op == nil {
				m.following = false
				close(m.followIdle)
				m.followMu.Unlock()
				return
			}
			m.followMu.Unlock()
			if holdFollow != nil {
				holdFollow()
			}
			// Each change sets its own limits: one may wait for the
			// endpoint's chats.
			err := op(context.Background())
			m.followed(err, "")
			if err != nil {
				m.log("piko: its entry of the Studio's endpoint did not follow it", "error", err)
			}
		}
	}()
}

// followed keeps how the last change to piko's entry went, said where the
// Studio's endpoint is shown until one works.
func (m *Module) followed(err error, what string) {
	m.followMu.Lock()
	if err == nil {
		m.followErr = ""
		m.followMu.Unlock()
		m.changed()
		return
	}
	defer m.followMu.Unlock()
	m.followErr = err.Error()
	if what != "" && !strings.HasPrefix(m.followErr, "piko ") {
		m.followErr = what + ": " + m.followErr
	}
}

// FollowError is the last change to piko's entry that did not work, "" for
// none.
func (m *Module) FollowError() string {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	return m.followErr
}

// Settled waits for the background changes, at most d; false if they are
// still running.
func (m *Module) Settled(d time.Duration) bool {
	m.followMu.Lock()
	idle := m.followIdle
	running := m.following
	m.followMu.Unlock()
	if !running {
		return true
	}
	select {
	case <-idle:
		return true
	case <-time.After(d):
		return false
	}
}

// OlderKey is whether piko's entry name is the Studio's own and holds
// another key (or address) than the endpoint saved in Settings, Accounts
// now: a change noted as pending (not followed yet: it waits for the
// endpoint's chats, it failed, or a stop came before it), or one whose
// sums are both known and differ. The sums are kept in memory alone, and
// an unknown one is not older: after a start with nothing pending, piko
// is taken to hold the saved key.
func (m *Module) OlderKey(name string) bool {
	cur, h, ok := m.handedNow()
	if name == "" || m.StudioEndpoint == nil || !ok || name != cur.Name {
		return false
	}
	e := m.StudioEndpoint()
	if e == nil || e.Why != "" {
		return false
	}
	if h.Pending {
		return true
	}
	held := m.sumOf(name)
	return held != "" && held != sumOf(*e)
}

// FollowAtStart gives piko's entry a change of the Studio's endpoint that
// a stop came before, once as the Studio starts, in the background: only
// where one is noted as pending, or where the Studio was making the entry
// again (remake), and only where the Studio can read its endpoint now,
// with a key if piko's entry had one (a key the Studio does not keep on
// disk is not there after a restart). Else piko's entry is left as it is
// and the note kept. A piko command the stop came during and that still
// runs is waited for first (waitLeftover): the entry may still be in
// piko's list as the start begins and go when that command ends. A
// removal noted wins (RemoveNoted). Nothing noted, it runs no piko command
// and writes nothing.
func (m *Module) FollowAtStart(get func() *StudioEndpoint) {
	_, h, there := m.handedNow()
	_, row, ok := m.studioRow()
	switch {
	case ok && row.Remaking && !row.Remove:
		h = row
	case !there || !h.Pending || h.Remove:
		return
	}
	r := m.read(get)
	e := r.e
	if e == nil || e.Why != "" || hostOf(e.URL) == "" || (h.Token != "" && e.Token == "") {
		return
	}
	m.later(false, func(ctx context.Context) error {
		if err := m.waitLeftover(ctx); err != nil {
			return err
		}
		c := *e
		return m.followWhenIdle(ctx, reading{e: &c, since: r.since})
	})
}

// sumOf is what an endpoint handed to piko is, for telling a change: kept
// in memory alone.
func sumOf(e StudioEndpoint) string {
	h := sha256.Sum256([]byte(e.URL + "\x00" + strings.Join(e.Models, "\x00") + "\x00" + e.Token))
	return hex.EncodeToString(h[:])
}

func (m *Module) sumOf(name string) string {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	return m.sums[name]
}

func (m *Module) setSum(name, sum string) {
	m.followMu.Lock()
	defer m.followMu.Unlock()
	if m.sums == nil {
		m.sums = map[string]string{}
	}
	m.sums[name] = sum
}

// rotate gives entry name the token now: the file rewritten, or piko's own
// auth command with it on stdin.
func (m *Module) rotate(ctx context.Context, name string, h handed, token string) error {
	switch h.Token {
	case "file":
		_, err := m.writeToken(name, token)
		return err
	case "keychain":
		return m.inference(ctx, token+"\n", "auth", name)
	}
	return nil
}

func (m *Module) tokenDir() string { return filepath.Join(m.pikoDir(), "tokens") }

// writeToken keeps token in a file only the person can read (0600), in a
// folder only they can open (0700), written in one move.
func (m *Module) writeToken(name, token string) (string, error) {
	f := filepath.Join(m.tokenDir(), name)
	return f, writeFileAtomic(f, []byte(token+"\n"), 0o700, 0o600)
}

func writeFileAtomic(f string, b []byte, dirMode, mode os.FileMode) error {
	dir := filepath.Dir(f)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}

// inference runs `pw piko inference-servers <args>`, stdin its standard
// input, with none of the Studio's keys or platform variables in its
// environment: what it is given is the whole of what it learns.
func (m *Module) inference(ctx context.Context, stdin string, args ...string) error {
	_, err := m.runPiko(ctx, stdin, args...)
	return err
}

// inferenceOutput is inference's standard output.
func (m *Module) inferenceOutput(ctx context.Context, args ...string) (string, error) {
	return m.runPiko(ctx, "", args...)
}

func (m *Module) runPiko(ctx context.Context, stdin string, args ...string) (string, error) {
	out, _, err := m.runPikoAll(ctx, 30*time.Second, stdin, args...)
	return out, err
}

// runPikoAll is runPiko with a limit of its own, giving what piko wrote on
// its standard error too. A command that took longer is an error that is
// context.DeadlineExceeded.
func (m *Module) runPikoAll(ctx context.Context, limit time.Duration, stdin string, args ...string) (string, string, error) {
	pw := ""
	if m.FindPW != nil {
		pw = m.FindPW()
	}
	if pw == "" {
		return "", "", errors.New("piko is not on this computer")
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, pw, append([]string{"piko", "inference-servers"}, args...)...)
	cmd.Env = m.commandEnv()
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = WaitDelay
	ownSession(cmd)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	err := cmd.Start()
	if err == nil {
		if f, ok := ctx.Value(startedKey{}).(func(int)); ok {
			f(cmd.Process.Pid)
		}
		err = cmd.Wait()
	}
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if ctx.Err() != nil {
			return "", "", fmt.Errorf("piko did not answer within %s: %s: %w", limit, strings.Join(args[:1], " "), context.DeadlineExceeded)
		}
		return out.String(), errs.String(), fmt.Errorf("piko refused it: %s", lastLine(out.String()+errs.String(), err))
	}
	return out.String(), errs.String(), nil
}

// startedKey is the context key of a func a piko command calls with its
// process id once it runs (whenStarted).
type startedKey struct{}

// whenStarted is ctx with f, which a piko command run with it calls with
// its process id once it runs.
func whenStarted(ctx context.Context, f func(pid int)) context.Context {
	return context.WithValue(ctx, startedKey{}, f)
}

// commandEnv is what a piko command the Studio runs is given: what the
// endpoint daemon is given (pwcode.EndpointEnvKeys), with the person's
// proxy and certificate settings, since piko's list asks the endpoints;
// and the session bus a Linux credential store is reached by.
func (m *Module) commandEnv() []string {
	var env []string
	for _, k := range append(slices.Clone(pwcode.EndpointEnvKeys), "DBUS_SESSION_BUS_ADDRESS") {
		if v := m.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	if m.Getenv("HOME") == "" && m.Home != "" {
		env = append(env, "HOME="+m.Home)
	}
	return env
}

// lastLine is the last thing piko said, without its time and level.
func lastLine(s string, err error) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if j := strings.Index(l, "[ERROR] "); j >= 0 {
			return l[j+len("[ERROR] "):]
		}
	}
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return err.Error()
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") {
		return ""
	}
	return p.Host
}

// nameFor is a list name from an endpoint's address: its host's first
// label, as piko's names go.
func nameFor(u string) string {
	h := strings.ToLower(hostOf(u))
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	h = strings.Trim(h, "[]")
	if net := strings.Split(h, "."); len(net) > 0 && net[0] != "" && !isNumber(net[0]) {
		h = net[0]
	} else {
		h = "endpoint"
	}
	h = regexp.MustCompile(`[^a-z0-9._-]+`).ReplaceAllString(h, "-")
	if !nameRe.MatchString(h) {
		h = "endpoint"
	}
	return h
}

func isNumber(s string) bool { _, err := strconv.Atoi(s); return err == nil }

func freeName(base string, taken map[string]bool) string {
	if !taken[base] {
		return base
	}
	for i := 2; ; i++ {
		if n := base + "-" + strconv.Itoa(i); !taken[n] {
			return n
		}
	}
}

// FromCred is the Studio's endpoint c as piko can take it, nil for none.
// piko sends a bearer token, or none, to an OpenAI-compatible address:
// whatever else the endpoint needs is named in Why, never a secret, and
// nothing is handed. activate is the hosts of the person's ACTIVATE
// platform: an endpoint there is ACTIVATE itself.
func FromCred(c *modelkeys.Cred, activate ...string) *StudioEndpoint {
	if c == nil || hostOf(c.Base()) == "" {
		return nil
	}
	e := &StudioEndpoint{URL: c.Base(), Token: c.Key}
	o := c.Endpoint
	if o != nil {
		e.Models = o.Models
	}
	p, _ := url.Parse(c.Base())
	switch auth := o.AuthOr(); {
	case p.User != nil:
		e.Why = "its address (" + withoutUser(c.Base()) + ") has a name and password in it, which piko's command would show every account on this computer: give the key in its own field instead"
	case onHosts(p, activate):
		e.Why = "it is ACTIVATE itself: sign piko in to ACTIVATE instead"
	case o != nil && o.Protocol == "anthropic":
		e.Why = "it speaks Anthropic's Messages API, and piko speaks the OpenAI one"
	case auth == "api-key" || auth == "x-api-key":
		e.Why = "its key goes in an " + auth + " header, and piko sends it as a bearer token"
	case o != nil && len(o.Headers) > 0:
		names := make([]string, 0, len(o.Headers))
		for _, h := range o.Headers {
			names = append(names, h.Name)
		}
		e.Why = "it needs headers piko cannot send (" + strings.Join(names, ", ") + ")"
	case o != nil && o.Query != "":
		// Its names alone: a gateway may take a key in a value.
		q, _ := url.ParseQuery(strings.TrimPrefix(o.Query, "?"))
		names := make([]string, 0, len(q))
		for k := range q {
			names = append(names, k)
		}
		slices.Sort(names)
		e.Why = "its address takes a query piko cannot add (" + strings.Join(names, ", ") + ")"
	case auth == "none":
		e.Token = ""
	}
	return e
}

// withoutUser is u without a name and password.
func withoutUser(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.User == nil {
		return u
	}
	p.User = nil
	return p.String()
}

// onHosts is whether the endpoint at u is on one of hosts: the same host
// name and the same port, the scheme's own where none is given. A host
// given without a scheme is an https one, as the platform's are.
func onHosts(u *url.URL, hosts []string) bool {
	host, port := hostPort(u)
	if host == "" {
		return false
	}
	for _, h := range hosts {
		if h = strings.TrimSpace(h); h == "" {
			continue
		}
		if !strings.Contains(h, "://") {
			h = "https://" + h
		}
		p, err := url.Parse(h)
		if err != nil {
			continue
		}
		if ph, pp := hostPort(p); ph == host && pp == port {
			return true
		}
	}
	return false
}

// hostPort is u's host name, in lower case, and its port: the one given,
// else 443 for https and 80 for http.
func hostPort(u *url.URL) (string, string) {
	host, port := strings.TrimSuffix(strings.ToLower(u.Hostname()), "."), u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return host, port
}

// EndpointModel is one model of an entry of piko's list, as a picker
// shows it: under its endpoint's host.
type EndpointModel struct {
	// ID is the model as piko names it: inference-server/<name>/<model>.
	ID       string `json:"id"`
	Model    string `json:"model"`
	Endpoint string `json:"endpoint"`
	Host     string `json:"host"`
	// Ours: the entry is one the Studio made, so the Studio gives its key
	// again (Refused, NoKey).
	Ours bool `json:"ours,omitempty"`
	// OlderKey: ours, and piko holds an older key than the one saved in
	// Settings, Accounts (Module.OlderKey), so a refused key is mended by
	// giving it again.
	OlderKey bool `json:"olderKey,omitempty"`
}

// ListLimit is how long the picker's list waits for piko: its list asks
// every endpoint without fixed models for them.
var ListLimit = 10 * time.Second

// EndpointError is an endpoint of piko's list that did not list its models.
type EndpointError struct {
	Endpoint string `json:"endpoint"`
	Host     string `json:"host"`
	Error    string `json:"error"`
	// OlderKey: the Studio's own entry, holding an older key than the one
	// saved in Settings, Accounts (Module.OlderKey), as EndpointModel's.
	OlderKey bool `json:"olderKey,omitempty"`
}

// Models is every model of piko's list, as `pw piko inference-servers
// list` gives them: an entry's fixed models, or the ones its endpoint
// lists, which piko asks it for each time. An endpoint that did not answer
// is in failed, with what piko said, and hides no other's models; where
// piko takes longer than ListLimit, the fixed models are given and every
// other endpoint is said not to have answered.
func (m *Module) Models(ctx context.Context) (models []EndpointModel, failed []EndpointError, err error) {
	list, err := m.Endpoints()
	if err != nil || len(list) == 0 {
		return nil, nil, err
	}
	hosts, ours := map[string]string{}, map[string]bool{}
	for _, e := range list {
		hosts[e.Name], ours[e.Name] = e.Host, e.Ours
	}
	out, errs, err := m.runPikoAll(ctx, ListLimit, "", "list")
	// fixedOnly is the list's fixed models, and each other endpoint said in
	// its own entry with why.
	fixedOnly := func(why func(e Endpoint) string) ([]EndpointModel, []EndpointError, error) {
		for _, e := range list {
			if w := why(e); w != "" || len(e.Models) == 0 {
				if w == "" {
					w = e.Host + "'s models were not read."
				}
				failed = append(failed, EndpointError{Endpoint: e.Name, Host: e.Host, Error: w})
				if len(e.Models) == 0 {
					continue
				}
			}
			for _, md := range e.Models {
				models = append(models, EndpointModel{ID: "inference-server/" + e.Name + "/" + md, Model: md, Endpoint: e.Name, Host: e.Host, Ours: e.Ours})
			}
		}
		return models, failed, nil
	}
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return fixedOnly(func(e Endpoint) string {
			if len(e.Models) > 0 {
				return ""
			}
			return e.Host + " did not list its models within " + ListLimit.String() + "."
		})
	}
	if err != nil {
		// piko's list stops whole at an endpoint it cannot use (one whose
		// key is gone from the Keychain, say): that one is said, and the
		// rest give their fixed models.
		said, at := listErrors(errs+"\n"+out, list)
		if len(said) == 0 {
			return nil, nil, err
		}
		return fixedOnly(func(e Endpoint) string {
			if w := said[e.Name]; w != "" {
				return w
			}
			if len(e.Models) > 0 {
				return ""
			}
			return "Not read, because piko stopped at " + at + "."
		})
	}
	for _, line := range strings.Split(out, "\n") {
		id := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(id, "inference-server/")
		if !ok {
			continue
		}
		name, model, ok := strings.Cut(rest, "/")
		if !ok || model == "" || hosts[name] == "" {
			continue
		}
		models = append(models, EndpointModel{ID: id, Model: model, Endpoint: name, Host: hosts[name], Ours: ours[name]})
	}
	said, _ := listErrors(errs, list)
	for _, e := range list {
		if w := said[e.Name]; w != "" {
			failed = append(failed, EndpointError{Endpoint: e.Name, Host: e.Host, Error: w})
		}
	}
	return models, failed, nil
}

// listErrors is what piko's list said of each endpoint it could not use
// ("<name>: <why>" on its standard error), in words for the person, and the
// first of them by name. A key piko cannot read now says how to put it
// right: given again in Settings where the Studio gave it, piko's own
// command for an entry the person added in a terminal.
func listErrors(errs string, list []Endpoint) (said map[string]string, at string) {
	said = map[string]string{}
	hosts, ours := map[string]string{}, map[string]bool{}
	for _, e := range list {
		hosts[e.Name], ours[e.Name] = e.Host, e.Ours
	}
	for _, line := range strings.Split(errs, "\n") {
		line = strings.TrimSpace(line)
		if j := strings.Index(line, "] "); j >= 0 && strings.HasPrefix(line, "20") {
			line = line[j+2:]
		}
		name, why, ok := strings.Cut(line, ": ")
		if !ok || hosts[name] == "" || said[name] != "" {
			continue
		}
		if at == "" {
			at = name
		}
		said[name] = hosts[name] + " did not list its models: " + why
		if KeyUnread(why) {
			said[name] = NoKey(name, ours[name])
		}
	}
	return said, at
}

// KeyUnread says whether piko's error is that it could not read an
// endpoint's key (its Keychain item or its key file removed by hand), as
// pw v8.3.0 says it: the list's "credential is unavailable", a turn's
// "could not read the inference server token from the OS credential store"
// (macOS) or "… credential file" (Linux).
func KeyUnread(text string) bool {
	low := strings.ToLower(text)
	return strings.Contains(low, "inference server credential is unavailable") || strings.Contains(low, "could not read the inference server token") ||
		strings.Contains(low, "could not read the inference server credential")
}

// KeyRefused is whether text is piko's error for an endpoint that refused
// the key piko sent it ("Inference server <name> rejected its credential").
func KeyRefused(text string) bool {
	return strings.Contains(strings.ToLower(text), "rejected its credential")
}

// Refused is what a chat says where the endpoint refused the key of an
// entry the Studio handed piko, with the way out that works here: piko's
// own advice (its inference-servers auth command) is for an entry the
// person made. The Studio gives piko the key saved in Settings, Accounts
// whenever it changes (Follow), so the refused key is that one, and the
// notice beside the line says the same.
const Refused = "The endpoint refused the key. Put the right key in Settings, Accounts."

// RefusedOlder is what a chat says where the endpoint refused the key of
// the entry the Studio handed piko and piko holds an older key than the one
// saved in Settings, Accounts (OlderKey: a change not followed yet, or one
// that failed): giving it again mends it, by the notice's button.
const RefusedOlder = "The endpoint refused the key piko has, an older one than the key saved in Settings, Accounts. Press Give it the key again in the notice on this chat."

// NoKey says that piko cannot read the key of entry name now (its Keychain
// item removed by hand, say), and the way out: ours is an entry the Studio
// handed over, whose key the notice on the chat gives again.
func NoKey(name string, ours bool) string {
	if ours {
		return "piko has no key for " + name + " on this computer now. Press Give it the key again in the notice on this chat."
	}
	return "piko has no key for " + name + " on this computer now. Run pw piko inference-servers auth " + name
}

// ListRefused is whether piko's list said of an endpoint that it refused
// the key piko sent: "model discovery failed (HTTP 401)" (or 403), as pw
// v8.3.0 and v8.5.0 say it (TestRealPikoListSaysAKeyRefused).
func ListRefused(e EndpointError) bool {
	return strings.Contains(e.Error, "(HTTP 401)") || strings.Contains(e.Error, "(HTTP 403)")
}

// RefusedAtInstall is what an install says where the endpoint refused the
// key it gave piko: nothing answers until the key is put right, in
// Settings, Accounts, where the banner over the chat sends the person too.
// piko is installed and has the endpoint by then, and the Studio gives
// piko the key saved there (Follow): nothing is left to press here.
func RefusedAtInstall(host string) string {
	return host + " refused the key. Put the right key in Settings, Accounts: piko is given it as you save it."
}

// Changes counts the changes to piko's list the Studio made (an entry given,
// its key or address followed, one removed), so a page that shows what the
// list gives reads it again when the count moves (GET /api/piko/changes).
func (m *Module) Changes() int64 { return m.changes.Load() }

// changed counts a change to piko's list, and forgets the models kept for
// the Studio's entry, which may answer otherwise now (a key put right).
func (m *Module) changed() {
	m.handedMu.Lock()
	m.handed = handedSeen{}
	m.handedMu.Unlock()
	m.changes.Add(1)
}

// KeyStillRefused is what Give it the key again says where the endpoint
// refuses the key saved in the Studio: piko has that key, and it is the key
// that is wrong.
func KeyStillRefused(host string) string {
	return host + " refuses the key saved in the Studio, so giving it to piko again does not help. Put the right key in Settings, Accounts."
}

// keyCheckSaid is what the check says of an entry piko's list gave none of
// its models for.
func keyCheckSaid(e EndpointError) string {
	if ListRefused(e) {
		return KeyStillRefused(e.Host)
	}
	return strings.TrimSuffix(e.Error, ".") + ". Check the endpoint in Settings, Accounts."
}

// CheckEntry asks piko's list for entry name's models, as a chat on it
// needs them: "" where piko gives one, or where the entry has fixed models
// (piko does not ask its endpoint then); else what to say, and whether the
// endpoint refused the key.
func (m *Module) CheckEntry(ctx context.Context, name string) (string, bool) {
	list, err := m.Endpoints()
	if err != nil {
		return err.Error(), false
	}
	host := ""
	for _, e := range list {
		if e.Name == name {
			if len(e.Models) > 0 {
				return "", false
			}
			host = e.Host
		}
	}
	if host == "" {
		return "piko's list has no endpoint " + name + ".", false
	}
	ctx, cancel := context.WithTimeout(ctx, ListLimit+5*time.Second)
	defer cancel()
	models, failed, err := m.Models(ctx)
	if err != nil {
		return err.Error(), false
	}
	for _, md := range models {
		if md.Endpoint == name {
			return "", false
		}
	}
	for _, f := range failed {
		if f.Endpoint == name {
			return keyCheckSaid(f), ListRefused(f)
		}
	}
	return host + " lists no model. Check the endpoint in Settings, Accounts.", false
}

// listNow is piko's list, empty where it cannot be read.
func (m *Module) listNow() []Endpoint {
	list, _ := m.Endpoints()
	return list
}
