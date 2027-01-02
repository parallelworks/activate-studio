// Package mainlib decides who may change the main library (the knowledge
// base at KB_ROOT, library id "kb").
//
// On a Studio without sign-in it is its one person's folder, and they may
// write in it. On a Studio with sign-in it is written and read with the
// Studio's own account for everyone. Its administrators (the deployment's
// owner, PW_USER, and the accounts STUDIO_ADMINS names) always change it.
// Everyone else who signs in adds, edits, replaces, renames, moves, labels
// and deletes there too, unless Settings narrows that: mainLibraryEditors
// "admins" lets them only add new files and folders, and
// mainLibraryAdders "admins" leaves it read only for them. A request with
// no signed-in person on such a Studio never writes. People keep their
// own writable libraries (My library, and libraries they build on their
// systems), written as them.
//
// The Studio's own settings, extensions, model endpoint, notices, chat
// attachments and how its libraries are indexed stay its administrators'
// (Administers, AdminRequest) whatever these settings say.
package mainlib

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// ReadOnly is the reason a signed-in person who is not an administrator
// is given for a refused write in the main library.
const ReadOnly = "On a Studio with sign-in, the main library is read only: only its administrators change it. Use My library, or a library of your own on one of your remote computers, for your files."

// AddsOnly is the reason a signed-in person who may add files to the main
// library, but is not one of its administrators, is given for a refused
// change to what is there.
const AddsOnly = "On a Studio with sign-in, you can add files and folders to the main library; only its administrators replace, rename, move, label, edit or delete what is there."

// Settings is the refusal of a change to how one of the deployment's
// libraries is indexed (its depth or meaning) by a signed-in person who
// does not administer the Studio.
const Settings = "On a Studio with sign-in, the deployment's libraries are indexed as its administrators set them. Set the depth of a library of your own instead."

// Attach is the refusal of a chat attachment from a person with no My
// library on a Studio with sign-in: theirs go there, as them, and the main
// library, which everyone who signs in reads, takes only its
// administrators'.
const Attach = "Attachments go into your My library, which you have not added yet. To add it, open Library, click the arrow beside + Add, then Add a library."

// Index is the refusal of a change to the main library's index (build,
// rebuild, delete, cancel, its snapshots) by a signed-in person who does
// not administer the Studio.
const Index = "On a Studio with sign-in, the main library's index and its history are its administrators' to build, rebuild or remove."

// IndexLog is the refusal of the index log to a person who does not
// administer the Studio: its lines name files of every library built here.
const IndexLog = "On a Studio with sign-in, the index log is its administrators' to read."

// Person is who asks: whether sign-in is on, and the person signed in.
type Person struct {
	AuthEnabled bool
	ID          string
	Username    string
	Email       string
	// Groups is the groups the person's sign-in token names.
	Groups []string
	// InGroup says whether they are in the ACTIVATE group named (NAME, or
	// ORGANIZATION/NAME), as the platform answers now; nil where the token
	// says it, or nobody can be asked (activateGroups).
	InGroup func(name string) bool
}

// Getenv reads the settings; tests replace it.
var Getenv = os.Getenv

// Admin says whether p administers this Studio: its owner (PW_USER) or an
// account STUDIO_ADMINS names, by user name, id or e-mail, or a group as
// group:NAME. Names are matched without case. Who is named is looked at
// before which groups they are in, which may have to be asked.
func Admin(p Person) bool {
	if p.ID == "" && p.Username == "" && p.Email == "" {
		return false
	}
	is := func(name string) bool {
		for _, have := range []string{p.Username, p.ID, p.Email} {
			if have != "" && strings.EqualFold(have, name) {
				return true
			}
		}
		return false
	}
	if o := RunsAs(); o != "" && is(o) {
		return true
	}
	var groups []string
	for _, n := range strings.FieldsFunc(Getenv("STUDIO_ADMINS"), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		if g, ok := strings.CutPrefix(n, "group:"); ok {
			if g != "" {
				groups = append(groups, g)
			}
		} else if is(n) {
			return true
		}
	}
	for _, g := range groups {
		for _, have := range p.Groups {
			if have != "" && strings.EqualFold(have, g) {
				return true
			}
		}
	}
	if p.InGroup != nil {
		for _, g := range groups {
			if p.InGroup(g) {
				return true
			}
		}
	}
	return false
}

