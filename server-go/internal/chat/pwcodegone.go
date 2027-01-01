package chat

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/delegation"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/userlibs"
)

// A chat's pw code session can be gone from its machine: pw code keeps its
// sessions under home (~/.local/state/pw/code-sessions), and on a cloud
// cluster home can be lost (cloudhome.Fate), with the folders
// there the sessions worked in. The Studio keeps each chat's session and
// folder (PWCodeLink), so it can tell a session or folder that is gone from
// one that never was, and says which in one line (docs/MULTI-USER.md,
// Home folders on cloud clusters).

// siteWords is a site as a line names it.
func siteWords(site string) string {
	if site == agentsites.Local {
		return "this computer"
	}
	return agentSiteName(site)
}

// cloudWhere is what is known of the cluster site for r's viewer, nil for
// this computer or where nothing is known.
func (m *Module) cloudWhere(ctx context.Context, r *http.Request, site string) *cloudhome.Where {
	f := m.A.Providers.CloudWhere
	if f == nil || site == "" || site == agentsites.Local {
		return nil
	}
	return f(ctx, site, m.viewerPlatformKey(r))
}

// chatHome is where a person's pw code chats work on site when they have
// no library of their own there: on storage that outlives a cloud cluster
// where it has any, else ~/studio-chat.
func (m *Module) chatHome(ctx context.Context, r *http.Request, site string) string {
	if d := m.cloudWhere(ctx, r, site).Lasting(userlibs.PWCodeChatFolder); d != "" {
		return d
	}
	return studioChatFolder
}

// knownFolder: the Studio made or opened folder on site for r's viewer, as
// a chat's folder or their own library's.
func (m *Module) knownFolder(r *http.Request, site, folder string) bool {
	folder = strings.TrimSuffix(folder, "/")
	if u := user(r); u != nil {
		if s, f := m.spaceFolder(u.Username); f != "" && sameCluster(s, site) && strings.TrimSuffix(f, "/") == folder {
			return true
		}
	}
	for _, c := range m.ownChats(r) {
		if l := c.PWCode; l != nil && sameCluster(l.Site, site) && strings.TrimSuffix(l.Workspace, "/") == folder {
			return true
		}
	}
	for _, d := range delegated(r) {
		if sameCluster(d.Site, site) && strings.TrimSuffix(d.Workspace, "/") == folder {
			return true
		}
	}
	return false
}

// delegated is the sessions the Studio started for r's viewer as agents.
func delegated(r *http.Request) []delegation.Record {
	if delegation.Default == nil {
		return nil
	}
	return delegation.Default.Mine(r)
}

func (m *Module) spaceFolder(username string) (string, string) {
	if f := m.A.Providers.SpaceFolder; f != nil {
		return f(username)
	}
	return "", ""
}

// goneErr is err said in one line where it is pw code's refusal of a
// folder that is not there; err as it was otherwise.
func (m *Module) goneErr(ctx context.Context, r *http.Request, t *pwTarget, err error) error {
	folder := pwcode.FolderGone(err)
	if folder == "" || t == nil || t.relay {
		return err
	}
	machine := siteWords(t.site)
	line := cloudhome.Gone(folder, machine, m.knownFolder(r, t.site, folder), m.cloudWhere(ctx, r, t.site))
	return pwErr(409, line+" Start a new chat to work in another folder.")
}

// sessionGone is for a chat whose session pw code no longer has on its
// machine: the new session it starts works in the same folder where that
// is still there; in the person's own (made again) where it is gone, or,
// for a folder they chose, nowhere: that is an error. t.gone says so.
func (m *Module) sessionGone(ctx context.Context, r *http.Request, t *pwTarget, l *conversations.PWCodeLink) error {
	line, there := m.goneSaid(ctx, r, t, l)
	// pw code's own default model was under home too: the new session runs
	// on the model the old one did.
	if t.picked == "" && l.Model != "" {
		t.picked = l.Model
	}
	if !there {
		if t.folderPicked {
			return pwErr(409, line+" Start a new chat to work in another folder.")
		}
		s := pwSites()
		if s == nil {
			return pwErr(409, line)
		}
		ws, err := s.MakeWorkspace(ctx, t.site, m.viewerPlatformKey(r), m.chatHome(ctx, r, t.site))
		if err != nil {
			return err
		}
		t.workspace, t.inSpace = ws, false
	}
	if leftBehind(t, l) {
		folder := ""
		if trim := strings.TrimSuffix(l.Workspace, "/"); trim != "" && trim != strings.TrimSuffix(t.workspace, "/") {
			folder = t.workspace
		}
		t.gone, t.moved = movedLine(folder), true
		return nil
	}
	t.gone = line + " A new session started in " + t.workspace + ", with this chat's earlier messages."
	return nil
}

