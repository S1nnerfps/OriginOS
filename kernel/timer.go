//go:build originos

package main

import (
	"device/riscv"
	"runtime/volatile"
	"unsafe"
)

// Only the interrupt handler writes these counters; readers perform volatile
// RV64 loads. They count delivered S-mode notifications, not elapsed periods:
// multiple MTIs can coalesce into one SSIP while S interrupts are masked.
var timerTicks, timerKernelTicks, timerUserTicks volatile.Register64

func clockCounts() uint64 {
	return volatile.LoadUint64((*uint64)(unsafe.Pointer(uintptr(0x200bff8))))
}

func timerInterrupt(fromKernel bool) {
	riscv.Asm("csrci sip, 2")
	timerTicks.Set(timerTicks.Get() + 1)
	if fromKernel {
		timerKernelTicks.Set(timerKernelTicks.Get() + 1)
	} else {
		timerUserTicks.Set(timerUserTicks.Get() + 1)
	}
}

func initTimer() {
	riscv.Asm("csrsi sie, 2")
	riscv.Asm("csrsi sstatus, 2")
	puts("Timer: CLINT 10 MHz, 10 ms MTI -> SSIP enabled\n")
}

func testTimer() {
	before := timerKernelTicks.Get()
	deadline := clockCounts() + 10000000 // bounded one-second failure window
	for timerKernelTicks.Get()-before < 3 && clockCounts() < deadline {
	}
	check(timerKernelTicks.Get()-before >= 3, "repeated S-mode timer interrupts")

	// Masking S interrupts must prevent handler execution, even though M-mode
	// continues to rearm the hardware timer and latch SSIP.
	riscv.Asm("csrci sstatus, 2")
	masked := timerTicks.Get()
	end := clockCounts() + 250000
	for clockCounts() < end {
	}
	check(timerTicks.Get() == masked, "S-mode interrupt masking")
	riscv.Asm("csrsi sstatus, 2")
	deadline = clockCounts() + 10000000
	for timerTicks.Get() == masked && clockCounts() < deadline {
	}
	check(timerTicks.Get() > masked, "pending timer after unmask")

	before = timerUserTicks.Get()
	userExit = false
	enterUser(0x40000000, 0x40003000, 5)
	check(userExit, "timer preserves U-mode registers")
	check(timerUserTicks.Get()-before >= 2, "repeated U-mode timer delivery")
	check(timerStatus()&2 != 0, "restore caller SIE after U-mode exit")
	riscv.Asm("csrci sstatus, 2")
	userExit = false
	enterUser(0x40000000, 0x40003000, 1)
	check(userExit && timerStatus()&2 == 0, "preserve masked caller SIE after U-mode exit")
	riscv.Asm("csrsi sstatus, 2")
	puts("PASS timer: repeated S/U delivery, mask/unmask, register and SIE restore\n")
}

func timerStatus() uintptr {
	return riscv.AsmFull("csrr {}, sstatus", nil)
}
