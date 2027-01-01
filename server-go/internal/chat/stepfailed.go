package chat

import (
	"regexp"
	"strconv"
	"strings"
)

// stepFailed says whether a piko step failed, from its result in piko's
// words. piko sends no isError for a call of its own tools that failed, and
// its history has none, so the words are the record. pw v8.6.0 and piko's
// source give, for a call that failed:
//
//   - "Error executing <tool>: <why>" where the tool ended with an error:
//     wrong arguments, a folder that is not there, permission denied, a full
//     or read-only file system.
//   - "Error: <why>" where piko did not run it: an edit whose old text is not
//     in the file, a refusal, an unknown tool.
//   - Bash: a line "Exit code: N" for a command that ended with an error, the
//     last one, or followed only by the notice piko puts after a result it
//     cut to its limit (50 KB: its head, "... N bytes omitted ...", its tail,
//     then "... output truncated to 50KB ..." and where the whole is saved).
//   - WebFetch: "Error fetching URL: ..." or "HTTP 404: ...".
//   - GrepSearch: "ripgrep error (exit N): ...".
//
// A command's own output is given as it printed it, so it can begin with the
// word Error and still have gone through. piko's own words for a Bash call it
// did not run are one line with no line end, and a command's lines end with
// one: that tells them apart. ReadFile numbers each line and WebFetch puts
// "HTTP 200" first, so a file or page that begins with Error is no failure.
// A Studio tool that refused says "Tool error:" (failedResult).
//
// web/src/pwcode/stepFailed.ts reads the same words.
func stepFailed(name, result string) bool {
	switch name {
	case "Bash":
		if bashExitCode.MatchString(result) {
			return true
		}
		return !strings.Contains(result, "\n") && (strings.HasPrefix(result, "Error:") || errorExecuting.MatchString(result))
	case "WebFetch":
		if strings.HasPrefix(result, "Error ") {
			return true
		}
		if m := httpStatus.FindStringSubmatch(result); m != nil {
			code, _ := strconv.Atoi(m[1])
			return code >= 400
		}
		return false
	case "GrepSearch":
		if strings.HasPrefix(result, "ripgrep error (exit ") {
			return true
		}
	}
	return failedResult(result) || errorExecuting.MatchString(result)
}

var (
	errorExecuting = regexp.MustCompile(`^Error executing \S+: `)
	bashExitCode   = regexp.MustCompile(`(?:^|\n)Exit code: -?\d+(?:\n\n\.\.\. output truncated to \d+KB \.\.\.\n\n(?:Full output saved to: [^\n]*\nUse ReadFile with offset/limit to inspect it\.|Use a narrower tool call to inspect the omitted content\.))?$`)
	httpStatus     = regexp.MustCompile(`^HTTP (\d+)`)
)
