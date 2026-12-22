.section .init,"ax"
.global _start
_start:
 csrr t0, mhartid
 bnez t0, 1f
 la sp, _stack_top
 .option push
 .option norelax
 la gp, __global_pointer$
 .option pop
 # QEMU a1 is the FDT physical address. Keep it in initialized data because
 # TinyGo preinit clears BSS before calling the Go kernel.
 la t0, origin_boot_dtb
 sd a1, 0(t0)
 call main
1: wfi
 j 1b

.section .data.origin_boot,"aw"
.balign 8
.global origin_boot_dtb
origin_boot_dtb:
 .quad 0
