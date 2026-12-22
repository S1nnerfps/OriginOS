.section .text.origin_supervisor,"ax"
.global origin_supervisor
origin_supervisor:
 csrw mie, zero
 csrw satp, zero
 li t0, -1
 csrw pmpaddr0, t0
 li t0, 15
 csrw pmpcfg0, t0
 li t0, 0xffff
 csrw medeleg, t0
 li t0, 512
 csrw mideleg, t0
 li t0, 7
 csrw mcounteren, t0
 li t0, 2
 csrw scounteren, t0
 la t0, origin_trap
 csrw stvec, t0
 csrw sscratch, zero
 csrw sie, zero
 addi sp, sp, -16
 sd ra, 0(sp)
 call origin_timer_init
 ld ra, 0(sp)
 addi sp, sp, 16
 csrr t0, mstatus
 li t1, 0x1888
 not t1, t1
 and t0, t0, t1
 li t1, 0x800
 or t0, t0, t1
 csrw mstatus, t0
 csrw mepc, ra
 mret

.section .text.origin_user_enter,"ax"
.global origin_user_enter
origin_user_enter:
 addi sp, sp, -112
 csrrci t0, sstatus, 2
 sd t0, 104(sp)
 sd ra, 0(sp)
 sd s0, 8(sp)
 sd s1, 16(sp)
 sd s2, 24(sp)
 sd s3, 32(sp)
 sd s4, 40(sp)
 sd s5, 48(sp)
 sd s6, 56(sp)
 sd s7, 64(sp)
 sd s8, 72(sp)
 sd s9, 80(sp)
 sd s10, 88(sp)
 sd s11, 96(sp)
 csrw sscratch, sp
 csrw sepc, a0
 li t0, 32
 csrw sstatus, t0
 mv sp, a1
 mv a0, a2
 sret

.balign 4
.global origin_trap
origin_trap:
 csrrw sp, sscratch, sp
 bnez sp, 1f
 csrrw sp, sscratch, sp
1:
 addi sp, sp, -288
 sd zero, 0(sp)
 sd ra, 8(sp)
 sd t0, 40(sp)
 csrr t0, sstatus
 andi t0, t0, 256
 beqz t0, 2f
 addi t0, sp, 288
 j 3f
2:
 csrr t0, sscratch
3:
 sd t0, 16(sp)
 csrw sscratch, zero
 sd gp, 24(sp)
 sd tp, 32(sp)
 sd t1, 48(sp)
 sd t2, 56(sp)
 sd s0, 64(sp)
 sd s1, 72(sp)
 sd a0, 80(sp)
 sd a1, 88(sp)
 sd a2, 96(sp)
 sd a3, 104(sp)
 sd a4, 112(sp)
 sd a5, 120(sp)
 sd a6, 128(sp)
 sd a7, 136(sp)
 sd s2, 144(sp)
 sd s3, 152(sp)
 sd s4, 160(sp)
 sd s5, 168(sp)
 sd s6, 176(sp)
 sd s7, 184(sp)
 sd s8, 192(sp)
 sd s9, 200(sp)
 sd s10, 208(sp)
 sd s11, 216(sp)
 sd t3, 224(sp)
 sd t4, 232(sp)
 sd t5, 240(sp)
 sd t6, 248(sp)
 /* Slots 32..35 follow the integer registers in the 288-byte trap frame.
    Keep these byte offsets aligned with proc.TrapFrame and handleTrap. */
 csrr t0, sepc
 sd t0, 256(sp)
 csrr t0, sstatus
 sd t0, 264(sp)
 csrr t0, scause
 sd t0, 272(sp)
 csrr t0, stval
 sd t0, 280(sp)
 mv a0, sp
 .option push
 .option norelax
 la gp, __global_pointer$
 .option pop
 la t0, origin_process_scheduler_sp
 ld t0, 0(t0)
 beqz t0, 6f
 ld tp, 128(t0)
6:
 /* A zero return resumes this frame. A nonzero return hands control back
    to the saved scheduler stack before changing process resources. */
 call origin_handle_trap
 bnez a0, origin_user_return
