.section .text,"ax"
.global _start
_start:
 li t0, 2
 bne a0, t0, fail
 andi t0, sp, 15
 bnez t0, fail
 mv s5, a1
 ld a0, 0(s5)
 la a1, expected_second
 call check_string
 ld a0, 8(s5)
 la a1, expected_done
 call check_string
 ld t0, 16(s5)
 bnez t0, fail
 la t0, marker
 ld t0, 0(t0)
 li t1, 0x76543210
 bne t0, t1, fail
 la t0, zeros
 li t1, 1024
1:
 ld t2, 0(t0)
 bnez t2, fail
 addi t0, t0, 8
 addi t1, t1, -1
 bnez t1, 1b
 li a7, 2
 ecall
 beqz a0, fail
 # The ELF image continues to support scheduling after exec.
 li a7, 4
 ecall
 la a0, message
 li a1, message_end-message
 li a7, 1
 ecall
 li t0, message_end-message
 bne a0, t0, fail
 li a0, 0
 li a7, 3
 ecall
fail:
 li a0, 1
 li a7, 3
 ecall
 j fail
check_string:
 lbu t0, 0(a0)
 lbu t1, 0(a1)
 bne t0, t1, fail
 beqz t0, 1f
 addi a0, a0, 1
 addi a1, a1, 1
 j check_string
1: ret
.section .rodata,"a"
expected_second: .asciz "second"
expected_done: .asciz "done"
message: .ascii "ELF exec second\n"
message_end:
.section .data,"aw"
.balign 8
marker: .quad 0x76543210
.section .bss,"aw",@nobits
.balign 8
zeros: .zero 8192
