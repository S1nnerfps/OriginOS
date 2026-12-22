ENTRY(_start)
MEMORY { RAM (rwx) : ORIGIN = 0x80000000, LENGTH = 128M }
SECTIONS {
 .text : { _kernel_start = .; KEEP(*(.init)) *(.text .text.*) . = ALIGN(4096); _text_end = .; } > RAM
 .rodata : { _rodata_start = .; *(.rodata .rodata.*) . = ALIGN(4096); _rodata_end = .; } > RAM
 .stack (NOLOAD) : { . += 64K; _stack_top = .; } > RAM
 .data : { . = ALIGN(8); _sdata = .; PROVIDE(__global_pointer$ = . + 2048); *(.sdata .sdata.* .data .data.*) . = ALIGN(8); _edata = .; } > RAM
 _sidata = LOADADDR(.data);
 .bss (NOLOAD) : { . = ALIGN(8); _sbss = .; *(.sbss .sbss.* .bss .bss.* COMMON) . = ALIGN(8); _ebss = .; } > RAM
 _heap_start = ALIGN(4096); _kernel_end = _heap_start; _heap_end = ORIGIN(RAM) + LENGTH(RAM);
 _globals_start = _sdata; _globals_end = _ebss;
 ASSERT(_kernel_end < ORIGIN(RAM) + LENGTH(RAM), "kernel exceeds bootstrap RAM")
 /DISCARD/ : { *(.eh_frame*) }
}