origin_trap_restore:
 ld t0, 256(sp)
 csrw sepc, t0
 ld t0, 264(sp)
 csrw sstatus, t0
 ld ra, 8(sp)
 ld gp, 24(sp)
 ld tp, 32(sp)
 ld t1, 48(sp)
 ld t2, 56(sp)
 ld s0, 64(sp)
 ld s1, 72(sp)
 ld a0, 80(sp)
 ld a1, 88(sp)
 ld a2, 96(sp)
 ld a3, 104(sp)
 ld a4, 112(sp)
 ld a5, 120(sp)
 ld a6, 128(sp)
 ld a7, 136(sp)
 ld s2, 144(sp)
 ld s3, 152(sp)
 ld s4, 160(sp)
 ld s5, 168(sp)
 ld s6, 176(sp)
 ld s7, 184(sp)
 ld s8, 192(sp)
 ld s9, 200(sp)
 ld s10, 208(sp)
 ld s11, 216(sp)
 ld t3, 224(sp)
 ld t4, 232(sp)
 ld t5, 240(sp)
 ld t6, 248(sp)
 csrr t0, sstatus
 andi t0, t0, 256
 beqz t0, 4f
 ld t0, 40(sp)
 addi sp, sp, 288
 sret
4:
 ld t0, 16(sp)
 csrw sscratch, t0
 ld t0, 40(sp)
 addi sp, sp, 288
 csrrw sp, sscratch, sp
 sret
origin_user_return:
 la t0, origin_process_scheduler_sp
 ld t1, 0(t0)
 beqz t1, 5f
 j origin_process_return
5:
 addi sp, sp, 288
 csrw sscratch, zero
 ld ra, 0(sp)
 ld s0, 8(sp)
 ld s1, 16(sp)
 ld s2, 24(sp)
 ld s3, 32(sp)
 ld s4, 40(sp)
 ld s5, 48(sp)
 ld s6, 56(sp)
 ld s7, 64(sp)
 ld s8, 72(sp)
 ld s9, 80(sp)
 ld s10, 88(sp)
 ld s11, 96(sp)
 ld t0, 104(sp)
 addi sp, sp, 112
 csrw sstatus, t0
 ret

# Enter/resume a real process. a0 = complete user frame, a1 = private kernel
# stack top, a2 = process SATP. Save the scheduler on its own stack first.
.section .text.origin_process_enter,"ax"
.global origin_process_enter
origin_process_enter:
 addi sp, sp, -144
 csrrci t0, sstatus, 2
 sd t0, 104(sp)
 sd ra, 0(sp)
 sd s0, 8(sp)
 sd s1, 16(sp)
 sd s2, 24(sp)
 sd s3, 32(sp)
 sd s4, 40(sp)
 sd s5, 48(sp)
 sd s6, 56(sp)
 sd s7, 64(sp)
 sd s8, 72(sp)
 sd s9, 80(sp)
 sd s10, 88(sp)
 sd s11, 96(sp)
 csrr t0, satp
 sd t0, 112(sp)
 sd gp, 120(sp)
 sd tp, 128(sp)
 la t0, origin_process_scheduler_sp
 sd sp, 0(t0)
 csrw satp, a2
 sfence.vma zero, zero
 fence.i
 addi sp, a1, -288
 mv t0, sp
 li t1, 36
1:
 ld t2, 0(a0)
 sd t2, 0(t0)
 addi a0, a0, 8
 addi t0, t0, 8
 addi t1, t1, -1
 bnez t1, 1b
 j origin_trap_restore

origin_process_return:
 # t0 points to scheduler_sp, t1 is its saved stack. SIE remains masked.
 sd zero, 0(t0)
 csrw sscratch, zero
 ld t2, 112(t1)
 csrw satp, t2
 sfence.vma zero, zero
 mv sp, t1
 ld ra, 0(sp)
 ld s0, 8(sp)
 ld s1, 16(sp)
 ld s2, 24(sp)
 ld s3, 32(sp)
 ld s4, 40(sp)
 ld s5, 48(sp)
 ld s6, 56(sp)
 ld s7, 64(sp)
 ld s8, 72(sp)
 ld s9, 80(sp)
 ld s10, 88(sp)
 ld s11, 96(sp)
 ld t0, 104(sp)
 ld gp, 120(sp)
 ld tp, 128(sp)
 addi sp, sp, 144
 csrw sstatus, t0
 ret

.section .bss.origin_process,"aw",@nobits
.balign 8
origin_process_scheduler_sp:
 .zero 8

.section .rodata.origin_process_user,"a"
.balign 4
.global origin_process_user_start
origin_process_user_start:
 li t0, 2
 beq a3, t0, 12f
 bnez a3, 10f
 mv s0, a0
 mv s4, a2
 li s1, 3
 li s2, 0x12345678
 li s3, 0x40001000
 sd s0, 0(s3)
1:
 li a7, 2
 ecall
 bne a0, s0, 9f
 li a0, 0x80000000
 li a1, 1
 li a7, 1
 ecall
 li t0, -1
 bne a0, t0, 9f
 li a0, 0x40001ffe
 li a1, 3
 li a7, 1
 ecall
 li t0, 3
 bne a0, t0, 9f
 li t3, 0x23456789
 li a7, 4
 ecall
 li t0, 0x23456789
 bne t3, t0, 9f
 li t0, 0x12345678
 bne s2, t0, 9f
 ld t0, 0(s3)
 bne t0, s0, 9f
 addi s1, s1, -1
 bnez s1, 1b
 beqz s4, 2f
 # The other process's physical data alias is supervisor-only.
 ld t0, 0(s4)
 j 9f
