package extract

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/cfb"
	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

// UnreadMax is how many unread files a pass names; the rest are counted.
const UnreadMax = 50

// Unread is a file a pass could not read, and why in a few plain words.
type Unread struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// The reasons a file could not be read, as a library's card says them.
// Otherwise the reader's own message is said.
const (
	ReasonPassword = "password protected"
	ReasonDownload = "could not be downloaded from the provider"
	ReasonFormat   = "a format the Studio cannot read"
	ReasonTooLarge = "too large"
	ReasonTimeout  = "timed out"
	ReasonNoText   = "no text found"
	ReasonDenied   = "no permission to open it"
)

// ErrDownload is a file online only whose download failed.
var ErrDownload = errors.New("could not be downloaded")

// ReasonFor says why the file at path, which could not be read with err,
// was not read. path is the file itself, not a staged copy.
func ReasonFor(path string, err error) string {
	switch {
	case errors.Is(err, ErrDownload) || dataless.Still(path):
		return ReasonDownload
	case locked(path):
		return ReasonPassword
	}
	if err == nil {
		return ReasonNoText
	}
	var no *office.Refused
	if errors.As(err, &no) {
		return no.Reason
	}
	msg := strings.ToLower(err.Error())
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch {
	case errors.Is(err, fs.ErrPermission) || has("permission denied", "operation not permitted", "access is denied"):
		return ReasonDenied
	case has("password", "encrypted"):
		return ReasonPassword
	case errors.Is(err, context.DeadlineExceeded) || has("timed out", "deadline exceeded"):
		return ReasonTimeout
	case errors.Is(err, errTooLarge) || has("too large", "input limit"):
		return ReasonTooLarge
	case errors.Is(err, errNoText):
		return ReasonNoText
	case has("not a zip", "not a valid zip", "stream is missing", "unsupported", "unknown format", "not a pdf", "invalid header"):
		return ReasonFormat
	}
	return ownMessage(err.Error())
}

// ownMessage is a reader's message as a reason: its last line, short.
func ownMessage(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	m := strings.TrimSpace(lines[len(lines)-1])
	if utf8.RuneCountInString(m) > 160 {
		m = string([]rune(m)[:159]) + "…"
	}
	return m
}

// locked says whether a document is kept behind a password: an Office
// file saved with one is a compound file holding an EncryptedPackage
// stream, and an OpenDocument file's manifest names its encryption. A
// PDF's readers say so themselves.
func locked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	switch {
	case bytes.Equal(head, []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}):
		c, err := cfb.Open(f, st.Size())
		return err == nil && c.Has("EncryptedPackage")
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		z, err := zip.NewReader(f, st.Size())
		if err != nil {
			return false
		}
		m, err := z.Open("META-INF/manifest.xml")
		if err != nil {
			return false
		}
		defer m.Close()
		b, _ := io.ReadAll(io.LimitReader(m, 1<<20))
		return bytes.Contains(b, []byte("encryption-data"))
	}
	return false
}
