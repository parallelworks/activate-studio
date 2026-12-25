package libapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

// While the shared library follows its folders' permissions, a read the
// route table built for it reads the shared library as the person asking:
// on the system it is on, through their own ACTIVATE session, as a library
// of theirs (remote:<their hash>:kb). Nothing of it is read on this host
// for them, and a reading that cannot be made as them is refused with a
// sentence saying why, never made as the Studio's account.

// sharedReading is the shared library as people read it: its index tree
// and folder on the system the Studio runs beside, and the GUFI there.
func (s *Service) sharedReading() *libraries.SharedReading {
	if !s.a.FolderGateOn() {
		return nil
	}
	cfg := s.a.Cfg
	bin, why, making := cfg.GufiBin, "", false
	if people := s.a.Providers.PeopleGufi; people != nil {
		bin, why, making = people()
	}
	sr := &libraries.SharedReading{Label: s.kbLabel(), Site: libraries.HomeCluster(),
		IndexRoot: cfg.GufiIndex, SourceRoot: cfg.KBRoot, GufiBin: bin}
	if bin == "" {
		sr.NoGufi = noGufi(sr.Label, why, making, false)
	}
	return sr
}

// noGufi is the sentence a reading of the shared library as the person is
// refused with where people's own accounts have no GUFI to run on its
// index: why, to administrators.
func noGufi(label, why string, making, admin bool) string {
	switch {
	case making:
		return fmt.Sprintf("%s cannot be read as each person here: the copy of GUFI that every account runs is being made ready. Try again in a moment.", label)
	case admin && why != "":
		return fmt.Sprintf("%s cannot be read as each person here: %s.", label, strings.TrimSuffix(why, "."))
	}
	return fmt.Sprintf("%s cannot be read as each person here: the GUFI each person runs on its index is not ready. An administrator can see why on its card under Settings, Indexing, Libraries.", label)
}

// sharedAsPerson is kb.SharedAsPerson.
func (s *Service) sharedAsPerson(r *http.Request, lib kb.Library) (kb.Library, error) {
	viewer, err := s.viewer(r)
	if err != nil {
		return kb.Library{}, err
	}
	if viewer == nil || *viewer == "" {
		return kb.Library{}, apierr.New(401, "%s is read as the person who opens it: sign in with ACTIVATE first.", lib.Label)
	}
	sr := s.sharedReading()
	if sr == nil {
		return kb.Library{}, apierr.New(409, "%s no longer follows its folders' permissions: open it again.", lib.Label)
	}
	if sr.Site == "" {
		return kb.Library{}, apierr.New(503, "This Studio does not know which system %s is on, so it cannot read it as you. An administrator can turn off following its folders' permissions under Settings, Indexing, Libraries.", lib.Label)
	}
	if sr.GufiBin == "" {
		why, making := "", false
		if people := s.a.Providers.PeopleGufi; people != nil {
			_, why, making = people()
		}
		admin, _ := mainlib.AdminRequest(s.a, r)
		return kb.Library{}, apierr.New(503, "%s", noGufi(lib.Label, why, making, admin))
	}
	out := lib
	out.IndexRoot = s.Reg.Users().SharedRootOf(*viewer)
	out.Site = sr.Site
	return out, nil
}

// asPersonErr says, for the shared library read as the person, which of
// the things it needs failed and what to do; other errors are as they
// were. The pw CLI's own messages are matched (cmd/cli, its ssh and the
// platform's answers): no access to the system or no such system, no
// account there, the system stopped, the sign-in expired, the system or
// the platform unreachable. What matches none says the library could not
// be read as them, with what the system said shown to administrators only.
// Nothing said holds where the shared library is on its system.
func (s *Service) asPersonErr(r *http.Request, lib kb.Library, err error) error {
	if err == nil || !lib.AsPerson {
		return err
	}
	admin := false
	if r != nil {
		admin, _ = mainlib.AdminRequest(s.a, r)
	}
	return s.asPersonErrFor(lib, err, admin)
}

// personSaid is a sentence asPersonErrFor made, so it is not matched
// again where an error passes through it twice. orig is the error it was
// made from, from which an administrator's sentence is made again where
// the first was made for someone else (a reading kept for everyone, such
// as stats).
type personSaid struct {
	ae    *apierr.Error
	orig  error
	admin bool
}

