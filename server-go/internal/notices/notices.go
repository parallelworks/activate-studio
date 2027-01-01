// Package notices is what needs the person across the Studio: the chats
// that wait on them or have a reply they have not seen, the Code page's
// sessions and the standing agents that wait on them, delegated work that
// ended, transfers that failed, library indexes that could not be built,
// folders shared with them and files the Studio keeps that it could not
// read. The menu's marks, the chat list's marks and the Notices page all
// read one answer, GET /api/notices, which also carries the Code page's
// listing, so none of them can disagree.
//
// Each person sees their own. What they have seen and dismissed is kept
// per person under INDEX_BASE/notices.
package notices

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/chat"
	"github.com/parallelworks/activate-studio/server-go/internal/delegation"
	"github.com/parallelworks/activate-studio/server-go/internal/fleet"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/transfers"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// Item is one notice.
type Item struct {
	// ID names what happened: an approval, a reply, an ended session. One
	// dismissed comes back only when something else happens there.
	ID string `json:"id"`
	// Kind is where it is from: chat, code, fleet, delegated, transfer,
	// library, share or unread (a file the Studio could not read).
	Kind string `json:"kind"`
	// What is waiting (it goes on when they answer), reply, note, finished,
	// failed or shared.
	What  string `json:"what"`
	Title string `json:"title"`
	Text  string `json:"text"`
	At    string `json:"at"`
	Href  string `json:"href"`
	// Conversation and Session are the chat and the pw code session it is
	// about, where it is about one.
	Conversation string `json:"conversation,omitempty"`
	Session      string `json:"session,omitempty"`
	// Share is the folder someone shared with them, to add as a library.
	Share *Share `json:"share,omitempty"`
	// Nav is the menu entries that count it.
	Nav []string `json:"nav"`
}

// Share is a folder someone shared with the person, or with a group they
// are in: its ID, the account it is from, the folder and its path, the
// system it is on with its name, the group, and read or write.
type Share struct {
	ID     string `json:"id"`
	From   string `json:"from"`
	Label  string `json:"label"`
	Folder string `json:"folder"`
	Site   string `json:"site"`
	System string `json:"system"`
	Group  string `json:"group,omitempty"`
	Access string `json:"access"`
}

// Chat is the state of one of the person's chats, for its row in the list.
type Chat struct {
	Session string `json:"session,omitempty"`
	// Machine and MachineName are that session's machine as the chat knows
	// it, for one whose session is not listed now.
	Machine     string `json:"machine,omitempty"`
	MachineName string `json:"machineName,omitempty"`
	// Local: the session is on this computer.
	Local bool `json:"local,omitempty"`
	// Row is its session as pw code lists it, where the listing beside it
	// does not have it (a session no platform lists).
	Row     *jsonv.Object `json:"row,omitempty"`
	Working bool          `json:"working,omitempty"`
	Waiting bool          `json:"waiting,omitempty"`
	// Unread is reply or note, for one they have not seen.
	Unread string `json:"unread,omitempty"`
	// Title is the chat's, for the menu's mark of one that is working or
	// has something new.
	Title string `json:"title,omitempty"`
}

// Working is a standing agent in a wake-up, for the Agents entry's mark.
type Working struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Answer is GET /api/notices. Listed is whether the Code page's sessions
// could be read; Machines and Sessions are then that listing.
type Answer struct {
	Items    []Item          `json:"items"`
	Chats    map[string]Chat `json:"chats"`
	Listed   bool            `json:"listed"`
	Machines []any           `json:"machines"`
	Sessions []any           `json:"sessions"`
	// Transfers is the Transfers entry's summary, which the page would
	// otherwise ask for as well; absent where it cannot be read.
	Transfers *transfers.Summary `json:"transfers,omitempty"`
	// Looking: whether a folder is shared with them is being asked now, for
	// a page that reads again soon.
	Looking bool `json:"looking,omitempty"`
	// Agents is the person's standing agents in a wake-up now.
	Agents []Working `json:"agents,omitempty"`
}

// Sources is where the notices come from, each for the person a request
// is from.
type Sources struct {
	Listing func(r *http.Request) (machines, sessions []any, err error)
	Chats   func(r *http.Request) []chat.ChatState
	Local   func(r *http.Request, ids map[string]bool) map[string]*jsonv.Object
	Fleet   func(r *http.Request) []fleet.Agent
	// Delegated is the person's delegated work, none for one without
	// ACTIVATE: it opens on the Code page, which shows with it.
	Delegated func(r *http.Request) []delegation.Record
	Transfers func(r *http.Request) []transfers.Transfer
	// Summary is the Transfers entry's, or nil.
	Summary func(r *http.Request) *transfers.Summary
	// TransferSeen marks a failed transfer seen, as its details do.
	TransferSeen func(r *http.Request, id string)
	Libraries    func(r *http.Request) []Library
	// Shares is what is shared with them that they have not added, or nil.
	Shares func(r *http.Request) (list []userlibs.SharedNew, looking bool)
	// Unread is the files the Studio keeps that it could not read
	// (unread.HeldFiles) and the copies it kept of them (unread.Copies),
	// whether the person administers the Studio, and the hash of their
	// folder (unread.Held.For); or nil.
	Unread func(r *http.Request) (list []unread.Held, admin bool, mine string)
}

