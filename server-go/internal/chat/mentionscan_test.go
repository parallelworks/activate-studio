package chat

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// mentionTable is testdata/mentions.json, which the page's test reads too
// (web/test/mentionScan.test.ts), so both readers take the same text the
// same way.
type mentionTable struct {
	Libraries []struct {
		ID, Label string
	}
	Read []struct {
		Why, Text string
		Tokens    []struct{ Raw, Path, Lib string }
	}
	Write []struct{ Name, Written string }
	Links []struct{ Why, Text, Path, Lib string }
}

func readMentionTable(t *testing.T) mentionTable {
	t.Helper()
	b, err := os.ReadFile("testdata/mentions.json")
	if err != nil {
		t.Fatal(err)
	}
	var tb mentionTable
	if err := json.Unmarshal(b, &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestMentionsAsTheTableReadsThem(t *testing.T) {
	tb := readMentionTable(t)
	names := map[string][]string{}
	for _, l := range tb.Libraries {
		names[l.ID] = []string{l.Label}
	}
	for _, c := range tb.Read {
		spans := mentionSpans(c.Text)
		got := mentionsUpTo(c.Text, names, -1)
		if len(spans) != len(c.Tokens) || len(got) != len(c.Tokens) {
			t.Errorf("%s: %q gave %d tokens (%d files), want %d", c.Why, c.Text, len(spans), len(got), len(c.Tokens))
			continue
		}
		for i, w := range c.Tokens {
			if raw := c.Text[spans[i].start:spans[i].end]; raw != w.Raw {
				t.Errorf("%s: token %d is %q, want %q", c.Why, i, raw, w.Raw)
			}
			if got[i].path != w.Path || got[i].lib != w.Lib {
				t.Errorf("%s: token %d names %q in %q, want %q in %q", c.Why, i, got[i].path, got[i].lib, w.Path, w.Lib)
			}
		}
	}
	// What the page writes reads back as the name, and again as sent.
	for _, c := range tb.Write {
		text := "see @[" + c.Written + "] now"
		got := mentionsUpTo(text, nil, -1)
		if len(got) != 1 || got[0].path != c.Name {
			t.Errorf("%q written %q reads %#v", c.Name, c.Written, got)
		}
	}
	for _, c := range tb.Links {
		got := mentionsUpTo(c.Text, nil, -1)
		if len(got) != 1 || got[0].path != c.Path || got[0].lib != c.Lib {
			t.Errorf("%s: %q reads %#v, want %q in %q", c.Why, c.Text, got, c.Path, c.Lib)
		}
	}
}

// A harness (piko) reads the person's words as they are. Where a link of
// them is written with backslashes it is told the files by their paths as
// the library has them, after the words; a token without backslashes holds
// its path as it is, and nothing is added.
func TestAHarnessIsToldTheFilesOfLinksWrittenWithBackslashes(t *testing.T) {
	f := &fakeHarness{relays: true}
	m, base, _ := withHarness(t, f)
	f.run = says("Read.")
	c := m.Conv.Create(nil, "")
	askIt(t, base, c.ID, "u1", `Compare @[a\]b.txt] with @[o'neil's [draft] (v2).txt]`, map[string]any{"harnessAgent": "execute"})
	want := `Compare @[a\]b.txt] with @[o'neil's [draft] (v2).txt]` + "\n\n" + `(The files the @[...] links above name, as the library has them: "a]b.txt"; "o'neil's [draft] (v2).txt".)`
	if len(f.sent) != 1 || !strings.HasSuffix(f.sent[0].Text, want) {
		t.Fatalf("sent %q", f.sent)
	}
	got := m.Conv.Get(c.ID)
	last := got.Messages[len(got.Messages)-1]
	askIt(t, base, c.ID, "u2", `And @[o'neil's [draft] (v2).txt]`, map[string]any{"parentMessageId": last.ID, "engine": nil})
	if len(f.sent) != 2 || f.sent[1].Text != `And @[o'neil's [draft] (v2).txt]` {
		t.Errorf("the next message: %q", f.sent[1].Text)
	}
}
