#include "textflag.h"

// The functions of libc that ipc_openbsd.go calls. syscall.syscall6 takes
// the address of a trampoline, which jumps to the function.

TEXT libc_msgctl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_msgctl(SB)
GLOBL	·libc_msgctl_trampoline_addr(SB), RODATA, $8
DATA	·libc_msgctl_trampoline_addr(SB)/8, $libc_msgctl_trampoline<>(SB)

TEXT libc_msgget_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_msgget(SB)
GLOBL	·libc_msgget_trampoline_addr(SB), RODATA, $8
DATA	·libc_msgget_trampoline_addr(SB)/8, $libc_msgget_trampoline<>(SB)

TEXT libc_semctl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_semctl(SB)
GLOBL	·libc_semctl_trampoline_addr(SB), RODATA, $8
DATA	·libc_semctl_trampoline_addr(SB)/8, $libc_semctl_trampoline<>(SB)

TEXT libc_semget_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_semget(SB)
GLOBL	·libc_semget_trampoline_addr(SB), RODATA, $8
DATA	·libc_semget_trampoline_addr(SB)/8, $libc_semget_trampoline<>(SB)

TEXT libc_shmctl_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_shmctl(SB)
GLOBL	·libc_shmctl_trampoline_addr(SB), RODATA, $8
DATA	·libc_shmctl_trampoline_addr(SB)/8, $libc_shmctl_trampoline<>(SB)

TEXT libc_shmget_trampoline<>(SB),NOSPLIT,$0-0
	JMP	libc_shmget(SB)
GLOBL	·libc_shmget_trampoline_addr(SB), RODATA, $8
DATA	·libc_shmget_trampoline_addr(SB)/8, $libc_shmget_trampoline<>(SB)
