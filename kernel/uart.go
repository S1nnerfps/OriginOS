//go:build originos

package main

import (
	"device/riscv"
	"runtime/volatile"
	"unsafe"
)

const uartBase = uintptr(0x10000000)
const uartRingSize = uint32(256)

// Single-hart SPSC ring. IRQ owns head; foreground owns tail. Never overwrite
// unread data: on overflow continue draining hardware and count dropped bytes.
var uartRing [uartRingSize]byte
var uartHead, uartTail volatile.Register32
var uartReceived, uartDropped, uartIRQs volatile.Register64

func uartRead(reg uintptr) byte { return volatile.LoadUint8((*uint8)(unsafe.Pointer(uartBase + reg))) }
func uartWrite(reg uintptr, value byte) {
	volatile.StoreUint8((*uint8)(unsafe.Pointer(uartBase+reg)), value)
}

func initUART() {
	uartWrite(3, 3) // 8-bit, no parity, one stop bit, DLAB off
	uartWrite(1, 0)
	uartWrite(2, 7) // enable FIFO, clear RX/TX, one-byte RX trigger
	initPLIC()
	uartWrite(1, 1) // received-data-available interrupt only; TX remains polling
	puts("UART: PLIC IRQ 10, S-context 1, 256-byte RX ring\n")
}

func uartReceiveInterrupt() {
	uartIRQs.Set(uartIRQs.Get() + 1)
	for uartRead(5)&1 != 0 {
		c := uartRead(0)
		uartReceived.Set(uartReceived.Get() + 1)
		head, tail := uartHead.Get(), uartTail.Get()
		if head-tail == uartRingSize {
			uartDropped.Set(uartDropped.Get() + 1)
			continue
		}
		uartRing[head%uartRingSize] = c
		riscv.Asm("fence rw, rw")
		uartHead.Set(head + 1)
	}
}

func uartGet() (byte, bool) {
	tail := uartTail.Get()
	if tail == uartHead.Get() {
		return 0, false
	}
	riscv.Asm("fence rw, rw")
	c := uartRing[tail%uartRingSize]
	uartTail.Set(tail + 1)
	return c, true
}

func printIRQStats() {
	status := riscv.AsmFull("csrrci {}, sstatus, 2", nil)
	received, dropped := uartReceived.Get(), uartDropped.Get()
	claims, completed := plicClaims.Get(), plicCompletions.Get()
	if status&2 != 0 {
		riscv.Asm("csrsi sstatus, 2")
	}
	puts("UART rx=")
	number(received)
	puts(" dropped=")
	number(dropped)
	puts(" PLIC claims=")
	number(claims)
	puts(" completed=")
	number(completed)
	puts("\n")
}

func testUART() {
	// NS16550 hardware loopback exercises real UART->PLIC->S trap delivery,
	// including ring wrap/full behavior, without emitting test bytes to the user.
	for uartRead(5)&0x40 == 0 {
	}
	originalMCR := uartRead(4)
	uartWrite(4, 0x10)
	received, dropped := uartReceived.Get(), uartDropped.Get()
	for i := uint32(0); i <= uartRingSize; i++ {
		for uartRead(5)&0x20 == 0 {
		}
		uartWrite(0, byte(i%251))
		deadline := clockCounts() + 10000000
		for uartReceived.Get() == received+uint64(i) && clockCounts() < deadline {
		}
		check(uartReceived.Get() == received+uint64(i)+1, "UART hardware RX IRQ")
	}
	check(uartDropped.Get() == dropped+1, "UART ring full drops newest")
	for i := uint32(0); i < uartRingSize; i++ {
		c, ok := uartGet()
		check(ok && c == byte(i%251), "UART ring ordering")
	}
	_, ok := uartGet()
	check(!ok, "UART ring empty")
	// Refill after wrapping the ring indices, then consume again.
	uartWrite(0, 0x5a)
	deadline := clockCounts() + 10000000
	for uartReceived.Get() == received+uint64(uartRingSize)+1 && clockCounts() < deadline {
	}
	c, ok := uartGet()
	check(ok && c == 0x5a, "UART ring wraps and resumes")
	uartWrite(4, originalMCR)
	before := plicClaims.Get()
	externalInterrupt() // legal empty claim; must not complete ID 0
	check(plicClaims.Get() == before && plicClaims.Get() == plicCompletions.Get(), "PLIC empty claim and completion balance")
	puts("PASS UART IRQ: hardware loopback, ring ordering/overflow/wrap, PLIC claim/complete\n")
}
