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
 call main
1: wfi
 j 1b
