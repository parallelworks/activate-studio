//go:build darwin

package dataless

import (
	"os"
	"syscall"
)

const native = true

// sfDataless is SF_DATALESS in <sys/stat.h>.
const sfDataless = 0x40000000

func flagged(st os.FileInfo) bool {
	s, ok := st.Sys().(*syscall.Stat_t)
	return ok && s.Flags&sfDataless != 0
}

func marked(string) bool { return false }

func xattrValue(string, string) string { return "" }