// activateGroups answers InGroup for the person u, whom the ACTIVATE
// session proxy signed in: its token carries no groups, so the platform is
// asked for theirs with key, their own ACTIVATE sign-in or key. Only an
// answer the platform gives for a credential of the very account the token
// names counts, kept two minutes (platform.PersonGroups); with none, or no
// key, they are in no group. A group's name is unique only within its
// organization, and another organization's administrators may make one of
// the same name, so NAME is a group of the organization this Studio's own
// credential is in, and ORGANIZATION/NAME names one outright. With another
// sign-in than the proxy's, the token's groups are all there is.
func activateGroups(ctx context.Context, pf *platform.Platform, u *auth.User, key string) func(string) bool {
	account, ok := strings.CutPrefix(u.ID, "user:")
	if u.Source != "proxy" || !ok || account == "" || key == "" || len(u.Groups) > 0 {
		return nil
	}
	return func(name string) bool {
		groups, err := pf.PersonGroups(ctx, account, key)
		if err != nil || len(groups) == 0 {
			return false
		}
		org, group, named := strings.Cut(name, "/")
		if !named {
			org, group = pf.Organization(ctx), name
		}
		if org == "" || group == "" {
			return false
		}
		for _, g := range groups {
			if g.Organization == org && strings.EqualFold(g.Name, group) {
				return true
			}
		}
		return false
	}
}

// RunsAs is the platform user the deployment says this Studio runs as
// (PW_USER, the person who launched the workflow), "" where it says none.
func RunsAs() string { return strings.TrimSpace(Getenv("PW_USER")) }

// Owner says whether p is the person this Studio runs as: their user name,
// or their id less its "user:", is RunsAs, without case. An administrator
// STUDIO_ADMINS names is not, nor is anyone where RunsAs is "".
func Owner(p Person) bool {
	me := RunsAs()
	return me != "" && (strings.EqualFold(p.Username, me) || strings.EqualFold(strings.TrimPrefix(p.ID, "user:"), me))
}

// Administers says whether p may change what is the Studio's to set (its
// settings, extensions, model endpoint, how its libraries are indexed),
// and why not: everyone on a Studio without sign-in, its administrators
// on one with sign-in.
func Administers(p Person) (bool, string) {
	if !p.AuthEnabled || Admin(p) {
		return true, ""
	}
	return false, ReadOnly
}

// Adders is who adds files to the main library on a Studio with sign-in
// (Settings, mainLibraryAdders): "everyone" who signs in, or "admins".
const (
	AddersEveryone = "everyone"
	AddersAdmins   = "admins"
)

// Editors is who changes what is already in the main library on a Studio
// with sign-in (Settings, mainLibraryEditors): "everyone" who signs in
// and may add there, or "admins", which leaves the rest adding only.
const (
	EditorsEveryone = "everyone"
	EditorsAdmins   = "admins"
)

// Rule is who does what in the main library, as Settings has it.
type Rule struct {
	Adders  string
	Editors string
}

func signedIn(p Person) bool { return p.ID != "" || p.Username != "" }

// MayAdd says whether p may add new files and folders to the main library,
// with adders as Settings has it, and why not. Whoever administers it may
// add; otherwise a signed-in person may when adders is not "admins".
func MayAdd(p Person, adders string) (bool, string) {
	if ok, _ := Administers(p); ok {
		return true, ""
	}
	if adders != AddersAdmins && signedIn(p) {
		return true, ""
	}
	return false, ReadOnly
}

// MayChange says whether p may change what is in the main library (add,
// edit, replace, rename, move, label, delete), with rule as Settings has
// it, and why not: AddsOnly for one who may still add, ReadOnly else.
func MayChange(p Person, rule Rule) (bool, string) {
	if ok, _ := Administers(p); ok {
		return true, ""
	}
	if ok, _ := MayAdd(p, rule.Adders); !ok {
		return false, ReadOnly
	}
	if rule.Editors == EditorsAdmins {
		return false, AddsOnly
	}
	return true, ""
}