func (p *personSaid) Error() string { return p.ae.Error() }
func (p *personSaid) Unwrap() error { return p.ae }

// asPersonErrFor is asPersonErr for a reader known to administer the
// shared library or not.
func (s *Service) asPersonErrFor(lib kb.Library, err error, admin bool) error {
	var done *personSaid
	if errors.As(err, &done) {
		if admin && !done.admin {
			return s.asPersonErrFor(lib, done.orig, true)
		}
		return err
	}
	out := s.asPersonSentence(lib, err, admin)
	var ae *apierr.Error
	if out == nil || !errors.As(out, &ae) {
		return out
	}
	if reason, left, ok := remote.Resting(err); ok {
		// The reason's own sentence, then when the Studio logs in again.
		if errors.As(s.asPersonSentence(lib, reason, admin), &ae) {
			ae = apierr.New(ae.Status, "%s %s", ae.Message, remote.LogsInAgain(left))
		}
	}
	return &personSaid{ae: ae, orig: err, admin: admin}
}

// asPersonSentence is asPersonErrFor's sentence for err.
func (s *Service) asPersonSentence(lib kb.Library, err error, admin bool) error {
	place := remote.ShortName(lib.Site)
	var ae *apierr.Error
	if errors.Is(err, context.DeadlineExceeded) {
		return apierr.New(504, "%s, where %s is, did not answer in time. Try again in a moment.", place, lib.Label)
	}
	if errors.Is(err, remote.ErrLoopFolderGone) {
		return apierr.New(502, "Your account's session on %s, where %s is, could not keep its folder in %s", place, lib.Label, remote.LoopFolderWords(remote.GoneFolder(err)))
	}
	if errors.Is(err, remote.ErrLoginPrintsTooMuch) {
		return apierr.New(502, "Your account's login on %s, where %s is, prints too much for the Studio to read: look at the system's login banner and at startup files, such as .bashrc and .profile, for anything that prints.", place, lib.Label)
	}
	if !errors.As(err, &ae) {
		return s.notReadAsYou(lib, err.Error(), admin)
	}
	if ae.Status == 403 && strings.HasPrefix(ae.Message, "Your account on ") && !strings.Contains(ae.Message, ":/") {
		// The Studio's own sentence for a file the person may not read,
		// first: the file's name in it could hold any word matched below.
		return err
	}
	said := strings.ToLower(ae.Message)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(said, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("cluster not found", "worker not found"):
		return apierr.New(403, "Your ACTIVATE account has no access to %s, where %s is. Ask an administrator of %s to share it with you.", place, lib.Label, place)
	case has("ssh username is not set", "unable to authenticate", "failed to start ssh connection", "permission denied (publickey"):
		return apierr.New(403, "You have no account on %s, where %s is, that ACTIVATE can sign you in to. Ask an administrator of %s to add you.", place, lib.Label, place)
	case has("is not running", "tunnel not connected", "cluster disconnected", "is not connected", "may still be starting up"):
		return apierr.New(503, "%s, where %s is, is not running just now. Try again once it has started.", place, lib.Label)
	case has("unauthorized", "authentication has expired", "authenticate again"):
		return apierr.New(409, "Your ACTIVATE API key for this Studio has expired or was revoked: add a new one under Settings, Accounts, then open %s again.", lib.Label)
	case has("dial tcp", "no such host", "connection refused", "i/o timeout", "network is unreachable", "failed to connect to ssh websocket",
		"failed to get auth session", "failed to establish ssh connection", "failed to read ssh connection response"):
		return apierr.New(502, "%s, where %s is, could not be reached just now. Try again in a moment.", place, lib.Label)
	case strings.HasPrefix(ae.Message, "gufi_query on ") && strings.Contains(ae.Message, " did not finish (exit "):
		// Read as the person, gufi_query stopped before its end
		// (internal/search asPersonRead). The shell's 126 and 127 are a
		// GUFI that could not be run at all; its stderr cannot say, since
		// it names every folder it could not open on the way.
		if strings.Contains(ae.Message, "(exit 126)") || strings.Contains(ae.Message, "(exit 127)") {
			if admin {
				return apierr.New(502, "GUFI could not be run as you on %s, where %s is. (%s)", place, lib.Label, s.unplaced(ae.Message))
			}
			return apierr.New(502, "GUFI could not be run as you on %s, where %s is. Ask an administrator of this Studio to check it.", place, lib.Label)
		}
		return s.notReadAsYou(lib, ae.Message, admin)
	case ae.Status == 504 && has("did not finish in"):
		return apierr.New(504, "%s, where %s is, did not answer in time. Try again in a moment.", place, lib.Label)
	case has("permission denied"):
		return apierr.New(403, "Your account on %s may not open this.", place)
	case has("no such file"):
		return apierr.New(404, "There is no such file or folder in %s.", lib.Label)
	case (ae.Status == 409 || ae.Status == 429) && !strings.Contains(said, ":/"):
		// The Studio's own sentences (no key, no longer following, a
		// label walk that ran out of time).
		return err
	}
	return s.notReadAsYou(lib, ae.Message, admin)
}

