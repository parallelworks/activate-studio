package search

import (
	"os"
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// argLong is the longest argument a command here is given; Linux takes
// 128 KiB. A variable for tests.
var argLong = 120 * 1024

// tooLongThere is why plan, with a label on many files, cannot be sent to
// the computer called site, or nil. No file can be sent there, and a login
// takes the command as one argument (remoteLine).
func tooLongThere(site string, plan gufi.Plan) error {
	if !plan.Tables {
		return nil
	}
	n := 0
	for _, a := range plan.Args() {
		n += len(remote.ShellWord(a)) + 1
	}
	if n <= remoteLine*3/4 {
		return nil
	}
	return apierr.New(400, libraries.QueryTooLong+"%s. A label on very many single files makes it so: label their folder instead.", remote.SiteName(site))
}

// longArgs is args, a query's for gufi_query here, with its SQL's values in
// a file made for it where they are too long for its command line, such as
// the paths of a label on many files. done removes the file.
func (e *Engine) longArgs(args []string) ([]string, func(), error) {
	if !slices.ContainsFunc(args, func(a string) bool { return len(a) > argLong }) && !e.overLine(args) {
		return args, func() {}, nil
	}
	hidden, vals := gufi.HideValues(args)
	db, err := hiddenValuesDB(vals)
	if err != nil {
		return nil, nil, err
	}
	p, done, err := e.walkValuesFile()
	if err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(p, db, 0o600); err != nil {
		done()
		return nil, nil, err
	}
	for i, a := range hidden {
		hidden[i] = strings.ReplaceAll(a, gufi.HiddenPlace, sqlPlace(p))
	}
	return hidden, done, nil
}
