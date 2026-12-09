package ursa

import (
	"regexp"
	"slices"
	"strings"
)

// A run reports what it is doing only as the text it prints for a terminal:
// a line for each step ("⚙️ Execution Review: Complete"), each tool call
// and its result, and panels drawn with box characters (a file's code, a
// command's output). progress makes the chat's lines of it.

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// toolMarks start the lines about a tool call.
var toolMarks = []string{"✏️", "📖", "▶", "✔", "✅", "✖", "🔎", "⚠"}

// progress is the lines of one run's output so far.
type progress struct {
	// tools: the calls are shown as calls of their own, so their lines
	// here are left out.
	tools   bool
	partial string
	inTool  bool
	last    string
}

// add takes the next of the output, which may end inside a line, and
// returns the whole lines worth showing.
func (p *progress) add(s string) []string {
	s = p.partial + s
	i := strings.LastIndexByte(s, '\n')
	if i < 0 {
		p.partial = s
		return nil
	}
	p.partial = s[i+1:]
	var out []string
	for line := range strings.SplitSeq(s[:i], "\n") {
		if l := p.line(line); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// rest is the last line, which no newline ended.
func (p *progress) rest() []string { return p.add("\n") }

func (p *progress) line(raw string) string {
	l := strings.TrimSpace(ansiRe.ReplaceAllString(raw, ""))
	if l == "" || l[0] == '|' {
		return ""
	}
	first := []rune(l)[0]
	switch first {
	case '│', '╭', '╰', '├', '┌', '└', '┃', '┏', '┗', '━':
		return ""
	case '─':
		// A rule with a title: the agent that works now.
		l = strings.Trim(l, "─ ")
		if l == "" {
			return ""
		}
		first = '─'
	}
	tool := slices.ContainsFunc(toolMarks, func(mark string) bool { return strings.HasPrefix(l, mark) })
	// A tool's line is cut at the width of a terminal, and what it ran goes
	// on in the lines after it, until a line that starts a step of its own,
	// which begins with a mark.
	if p.inTool && first < 0x80 {
		return ""
	}
	p.inTool = tool
	if tool && p.tools || l == p.last {
		return ""
	}
	p.last = l
	return l
}