// notReadAsYou is the sentence for a failure no other matches; an
// administrator also sees what the system said.
func (s *Service) notReadAsYou(lib kb.Library, said string, admin bool) error {
	if admin {
		return apierr.New(502, "%s could not be read as you just now. Try again in a moment. (%s)", lib.Label, s.unplaced(said))
	}
	return apierr.New(502, "%s could not be read as you just now. Try again in a moment.", lib.Label)
}

// unplaced is msg without the shared library's folders on its system.
func (s *Service) unplaced(msg string) string {
	cfg := s.a.Cfg
	for _, p := range []string{cfg.GufiIndex, filepath.Dir(cfg.GufiIndex), cfg.KBRoot} {
		if p != "" && p != "." && p != "/" {
			msg = strings.ReplaceAll(msg, p, "")
		}
	}
	return msg
}

// asPersonLib is lib as the person in r reads it, where r is a read built
// for that and lib is the shared library; lib otherwise. The copy is not
// Primary, so nothing kept on this host for the shared library (its labels,
// who may write) is read for it.
func (s *Service) asPersonLib(r *http.Request, lib libraries.Library) (libraries.Library, kb.Library, error) {
	if !lib.Primary || !s.a.FolderGateOn() || !foldergate.ReadsAsPerson(r.Context()) {
		return lib, kb.Library{}, nil
	}
	k, err := s.sharedAsPerson(r, ToKB(lib))
	if err != nil {
		return lib, k, err
	}
	k.AsPerson = true
	out := lib
	out.IndexRoot, out.Site, out.SourceRoot, out.Writable, out.Primary = k.IndexRoot, k.Site, "", false, false
	return out, k, nil
}

// sharedReadCheck is App.Providers.SharedReadCheck: before the shared
// library follows its folders' permissions, and again once its index for
// that is in use, the administrator who turns it on must be able to read
// it as themselves, so no one is locked out by it.
func (s *Service) sharedReadCheck(ctx context.Context, owner, gufiDir, gufiWhy, indexRoot string) error {
	lib := kb.Library{ID: kb.PrimaryID, Label: s.kbLabel(), AsPerson: true, Site: libraries.HomeCluster()}
	if owner == "" {
		return apierr.New(409, "%s is read as the person who opens it: sign in with ACTIVATE first.", lib.Label)
	}
	if lib.Site == "" {
		return apierr.New(409, "This Studio does not know which system %s is on, so it cannot be read as each person.", lib.Label)
	}
	key := s.Engine.Keys.KeyOf(owner)
	if key == "" {
		return &app.NoOwnKey{Err: apierr.New(409, "%s is read as you, with your own ACTIVATE sign-in: sign in with ACTIVATE under Settings, Accounts, or add your ACTIVATE API key there, then try again.", lib.Label)}
	}
	// No gufiDir with a reason is a failure; with none, GUFI is left out
	// of this reading (before the index is built, the copy everyone runs
	// is not made yet), and so is the index's top.
	if gufiDir == "" && gufiWhy != "" {
		return apierr.New(409, "%s cannot be read as each person on %s: %s.", lib.Label, remote.ShortName(lib.Site), gufiWhy)
	}
	if gufiDir == "" {
		indexRoot = ""
	}
	script := `[ -x "$1" ] && ls -- "$1" >/dev/null 2>&1 || exit 4
[ -z "$2" ] || [ -x "$2/gufi_query" ] || exit 5
if [ -n "$2" ] && [ -n "$3" ]; then out=$("$2/gufi_query" -n 1 -S "SELECT 1" "$3" 2>/dev/null); [ -n "$out" ] || exit 6; fi
exit 0`
	res, err := s.Engine.Pool.Run(remote.AsPersonReading(ctx), lib.Site, key, []string{"bash", "-c", script, "_", s.a.Cfg.KBRoot, gufiDir, indexRoot}, 60*time.Second)
	if err != nil {
		return s.asPersonErrFor(lib, err, true)
	}
	place := remote.ShortName(lib.Site)
	switch res.Code {
	case 0:
		return nil
	case 4:
		return apierr.New(409, "Your account on %s may not open the top of %s, so following its folders' permissions would close it to you.", place, lib.Label)
	case 5:
		return apierr.New(409, "Your account on %s cannot run GUFI from %s.", place, gufiDir)
	case 6:
		return apierr.New(409, "Your account on %s cannot read the top of %s's index with GUFI.", place, lib.Label)
	}
	return s.asPersonErrFor(lib, apierr.New(502, "%s", lastLine(res.Stderr)), true)
}