// Library is a library whose index could not be built or updated.
type Library struct {
	ID, Label, Error string
	Built            bool
	// Connected: an index that was there already, which the Studio checks
	// and never updates.
	Connected bool
}

// build is the answer for the person r is from, whose record is st. It
// notes in st when an item with no time of its own was first seen.
func build(r *http.Request, src Sources, st *record, now time.Time) Answer {
	a := Answer{Chats: map[string]Chat{}, Machines: []any{}, Sessions: []any{}, Transfers: src.Summary(r)}
	listed := map[string]*jsonv.Object{}
	if ms, ss, err := src.Listing(r); err == nil {
		a.Listed, a.Machines, a.Sessions = true, ms, ss
		for _, s := range ss {
			if o := jsonv.Obj(s); o != nil {
				listed[str(o, "id")] = o
			}
		}
	}
	items := []Item{}
	// covered is the sessions an item is already about.
	covered := map[string]bool{}
	// code is the Code entry too, for a session its page lists.
	code := func(session string, nav ...string) []string {
		if o := listed[session]; o != nil && Waits(o) {
			nav = append(nav, "code")
		}
		return nav
	}

	chats := src.Chats(r)
	st.keepLooked(chats)
	unlisted := map[string]bool{}
	for _, c := range chats {
		if c.Session != "" && c.Local && listed[c.Session] == nil {
			unlisted[c.Session] = true
		}
	}
	local := src.Local(r, unlisted)
	for _, c := range chats {
		state := Chat{Session: c.Session, Machine: c.Machine, MachineName: c.MachineName, Local: c.Local, Working: c.Working}
		row := listed[c.Session]
		if row == nil && c.Session != "" {
			row = local[c.Session]
			state.Row = row
		}
		asks := []string{}
		text, at := "", ""
		for _, x := range c.Asks {
			asks = append(asks, x.ID)
			if text == "" {
				text, at = askText(x.Approval, x.Tool), x.At
			}
		}
		if row != nil {
			if len(asks) > 0 && !Waits(row) {
				// The turn followed here asked a moment ago, and the listing
				// is from before it.
				row.Set("status", "awaiting_approval")
			}
			for _, x := range approvals(row) {
				if id := str(x, "id"); !contains(asks, id) {
					asks = append(asks, id)
				}
				if text == "" {
					text, at = askText(x, ""), str(x, "createdAt")
				}
			}
			state.Working = state.Working || str(row, "status") == "running"
		}
		state.Waiting = len(asks) > 0 || (row != nil && Waits(row))
		if state.Waiting {
			state.Working = false
			if text == "" {
				text = askText(nil, "")
			}
			sort.Strings(asks)
			covered[c.Session] = true
			items = append(items, Item{ID: "chat:" + c.ID + ":" + strings.Join(asks, ","), Kind: "chat", What: "waiting", Title: titled(c.Title),
				Text: text, At: first(at, updated(row), c.UpdatedAt), Href: "#chat=" + c.ID, Conversation: c.ID, Session: c.Session, Nav: code(c.Session, "chat")})
		}
		if !state.Working && st.unread(c) {
			state.Unread = "reply"
			words := "New reply"
			if c.Reply.Note {
				state.Unread, words = "note", "New note"
			}
			if !state.Waiting {
				items = append(items, Item{ID: "reply:" + c.ID + ":" + c.Reply.ID, Kind: "chat", What: state.Unread, Title: titled(c.Title),
					Text: words, At: c.Reply.At, Href: "#chat=" + c.ID, Conversation: c.ID, Session: c.Session, Nav: []string{"chat"}})
			}
		}
		if state != (Chat{}) {
			if state.Working || state.Unread != "" {
				state.Title = titled(c.Title)
			}
			a.Chats[c.ID] = state
		}
	}

	for _, g := range src.Fleet(r) {
		if g.State == "working" {
			a.Agents = append(a.Agents, Working{ID: g.ID, Name: first(g.Name, "Agent")})
		}
		if g.State != "input-required" {
			continue
		}
		if g.Session != "" {
			if covered[g.Session] {
				continue
			}
			covered[g.Session] = true
		}
		text := first(g.Note, "Asks for a decision")
		items = append(items, Item{ID: "fleet:" + g.ID + ":" + sum(g.Session+"\n"+text), Kind: "fleet", What: "waiting", Title: first(g.Name, "Agent"),
			Text: text, Href: "#view=agents:fleet?agent=" + esc(g.ID), Session: g.Session, Nav: code(g.Session, "agents")})
	}

	for _, d := range src.Delegated(r) {
		it := Item{Kind: "delegated", Title: first(line(d.Objective), "Delegated work"), Session: d.Session, Href: "#view=code?session=" + esc(d.Session), At: d.Finished}
		switch d.State {
		case "waiting":
			if covered[d.Session] {
				continue
			}
			covered[d.Session] = true
			it.What, it.Text = "waiting", askText(firstApproval(listed[d.Session]), "")
			it.Nav = code(d.Session)
			it.ID = "delegated:" + d.Session + ":waiting:" + approvalIDs(listed[d.Session])
		case "finished", "stopped":
			if !after(d.Finished, st.Baseline) {
				continue
			}
			it.What, it.Text = "finished", "Delegated work finished"
			if d.State == "stopped" {
				it.What, it.Text = "failed", "Delegated work stopped: "+first(line(d.Error), "an error")
			}
			it.ID = "delegated:" + d.Session + ":" + d.State + ":" + d.Finished
		default:
			continue
		}
		items = append(items, it)
	}

	names := map[string]string{}
	for _, m := range a.Machines {
		if o := jsonv.Obj(m); o != nil {
			names[str(o, "id")] = str(o, "name")
		}
	}
	for _, s := range a.Sessions {
		o := jsonv.Obj(s)
		if o == nil || !Waits(o) || covered[str(o, "id")] {
			continue
		}
		id := str(o, "id")
		text := askText(firstApproval(o), "")
		if n := names[str(o, "machineId")]; n != "" {
			text += " · " + n
		}
		items = append(items, Item{ID: "code:" + id + ":" + approvalIDs(o), Kind: "code", What: "waiting",
			Title: first(str(o, "name"), str(o, "autoName"), line(str(o, "preview")), "piko session"), Text: text,
			At: first(str(firstApproval(o), "createdAt"), str(o, "updatedAt")), Href: chat.CodePageLink(str(o, "machineId"), id), Session: id, Nav: []string{"code"}})
	}

	for _, t := range src.Transfers(r) {
		items = append(items, Item{ID: "transfer:" + t.ID, Kind: "transfer", What: "failed",
			Title: first(t.Label, t.Source.Label+" to "+t.Destination.Label), Text: "Transfer failed: " + first(line(t.Error), "no reason was given"),
			At: t.EndedAt, Href: "#view=transfers?transfer=" + esc(t.ID), Nav: []string{"transfers"}})
	}
	for _, l := range src.Libraries(r) {
		did := "could not be built"
		if l.Connected {
			did = "could not be checked"
		} else if l.Built {
			did = "could not be updated"
		}
		items = append(items, Item{ID: "library:" + l.ID + ":" + sum(l.Error), Kind: "library", What: "failed", Title: first(l.Label, l.ID),
			Text: "The index " + did + ": " + line(l.Error), Href: "#view=settings:libraries"})
	}
	if src.Shares != nil {
		var list []userlibs.SharedNew
		list, a.Looking = src.Shares(r)
		for _, s := range list {
			items = append(items, shared(s))
		}
	}

	held := map[string]bool{}
	if src.Unread != nil {
		list, admin, mine := src.Unread(r)
		for _, it := range heldItems(list, admin, mine) {
			held[it.ID] = true
			items = append(items, it)
		}
	}
	// A file put right and gone bad again is told again.
	st.keepUnread(held)

	kept := map[string]bool{}
	a.Items = []Item{}
	for _, it := range items {
		if it.At == "" {
			it.At = st.first(it.ID, now)
			kept[it.ID] = true
		}
		if _, gone := st.Dismissed[it.ID]; gone {
			continue
		}
		if it.Nav == nil {
			it.Nav = []string{}
		}
		a.Items = append(a.Items, it)
	}
	st.keepFirst(kept)
	rank := func(it Item) int {
		if it.What == "waiting" {
			return 0
		}
		return 1
	}
	sort.SliceStable(a.Items, func(i, j int) bool {
		x, y := a.Items[i], a.Items[j]
		if rank(x) != rank(y) {
			return rank(x) < rank(y)
		}
		return parse(x.At).After(parse(y.At))
	})
	return a
}

