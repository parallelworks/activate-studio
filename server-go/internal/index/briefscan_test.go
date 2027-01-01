package index

import (
	"encoding/json"
	"testing"
)

// The brief status's scan is null when none runs, a nil one included,
// and one with no count or time while one does: never true, which the
// page cannot read.
func TestTheBriefScanIsNullOrAnObject(t *testing.T) {
	var none *sweepScan
	for _, c := range []struct {
		in   any
		want string
	}{
		{nil, "null"},
		{none, "null"},
		{false, "null"},
		{&sweepScan{Folders: 12, Since: "2026-12-22T00:00:00Z"}, `{"folders":null,"since":null}`},
		{true, `{"folders":null,"since":null}`},
	} {
		b, _ := json.Marshal(briefScan(c.in))
		if string(b) != c.want {
			t.Errorf("%#v: %s, want %s", c.in, b, c.want)
		}
	}
}
