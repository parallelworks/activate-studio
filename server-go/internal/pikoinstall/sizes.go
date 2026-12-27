package pikoinstall

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"
)

// Size is a model's context size (its window, in tokens) in an entry of
// piko's list, and who set it.
type Size struct {
	Tokens int64 `json:"tokens"`
	// By is who set it: "you" in Settings, piko; "endpoint" where the
	// endpoint's own list of models gave it; "file" where it is in piko's
	// list and the Studio did not put it there (the person did, in
	// inference-servers.json, as for an entry made in a terminal).
	By string `json:"by"`
}

const (
	byYou      = "you"
	byEndpoint = "endpoint"
	byFile     = "file"
)

// DefaultWindow is the size piko takes for a model whose size it is not
// given (its defaultContextWindow): a chat on it is compacted at four
// fifths of it.
const DefaultWindow = 128_000

// MaxWindow is the largest size taken from a person or an endpoint: more
// than any model has, short of a number that is plainly a mistake.
const MaxWindow = 100_000_000

// ListLock is how long a change of piko's list waits for piko's own lock
// on it, held by a piko command that is changing it now.
var ListLock = 10 * time.Second

// sizesOf reads the context sizes of an entry's modelOverrides in piko's
// list, by model.
func sizesOf(overrides map[string]struct {
	ContextWindow *int64 `json:"contextWindow"`
}) map[string]int64 {
	out := map[string]int64{}
	for id, o := range overrides {
		if o.ContextWindow != nil && *o.ContextWindow > 0 {
			out[id] = *o.ContextWindow
		}
	}
	return out
}

// whose is each size in an entry's list (inFile), with who set it: the
// Studio's where the receipt's row holds the same number, else the
// person's, set in the file.
func whose(inFile map[string]int64, kept map[string]Size, ours bool) map[string]Size {
	if len(inFile) == 0 {
		return nil
	}
	out := make(map[string]Size, len(inFile))
	for id, n := range inFile {
		s := Size{Tokens: n, By: byFile}
		if k, ok := kept[id]; ours && ok && k.Tokens == n {
			s.By = k.By
		}
		out[id] = s
	}
	return out
}

// errNotOurs is a change of sizes asked of an entry the Studio did not
// make: the person sets those in piko's file.
var errNotOurs = errors.New("the Studio did not make this entry, so it changes nothing in it: set a model's size in piko's file, inference-servers.json, under modelOverrides")

// SetSize sets model's context size in the Studio's entry name, as the
// person asked in Settings, piko: tokens 0 takes theirs away, and the
// endpoint's, if it gives one, is used again.
func (m *Module) SetSize(ctx context.Context, name, model string, tokens int64) error {
	if !validModel(model) {
		return errors.New("no model named")
	}
	if tokens < 0 || tokens > MaxWindow {
		return fmt.Errorf("a context size is a number of tokens from 1 to %d", MaxWindow)
	}
	listMu.Lock()
	defer listMu.Unlock()
	e, ok := m.entry(name)
	if !ok || !e.Ours {
		return errNotOurs
	}
	before := maps.Clone(m.readHanded()[name].Sizes)
	if err := m.editRow(name, func(h *handed) {
		if tokens == 0 {
			delete(h.Sizes, model)
			return
		}
		if h.Sizes == nil {
			h.Sizes = map[string]Size{}
		}
		h.Sizes[model] = Size{Tokens: tokens, By: byYou}
	}); err != nil {
		return err
	}
	if tokens > 0 {
		return m.writeOrPutBack(name, before, map[string]int64{model: tokens}, nil)
	}
	// Taken away: the endpoint's number, where it gave one, else none.
	var reported map[string]int64
	if all := m.readHanded(); all[name].Studio {
		reported, _ = m.reported(ctx, e)
	}
	if n := reported[model]; n > 0 {
		m.editRow(name, func(h *handed) {
			if h.Sizes == nil {
				h.Sizes = map[string]Size{}
			}
			h.Sizes[model] = Size{Tokens: n, By: byEndpoint}
		})
		return m.writeOrPutBack(name, before, map[string]int64{model: n}, nil)
	}
	return m.writeOrPutBack(name, before, nil, []string{model})
}

