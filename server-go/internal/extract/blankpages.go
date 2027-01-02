package extract

import (
	"context"
	"os"

	gpdf "github.com/giraffesyo/pdf"
)

// hasSomething says whether a PDF page has something on it that OCR could
// read: text (invisible text too, as a scan's text layer), an image, a
// path or shading it paints, in its content or the forms it uses, an
// annotation, or content that could not be read to its end. A page with
// none of these has nothing to read: it is not read with OCR and is never
// in the record of the pages not read.
func hasSomething(p gpdf.Page) bool {
	return len(p.Glyphs) > 0 || p.ImageCount > 0 || p.PaintCount > 0 || len(p.Annotations) > 0 || len(p.Warnings) > 0
}

// pagesWithSomething is, for each page of a PDF from 1, whether it has
// something on it (hasSomething); ok is false where the PDF reader cannot
// read the document, or gives another count of pages than pages, and then
// every page is read as before. Only the text layer is read, no image.
func pagesWithSomething(ctx context.Context, src string, pages int) (some []bool, ok bool) {
	f, err := os.Open(src)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, false
	}
	guard(func() error {
		doc, err := gpdf.ExtractWithOptions(ctx, f, st.Size(), gpdf.Options{Concurrency: 1, IncludeAnnotations: true})
		if err != nil || doc.PageCount != pages || len(doc.Pages) != pages {
			return err
		}
		got := make([]bool, pages+1)
		for _, p := range doc.Pages {
			if p.Number >= 1 && p.Number <= pages {
				got[p.Number] = hasSomething(p)
			}
		}
		some = got
		return nil
	})
	return some, some != nil
}