// filesAsPerson is kb.FilesAsPerson: rels of lib, read as the person,
// checked in one call on their system (search FilesAs) with r's time
// limit; an error is said as their reading says it.
func (s *Service) filesAsPerson(r *http.Request, lib kb.Library, rels []string) (string, error) {
	limit := 120 * time.Second
	if d, ok := r.Context().Deadline(); ok {
		limit = time.Until(d)
	}
	out, err := s.Engine.FilesAs(r.Context(), lib.IndexRoot, rels, limit)
	return out, s.asPersonErr(r, lib, err)
}

// personLabelsOf is kb.PersonLabelsOf: lib's labels as the person reads
// them (search PersonLabels); an error is said as their reading says it.
func (s *Service) personLabelsOf(r *http.Request, lib kb.Library) (*kb.LabelMap, error) {
	m, err := s.Engine.PersonLabels(r.Context(), lib.IndexRoot)
	return m, s.asPersonErr(r, lib, err)
}

// sharedInScope is libs with the shared library read as the person in r
// where the setting is on (asPersonLib). Where r may not reach it (the
// gate closed r, or it cannot be read as them), a scope of several
// libraries leaves it out, says why in om, and keeps the others; a scope of
// the shared library alone is refused with that sentence.
func (s *Service) sharedInScope(r *http.Request, libs []libraries.Library, om *libraries.Omissions) ([]libraries.Library, error) {
	out := make([]libraries.Library, 0, len(libs))
	for _, l := range libs {
		if !l.Primary {
			out = append(out, l)
			continue
		}
		err := libraries.Reachable(r.Context(), s.a.FolderGateOn(), l)
		if err == nil {
			var k kb.Library
			l2 := l
			if l2, k, err = s.asPersonLib(r, l); err != nil {
				err = s.asPersonErr(r, k, err)
			} else {
				l = l2
			}
		}
		if err != nil {
			if len(libs) == 1 {
				return nil, err
			}
			// A sentence made for the person (apierr): never what the
			// system said, which may name where the library is.
			reason := "it could not be read as you"
			var ae *apierr.Error
			if errors.As(err, &ae) {
				reason = ae.Message
			}
			om.Add(libraries.Omission{ID: l.ID, Label: l.Label, Reason: reason})
			continue
		}
		out = append(out, l)
	}
	return out, nil
}

// personReason is ctx, r's, with the sentence a search gives where the
// shared library read as the person fails (search.WithPersonReason): the
// one asPersonErr gives, as every other route does.
func (s *Service) personReason(ctx context.Context, r *http.Request) context.Context {
	return search.WithPersonReason(ctx, func(l libraries.Library, err error) string {
		// The search calls this only for the shared library read as the
		// person (known from its root), which ToKB does not carry.
		k := ToKB(l)
		k.AsPerson = true
		var ae *apierr.Error
		if errors.As(s.asPersonErr(r, k, err), &ae) {
			return ae.Message
		}
		return ""
	})
}
