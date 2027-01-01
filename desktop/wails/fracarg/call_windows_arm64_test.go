package fracarg

import (
	"syscall"
	"testing"
)

// llround, of Windows' own C library, takes a fraction alone, so it reads the
// floating point register Call fills, and answers the nearest whole number.
func TestAFractionReachesTheFunctionCalled(t *testing.T) {
	llround := syscall.NewLazyDLL("ucrtbase.dll").NewProc("llround")
	if err := llround.Find(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		x    float64
		want int64
	}{{1234.4, 1234}, {0.5, 1}, {-7.25, -7}, {1.25e9, 1250000000}, {0, 0}} {
		for range 1000 {
			if got := int64(Call(llround.Addr(), 0, c.x)); got != c.want {
				t.Fatalf("llround(%g) = %d, want %d", c.x, got, c.want)
			}
		}
	}
	// What this package is for: a plain call with the same bits. Once Go
	// passes them in the floating point register too, Call can be one.
	const bits = 0x40934999_9999999a // 1234.4
	if got, _, _ := syscall.SyscallN(llround.Addr(), 0, bits); int64(got) == 1234 {
		t.Error("a plain call passed the fraction: fracarg is not needed any more")
	} else {
		t.Logf("a plain call: llround(1234.4) = %d", int64(got))
	}
}
