# Single hart QEMU virt CLINT: mtime=10 MHz, 100000 counts per 10 ms tick.
# M-mode forwards a hardware MTI to delegated SSIP. No user stack is touched.
.section .text.origin_timer,"ax"
.balign 4
.global origin_timer_init
origin_timer_init:
 la t0, origin_machine_scratch
 csrw mscratch, t0
 la t0, origin_machine_timer
 csrw mtvec, t0
 li t0, 0x200bff8
 ld t1, 0(t0)
 li t2, 100000
 add t1, t1, t2
 li t0, 0x2004000
 sd t1, 0(t0)
 li t0, 2
 csrs mideleg, t0
 li t0, 128
 csrs mie, t0
 ret

.balign 4
origin_machine_timer:
 csrrw a0, mscratch, a0
 sd a1, 0(a0)
 sd a2, 8(a0)
 sd a3, 16(a0)
 # Only MTI is enabled for M-mode. Synchronous faults are fatal, not ticks.
 csrr a1, mcause
 li a2, 0x8000000000000007
 bne a1, a2, origin_machine_fault
 li a1, 0x200bff8
 ld a2, 0(a1)
 li a3, 100000
 add a2, a2, a3
 li a1, 0x2004000
 sd a2, 0(a1)
 li a1, 2
 csrs mip, a1
 ld a1, 0(a0)
 ld a2, 8(a0)
 ld a3, 16(a0)
 csrrw a0, mscratch, a0
 mret
origin_machine_fault:
 li a1, 0x100000
 li a2, 0x13333
 sw a2, 0(a1)
1: wfi
 j 1b

.section .bss.origin_machine_scratch,"aw",@nobits
.balign 16
origin_machine_scratch:
 .skip 32
