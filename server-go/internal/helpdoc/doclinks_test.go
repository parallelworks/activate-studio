package helpdoc

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every link in docs/ and the README to a file of the repository names a
// file that is there, and a link to a heading names a heading of that file,
// as GitHub makes its anchors. Links written as
// https://github.com/parallelworks/activate-studio/blob/main/<path> count
// as links to <path>, since the user guide links its files that way.

var (
	mdLink      = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	repoBlob    = regexp.MustCompile(`^https://github\.com/parallelworks/activate-studio/(?:blob|tree)/main/(.+)$`)
	fence       = regexp.MustCompile("^\\s*(```|~~~)")
	headingLine = regexp.MustCompile(`^#{1,6}\s+(.*?)\s*#*\s*$`)
	htmlAnchor  = regexp.MustCompile(`<a\s+(?:name|id)="([^"]+)"`)
)

// githubSlug makes the anchor GitHub gives a heading: lower case, markup
// and punctuation dropped, spaces turned into hyphens.
func githubSlug(h string) string {
	h = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`).ReplaceAllString(h, "$1")
	h = strings.ToLower(h)
	var b strings.Builder
	for _, r := range h {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_':
			b.WriteRune(r)
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r > 127 && (isLetter(r)):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isLetter(r rune) bool {
	return strings.ContainsRune("éèàüöäçñ", r) || (r >= 0x00C0 && r <= 0x024F)
}

// anchorsOf lists the anchors of a markdown file, numbering repeats as
// GitHub does (name, name-1, name-2).
func anchorsOf(t *testing.T, path string) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	seen := map[string]int{}
	out := map[string]bool{}
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		if fence.MatchString(line) {
			in = !in
			continue
		}
		if in {
			continue
		}
		for _, m := range htmlAnchor.FindAllStringSubmatch(line, -1) {
			out[m[1]] = true
		}
		m := headingLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		s := githubSlug(m[1])
		n := seen[s]
		seen[s] = n + 1
		if n > 0 {
			s = s + "-" + itoa(n)
		}
		out[s] = true
	}
	return out
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var d []byte
	for n > 0 {
		d = append([]byte{byte('0' + n%10)}, d...)
		n /= 10
	}
	return string(d)
}

func TestDocsLinksLeadToFilesAndHeadings(t *testing.T) {
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	files = append(files, filepath.Join(root, "README.md"))
	cache := map[string]map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		in := false
		for i, line := range strings.Split(string(b), "\n") {
			if fence.MatchString(line) {
				in = !in
				continue
			}
			if in {
				continue
			}
			line = regexp.MustCompile("`[^`]*`").ReplaceAllString(line, "")
			for _, m := range mdLink.FindAllStringSubmatch(line, -1) {
				link := m[1]
				var target string
				if g := repoBlob.FindStringSubmatch(link); g != nil {
					target = filepath.Join(root, g[1])
				} else if strings.Contains(link, "://") || strings.HasPrefix(link, "mailto:") {
					continue
				} else if strings.HasPrefix(link, "#view=") {
					continue // a page of the in-app guide; web/test/helpLinks.test.tsx checks these
				} else if strings.HasPrefix(link, "#") {
					target = f + link
				} else {
					target = filepath.Join(filepath.Dir(f), link)
				}
				path, anchor, _ := strings.Cut(target, "#")
				where := filepath.Base(f) + ":" + itoa(i+1)
				if _, err := os.Stat(path); err != nil {
					t.Errorf("%s links %q: no such file", where, link)
					continue
				}
				if anchor == "" || !strings.HasSuffix(path, ".md") {
					continue
				}
				if cache[path] == nil {
					cache[path] = anchorsOf(t, path)
				}
				if !cache[path][anchor] {
					t.Errorf("%s links %q: %s has no such heading", where, link, filepath.Base(path))
				}
			}
		}
	}
}
