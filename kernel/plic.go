//go:build originos

package main

import (
	"device/riscv"
	"runtime/volatile"
	"unsafe"
)

const plicBase = uintptr(0x0c000000)
const uartIRQ = uint32(10)
const plicClaim = plicBase + 0x201004 // hart 0, S-mode context 1

var plicClaims, plicCompletions, plicEmpty volatile.Register64

func plicRead(addr uintptr) uint32 { return volatile.LoadUint32((*uint32)(unsafe.Pointer(addr))) }
func plicWrite(addr uintptr, value uint32) {
	volatile.StoreUint32((*uint32)(unsafe.Pointer(addr)), value)
}

func initPLIC() {
	plicWrite(plicBase+4*uintptr(uartIRQ), 1)
	plicWrite(plicBase+0x2080, 1<<uartIRQ)
	plicWrite(plicBase+0x201000, 0)
	riscv.Asm("fence iorw, iorw")
	riscv.AsmFull("csrs sie, {mask}", map[string]interface{}{"mask": uintptr(1 << 9)})
}

func externalInterrupt() {
	for {
		id := plicRead(plicClaim)
		if id == 0 {
			plicEmpty.Set(plicEmpty.Get() + 1)
			return
		}
		plicClaims.Set(plicClaims.Get() + 1)
		if id == uartIRQ {
			uartReceiveInterrupt()
		}
		// Complete exactly the nonzero ID that was claimed, including unexpected
		// sources, before reporting a fatal configuration error.
		riscv.Asm("fence iorw, iorw")
		plicWrite(plicClaim, id)
		plicCompletions.Set(plicCompletions.Get() + 1)
		if id != uartIRQ {
			puts("Unexpected PLIC source ")
			number(uint64(id))
			puts("\n")
			stop(false)
		}
	}
}
