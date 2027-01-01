package reach

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func openQuiet(abs string) (*os.File, error) { return os.Open(abs) }

// placeOf is GetFinalPathNameByHandle, as a path is usually written.
func placeOf(f *os.File) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			p := windows.UTF16ToString(buf[:n])
			if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
				return `\\` + rest, nil
			}
			return strings.TrimPrefix(p, `\\?\`), nil
		}
		buf = make([]uint16, n+1)
	}
}