// User is the person u on a Studio with sign-in on or off, as an agent
// that acts for them later (a Fleet wake) knows them.
func User(authEnabled bool, u *auth.User) Person {
	p := Person{AuthEnabled: authEnabled}
	if u != nil {
		p.ID, p.Username, p.Groups = u.ID, u.Username, u.Groups
		if e, ok := u.Claims["email"].(string); ok {
			p.Email = e
		}
	}
	return p
}

// Of is who asks in r. When who it is cannot be told, it is a person
// with no account on a Studio with sign-in, who never writes.
func Of(a *app.App, r *http.Request) Person {
	p := Person{AuthEnabled: true}
	v, err := platform.Of(a).ViewerOf(r)
	if err != nil || v == nil {
		if err != nil && !a.Cfg.AuthEnabled() {
			p.AuthEnabled = false
		}
		return p
	}
	p.AuthEnabled = v.AuthEnabled
	if v.User != nil {
		p.ID, p.Username = v.User.ID, v.User.Username
	}
	if u := auth.UserOf(r); u != nil && (p.ID == "" || u.ID == p.ID) {
		p.ID, p.Username = u.ID, u.Username
		p.Groups = u.Groups
		if v.AuthEnabled {
			p.InGroup = activateGroups(r.Context(), platform.Of(a), u, v.PlatformKey())
		}
		if e, ok := u.Claims["email"].(string); ok {
			p.Email = e
		}
	}
	return p
}

// AdminRequest says whether the person in r administers the Studio
// (Administers), and why not.
func AdminRequest(a *app.App, r *http.Request) (bool, string) {
	return Administers(Of(a, r))
}

// Request says whether the person in r may change what is in the main
// library (MayChange), and why not.
func Request(a *app.App, r *http.Request) (bool, string) {
	return MayChange(Of(a, r), RuleOf(a))
}

// AddRequest says whether the person in r may add files and folders to the
// main library, and why not.
func AddRequest(a *app.App, r *http.Request) (bool, string) {
	return MayAdd(Of(a, r), RuleOf(a).Adders)
}

// Access is what the person in r may do in the main library: change it
// (write), only add to it (add, with why the rest is refused in why), or
// neither (why says so).
func Access(a *app.App, r *http.Request) (write, add bool, why string) {
	return AccessOf(Of(a, r), RuleOf(a))
}

// AccessOf is Access for p under rule.
func AccessOf(p Person, rule Rule) (write, add bool, why string) {
	if ok, _ := MayChange(p, rule); ok {
		return true, true, ""
	}
	if ok, _ := MayAdd(p, rule.Adders); ok {
		return false, true, AddsOnly
	}
	return false, false, ReadOnly
}

// RuleOf is the rule a's Settings set; everyone, the default, without them.
// While the shared library follows its folders' permissions, or it is not
// known whether it does, only administrators change or add to it, whatever
// Settings says: every check of who may change it (the routes, the tools,
// the line on its card) asks this. Settings keeps its own choice, back in
// force with the setting off.
func RuleOf(a *app.App) Rule {
	if a != nil && a.FolderGateOn() {
		return Rule{AddersAdmins, EditorsAdmins}
	}
	if a == nil || a.Settings == nil {
		return Rule{AddersEveryone, EditorsEveryone}
	}
	e := a.Settings.Effective()
	return Rule{e.MainLibraryAdders, e.MainLibraryEditors}
}

// Says is who can open one of the deployment's libraries and, for the main
// library (main), who changes its files: the line on its card and in the
// library picker of a Studio with sign-in.
func Says(a *app.App, main bool) string {
	people := "Everyone who signs in"
	read := people + " can read it"
	if !a.Cfg.Auth.Required {
		// A request with no sign-in is answered too, and never writes.
		read = "Everyone who can reach this Studio can read it"
	}
	rule := RuleOf(a)
	switch {
	case !main:
		return read + "."
	case a.FolderState() == app.FoldersNotKnown:
		return "Only administrators can open it until its access setting is checked."
	case a.FolderState() == app.FoldersOn:
		// While its index follows the folders' permissions, those decide who
		// opens it, and only administrators change files, through the Studio.
		return "Only people the folder permissions allow can open its folders. Administrators change files."
	case rule.Adders == AddersAdmins:
		return read + ". Administrators change files."
	case rule.Editors == EditorsAdmins && a.Cfg.Auth.Required:
		return read + " and add files. Administrators change files."
	case rule.Editors == EditorsAdmins:
		return read + ". " + people + " can add files, and administrators change them."
	case a.Cfg.Auth.Required:
		return read + " and change files."
	}
	return read + ". " + people + " can change files."
}

