package kb

import (
	"io"
	"os"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// CachedPages is the record of the pages not read of a file rel, from the
// first line of its entry in a library's extraction cache, the line only
// the Studio writes; ok false when the entry names none (read whole, or
// no entry: nothing is claimed).
func CachedPages(rel, cacheRoot string) (pagesread.Record, bool) {
	file, err := Resolve(ExtractRel(rel), cacheRoot)
	if err != nil {
		return pagesread.Record{}, false
	}
	f, err := os.Open(file)
	if err != nil {
		return pagesread.Record{}, false
	}
	defer f.Close()
	buf := make([]byte, pagesread.HeadLimit)
	n, _ := io.ReadFull(f, buf)
	return pagesread.FromHead(string(buf[:n]))
}
