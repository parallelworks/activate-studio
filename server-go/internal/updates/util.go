package updates

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/state"
)

// Brief is a snapshot without its file list, as the status shows it.
type Brief struct {
	ID     string  `json:"id"`
	From   string  `json:"from"`
	To     *string `json:"to"`
	Reason string  `json:"reason"`
	Format int     `json:"format"`
	At     string  `json:"at"`
}

func brief(s state.Snapshot) Brief {
	return Brief{ID: s.ID, From: s.From, To: s.To, Reason: s.Reason, Format: s.Format, At: s.At}
}

func strp(s string) *string { return &s }

// writeRename writes file through a temporary file renamed over it.
func writeRename(file string, b []byte) error {
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// sizeText is a size as the Studio's pages show it (the ui's formatBytes):
// counted in 1024s, as 512 B, 1.5 KB or 140.69 MB, with at most two
// decimals, so a size the updater says reads the same as on the page.
func sizeText(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	if n < 1 {
		return "0 B"
	}
	v, i := float64(n), 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	s := strconv.FormatFloat(math.Round(v*100)/100, 'f', -1, 64)
	whole, frac, _ := strings.Cut(s, ".")
	for j := len(whole) - 3; j > 0; j -= 3 {
		whole = whole[:j] + "," + whole[j:]
	}
	if frac != "" {
		whole += "." + frac
	}
	return whole + " " + units[i]
}
