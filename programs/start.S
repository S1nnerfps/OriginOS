.section .text.start,"ax"
.global _start
_start:
    /* The loader supplies aligned sp, a0=argc, a1=argv. C is compiled with
       -msmall-data-limit=0 and no relaxation, so inherited gp is unnecessary. */
    call program_main
    tail os_exit
