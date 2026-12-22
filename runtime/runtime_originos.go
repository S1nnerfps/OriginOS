//go:build originos

// OriginOS's minimal TinyGo platform layer. Installed by scripts/build.py.
package runtime

import (
	"device/riscv"
	"runtime/volatile"
	"unsafe"
)

//export main
func main() { preinit(); run(); exit(0) }

func putchar(c byte) {
	for volatile.LoadUint8((*uint8)(unsafe.Pointer(uintptr(0x10000005))))&32 == 0 {
	}
	volatile.StoreUint8((*uint8)(unsafe.Pointer(uintptr(0x10000000))), c)
}
func getchar() byte {
	for buffered() == 0 {
	}
	return volatile.LoadUint8((*uint8)(unsafe.Pointer(uintptr(0x10000000))))
}
func buffered() int {
	return int(volatile.LoadUint8((*uint8)(unsafe.Pointer(uintptr(0x10000005)))) & 1)
}
func ticks() timeUnit {
	return timeUnit(volatile.LoadUint64((*uint64)(unsafe.Pointer(uintptr(0x200bff8)))))
}
func ticksToNanoseconds(t timeUnit) int64 { return int64(t) * 100 }
func nanosecondsToTicks(t int64) timeUnit { return timeUnit(t / 100) }
func sleepTicks(d timeUnit) {
	end := ticks() + d
	for ticks() < end {
	}
}
func abort() { exit(1) }
func exit(code int) {
	value := uint32(0x5555)
	if code != 0 {
		value = uint32(code)<<16 | 0x3333
	}
	volatile.StoreUint32((*uint32)(unsafe.Pointer(uintptr(0x100000))), value)
	for {
		riscv.Asm("wfi")
	}
}

//export handleInterrupt
func handleInterrupt() { abort() }
