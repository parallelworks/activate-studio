package remote

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// Work begun on a context of its own (context.Background(), a service's
// own) that keeps the act of the request that started it (Carry) may try
// a system that refused the sign-in after the request has ended. Each is
// bounded by the gate: an act lets a system be tried only until its first
// refusal after the act (mayTryLocked; TestAJobCarriesThePressThatStartedIt),
// so such work makes at most one refused try per system, as the press
// would. This lists every place that keeps an act so, with what it is
// for; a new one fails here until it is read and listed.
var actsKept = map[string]string{
	"libapi/build.go: start":            "a library's build, for the Rebuild pressed (nothing for one the Studio starts)",
	"libapi/copy.go: copyUpdate":        "a copy's look, for the Update now pressed",
	"remote/pool.go: run":               "a request run once instead of in its session, as the request would",
	"transfers/jobs.go: launch":         "a transfer, for the press that confirmed its plan",
	"userlibs/build.go: startRemote":    "the helper and the model sent as a build starts, for the press that started it",
	"userlibs/build.go: follow":         "the following of a library's index job, for the Build pressed",
	"userlibs/check.go: onItsOwn":       "a Check, and the look at a folder already indexed, which go on after the page is gone; each command has its own time limit",
	"userlibs/embed.go: send":           "files sent for a build, for the build that asked",
	"userlibs/extdb.go: startConvert":   "the helper sent as GUFI's format is written, for the press that started it",
	"userlibs/listcache.go: readBehind": "a kept listing read again behind its answer, as the listing asked for (the page's own are its own)",
	"userlibs/shares.go: dropAdopted":   "an index removed as a share ends, for the press that ended it",
	"userlibs/shares.go: endShares":     "the shares of a space taken back as it is removed, for the Remove pressed",
	"userlibs/spacefs.go: spaceBuild":   "a space's index built again, queued after the write that asked, at most a few times",
	"userlibs/userlibs.go: carry":       "who.carry, the request's acts for the jobs above",
	"userlibs/userlibs.go: whoOf":       "who.acts, kept with the request's viewer for the jobs above",
	"userlibs/writetool.go: settle":     "who else may change a library's folder read again after a write, for that write",
}

var carryRe = regexp.MustCompile(`\bremote\.Carry\(|\bCarry\(context\.Background\(\)|\bw\.carry\(|acts:\s*remote\.Carry\(`)
var funcRe = regexp.MustCompile(`^func (?:\([^)]*\) )?([A-Za-z0-9_]+)`)

func TestEveryActKeptPastItsRequestIsListed(t *testing.T) {
	root := ".."
	found := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		fn := ""
		for _, line := range strings.Split(string(raw), "\n") {
			if m := funcRe.FindStringSubmatch(line); m != nil {
				fn = m[1]
			}
			if strings.HasPrefix(strings.TrimSpace(line), "//") || !carryRe.MatchString(line) {
				continue
			}
			found[rel+": "+fn] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var unlisted, gone []string
	for k := range found {
		if actsKept[k] == "" {
			unlisted = append(unlisted, k)
		}
	}
	for k := range actsKept {
		if !found[k] {
			gone = append(gone, k)
		}
	}
	sort.Strings(unlisted)
	sort.Strings(gone)
	if len(unlisted) > 0 {
		t.Errorf("acts kept past their request, not listed in actsKept (read what each tries, then list it):\n%s", strings.Join(unlisted, "\n"))
	}
	if len(gone) > 0 {
		t.Errorf("listed in actsKept, no longer there:\n%s", strings.Join(gone, "\n"))
	}
}
