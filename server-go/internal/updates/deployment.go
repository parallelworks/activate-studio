package updates

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
)

// A hosted Studio (people sign in, or the platform launched it) updates
// itself when it runs where that works, however it was launched: from a
// Linux payload the account it runs as can replace, under a run loop that
// starts the new payload after exit 76 and puts the previous one back when
// the new one keeps stopping. A run loop says it is there with
// STUDIO_RUN_LOOP, which it sets itself to its own process id, so that a
// server started by anything under a Studio does not take it for its own:
// the payload's (deploy/linux/studio-run.sh), followed by " window" where
// the desktop window does the restarting, and the ACTIVATE workflow's.
// STUDIO_HOSTED_UPDATES=1, all that workflows before STUDIO_RUN_LOOP set,
// counts as a run loop. It then installs as the per-user Linux app does.
// The macOS app is always under its launcher's loop.
//
// Where it cannot, Settings, Updates still shows the version running and
// the newest one, and hostedReason says why in one sentence and what to do.
//
// Where people sign in, only the Studio's administrators (the same people
// who change its settings) and whoever STUDIO_UPDATE_OWNERS names see and
// install updates, since installing restarts the Studio for everyone; the
// rest are told who may (adminsOnly). A Studio without sign-in is one
// person's, reached only by them.

// runLoop is what starts this server again on a new payload: "loop" for a
// run loop, "window" for the desktop window, "" for nothing.
func (u *Updater) runLoop() string {
	pid, kind, _ := strings.Cut(u.env("STUDIO_RUN_LOOP"), " ")
	ppid := os.Getppid()
	if u.o.Getppid != nil {
		ppid = u.o.Getppid()
	}
	if n, err := strconv.Atoi(pid); err == nil && n == ppid {
		if kind == "window" {
			return "window"
		}
		return "loop"
	}
	if u.env("STUDIO_HOSTED_UPDATES") == "1" {
		return "loop"
	}
	return ""
}

// deployment: a hosted Studio that updates itself with no window to reopen:
// under a run loop, and not the desktop app (which runs hosted when it is
// opened in a platform desktop session, or with sign-in turned on).
func (u *Updater) deployment() bool {
	return u.hosted() && u.appBundle() == "" && u.runLoop() == "loop"
}

// hostedMode is Mode for a hosted Studio: app where it updates itself.
func (u *Updater) hostedMode() string {
	if u.appBundle() != "" {
		if u.bundleWritable() {
			return "app"
		}
	} else if p := u.payload(); p != nil && p.selfUpdates && u.runLoop() != "" {
		return "app"
	}
	return "hosted"
}

// hostedReason is why a hosted Studio cannot update itself here, and what
// to do, in one sentence.
func (u *Updater) hostedReason() string {
	if b := u.appBundle(); b != "" {
		return "This Studio cannot update itself because the folder holding the app (" + filepath.Dir(b) + ") is not writable; move the app to ~/Applications."
	}
	if u.container() {
		return "This Studio runs from a container image, so it is updated by starting it again with a newer image."
	}
	p := u.payload()
	if p == nil {
		return "This Studio runs from its source folder, so whoever runs it updates that folder (" + strings.ReplaceAll(cloneCommand, "\n", " && ") + ") and starts it again."
	}
	if p.kind == "deb" || p.kind == "rpm" {
		how := "apt"
		if p.kind == "rpm" {
			how = "dnf"
		}
		return "This Studio was installed from a package, so whoever manages its computer updates it with " + how + " and starts it again."
	}
	if !p.selfUpdates {
		return "This Studio cannot replace its own files because the account it runs as cannot write to " + filepath.Dir(p.root) + "; make that folder writable for it, or have whoever installed this Studio update it."
	}
	if u.fromWorkflow(p.root) {
		return "This Studio was launched from an older copy of its workflow, which does not install updates from here; launch it again from the current copy."
	}
	return "This Studio was started without its run loop, which restarts it on a new version; start it with the studio-run.sh in " + p.root + " to install updates from here."
}

// container: the server runs inside a container, whose image is replaced
// from outside.
func (u *Updater) container() bool {
	if u.o.Container != nil {
		return u.o.Container()
	}
	return u.env("APPTAINER_CONTAINER") != "" || u.env("SINGULARITY_CONTAINER") != "" ||
		exists("/.singularity.d") || exists("/.dockerenv") || exists("/run/.containerenv")
}

// fromWorkflow: the ACTIVATE workflow put this payload here. It keeps what
// it came from in .bundle, beside the payload.
func (u *Updater) fromWorkflow(root string) bool {
	return isFile(filepath.Join(filepath.Dir(root), ".bundle"))
}

// owners are the usernames STUDIO_UPDATE_OWNERS names.
func (u *Updater) owners() []string {
	return strings.FieldsFunc(u.env("STUDIO_UPDATE_OWNERS"), func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
}

// MayUpdate is whether the person behind a request may see and install
// updates: anyone, except where people sign in, where the Studio's
// administrators and STUDIO_UPDATE_OWNERS may.
func (u *Updater) MayUpdate(r *http.Request) bool {
	if !u.o.AuthEnabled {
		return true
	}
	if u.o.Administers != nil && u.o.Administers(r) {
		return true
	}
	user := auth.UserOf(r)
	if user == nil {
		return false
	}
	for _, o := range u.owners() {
		o = strings.TrimPrefix(o, "user:")
		if strings.EqualFold(o, user.Username) || strings.EqualFold(o, strings.TrimPrefix(user.ID, "user:")) {
			return true
		}
	}
	return false
}

// adminsOnly tells someone who may not update this Studio who may, and who
// they are signed in as (a platform administrator who impersonates someone
// is signed in here as that person).
func (u *Updater) adminsOnly(r *http.Request) string {
	user := auth.UserOf(r)
	if user == nil {
		return "Only this Studio's administrators install updates; you are not signed in."
	}
	owner := strings.TrimSpace(u.env("PW_USER"))
	who := "Only this Studio's administrators install updates"
	switch {
	case owner != "":
		who = "Only " + owner + ", who runs this Studio, and its other administrators install updates"
	case strings.TrimSpace(u.env("STUDIO_ADMINS")) == "" && len(u.owners()) == 0:
		who = "This Studio names no administrator, so nobody installs updates until STUDIO_ADMINS names one"
	}
	return who + "; you are signed in as " + user.Username + "."
}

// statusFor is the status as the person behind r sees it: whole, or, for
// someone who may not update this Studio, the version running and who may.
func (u *Updater) statusFor(r *http.Request) Status {
	if u.MayUpdate(r) {
		return u.Status()
	}
	why := u.adminsOnly(r)
	return Status{Mode: "hosted", Current: u.running(), Policy: u.policy(), Reason: &why, AdminsOnly: true,
		State: "idle", Releases: []UpdateRelease{}, Versions: []UpdateVersion{}, Snapshots: []Brief{}}
}

// windowFiles are the Linux payload's window and installer, which a
// deployment removes (deploy/workflow.yaml).
var windowFiles = []string{"bin", "share", "install.sh", "uninstall.sh"}

// withoutWindow removes from a new payload the window files the payload it
// replaces does not have.
func withoutWindow(dir, running string) error {
	for _, f := range windowFiles {
		if exists(filepath.Join(running, f)) {
			continue
		}
		if err := rmTree(filepath.Join(dir, f)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
