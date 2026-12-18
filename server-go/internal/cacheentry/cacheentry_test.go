package cacheentry

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const stamp = "<!-- studio source 4096 1700000000000000000 1700000000000000001 " +
	"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08 -->"

// An entry with a stamp line and text worth compressing is written with
// the line plain and the text compressed, and decodes to exactly the plain
// entry it stands for, whatever its first line holds.
func TestACompressedEntryDecodesToThePlainOne(t *testing.T) {
	body := strings.Repeat("The quarterly report names the okapi keeper. ", 200)
	for name, text := range map[string]string{
		"plain text":       stamp + "\n" + body,
		"downmark":         "<!-- extracted by downmark 0.10.0 --> " + stamp + "\n\n# Report\n" + body,
		"windows newlines": stamp + "\r\n" + strings.ReplaceAll(body, ". ", ".\r\n"),
	} {
		out := Compress(text)
		if len(out) >= len(text)/4 {
			t.Errorf("%s: %d bytes of %d", name, len(out), len(text))
		}
		line := string(out[:bytes.IndexByte(out, '\n')])
		if enc, n := Encoding(out); enc != Br || n != int64(len(text)-len(text[:strings.IndexByte(text, '\n')+1])) {
			t.Errorf("%s: encoding %q, length %d: %q", name, enc, n, line)
		}
		if n, ok := Size(out); !ok || n != int64(len(text)) {
			t.Errorf("%s: Size %d, want %d", name, n, len(text))
		}
		if !strings.Contains(line, StampPrefix) || !strings.HasSuffix(strings.TrimSuffix(line, "\r"), StampEnd) {
			t.Errorf("%s: first line %q", name, line)
		}
		got, err := Decode(out)
		if err != nil || string(got) != text {
			t.Errorf("%s: decoded %d bytes (%v), want the plain entry", name, len(got), err)
		}
		file := filepath.Join(t.TempDir(), "e.txt")
		os.WriteFile(file, out, 0o600)
		for _, n := range []int{10, len(line) + 1, len(line) + 40, len(text), len(text) + 100} {
			head, err := Head(file, n)
			if want := text[:min(n, len(text))]; err != nil || string(head) != want {
				t.Errorf("%s: Head(%d) = %q (%v), want %q", name, n, head, err, want)
			}
		}
	}
}

// What is not worth compressing, or has no stamp line to say it is, is
// written as it is, and read as it is.
func TestAnEntryNotWorthCompressingStaysPlain(t *testing.T) {
	long := strings.Repeat("abc ", 500)
	for name, text := range map[string]string{
		"short":    stamp + "\nthe okapi",
		"no stamp": long,
		"empty":    stamp + "\n",
		"incompressible": stamp + "\n" + func() string {
			b := make([]byte, 2000)
			rand.Read(b)
			return string(b)
		}(),
	} {
		if out := Compress(text); string(out) != text {
			t.Errorf("%s: written as %d bytes, not as it is", name, len(out))
		}
		if got, err := Decode([]byte(text)); err != nil || string(got) != text {
			t.Errorf("%s: read as %q (%v)", name, got, err)
		}
	}
	// A stamp that already names an encoding is not compressed again.
	text := strings.Replace(stamp, " -->", " br 10 -->", 1) + "\n" + long
	if out := Compress(text); string(out) != text {
		t.Error("an entry whose stamp names an encoding was compressed again")
	}
}

// An encoding this version does not know is no text, not its bytes.
func TestAnUnknownEncodingIsNoText(t *testing.T) {
	b := []byte(strings.Replace(stamp, " -->", " zstd 9 -->", 1) + "\n\x28\xb5\x2f\xfd")
	if _, err := Decode(b); !errors.Is(err, ErrEncoding) {
		t.Errorf("Decode: %v", err)
	}
	file := filepath.Join(t.TempDir(), "e.txt")
	os.WriteFile(file, b, 0o600)
	if _, err := Head(file, 100); !errors.Is(err, ErrEncoding) {
		t.Errorf("Head: %v", err)
	}
}
