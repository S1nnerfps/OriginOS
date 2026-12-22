//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/proc"
	"originos/internal/vm"
)

// Raw TTY input: the user shell handles editing/echo. Peek first so invalid
// copyout never consumes input; schedulerMask serializes the ring consumer.
func consoleRead(h proc.Handle, request pendingPipeIO, status uintptr) bool {
	tail, head := uartTail.Get(), uartHead.Get()
	if tail == head {
		r := &processRecords[h.Slot]
		r.io.waiting = true
		check(processTable.Sleep(h, h.PID) == proc.OK, "TTY input sleep")
		schedulerUnmask(status)
		return true
	}
	n := int(head - tail)
	if n > int(request.length) {
		n = int(request.length)
	}
	riscv.Asm("fence rw, rw")
	for i := 0; i < n; i++ {
		processBuffer[i] = uartRing[(tail+uint32(i))%uartRingSize]
	}
	if _, e := processSpace(&processRecords[h.Slot]).CopyOut(request.va, processBuffer[:n]); e != vm.OK {
		return finishIO(h, ^uint64(0), status)
	}
	uartTail.Set(tail + uint32(n))
	return finishIO(h, uint64(n), status)
}

// Multiple readers may wake for one byte. Each retries consoleRead before
// resuming user code; only a successful copy advances the shared tail.
func wakeConsole() {
	if uartHead.Get() == uartTail.Get() {
		return
	}
	for i := range processRecords {
		r := &processRecords[i]
		if !r.io.active || !r.io.waiting || r.io.write || r.io.fd >= maxFDs || processFDs[i][r.io.fd].kind != fdConsoleRead {
			continue
		}
		n, e := processTable.Wake(r.handle.PID)
		check(e == proc.OK && n == 1, "wake TTY reader")
		r.io.waiting = false
	}
}
