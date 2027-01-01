#include "textflag.h"

// trampoline(first, bits, fn) is called as Windows calls a function: its
// arguments are in R0, R1 and R2. It puts the fraction where Windows looks
// for the first one, D0 (F0 to Go), and goes on to fn, which returns to the
// trampoline's caller.
TEXT trampoline<>(SB),NOSPLIT|NOFRAME,$0-0
	FMOVD	R1, F0
	JMP	(R2)

GLOBL	·trampolineAddr(SB), RODATA, $8
DATA	·trampolineAddr(SB)/8, $trampoline<>(SB)