// shared is the notice of a folder shared with a person. One given more
// access is another.
func shared(s userlibs.SharedNew) Item {
	label, with, can := first(line(s.Label), "a folder"), "you", "Read"
	if s.Group != "" {
		with = "your group " + s.Group
	}
	if s.Access == "write" {
		can = "Read and write"
	}
	return Item{ID: "share:" + s.ID + ":" + s.Access, Kind: "share", What: "shared", Title: s.From + " shared " + label + " with " + with,
		Text: can + " · " + s.Folder + " · " + s.System, At: s.At, Href: "#view=notices",
		Share: &Share{ID: s.ID, From: s.From, Label: label, Folder: s.Folder, Site: s.Site, System: s.System, Group: s.Group, Access: s.Access}}
}

// heldItems are the notices of the files the Studio could not read. An
// administrator gets one for each, with the file, why and what to do,
// named by where the file is now and why (two files set aside are two);
// it opens where the store gives (Settings, for its file), else nowhere.
// The others get one for each sentence there is for them, without the
// path, named by the sentence alone, so that a file moved aside does not
// bring it back; none for a file only administrators are told of, and a
// person's own list is told to that person alone (mine, their folder's
// hash).
func heldItems(list []unread.Held, admin bool, mine string) []Item {
	var out []Item
	said := map[string]bool{}
	for _, h := range list {
		if admin {
			// A file several stores read (one all indexes read, say) is
			// listed once, as the first source holds it.
			id := "unread:" + sum(h.Where()+"\n"+h.Why)
			if !said[id] {
				said[id] = true
				out = append(out, Item{ID: id, Kind: "unread", What: "failed", Title: h.Title, Text: h.Admin, Href: h.Href})
			}
			continue
		}
		if h.Others == "" || said[h.Others] || h.For != "" && h.For != mine {
			continue
		}
		said[h.Others] = true
		out = append(out, Item{ID: "unread:" + sum("others\n"+h.Others), Kind: "unread", What: "failed", Title: first(h.OthersTitle, h.Title), Text: h.Others})
	}
	return out
}

