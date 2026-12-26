#include "textflag.h"

// The functions of libSystem that logins_darwin.go calls, as in
// procs_darwin.s.

TEXT libc_setutxent_wtmp_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_setutxent_wtmp(SB)
GLOBL	·libc_setutxent_wtmp_trampoline_addr(SB), RODATA, $8
DATA	·libc_setutxent_wtmp_trampoline_addr(SB)/8, $libc_setutxent_wtmp_trampoline<>(SB)

TEXT libc_getutxent_wtmp_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getutxent_wtmp(SB)
GLOBL	·libc_getutxent_wtmp_trampoline_addr(SB), RODATA, $8
DATA	·libc_getutxent_wtmp_trampoline_addr(SB)/8, $libc_getutxent_wtmp_trampoline<>(SB)

TEXT libc_endutxent_wtmp_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_endutxent_wtmp(SB)
GLOBL	·libc_endutxent_wtmp_trampoline_addr(SB), RODATA, $8
DATA	·libc_endutxent_wtmp_trampoline_addr(SB)/8, $libc_endutxent_wtmp_trampoline<>(SB)

TEXT libc_memcpy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_memcpy(SB)
GLOBL	·libc_memcpy_trampoline_addr(SB), RODATA, $8
DATA	·libc_memcpy_trampoline_addr(SB)/8, $libc_memcpy_trampoline<>(SB)
