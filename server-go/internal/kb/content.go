package kb

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/mail"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// CachedText is kb.ts's cachedText: the text a library's extraction cache
// holds for a document or an image, without downmark's provenance line or
// a stamp line of its own, or ok false when there is none. It reads the
// cache entry only.
func CachedText(rel, cacheRoot string) (content string, truncated bool, format string, ok bool) {
	file, err := Resolve(ExtractRel(rel), cacheRoot)
	if err != nil {
		return "", false, "", false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", false, "", false
	}
	raw := DecodeUTF8(b)
	if JSTrim(raw) == "" {
		return "", false, "", false
	}
	isMarkdown := strings.HasPrefix(raw, ProvenancePrefix)
	text := raw
	switch {
	case isMarkdown:
		text = raw[strings.IndexByte(raw, '\n')+1:]
		text = strings.TrimPrefix(text, "\n")
	case strings.HasPrefix(raw, StampPrefix):
		// The stamp line is metadata; an entry with nothing after it holds
		// no text.
		nl := strings.IndexByte(raw, '\n')
		if nl < 0 {
			return "", false, "", false
		}
		text = raw[nl+1:]
		if JSTrim(text) == "" {
			return "", false, "", false
		}
	}
	format = "text"
	if isMarkdown {
		format = "markdown"
	}
	return SliceUTF16(text, MaxPreviewBytes), UTF16Len(text) > MaxPreviewBytes, format, true
}

// ReadFileContent is kb.ts's readFileContent: what the viewer shows of a
// file, as the JSON object Node answers with (its keys in Node's order).
// cacheRoot is where the library keeps extracted text.
func ReadFileContent(rel, root, cacheRoot string) (*Obj, error) {
	abs, err := Resolve(rel, root)
	if err != nil {
		return nil, err
	}
	f, err := reach.Open(root, abs)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		// A file that is not there is a 404, where Node answered a 500:
		// the viewer says it may have moved only for a 404.
		return nil, Error(404, "no such file")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, Error(400, "path is a directory")
	}
	kind := Classify(abs, false)
	out := O("path", rel, "kind", kind, "size", st.Size(), "mtime", mtimeSec(st))
	size := st.Size()
	if mail.Suffixes[strings.ToLower(ExtName(abs))] {
		// An email (Apple Mail's .emlx, or .eml) shows as its message:
		// headers and body text, read from the file itself, the way the
		// index reads it. One that does not read shows as before.
		if text, err := mail.ReadNamed(f.Path(), abs, MaxPreviewBytes+1); err == nil {
			return out.Set("kind", KindText).Set("truncated", UTF16Len(text) > MaxPreviewBytes).
				Set("content", SliceUTF16(text, MaxPreviewBytes)).Set("source", "extracted").Set("format", "text"), nil
		}
	}
	switch kind {
	case KindText:
		b, err := readHead(f.Path(), min(size, MaxPreviewBytes))
		if err != nil {
			return nil, err
		}
		return out.Set("truncated", size > MaxPreviewBytes).Set("content", DecodeUTF8(b)).Set("source", "raw"), nil
	case KindExtracted, KindImage:
		// The text the documents pass read, kept beside the index: the
		// text pass puts it in the index, which may not hold it yet, or
		// at all (the index log says why).
		if content, truncated, format, ok := CachedText(rel, cacheRoot); ok {
			out.Set("content", content).Set("truncated", truncated).Set("format", format).Set("source", "extracted").Set("textFrom", "read")
			// A scanned document read in part says which pages are
			// not in its text, from the same entry's first line.
			if rec, partial := CachedPages(rel, cacheRoot); partial {
				out.Set("pagesNotRead", O("pages", rec.Pages, "unread", rec.Unread(), "said", rec.Sentence()))
			}
			return out, nil
		}
		return out.Set("truncated", false).Set("content", nil).Set("source", "none"), nil
	case KindBinary:
		head, err := readHead(f.Path(), min(size, 65536))
		if err != nil {
			return nil, err
		}
		if looksLikeText(head) {
			preview := head
			if n := min(size, MaxPreviewBytes); n != int64(len(head)) {
				if preview, err = readHead(f.Path(), n); err != nil {
					return nil, err
				}
			}
			out.Set("kind", KindText)
			return out.Set("truncated", size > MaxPreviewBytes).Set("content", DecodeUTF8(preview)).Set("source", "raw"), nil
		}
	}
	return out.Set("truncated", false).Set("content", nil).Set("source", "none"), nil
}

// readHead reads up to n bytes from the start of a file. Node's fh.read
// into a buffer of n leaves zeros where the file was shorter (it shrank
// since its stat); so does this.
func readHead(abs string, n int64) ([]byte, error) {
	f, err := os.Open(abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, n)
	if _, err := io.ReadFull(f, buf); err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return nil, err
	}
	return buf, nil
}

// looksLikeText: no NUL and under 2% control characters other than tab,
// newline and carriage return.
func looksLikeText(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	control := 0
	for _, c := range b {
		if c == 0 {
			return false
		}
		if c < 32 && c != 9 && c != 10 && c != 13 {
			control++
		}
	}
	return float64(control)/float64(len(b)) < 0.02
}