2:
 li a0, 0
 j 3f
9:
 li a0, 1
3:
 li a7, 3
 ecall
 j 3b
10:
 mv s0, a0
 li s1, 0x12345678
 li s2, 0x40001000
 sd s0, 0(s2)
 li t3, 0x23456789
 li t4, 0
 li a7, 2
 ecall
 bne a0, s0, 9b
 rdtime s3
 li t0, 900000
 add s3, s3, t0
11:
 addi t4, t4, 1
 rdtime t0
 bltu t0, s3, 11b
 li t0, 0x12345678
 bne s1, t0, 9b
 li t0, 0x23456789
 bne t3, t0, 9b
 beqz t4, 9b
 ld t0, 0(s2)
 bne t0, s0, 9b
 li a0, 0
 j 3b
12:
 mv s0, a0
 mv s4, a4
 li s1, 0x40001000
 sd s0, 0(s1)
 li s2, 3
 li a0, 1001
 li a7, 5
 ecall
 li t0, -1
 bne a0, t0, 9b
 li a0, 0
 li a7, 5
 ecall
 bnez a0, 9b
13:
 rdtime s3
 li t3, 0x3456789a
 mv a0, s4
 li a7, 5
 ecall
 bnez a0, 9b
 rdtime t0
 sub t0, t0, s3
 li t1, 10000
 mul t1, t1, s4
 bltu t0, t1, 9b
 li t0, 0x3456789a
 bne t3, t0, 9b
 ld t0, 0(s1)
 bne t0, s0, 9b
 addi s2, s2, -1
 bnez s2, 13b
 li a0, 0
 j 3b
.global origin_process_user_end
origin_process_user_end:

.section .rodata.origin_user,"a"
.balign 4
.global origin_user_start
origin_user_start:
 li t0, 5
 beq a0, t0, 9f
 li t0, 2
 beq a0, t0, 6f
 li t0, 3
 beq a0, t0, 7f
 li t0, 4
 beq a0, t0, 8f
 bnez a0, 2f
 li a7, 2
 ecall
 li t0, 1
 bne a0, t0, 3f
 li a7, 99
 ecall
 li t0, -1
 bne a0, t0, 3f
 li a0, 0x80000000
 li a1, 1
 li a7, 1
 ecall
 li t0, -1
 bne a0, t0, 3f
 li a0, 0x40000fff
 li a1, 2
 li a7, 1
 ecall
 li t0, -1
 bne a0, t0, 3f
 la a0, 4f
 li a1, 22
 li a7, 1
 ecall
 li t0, 0x10000000
 sb zero, 0(t0)
 j 3f
6: li t0, 0x40000000
 sb zero, 0(t0)
 j 3f
7: li t0, 0x40001000
 sb zero, 0(t0)
 j 3f
8: li t0, 0x80000000
 sb zero, 0(t0)
 j 3f
9:
 # Keep register sentinels live across real timer interrupts in U-mode.
 li t0, 0x12345
 li t1, 0x23456
 li t2, 0x34567
 li a2, 0x45678
 li a3, 0x56789
 li s0, 0x6789a
 li s11, 0x789ab
 rdtime a4
 li a5, 500000
 add a4, a4, a5
10:
 rdtime a5
 bltu a5, a4, 10b
 li a5, 0x12345
 bne t0, a5, 3f
 li a5, 0x23456
 bne t1, a5, 3f
 li a5, 0x34567
 bne t2, a5, 3f
 li a5, 0x45678
 bne a2, a5, 3f
 li a5, 0x56789
 bne a3, a5, 3f
 li a5, 0x6789a
 bne s0, a5, 3f
 li a5, 0x789ab
 bne s11, a5, 3f
 j 2f
3: li a0, 1
 j 5f
2: li a0, 0
5: li a7, 3
 ecall
 j 5b
4: .ascii "hello from OriginOS U\n"
.global origin_user_end
origin_user_end:

.section .text.origin_probe,"ax"
.option push
.option norvc
.global origin_probe_store
origin_probe_store:
 sd zero, 0(a0)
 ret
.global origin_probe_exec
origin_probe_exec:
 addi sp, sp, -16
 sd ra, 0(sp)
 jalr ra, a0, 0
.global origin_probe_resume
origin_probe_resume:
 ld ra, 0(sp)
 addi sp, sp, 16
 ret
.option pop
