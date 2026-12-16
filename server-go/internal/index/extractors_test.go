package index

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/office"
)

// The readers report says what LibreOffice is used for on this Studio.
func TestTheReportSaysWhatLibreOfficeReads(t *testing.T) {
	getProbe()
	was := *probe
	t.Cleanup(func() { *probe = was; office.SetAlone(false) })
	probe.soffice = "/usr/bin/soffice"
	for _, c := range []struct {
		alone    bool
		off      string
		old, odf bool
	}{{true, "", true, true}, {true, "off", true, true}, {false, "", false, true}, {false, "off", false, false}} {
		office.SetAlone(c.alone)
		t.Setenv(office.PagesEnv, c.off)
		r := ExtractorReportFor(ReaderOptions{Documents: true, LegacyOffice: true}, "")
		for _, f := range r.Formats {
			want, named := map[string]bool{".doc": c.old, ".xls": c.old, ".ppt": c.old, ".odt, .ods, .odp": c.odf}[f.Formats]
			if !named {
				continue
			}
			if got := strings.Contains(f.Note, "LibreOffice"); got != want || !f.OK {
				t.Errorf("%+v %s: %s", c, f.Formats, f.Note)
			}
		}
		for _, e := range r.Extractors {
			if e.Name == "LibreOffice" && strings.Contains(e.Covers, ".doc,") != c.old {
				t.Errorf("%+v: %+v", c, e)
			}
		}
	}
}
