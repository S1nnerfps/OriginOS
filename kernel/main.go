//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/mm"
	"runtime/volatile"
	"unsafe"
)

func putc(c byte) {
	for volatile.LoadUint8((*uint8)(unsafe.Pointer(uintptr(0x10000005))))&0x20 == 0 {
	}
	volatile.StoreUint8((*uint8)(unsafe.Pointer(uintptr(0x10000000))), c)
}
func puts(s string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			putc('\r')
		}
		putc(s[i])
	}
}

//go:linkname supervisor origin_supervisor
func supervisor()

//go:linkname enterUser origin_user_enter
func enterUser(pc, sp, mode uintptr)

//go:extern origin_user_start
var userStart [0]byte

//go:extern origin_user_end
var userEnd [0]byte

var pages mm.Allocator
var root, userCode, userStack uint64
var userCalls uint64
var userFault, userExit bool
var expectedFault uint64

func stop(ok bool) {
	value := uint32(0x5555)
	if !ok {
		value = 0x13333
	}
	volatile.StoreUint32((*uint32)(unsafe.Pointer(uintptr(0x100000))), value)
	for {
		riscv.Asm("wfi")
	}
}
func check(ok bool, what string) {
	if !ok {
		puts("FAIL: ")
		puts(what)
		puts("\n")
		stop(false)
	}
}
func number(n uint64) {
	var b [20]byte
	i := len(b)
	for {
		i--
		b[i] = byte(n%10) + '0'
		n /= 10
		if n == 0 {
			break
		}
	}
	for ; i < len(b); i++ {
		putc(b[i])
	}
}
func hex(n uint64) {
	puts("0x")
	for i := 60; i >= 0; i -= 4 {
		putc("0123456789abcdef"[(n>>uint(i))&15])
	}
}
func page() uint64 {
	p, e := pages.Alloc()
	check(e == mm.OK, "page allocation")
	for i := uintptr(0); i < 4096; i += 8 {
		*(*uint64)(unsafe.Pointer(uintptr(p) + i)) = 0
	}
	return p
}
func table(p uint64) *[512]uint64 { return (*[512]uint64)(unsafe.Pointer(uintptr(p))) }
func pte(p, flags uint64) uint64 {
	v, e := mm.MakePTE(p, flags)
	check(e == mm.OK, "PTE encode")
	return v
}
func initVM() {
	root = page()
	flags := mm.PTEValid | mm.PTERead | mm.PTEWrite | mm.PTEAccessed | mm.PTEDirty
	mapKernel()
	userCode, userStack = page(), page()
	start, end := uintptr(unsafe.Pointer(&userStart)), uintptr(unsafe.Pointer(&userEnd))
	check(end > start && end-start < 4096, "user image size")
	for i := uintptr(0); i < end-start; i++ {
		*(*byte)(unsafe.Pointer(uintptr(userCode) + i)) = *(*byte)(unsafe.Pointer(start + i))
	}
	protectCodeAlias(userCode)
	mapPage(0x40000000, userCode, mm.PTEValid|mm.PTERead|mm.PTEExec|mm.PTEUser|mm.PTEAccessed)
	// VA 0x40001000 is an unmapped guard page.
	mapPage(0x40002000, userStack, flags|mm.PTEUser)
	value, e := mm.SATP(root)
	check(e == mm.OK, "satp")
	riscv.AsmFull("csrw satp, {value}", map[string]interface{}{"value": uintptr(value)})
	riscv.Asm("sfence.vma zero, zero")
	riscv.Asm("fence.i")
	puts("Sv39 enabled; kernel W^X, explicit MMIO, user RX/stack RW + guard\n")
}

// The assembly entry passes x0..x31 followed by sepc, sstatus, scause and stval.
// A timer may interrupt either privilege level. Only a user frame can be
// handed back to the scheduler; supervisor handlers resume in place.

