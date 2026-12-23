#include "abi.h"
.section .text,"ax"
/* The RV64 calling convention already places arguments in a0..a5.
   The kernel uses a7 for the call number and returns the result in a0. */
.macro SYSCALL name, number
.global \name
\name:
 li a7, \number
 ecall
 ret
.endm
SYSCALL os_getpid, SYS_GETPID
SYSCALL os_yield, SYS_YIELD
SYSCALL os_sleep, SYS_SLEEP
SYSCALL os_exec, SYS_EXEC
SYSCALL os_fork, SYS_FORK
SYSCALL os_task_fork, SYS_TASK_FORK
SYSCALL os_wait, SYS_WAIT
SYSCALL os_pipe, SYS_PIPE
SYSCALL os_read, SYS_READ
SYSCALL os_write, SYS_WRITE
SYSCALL os_close, SYS_CLOSE
SYSCALL os_dup, SYS_DUP
SYSCALL os_open, SYS_OPEN
SYSCALL os_mkdir, SYS_MKDIR
SYSCALL os_unlink, SYS_UNLINK
SYSCALL os_fstat, SYS_FSTAT
SYSCALL os_readdir, SYS_READDIR
SYSCALL os_seek, SYS_SEEK
SYSCALL os_dup2, SYS_DUP2
SYSCALL os_shutdown, SYS_SHUTDOWN
SYSCALL os_info, SYS_INFO
SYSCALL os_relay, SYS_RELAY
SYSCALL os_display, SYS_DISPLAY
.global os_exit
os_exit:
 li a7, SYS_EXIT
 ecall
1: j 1b
