package extract

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	dmocr "github.com/giraffesyo/downmark/ocr"
	gpdf "github.com/giraffesyo/pdf"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// pageLimiter bounds the OCR of one document as downmark's ocr.Limit does
// (at most maxPages pages, perPage a page, total for them all from the
// first), with the same warnings, and notes each page it did not read and
// why: refused for the page or the time limit, or asked and failed. A page
// that paints no picture counts against neither limit, where ocr.Limit
// counted it: its text is nothing either way, so a document whose pages
// were all read has what ocr.Limit gave, and nothing noted.
type pageLimiter struct {
	engine   gpdf.OCR
	maxPages int
	perPage  time.Duration
	total    time.Duration

	pages     atomic.Int64
	asked     atomic.Int64 // pages asked about, pictured or not
	startOnce sync.Once
	start     time.Time
	reported  atomic.Bool

	mu     sync.Mutex
	unread map[int]pagesread.Why
}

func newPageLimiter(engine gpdf.OCR, maxPages int, perPage, total time.Duration) *pageLimiter {
	return &pageLimiter{engine: engine, maxPages: maxPages, perPage: perPage, total: total, unread: map[int]pagesread.Why{}}
}

func (l *pageLimiter) ExtractPage(ctx context.Context, req gpdf.OCRRequest) ([]gpdf.Glyph, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.asked.Add(1)
	// A page that paints no picture OCR would read has nothing to read: it
	// costs nothing, counts against no limit, and is never in the record.
	// The engine reads nothing of it (it skips pictures smaller than
	// minPicture) and starts no process.
	// One whose picture could not be read (damaged, or of a kind the
	// reader cannot decode) has something on it all the same: it takes
	// its turn, and is named as failed.
	broken := req.Page.ImageCount > len(req.Page.Images)
	if !paintsPicture(req.Page) && !broken {
		return l.engine.ExtractPage(ctx, req)
	}
	page := req.PageNumber
	l.startOnce.Do(func() { l.start = time.Now() })
	if n := l.maxPages; n > 0 && l.pages.Add(1) > int64(n) {
		l.note(page, pagesread.PageLimit)
		return l.refuse(fmt.Errorf("%w: page budget of %d reached, later pages were not read", dmocr.ErrBudget, n))
	}
	if !paintsPicture(req.Page) {
		l.note(page, pagesread.Failed)
		return nil, nil
	}
	var deadline time.Time
	if d := l.total; d > 0 {
		deadline = l.start.Add(d)
		if !time.Now().Before(deadline) {
			l.note(page, pagesread.TimeLimit)
			return l.refuse(fmt.Errorf("%w: total budget of %s spent, later pages were not read", dmocr.ErrBudget, d))
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	if d := l.perPage; d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	glyphs, err := l.engine.ExtractPage(ctx, req)
	if err != nil && len(glyphs) == 0 {
		why := pagesread.Failed
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			why = pagesread.TimeLimit
		}
		l.note(page, why)
	}
	return glyphs, err
}

// minPicture is the least width and height of an image the OCR reads, as
// downmark's tesseract engine skips smaller ones.
const minPicture = 16

// paintsPicture says whether a page paints an image the OCR reads.
func paintsPicture(p gpdf.Page) bool {
	for _, im := range p.Images {
		if min(im.Width, im.Height) >= minPicture {
			return true
		}
	}
	return false
}

// refuse reports err for the first page refused and stays quiet for the
// rest, as ocr.Limit does.
func (l *pageLimiter) refuse(err error) ([]gpdf.Glyph, error) {
	if l.reported.CompareAndSwap(false, true) {
		return nil, err
	}
	return nil, nil
}

func (l *pageLimiter) note(page int, why pagesread.Why) {
	if page < 1 {
		return
	}
	l.mu.Lock()
	l.unread[page] = why
	l.mu.Unlock()
}

// askedMore says whether more pages were asked about than the page limit,
// pictured or not: a document read whole though it did says so (the record
// read to the end), so that the look, which cannot tell the pages a build
// read without text from those it refused, leaves it.
func (l *pageLimiter) askedMore() bool { return l.maxPages > 0 && l.asked.Load() > int64(l.maxPages) }

// notRead are the pages noted, by page number.
func (l *pageLimiter) notRead() map[int]pagesread.Why {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[int]pagesread.Why, len(l.unread))
	for p, w := range l.unread {
		out[p] = w
	}
	return out
}
