.section .text,"ax"
.global _start
_start:
 li t0, 2
 bne a0, t0, fail
 andi t0, sp, 15
 bnez t0, fail
 mv s5, a1
 ld a0, 0(s5)
 la a1, expected_first
 call check_string
 ld a0, 8(s5)
 la a1, expected_hello
 call check_string
 ld t0, 16(s5)
 bnez t0, fail
 la s1, marker
 ld t0, 0(s1)
 li t1, 0x12345678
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
 mv s0, a0
 sd s0, 0(s1)
 # Bad path pointer, unknown built-in path and truncated ELF all return -1.
 li a0, 0x80000000
 li a1, 0
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, missing
 li a1, 0
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, second_path
 li a1, 0x80000000
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, bad_path
 la a1, new_argv
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, second_path
 la a1, too_many_argv
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, second_path
 la a1, long_argv
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 la a0, second_path
 la a1, bad_string_argv
 li a7, 6
 ecall
 li t0, -1
 bne a0, t0, fail
 ld t0, 0(s1)
 bne t0, s0, fail
 li a7, 2
 ecall
 bne a0, s0, fail
 la a0, message
 li a1, message_end-message
 li a7, 1
 ecall
 la a0, second_path
 la a1, new_argv
 li a7, 6
 ecall
 # Successful exec must never return to this instruction.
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
expected_first: .asciz "first"
expected_hello: .asciz "hello"
missing: .asciz "/elf/missing"
bad_path: .asciz "/elf/bad"
second_path: .asciz "/elf/second"
arg0: .asciz "second"
arg1: .asciz "done"
.balign 8
new_argv: .quad arg0, arg1, 0
too_many_argv: .quad arg0, arg1, arg0, arg1, arg0, 0
long_argv: .quad long_argument, 0
bad_string_argv: .quad 0x80000000, 0
long_argument: .fill 64, 1, 0x71
 .byte 0
message: .ascii "ELF first\n"
message_end:
.section .data,"aw"
.balign 8
marker: .quad 0x12345678
.section .bss,"aw",@nobits
.balign 8
zeros: .zero 8192
