package extract

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/giraffesyo/downmark"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

const sofficeTimeout = 180 * time.Second

// Legacy reads a file through LibreOffice, as enrich.py's extract_legacy
// does: converted to its OOXML counterpart (LegacySuffixes), then read with
// the flat OOXML reader. What LibreOffice is given, and with which settings,
// is internal/office's. A web page saved under an Office name is read here.
// "" without LibreOffice, with why a document is not converted, if so.
func (x *Extractor) Legacy(ctx context.Context, path string) (string, error) {
	target := LegacySuffixes[Suffix(path)]
	if target == "" {
		return "", nil
	}
	in, err := os.Open(path)
	if err != nil {
		return "", nil
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return "", nil
	}
	if office.KindOf(office.Head(in)) == office.HTML {
		return x.webPage(ctx, in, st.Size()), nil
	}
	if x.opt.Soffice == "" {
		return "", nil
	}
	select {
	case x.converts <- struct{}{}:
	case <-ctx.Done():
		return "", nil
	}
	defer func() { <-x.converts }()
	run, err := office.Prepare(ctx, x.opt.Soffice, path, in, st.Size(), target)
	if err != nil {
		return "", err
	}
	defer run.Done()
	cmd, hctx, cancel := helper(ctx, sofficeTimeout, x.opt.Soffice, run.Args...)
	cmd.Env = append(cmd.Env, run.Env...)
	defer cancel()
	if err := cmd.Run(); err != nil && hctx.Err() != nil {
		return "", nil
	}
	made := run.Out()
	if made == "" {
		return "", nil
	}
	f, err := os.Open(made)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil {
		return "", nil
	}
	switch target {
	case "docx":
		return ooxmlDocx(f, st.Size()), nil
	case "pptx":
		return ooxmlPptx(f, st.Size()), nil
	default:
		return ooxmlXlsx(f, st.Size()), nil
	}
}

// webPage is the text of a web page, by downmark's reader, which opens
// nothing the page names.
func (x *Extractor) webPage(ctx context.Context, in io.ReaderAt, size int64) string {
	if size > MaxInputBytes {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, DocumentTimeout)
	defer cancel()
	text := ""
	_ = guard(func() error {
		res, err := x.engineFor(false).Convert(ctx, io.NewSectionReader(in, 0, size), downmark.StreamInfo{Extension: ".html"})
		if err == nil {
			text = pytext.JSONSafe(res.Markdown)
		}
		return err
	})
	return text
}
