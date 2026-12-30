package gufi

import (
	"fmt"
	"strings"
	"testing"
)

// windowsLine is the command line Go on Windows gives CreateProcess for
// prog and args: each quoted as syscall.EscapeArg quotes it, joined by
// spaces.
func windowsLine(prog string, args []string) string {
	escape := func(s string) string {
		if s == "" {
			return `""`
		}
		slash, space := strings.ContainsAny(s, `"\`), strings.ContainsAny(s, " \t")
		if !slash && !space {
			return s
		}
		if !slash {
			return `"` + s + `"`
		}
		var b strings.Builder
		if space {
			b.WriteByte('"')
		}
		n := 0
		for i := 0; i < len(s); i++ {
			switch c := s[i]; c {
			case '\\':
				n++
			case '"':
				b.WriteString(strings.Repeat(`\`, n+1))
				n = 0
			default:
				n = 0
			}
			b.WriteByte(s[i])
		}
		if space {
			b.WriteString(strings.Repeat(`\`, n) + `"`)
		}
		return b.String()
	}
	parts := []string{escape(prog)}
	for _, a := range args {
		parts = append(parts, escape(a))
	}
	return strings.Join(parts, " ")
}

// windowsMax is the most characters CreateProcess takes for a command line.
const windowsMax = 32767

// A walk with five passages a file never makes gufi_query's command line
// longer than Windows takes where the walk with one fits, for a Studio
// index, GUFI's tables, and both in one walk, with MiniLM alone and with
// an endpoint model beside it: an endpoint model's vector is written once
// in such a walk (qm), not in each statement that measures with it.
func TestPassagesKeepTheCommandLineWindowsTakes(t *testing.T) {
	hexOf := func(n, seed int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "%02x", (i*7+seed)%251)
		}
		return b.String()
	}
	mini := hexOf(384*4, 3)
	minilm := []QueryVector{{Pattern: "minilm-l6-mean-int8", Hex: mini}, {Pattern: "minilm-l6-mean-int8-t%", Hex: mini}, {Pattern: "%all-MiniLM-L6-v2", Hex: mini}}
	ext := `\.db$`
	root := `C:\Users\someone\Documents\Studio\index\field-notes`
	prog := `C:\Users\someone\AppData\Local\Programs\Studio\gufi\gufi_query.exe`
	line := func(lim WalkLimits, vecs []QueryVector, passages int) string {
		if passages > 1 {
			lim.Passages, lim.PassageFiles = passages, 20
		}
		args := append([]string{"-n", "16", "-d", "\x1e", "--no-print-sql-on-err"}, OnePassStages("lynx survey tracks", lim, []string{root}, vecs, nil)...)
		return windowsLine(prog, append(args, root))
	}
	kinds := []struct {
		name                      string
		words, vec, guard, common bool
	}{{"a Studio index", true, true, false, false}, {"GUFI's tables", false, false, false, true}, {"both", true, true, true, true}}
	for _, dims := range []int{0, 384, 768, 1024, 1536} {
		vecs, endpoint := minilm, ""
		if dims > 0 {
			endpoint = hexOf(dims*4, 5)
			vecs = append(append([]QueryVector{}, minilm...), QueryVector{Pattern: "text-embedding-3-small", Hex: endpoint, K: 10})
		}
		for _, k := range kinds {
			lim := WalkLimits{Names: 10, Paths: 10, Words: 45, WordsPerDir: 15, Vectors: 10, VectorsPerDir: 3,
				StudioText: k.words, StudioVectors: k.vec, External: &ext, Guard: k.guard, CommonOnly: k.common}
			one, five := line(lim, vecs, 1), line(lim, vecs, 5)
			t.Logf("%s, endpoint model of %d dimensions: %d characters with one passage, %d with five", k.name, dims, len(one), len(five))
			if len(one) <= windowsMax && len(five) > windowsMax {
				t.Errorf("%s, endpoint %d: five passages take the command to %d characters, past Windows' %d; one takes %d", k.name, dims, len(five), windowsMax, len(one))
			}
			if dims == 0 && len(five) > windowsMax {
				t.Errorf("%s with MiniLM alone: %d characters with five passages", k.name, len(five))
			}
			if dims > 0 {
				if n := strings.Count(five, endpoint); n != 1 {
					t.Errorf("%s, endpoint %d: its vector %d times with five passages", k.name, dims, n)
				}
				if len(five) > len(one) {
					t.Errorf("%s, endpoint %d: %d characters with five passages, %d with one", k.name, dims, len(five), len(one))
				}
			}
		}
	}
}
