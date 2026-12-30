package chat

import "regexp"

// modeRefusedRe is a step piko refused because of the chat's own
// permission mode, by piko's words: piko gives these refusals no code. The
// words are the same in piko 0.9.0 (pw v8.3.0, the oldest the Studio
// offers) through 0.18.1, and pw v8.6.0 sends them as the step's result:
//
//   - permissions/engine.go: "<tool> is not available in read-only mode"
//   - permissions/plan_mode.go: "<tool> is not available in plan mode", and
//     "plan mode only allows edits to plan files (...)"
//   - permissions/bash_validation.go: "read-only mode allows only
//     non-mutating shell commands (...)", the same for plan
//
// The tool runner puts "Error: " before each (piko/tools.go).
// web/src/pwcode/modeRefused.ts reads the same words.
var modeRefusedRe = regexp.MustCompile(`^Error: (?:\S+ is not available in (read-only|plan) mode|(read-only|plan) mode allows only non-mutating shell commands|(plan) mode only allows edits to plan files)`)

// modeRefused is the mode, "read-only" or "plan", that refused a step with
// this result; "" for any other result.
func modeRefused(result string) string {
	g := modeRefusedRe.FindStringSubmatch(result)
	for _, m := range g[min(1, len(g)):] {
		if m != "" {
			return m
		}
	}
	return ""
}