// leftBehind reports whether session l is still in the pw code on this
// computer that the Studio does not use now, another ACTIVATE platform's or
// one it cannot tell (a test seam).
var leftBehind = func(t *pwTarget, l *conversations.PWCodeLink) bool {
	s := pwSites()
	return s != nil && t.site == agentsites.Local && s.Daemon.LeftBehind(l.Session)
}

// movedLine is for a chat that goes on in the Studio's own pw code, its
// session left behind (leftBehind): nothing was lost, so it is said as a
// note. folder is where the chat works now, "" where it worked before.
func movedLine(folder string) string {
	in := ""
	if folder != "" {
		in = ", in " + folder
	}
	return "This chat now continues in the Studio's own piko" + in + ", since piko in your terminal may be on another ACTIVATE platform. Earlier messages came along."
}

// goneSaid is the line for a chat whose session pw code no longer has, and
// whether its folder is still there.
func (m *Module) goneSaid(ctx context.Context, r *http.Request, t *pwTarget, l *conversations.PWCodeLink) (string, bool) {
	machine := siteWords(t.site)
	there := true
	if s := pwSites(); s != nil && l.Workspace != "" {
		if ok, err := s.FolderThere(ctx, t.site, m.viewerPlatformKey(r), l.Workspace); err == nil {
			there = ok
		}
	}
	line := "This chat's piko session is no longer on " + machine
	if leftBehind(t, l) {
		// The computer's pw code has it, which the Studio does not use now.
		line = "This chat's session is in the piko on " + machine + ", which is not known to run on this Studio's ACTIVATE platform, so the Studio uses its own"
	}
	if !there {
		line += ", and its folder " + l.Workspace + " is gone"
	}
	line += "."
	if w := m.cloudWhere(ctx, r, t.site); w != nil && w.Cloud && !w.HomeShared {
		line += " " + cloudhome.StoreFate(machine)
	}
	return line, there
}

// viewGone answers the view of chat c, whose session pw code no longer has:
// the chat keeps the line and shows its own thread, and its next message
// starts a new session (pwcodeSession).
func (m *Module) viewGone(ctx context.Context, r *http.Request, c *conversations.Conversation, t *pwTarget) error {
	l, moved := c.PWCode, false
	line, there := m.goneSaid(ctx, r, t, l)
	switch {
	case leftBehind(t, l) && !l.Continued && (there || !l.Picked):
		line, moved = movedLine(""), true
	case l.Continued:
		line += " Start a new chat to go on."
	case !there && l.Picked:
		line += " Start a new chat to work in another folder."
	default:
		line += " Send a message to go on in a new session, with this chat's earlier messages."
	}
	m.changeLink(c, func(l *conversations.PWCodeLink) { l.Gone, l.Moved = line, moved })
	return pwErr(409, line)
}

// notGone is for chat c, whose session took a message: what a view was
// told while pw code did not have the session (viewGone) is not so now.
func (m *Module) notGone(c *conversations.Conversation) {
	if c.PWCode != nil && (c.PWCode.Gone != "" || c.PWCode.Moved) {
		m.changeLink(c, func(l *conversations.PWCodeLink) { l.Gone, l.Moved = "", false })
	}
}