// Account is who a change in r is recorded as: the signed-in person's
// user name (or id), else the deployment's owner (PW_USER) on a Studio
// without sign-in, else "local".
func Account(r *http.Request) string {
	if r != nil {
		if u := auth.UserOf(r); u != nil {
			if u.Username != "" {
				return u.Username
			}
			if u.ID != "" {
				return u.ID
			}
		}
	}
	return AccountOf(nil)
}

// AccountOf is Account for a person known without a request (a standing
// agent acting for them).
func AccountOf(u *auth.User) string {
	if u != nil {
		if u.Username != "" {
			return u.Username
		}
		if u.ID != "" {
			return u.ID
		}
	}
	if o := strings.TrimSpace(Getenv("PW_USER")); o != "" {
		return o
	}
	return "local"
}

// Changed records a change to the main library: one line in the app log
// for each path, with the account that made it (Account) and the action
// (add, edit, replace, rename, move, copy, label, delete). A nil log
// records nothing.
func Changed(log *slog.Logger, r *http.Request, action string, paths ...string) {
	ChangedAs(log, Account(r), action, paths...)
}

// ChangedAs is Changed for an account already known.
func ChangedAs(log *slog.Logger, account, action string, paths ...string) {
	for _, p := range paths {
		if p = strings.Trim(p, "/"); p != "" {
			if log != nil {
				log.Info("main library: "+action, "account", account, "action", action, "path", p)
			}
			record(account, action, p, "")
		}
	}
}

// Record, when set, keeps each change Changed records as well, for the
// History page (the index's change record beside its snapshots).
var Record func(at time.Time, account, action, path, to string)

func record(account, action, path, to string) {
	if Record != nil {
		Record(time.Now(), account, action, path, to)
	}
	Wrote(account, primary, false)
}

// Touched, when set, is told that files in a library may have changed:
// the pages that show them read them again at once (internal/live)
// rather than at their next look. Each change Changed records tells it,
// as does a write to a person's own library.
var Touched func()

// primary is the main library's id (libraries.PrimaryID, which imports
// this package).
const primary = "kb"

// Wrote counts a change account ("" where not known) made to the files or
// labels of the library lib (Writes), and tells Touched. own is that the
// library is account's alone, not in everyone's list.
func Wrote(account, lib string, own bool) {
	if lib == "" {
		return
	}
	writesMu.Lock()
	if account != "" {
		writes[writeKey{account, lib}]++
	}
	if !own {
		writes[writeKey{"", lib}]++
	}
	writesMu.Unlock()
	if Touched != nil {
		Touched()
	}
}

// writes counts the changes since the server started, by who made them
// and, as "", for the libraries everyone has.
var (
	writesMu sync.Mutex
	writes   = map[writeKey]int64{}
)

type writeKey struct{ account, lib string }

// Writes has, by library id, a number that differs once that library was
// changed: an open page that shows it reads it again then (GET
// /api/index/status). all is of the libraries the person in r has; own
// counts only the changes made as them.
func Writes(r *http.Request) (all, own map[string]int64) {
	account := Account(r)
	all, own = map[string]int64{}, map[string]int64{}
	writesMu.Lock()
	defer writesMu.Unlock()
	for k, n := range writes {
		switch k.account {
		case account:
			all[k.lib] += n
			own[k.lib] = n
		case "":
			all[k.lib] += n
		}
	}
	return all, own
}

// ChangedTo records an item moved, renamed or copied from one path to
// another: Changed's line with the new path as to.
func ChangedTo(log *slog.Logger, account, action, from, to string) {
	from, to = strings.Trim(from, "/"), strings.Trim(to, "/")
	if log != nil {
		log.Info("main library: "+action, "account", account, "action", action, "path", from, "to", to)
	}
	record(account, action, from, to)
}