// writeOrPutBack is writeSizes, after the receipt's row of name was given
// the sizes written: where piko's list could not be written (its lock held
// too long, a full disk), the row is put back as it was (before), so the
// list's sizes, which the Studio wrote, are not taken for the person's.
func (m *Module) writeOrPutBack(name string, before map[string]Size, set map[string]int64, unset []string) error {
	err := m.writeSizes(name, set, unset)
	if err != nil {
		if perr := m.editRow(name, func(h *handed) { h.Sizes = before }); perr != nil {
			m.log("piko: the receipt's sizes could not be put back", "error", perr)
		}
	}
	return err
}

func validModel(id string) bool {
	return id != "" && len(id) <= 1024 && !bytes.ContainsAny([]byte(id), "\x00\r\n")
}

// entry is entry name of piko's list.
func (m *Module) entry(name string) (Endpoint, bool) {
	list, _ := m.Endpoints()
	for _, e := range list {
		if e.Name == name {
			return e, true
		}
	}
	return Endpoint{}, false
}

// reported is the context size the endpoint of the Studio's entry gives
// each of its models in its own list (EndpointWindows), only where the
// Studio's endpoint is still at the entry's address: ok is false where it
// could not be read.
func (m *Module) reported(ctx context.Context, e Endpoint) (map[string]int64, bool) {
	if m.EndpointWindows == nil || m.StudioEndpoint == nil {
		return nil, false
	}
	now := m.StudioEndpoint()
	if now == nil || now.URL != e.raw {
		return nil, false
	}
	w, err := m.EndpointWindows(ctx)
	if err != nil {
		return nil, false
	}
	out := map[string]int64{}
	for id, n := range w {
		if n > 0 && n <= MaxWindow && validModel(id) {
			out[id] = n
		}
	}
	return out, true
}

// SyncSizes gives the Studio's entry the context sizes it should have: the
// person's (set in Settings, piko), else the one the endpoint gives the
// model now, else none (piko's DefaultWindow). A size in piko's list that
// the Studio did not put there is the person's, set in the file: it is
// kept and never written over. Where the endpoint's list cannot be read
// now, the sizes it gave before are kept. It runs after each add of the
// entry (a remake, a new address), as the Studio reads its endpoint's list
// of models anew (the chat module), and as the entry's models are read
// again (learnHanded), so an entry handed over before the Studio did this
// gets its sizes too.
func (m *Module) SyncSizes(ctx context.Context) error {
	listMu.Lock()
	defer listMu.Unlock()
	return m.syncSizes(ctx)
}

func (m *Module) syncSizes(ctx context.Context) error {
	e, h, ok := m.handedNow()
	if !ok {
		return nil
	}
	reported, read := m.reported(ctx, e)
	inFile := m.fileSizes(e.Name)
	kept := map[string]Size{}
	for id, s := range h.Sizes {
		kept[id] = s
	}
	set, unset := map[string]int64{}, []string(nil)
	ids := map[string]bool{}
	for id := range kept {
		ids[id] = true
	}
	for id := range reported {
		ids[id] = true
	}
	for id := range ids {
		k, isKept := kept[id]
		have, inList := inFile[id]
		if inList && (!isKept || k.Tokens != have) {
			// The person's, set in the file: theirs from here on.
			delete(kept, id)
			continue
		}
		want := int64(0)
		switch {
		case isKept && k.By == byYou:
			want = k.Tokens
		case read && reported[id] > 0:
			want = reported[id]
			kept[id] = Size{Tokens: want, By: byEndpoint}
		case read:
			// The endpoint gives no size for it now.
			delete(kept, id)
		case isKept:
			want = k.Tokens
		}
		switch {
		case want > 0 && have != want:
			set[id] = want
		case want == 0 && inList:
			unset = append(unset, id)
		}
	}
	if !sameSizes(kept, h.Sizes) {
		if err := m.editRow(e.Name, func(r *handed) { r.Sizes = kept }); err != nil {
			return err
		}
	}
	if len(set) == 0 && len(unset) == 0 {
		return nil
	}
	return m.writeOrPutBack(e.Name, h.Sizes, set, unset)
}