//export origin_handle_trap
func handleTrap(f *[36]uint64) uintptr {
	if f[34] == (uint64(1)<<63)|9 {
		externalInterrupt()
		return 0
	}
	if f[34] == (uint64(1)<<63)|1 {
		timerInterrupt(f[33]&256 != 0)
		if f[33]&256 == 0 && processCurrent.PID != 0 && processPreemptEnabled {
			return preemptProcess(f)
		}
		return 0
	}
	if f[33]&256 != 0 {
		if memoryProbeCause != 0 && f[34] == memoryProbeCause && f[35] == memoryProbeAddress {
			memoryProbePassed = true
			if memoryProbeCause == 12 {
				f[32] = addr(&probeResume)
			} else {
				f[32] += 4
			}
			memoryProbeCause = 0
			return 0
		}
		puts("KERNEL TRAP cause=")
		hex(f[34])
		puts(" pc=")
		hex(f[32])
		puts(" value=")
		hex(f[35])
		puts("\n")
		stop(false)
	}
	if processCurrent.PID != 0 {
		return handleProcessTrap(f)
	}
	if f[34] == 8 {
		f[32] += 4
		userCalls++
		switch f[17] {
		case 1:
			addr, n := f[10], f[11]
			// Copy via physical alias after checking complete user range, without SUM.
			if addr < 0x40000000 || addr >= 0x40001000 || n > 0x40001000-addr {
				f[10] = ^uint64(0)
				break
			}
			for i := uint64(0); i < n; i++ {
				putc(*(*byte)(unsafe.Pointer(uintptr(userCode + addr - 0x40000000 + i))))
			}
			f[10] = n
		case 2:
			f[10] = 1
		case 3:
			userExit = f[10] == 0
			return 1
		default:
			f[10] = ^uint64(0)
		}
		return 0
	}
	if f[34] == 15 && f[35] == expectedFault {
		userFault = true
		return 1
	}
	puts("UNEXPECTED USER TRAP cause=")
	hex(f[34])
	puts(" pc=")
	hex(f[32])
	puts(" value=")
	hex(f[35])
	puts("\n")
	stop(false)
	return 1
}
func selftest() {
	testKernelPermissions()
	testTimer()
	before := pages.Stats().Free
	p, e := pages.Alloc()
	check(e == mm.OK, "alloc")
	check(pages.IncRef(p) == mm.OK, "incref")
	check(pages.Free(p) == mm.OK, "release shared")
	ref, e := pages.RefCount(p)
	check(e == mm.OK && ref == 1, "ref count")
	check(pages.Free(p) == mm.OK, "free")
	check(pages.Free(p) != mm.OK, "double free rejected")
	check(pages.Stats().Free == before, "no page leak")
	userFault = false
	userExit = false
	userCalls = 0
	expectedFault = 0x10000000
	enterUser(0x40000000, 0x40003000, 0)
	check(userFault && userCalls == 5, "U-mode syscalls, bad pointers, device isolation")
	enterUser(0x40000000, 0x40003000, 1)
	check(userExit && userCalls == 6, "U-mode exit")
	for mode := uintptr(2); mode <= 4; mode++ {
		switch mode {
		case 2:
			expectedFault = 0x40000000
		case 3:
			expectedFault = 0x40001000
		case 4:
			expectedFault = 0x80000000
		}
		userFault = false
		enterUser(0x40000000, 0x40003000, mode)
		check(userFault, "U-mode code/guard/kernel protection")
	}
	testProcesses()
	testFiles()
	puts("PASS pages/refcounts, Sv39, U-mode getpid/write/exit, bad pointers\nPASS device/code/guard/kernel isolation\nALL TESTS PASSED\n")
}
func shell() {
	var line [80]byte
	n := 0
	overflow := false
	skipLF := false
	puts("OriginOS ready\norigin> ")
	for {
		c, ok := uartGet()
		if !ok {
			continue
		}
		if c == '\r' {
			skipLF = true
			c = '\n'
		} else if c == '\n' && skipLF {
			skipLF = false
			continue
		} else {
			skipLF = false
		}
		if c == '\n' {
			puts("\n")
			if overflow {
				puts("command too long\n")
			} else {
				switch unsafe.String(&line[0], n) {
				case "help":
					puts("help mem test shutdown irq\n")
				case "irq":
					printIRQStats()
				case "ttytest":
					if diskMounted {
						execTwoArgs("files", "tty")
						_, ok := launchELF(7)
						check(ok, "load TTY test")
						check(runUserProcesses(0), "TTY user success")
						puts("PASS TTY blocking read and invalid-copyout retry\n")
					}
				case "mem":
					s := pages.Stats()
					number(uint64(s.Free))
					puts(" free pages / ")
					number(uint64(s.Total))
					puts(" total (4 KiB)\n")
				case "test":
					selftest()
				case "shutdown":
					puts("OriginOS shutdown\n")
					stop(true)
				case "":
				default:
					puts("unknown command; type help\n")
				}
			}
			n = 0
			overflow = false
			puts("origin> ")
			continue
		}
		if c == 127 || c == 8 {
			if n > 0 {
				n--
				puts("\b \b")
			}
			continue
		}
		if c >= 32 && c < 127 {
			if n < len(line) {
				line[n] = c
				n++
				putc(c)
			} else {
				overflow = true
			}
		}
	}
}

// Device setup needs mapped MMIO and allocator pages. Finish diagnostics
// before bootUserspace resets the process table for PID 1. The monitor is
// also the fallback when the disk has no init image.
func main() {
	puts("OriginOS 0.1.0 | Go | RISC-V64 | QEMU virt\n")
	supervisor()
	puts("M-mode -> S-mode OK\n")
	discoverMemory()
	initVM()
	initTimer()
	initUART()
	testUART()
	initStorage()
	initRelay()
	initDisplay()
	selftest()
	bootUserspace()
	shell()
}
