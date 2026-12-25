#include "textflag.h"

// The functions of libSystem that users_darwin.go calls, as in
// procs_darwin.s.

TEXT libc_getpwnam_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getpwnam_r(SB)
GLOBL	·libc_getpwnam_r_trampoline_addr(SB), RODATA, $8
DATA	·libc_getpwnam_r_trampoline_addr(SB)/8, $libc_getpwnam_r_trampoline<>(SB)

TEXT libc_getpwuid_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getpwuid_r(SB)
GLOBL	·libc_getpwuid_r_trampoline_addr(SB), RODATA, $8
DATA	·libc_getpwuid_r_trampoline_addr(SB)/8, $libc_getpwuid_r_trampoline<>(SB)

TEXT libc_getgrnam_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getgrnam_r(SB)
GLOBL	·libc_getgrnam_r_trampoline_addr(SB), RODATA, $8
DATA	·libc_getgrnam_r_trampoline_addr(SB)/8, $libc_getgrnam_r_trampoline<>(SB)

TEXT libc_getgrgid_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getgrgid_r(SB)
GLOBL	·libc_getgrgid_r_trampoline_addr(SB), RODATA, $8
DATA	·libc_getgrgid_r_trampoline_addr(SB)/8, $libc_getgrgid_r_trampoline<>(SB)

TEXT libc_getgrouplist_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getgrouplist(SB)
GLOBL	·libc_getgrouplist_trampoline_addr(SB), RODATA, $8
DATA	·libc_getgrouplist_trampoline_addr(SB)/8, $libc_getgrouplist_trampoline<>(SB)

TEXT libc_getlogin_r_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_getlogin_r(SB)
GLOBL	·libc_getlogin_r_trampoline_addr(SB), RODATA, $8
DATA	·libc_getlogin_r_trampoline_addr(SB)/8, $libc_getlogin_r_trampoline<>(SB)
