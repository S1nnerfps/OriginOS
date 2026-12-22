OUTPUT_ARCH(riscv)
ENTRY(_start)
PHDRS {
 text PT_LOAD FLAGS(5);
 rodata PT_LOAD FLAGS(4);
 data PT_LOAD FLAGS(6);
}
SECTIONS {
 . = 0x40000000;
 .text : { *(.text.start) *(.text .text.*) } :text
 . = ALIGN(4096);
 .rodata : { *(.rodata .rodata.*) *(.srodata .srodata.*) } :rodata
 . = ALIGN(4096);
 .data : { *(.data .data.*) *(.sdata .sdata.*) } :data
 .bss (NOLOAD) : { *(.bss .bss.*) *(.sbss .sbss.*) *(COMMON) } :data
 /DISCARD/ : { *(.riscv.attributes) *(.comment) *(.note*) *(.eh_frame*) }
}