// machineSite is the platform's machine id as the Studio names it: its
// name, and the cluster site its sessions run on for this Studio's chats
// (the cluster the Studio runs beside, else the machine's name).
func (m *Module) machineSite(r *http.Request, machine, name string) (string, string) {
	if m.pf == nil || !m.A.Cfg.AuthEnabled() {
		return siteWords(agentsites.Local), agentsites.Local
	}
	o, err := codesessions.PlatformMachine(r, m.pf, machine)
	if err != nil {
		return firstNonEmpty(name, machine), ""
	}
	str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
	name = firstNonEmpty(str("name"), name, machine)
	if home := userlibs.HomeCluster(); codesessions.IsHomeCluster(home, str("kind"), str("name"), str("owner")) {
		return name, home
	}
	return name, name
}

// pageGone words, for the Code page, an answer that a folder or a session
// is not on the machine: a folder in one line (gone where the Studio knew
// it, else it does not exist); a session only where it is one the Studio
// opened, a chat's.
func (m *Module) pageGone(r *http.Request, machine, name, folder, session string) string {
	if session != "" {
		known := false
		for _, c := range m.ownChats(r) {
			known = known || c.PWCode.Session == session
		}
		for _, d := range delegated(r) {
			known = known || d.Session == session
		}
		if !known {
			return ""
		}
	}
	name, site := m.machineSite(r, machine, name)
	w := m.cloudWhere(r.Context(), r, site)
	if folder != "" {
		return cloudhome.Gone(folder, name, m.knownFolder(r, site, folder), w)
	}
	return cloudhome.StoreGone(0, name, w)
}

// missingSeen is what pageMissing last found for each viewer.
var (
	missingMu   sync.Mutex
	missingSeen = map[string]any{}
)

func viewerID(r *http.Request) string {
	if u := user(r); u != nil {
		return u.Username
	}
	return ""
}

// pageMissing finds, in a listing the Code page draws, the sessions the
// Studio opened for the viewer's chats on the cluster it runs beside that
// the cluster's pw code no longer has. Only a machine that is connected
// counts: one that is not lists no sessions.
func (m *Module) pageMissing(r *http.Request, machines, sessions []any) {
	home := userlibs.HomeCluster()
	if home == "" || !m.A.Cfg.AuthEnabled() {
		return
	}
	var found []any
	for _, x := range machines {
		mach := jsonv.Obj(x)
		str := func(k string) string { return jsonv.String(jsonv.Path(mach, k)) }
		if mach == nil || jsonv.Path(mach, codesessions.StudioHome) != true || str("status") != "connected" {
			continue
		}
		id := str("id")
		listed := map[string]bool{}
		for _, s := range sessions {
			if o := jsonv.Obj(s); o != nil && jsonv.String(jsonv.Path(o, "machineId")) == id {
				listed[jsonv.String(jsonv.Path(o, "id"))] = true
			}
		}
		var gone []any
		for _, c := range m.ownChats(r) {
			if l := c.PWCode; !l.Relay && sameCluster(l.Site, home) && !listed[l.Session] {
				gone = append(gone, jsonv.NewObject("session", l.Session, "conversationId", c.ID, "title", c.Title, "folder", l.Workspace))
			}
		}
		for _, d := range delegated(r) {
			if sameCluster(d.Site, home) && d.Session != "" && !listed[d.Session] {
				gone = append(gone, jsonv.NewObject("session", d.Session, "title", d.Objective, "folder", d.Workspace))
			}
		}
		if len(gone) == 0 {
			continue
		}
		name := firstNonEmpty(str("name"), agentSiteName(home))
		w := m.cloudWhere(r.Context(), r, home)
		found = append(found, jsonv.NewObject("machineId", id, "machine", name, "line", cloudhome.StoreGone(len(gone), name, w),
			"sessionLine", cloudhome.StoreGone(0, name, w), "sessions", gone))
	}
	missingMu.Lock()
	defer missingMu.Unlock()
	if found == nil {
		delete(missingSeen, viewerID(r))
		return
	}
	missingSeen[viewerID(r)] = found
}

// missingNow is what pageMissing last found for r's viewer.
func (m *Module) missingNow(r *http.Request) any {
	missingMu.Lock()
	defer missingMu.Unlock()
	return missingSeen[viewerID(r)]
}
