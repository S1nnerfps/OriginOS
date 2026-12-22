.section .text,"ax"
.global _start
_start:
 li t0, 2
 bne a0, t0, fail
 ld t0, 8(a1)
 lbu s0, 0(t0)
 li t1, '3'
 bne s0, t1, fail
 lbu t1, 1(t0)
 bnez t1, fail
 addi s0, s0, -48
 la s1, block
 li s2, 0
 # Give the producer time to fill its bounded ring and block.
 li a0, 50
 call os_sleep
 mv a0, s0
 li a1, 0x80000000
 li a2, 1
 call os_read
 li t0, -1
 bne a0, t0, fail
1:
 mv a0, s0
 mv a1, s1
 li a2, 64
 call os_read
 beqz a0, eof
 bltz a0, fail
 li t0, 0
2:
 add t1, s1, t0
 lbu t1, 0(t1)
 andi t2, s2, 63
 bne t1, t2, fail
 addi s2, s2, 1
 addi t0, t0, 1
 bltu t0, a0, 2b
 j 1b
eof:
 li t0, 640
 bne s2, t0, fail
 li a0, 1
 la a1, message
 li a2, message_end-message
 call os_write
 li t0, message_end-message
 bne a0, t0, fail
 # Leave the read endpoint open: exit must drop the last reference.
 li a0, 0
 j exit
fail:
 li a0, 1
exit:
 call os_exit
 j fail
.section .rodata,"a"
message: .ascii "PIPE reader\n"
message_end:
.section .data,"aw"
.quad 0
.section .bss,"aw",@nobits
.balign 8
block: .zero 64
