package extract

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/parallelworks/activate-studio/server-go/internal/dataless"
)

// StageMax is the largest file staged; a bigger one is read where it is.
const StageMax = 1 << 30

// stageBuffer is the size of each read of a staged copy.
const stageBuffer = 4 << 20

// checksOnline says whether a pass looks for files that are online only:
// where there can be any, and they are not to be read.
func (x *Extractor) checksOnline() bool { return !x.opt.Download && dataless.Possible() }

// onlineOnly says whether src is a placeholder left unread.
func (x *Extractor) onlineOnly(src string, st os.FileInfo) bool {
	return x.checksOnline() && dataless.Is(src, st)
}

// SetDownload sets Options.Download, before a pass.
func (x *Extractor) SetDownload(on bool) { x.opt.Download = on }

// SetStage turns staging on or off (Options.Stage), before a pass.
func (x *Extractor) SetStage(on bool) { x.opt.Stage = on }

// local is where a reader reads src from, and what to call when done.
// With Options.Stage it is a copy in a temporary folder of this computer,
// made by one sequential read: on a network share every read the client
// does not have cached is a round trip, and the readers of PDFs and of
// Office and OpenDocument files (zip archives) seek back and forth. The
// copy keeps the file's name, which picks its reader. Where it cannot be
// made the file is read in place. A file online only, to be downloaded
// (Options.Download), is copied too, whatever Stage says: the copy is
// its download, and an error then is the download's (ErrDownload).
func (x *Extractor) local(src string, st os.FileInfo) (string, func(), error) {
	none := func() {}
	online := x.opt.Download && dataless.Possible() && dataless.Is(src, st)
	if !x.opt.Stage && !online || st.Size() > StageMax {
		return src, none, nil
	}
	if online {
		if err := dataless.Fetch(src); err != nil {
			return src, none, fmt.Errorf("%w: %v", ErrDownload, err)
		}
	}
	dir, err := os.MkdirTemp("", "studio-stage-")
	if err != nil {
		x.log("stage %s: %v", src, err)
		return src, none, nil
	}
	done := func() { os.RemoveAll(dir) }
	dst := filepath.Join(dir, filepath.Base(src))
	if err := copyWhole(src, dst); err != nil {
		done()
		if online {
			return src, none, fmt.Errorf("%w: %v", ErrDownload, err)
		}
		x.log("stage %s: %v", src, err)
		return src, none, nil
	}
	os.Chtimes(dst, st.ModTime(), st.ModTime())
	return dst, done, nil
}

func copyWhole(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	// Plain reads of stageBuffer each: the copy_file_range and splice paths
	// os.File takes on Linux read a share in small pieces.
	if _, err := io.CopyBuffer(struct{ io.Writer }{out}, struct{ io.Reader }{in}, make([]byte, stageBuffer)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
