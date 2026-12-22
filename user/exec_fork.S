.section .text,"ax"
.global _start
_start:
 li a7, 2
 ecall
 mv s0, a0
 la s2, marker
 li t0, 0x12345678
 sd t0, 0(s2)
 li a7, 7
 ecall
 beqz a0, child_one
 li t0, -1
 beq a0, t0, fail
 mv s1, a0
 beq s1, s0, fail
 # Invalid status pointer must leave the zombie available for the next wait.
 li a0, 0x80000000
 li a7, 8
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, status
 li a7, 8
 ecall
 bne a0, s1, fail
 la t0, status
 lw t0, 0(t0)
 li t1, 42
 bne t0, t1, fail
 ld t0, 0(s2)
 li t1, 0x12345678
 bne t0, t1, fail
 # Child was consumed exactly once.
 li a0, 0
 li a7, 8
 ecall
 li t0, -1
 bne a0, t0, fail
 li a7, 7
 ecall
 beqz a0, child_two
 li t0, -1
 beq a0, t0, fail
 mv s1, a0
 la a0, status
 li a7, 8
 ecall
 bne a0, s1, fail
 la t0, status
 lw t0, 0(t0)
 bnez t0, fail
 # Parent exits before its third child. The kernel reaper must adopt it.
 li a7, 7
 ecall
 beqz a0, orphan
 li t0, -1
 beq a0, t0, fail
 la a0, message
 li a1, message_end-message
 li a7, 1
 ecall
 li a0, 0
 j exit
child_one:
 li a7, 2
 ecall
 beq a0, s0, fail
 li t0, 0x76543210
 sd t0, 0(s2)
 li a0, 20
 li a7, 5
 ecall
 li a0, 42
 j exit
child_two:
 la a0, second_path
 la a1, new_argv
 li a7, 6
 ecall
 j fail
orphan:
 li a0, 10
 li a7, 5
 ecall
 li a0, 7
 j exit
fail:
 li a0, 1
exit:
 li a7, 3
 ecall
 j fail
.section .rodata,"a"
second_path: .asciz "/elf/second"
arg0: .asciz "second"
arg1: .asciz "done"
.balign 8
new_argv: .quad arg0, arg1, 0
message: .ascii "FORK parent\n"
message_end:
.section .data,"aw"
.balign 8
marker: .quad 0
status: .word -1
