package kb

import (
	"strings"
	"testing"
)

// A zip's limit is said with its comma, as people write the number.
func TestZipLimitWords(t *testing.T) {
	if !strings.Contains(errTooBig.Error(), "over 50,000 files or 8 GB") {
		t.Errorf("errTooBig = %q", errTooBig.Error())
	}
	if got := errSelectionTooBig(zipMaxFiles, 8, "").Error(); !strings.Contains(got, "over 50,000 files") {
		t.Errorf("selection: %q", got)
	}
}