// SyncSizesLater is SyncSizes in the background: as the Studio's list of
// its endpoint's models is read anew, and as the entry's models are read
// again.
func (m *Module) SyncSizesLater() {
	m.background("piko: the context sizes of the Studio's entry", func(ctx context.Context) {
		if err := m.SyncSizes(ctx); err != nil {
			m.log("piko: the context sizes of its entry could not be given", "error", err)
		}
	})
}

func sameSizes(a, b map[string]Size) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// fileSizes is the context sizes entry name has in piko's list.
func (m *Module) fileSizes(name string) map[string]int64 {
	b, err := os.ReadFile(m.ListFile())
	if err != nil {
		return nil
	}
	var raw map[string]struct {
		ModelOverrides map[string]struct {
			ContextWindow *int64 `json:"contextWindow"`
		} `json:"modelOverrides"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return nil
	}
	return sizesOf(raw[name].ModelOverrides)
}

// writeSizes sets, in piko's list, modelOverrides.<model>.contextWindow
// of entry name for each model of set, and takes it away for each of
// unset. piko has no command for it (its add takes no size): this is the
// one thing the Studio writes in piko's list itself, and only in an entry
// it made. It holds piko's own lock on the list (the lock file piko's
// commands take, the same kind of lock), reads the list again under it,
// changes only that entry's modelOverrides, every other byte of every
// other entry as it was, and writes it whole in one move (a file beside
// it, renamed over it), readable by the person alone, as piko does.
func (m *Module) writeSizes(name string, set map[string]int64, unset []string) error {
	if len(set) == 0 && len(unset) == 0 {
		return nil
	}
	f := m.ListFile()
	unlock, err := lockList(f+".lock", ListLock)
	if err != nil {
		return fmt.Errorf("piko's list is being changed by piko: %w", err)
	}
	defer unlock()
	b, err := os.ReadFile(f)
	if err != nil {
		return err
	}
	var list map[string]json.RawMessage
	if err := json.Unmarshal(b, &list); err != nil {
		return fmt.Errorf("%s could not be read: %v", f, err)
	}
	raw, ok := list[name]
	if !ok {
		return fmt.Errorf("piko's list has no entry %s now", name)
	}
	var entry map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entry); err != nil {
		return fmt.Errorf("piko's entry %s could not be read: %v", name, err)
	}
	// Still the Studio's: made by it, at the address it made it at.
	var u string
	_ = json.Unmarshal(entry["url"], &u)
	if h, mine := m.readHanded()[name]; !mine || h.URL != u {
		return errNotOurs
	}
	overrides := map[string]map[string]json.RawMessage{}
	if o, ok := entry["modelOverrides"]; ok {
		if err := json.Unmarshal(o, &overrides); err != nil {
			return fmt.Errorf("piko's entry %s has modelOverrides the Studio cannot read: %v", name, err)
		}
	}
	for id, n := range set {
		if n <= 0 || n > MaxWindow || !validModel(id) {
			return fmt.Errorf("%d is not a context size", n)
		}
		o := overrides[id]
		if o == nil {
			o = map[string]json.RawMessage{}
		}
		o["contextWindow"] = json.RawMessage(fmt.Sprint(n))
		overrides[id] = o
	}
	for _, id := range unset {
		if o := overrides[id]; o != nil {
			delete(o, "contextWindow")
			if len(o) == 0 {
				delete(overrides, id)
			}
		}
	}
	if len(overrides) == 0 {
		delete(entry, "modelOverrides")
	} else {
		ob, _ := json.Marshal(overrides)
		entry["modelOverrides"] = ob
	}
	eb, _ := json.Marshal(entry)
	list[name] = eb
	out, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	if err := writeListAtomic(f, append(out, '\n')); err != nil {
		return err
	}
	m.changed()
	return nil
}

// writeListAtomic writes piko's list in one move, 0600 as piko writes it,
// in its own folder: never the folder's mode changed, as piko made it.
func writeListAtomic(f string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(f), ".inference-servers-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}
