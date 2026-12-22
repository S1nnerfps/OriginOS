.section .text,"ax"
.global _start
_start:
 # A failed result copy must not allocate descriptors or leak pipe leases.
 li a0, 0x80000000
 call os_pipe
 li t0, -1
 bne a0, t0, fail
 la a0, fds
 call os_pipe
 bnez a0, fail
 la t0, fds
 lw s0, 0(t0)
 lw s1, 4(t0)
 li t1, 3
 bne s0, t1, fail
 li t1, 4
 bne s1, t1, fail
 la a0, fds_two
 call os_pipe
 bnez a0, fail
 la a0, fds_three
 call os_pipe
 li t0, -1
 bne a0, t0, fail
 li s6, 3
1:
 mv a0, s6
 call os_close
 bnez a0, fail
 addi s6, s6, 1
 li t0, 7
 bltu s6, t0, 1b
 # The actual pipeline reuses descriptor slots 3 and 4.
 la a0, fds
 call os_pipe
 bnez a0, fail
 la s3, block
 li t0, 0
2:
 add t1, s3, t0
 sb t0, 0(t1)
 addi t0, t0, 1
 li t1, 64
 bltu t0, t1, 2b
 mv a0, s1
 li a1, 0x80000000
 li a2, 0
 call os_write
 bnez a0, fail
 mv a0, s1
 li a1, 0x80000000
 li a2, 1
 call os_write
 li t0, -1
 bne a0, t0, fail
 call os_fork
 beqz a0, child
 li t0, -1
 beq a0, t0, fail
 mv s2, a0
 mv a0, s0
 call os_close
 bnez a0, fail
 li s4, 10
3:
 mv a0, s1
 mv a1, s3
 li a2, 64
 call os_write
 li t0, 64
 bne a0, t0, fail
 addi s4, s4, -1
 li t0, 5
 bne s4, t0, 4f
 # After filling the ring, let the reader drain it and actually block.
 li a0, 30
 call os_sleep
4:
 bnez s4, 3b
 mv a0, s1
 call os_close
 bnez a0, fail
 la a0, status
 call os_wait
 bne a0, s2, fail
 la t0, status
 lw t0, 0(t0)
 bnez t0, fail
 # dup owns a distinct reference; removing the last reader makes write fail.
 la a0, fds
 call os_pipe
 bnez a0, fail
 li a0, 3
 call os_close
 bnez a0, fail
 li a0, 4
 call os_dup
 li t0, 3
 bne a0, t0, fail
 li a0, 4
 call os_close
 bnez a0, fail
 li a0, 3
 mv a1, s3
 li a2, 1
 call os_write
 li t0, -1
 bne a0, t0, fail
 li a0, 3
 call os_close
 bnez a0, fail
 li a0, 3
 call os_close
 li t0, -1
 bne a0, t0, fail
 li a0, 1
 la a1, message
 li a2, message_end-message
 call os_write
 li t0, message_end-message
 bne a0, t0, fail
 li a0, 0
 j exit
child:
 mv a0, s1
 call os_close
 bnez a0, fail
 la a0, reader_path
 la a1, reader_argv
 call os_exec
fail:
 li a0, 1
exit:
 call os_exit
 j fail
.section .rodata,"a"
reader_path: .asciz "/elf/reader"
arg0: .asciz "reader"
arg1: .asciz "3"
.balign 8
reader_argv: .quad arg0, arg1, 0
message: .ascii "PIPE parent\n"
message_end:
.section .data,"aw"
.balign 8
fds: .word 0,0
fds_two: .word 0,0
fds_three: .word 0,0
status: .word -1
.section .bss,"aw",@nobits
.balign 8
block: .zero 64