// Waits: a session as pw code lists it waits on its person (waiting.ts's
// waitsOnYou).
func Waits(s *jsonv.Object) bool {
	if str(s, "archivedAt") != "" {
		return false
	}
	return str(s, "status") == "awaiting_approval" || len(approvals(s)) > 0
}

func approvals(s *jsonv.Object) []*jsonv.Object {
	if s == nil {
		return nil
	}
	var out []*jsonv.Object
	for _, x := range jsonv.Arr(jsonv.Path(s, "approvals")) {
		if o := jsonv.Obj(x); o != nil {
			out = append(out, o)
		}
	}
	return out
}

func firstApproval(s *jsonv.Object) *jsonv.Object {
	if as := approvals(s); len(as) > 0 {
		return as[0]
	}
	return nil
}

func approvalIDs(s *jsonv.Object) string {
	var ids []string
	for _, x := range approvals(s) {
		ids = append(ids, str(x, "id"))
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// askText is what a request asks of the person, in a line: pw code's
// approval a, or a call of tool the Studio assistant holds.
func askText(a *jsonv.Object, tool string) string {
	switch str(a, "kind") {
	case "ask":
		if qs := jsonv.Arr(jsonv.Path(a, "questions")); len(qs) > 0 {
			if q := line(str(jsonv.Obj(qs[0]), "question")); q != "" {
				return "Asks: " + q
			}
		}
		return "Asks you a question"
	case "plan":
		return "Has a plan for you to approve"
	}
	what := first(tool, line(str(a, "command")), str(a, "tool"))
	if what == "" {
		return "Waits for your approval"
	}
	return "Waits for your approval: " + what
}

func str(o *jsonv.Object, k string) string {
	if o == nil {
		return ""
	}
	return jsonv.String(jsonv.Path(o, k))
}

func updated(o *jsonv.Object) string { return str(o, "updatedAt") }

func titled(t string) string { return first(line(t), "Untitled chat") }

// line is the first line of s, cut to a readable length.
func line(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if r := []rune(s); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return s
}

func first(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func contains(vs []string, v string) bool {
	for _, x := range vs {
		if x == v {
			return true
		}
	}
	return false
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:6])
}

func parse(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// after: time a is later than b.
func after(a, b string) bool { return parse(a).After(parse(b)) }

// failedUser is failed for a library a person added on another computer.
func failedUser(d *libraries.UserDef) (Library, bool) {
	l, ok := failed(d.ID, d.Label, d.State, d.Error)
	l.Connected = d.Build == nil && (d.IsSSH() || (d.Existing != nil && *d.Existing))
	return l, ok
}

// failed is a library whose build failed, or ok false.
func failed(id, label, state string, err *string) (Library, bool) {
	if err == nil || *err == "" || (state != "failed" && state != "ready") {
		return Library{}, false
	}
	return Library{ID: id, Label: label, Error: *err, Built: state == "ready"}, true
}
