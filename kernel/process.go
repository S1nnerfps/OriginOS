//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/mm"
	"originos/internal/proc"
	"originos/internal/vm"
	"runtime/volatile"
	"unsafe"
)

//go:linkname processEnter origin_process_enter
func processEnter(frame *proc.TrapFrame, stackTop, satp uintptr)

//go:extern origin_process_user_start
var processUserStart [0]byte

//go:extern origin_process_user_end
var processUserEnd [0]byte

const processStackSize = uint64(64 * 1024)
const processStackRegion = uint64(0xffffffc000000000)

var processTable proc.Table
var processCurrent proc.Handle
var processEvent volatile.Register32 // 1 yield, 2 exit, 3 fault, 4 preempt, 5 sleep, 6 exec, 7 fork, 8 wait, 9 fd I/O
var processPreemptEnabled bool
var processExitCode int64
var processBuffer [64]byte
var processPhysical physicalRAM

// processRecord holds the resources and deferred syscall state for one
// live table handle. Bit i in readOnly refers to owned[i], not a virtual
// page number. Keep both in sync when changing page ownership.
type processRecord struct {
	taskKind                                                uint8
	relayRole                                               relayRole
	handle                                                  proc.Handle
	owned                                                   [64]uint64
	readOnly                                                uint64
	allocationLimit                                         int
	count                                                   int
	root, code, data, data2                                 uint64
	yields, writes                                          uint64
	preemptions                                             uint64
	faultAddress                                            uint64
	faultCause, faultValue                                  uint64
	wakeDeadline                                            uint64
	sleepArmed                                              bool
	sleepRequests, sleepBlocks, wakes                       uint64
	execs, execFailures                                     uint64
	forks                                                   uint64
	waitPending, waiting                                    bool
	waitStatusVA                                            uint64
	waitReaps, waitBlocks, waitStatusErrors, waitNoChildren uint64
	io                                                      pendingPipeIO
	ioReadBlocks, ioWriteBlocks, pipeEOF, pipeBroken        uint64
}

var processRecords [proc.MaxProcs]processRecord

// Physical access is limited to allocated arena pages, one page per request.
// The scheduler is single hart; no page is freed during a user-copy operation.
type physicalRAM struct{}

func physicalAllowed(pa uint64, n int) bool {
	if n < 0 || uint64(n) > 4096-(pa&4095) {
		return false
	}
	refs, e := pages.RefCount(down(pa))
	return e == mm.OK && refs != 0
}
func (*physicalRAM) ReadPTE(pa uint64) (uint64, bool) {
	if pa%8 != 0 || !physicalAllowed(pa, 8) {
		return 0, false
	}
	return *(*uint64)(unsafe.Pointer(uintptr(pa))), true
}
func (*physicalRAM) Read(pa uint64, b []byte) bool {
	if !physicalAllowed(pa, len(b)) {
		return false
	}
	copy(b, unsafe.Slice((*byte)(unsafe.Pointer(uintptr(pa))), len(b)))
	return true
}
func (*physicalRAM) Write(pa uint64, b []byte) bool {
	if !physicalAllowed(pa, len(b)) {
		return false
	}
	copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(pa))), len(b)), b)
	return true
}
func processSpace(r *processRecord) vm.Space { return vm.Space{Root: r.root, Memory: &processPhysical} }

func (r *processRecord) canOwnPage() bool {
	return r.count < len(r.owned) && (r.allocationLimit <= 0 || r.count < r.allocationLimit)
}

func (r *processRecord) alloc() uint64 {
	if !r.canOwnPage() {
		return 0
	}
	p, e := pages.Alloc()
	if e != mm.OK {
		return 0
	}
	r.owned[r.count] = p
	r.count++
	for n := uintptr(0); n < 4096; n += 8 {
		*(*uint64)(unsafe.Pointer(uintptr(p) + n)) = 0
	}
	return p
}

func (r *processRecord) retainReadOnly(pa uint64) bool {
	if !r.canOwnPage() || pages.IncRef(pa) != mm.OK {
		return false
	}
	r.owned[r.count] = pa
	r.readOnly |= uint64(1) << uint(r.count)
	r.count++
	return true
}

func (r *processRecord) ownsReadOnly(pa uint64) bool {
	for i := 0; i < r.count; i++ {
		if r.owned[i] == pa {
			return r.readOnly&(uint64(1)<<uint(i)) != 0
		}
	}
	return false
}
func (r *processRecord) mapUser(va, pa, flags uint64) bool {
	if pa == 0 {
		return false
	}
	current := r.root
	for level := uint(2); level > 0; level-- {
		index := (va >> (12 + level*9)) & 511
		entry := table(current)[index]
		if entry&mm.PTEValid == 0 {
			next := r.alloc()
			if next == 0 {
				return false
			}
			table(current)[index] = pte(next, mm.PTEValid)
			current = next
		} else {
			check(!mm.PTELeaf(entry), "process nonleaf")
			current = mm.PTEAddress(entry)
		}
	}
	slot := &table(current)[(va>>12)&511]
	check(*slot == 0, "process duplicate mapping")
	*slot = pte(pa, flags)
	return true
}
func processStackBase(h proc.Handle) uint64 {
	return processStackRegion + uint64(h.Slot)*0x20000 + 4096
}

func codeAliasPTE(pa uint64) *uint64 {
	current := root
	for level := uint(2); level > 0; level-- {
		current = mm.PTEAddress(table(current)[(pa>>(12+level*9))&511])
	}
	return &table(current)[(pa>>12)&511]
}

func restoreCodeAlias(pa uint64) {
	*codeAliasPTE(pa) = pte(pa, mm.PTEValid|mm.PTERead|mm.PTEWrite|mm.PTEAccessed|mm.PTEDirty)
	riscv.Asm("sfence.vma zero, zero")
}

// A read-only physical page may still be executable in a different process.
// Restore write access to the kernel alias only on the final reference.
func (r *processRecord) release() {
	// All process roots are inactive, and we are on the scheduler stack.
	for n := r.count; n > 0; n-- {
		pa := r.owned[n-1]
		if r.readOnly&(uint64(1)<<uint(n-1)) != 0 {
			refs, status := pages.RefCount(pa)
			check(status == mm.OK && refs != 0, "release read-only page reference")
			if refs == 1 {
				restoreCodeAlias(pa)
			}
		}
		check(pages.Free(pa) == mm.OK, "process release page")
	}
	*r = processRecord{}
}

func (r *processRecord) protect(pa uint64) {
	for n := 0; n < r.count; n++ {
		if r.owned[n] == pa {
			r.readOnly |= uint64(1) << uint(n)
			protectCodeAlias(pa)
			return
		}
	}
	check(false, "protect owned code page")
}

func buildProcess(label byte) (proc.Handle, bool) {
	h, e := processTable.Alloc()
	if e != proc.OK {
		return proc.Handle{}, false
	}
	if !prepareProcess(h, label) {
		processRecords[h.Slot].release()
		check(processTable.Abort(h) == proc.OK, "process abort")
		return proc.Handle{}, false
	}
	initDescriptors(h)
	return h, true // still Embryo until all startup resources are ready
}
func prepareProcess(h proc.Handle, label byte) bool {
	r := &processRecords[h.Slot]
	r.handle = h
	r.root = r.alloc()
	if r.root == 0 {
		return false
	}
	// Devices and kernel RAM are supervisor-only and share the kernel tables.
	// User root slot 1 and high kernel-stack slot 256 remain private.
	table(r.root)[0] = table(root)[0]
	table(r.root)[2] = table(root)[2]
	write := mm.PTEValid | mm.PTERead | mm.PTEWrite | mm.PTEAccessed | mm.PTEDirty
	base := processStackBase(h)
	for off := uint64(0); off < processStackSize; off += 4096 {
		if !r.mapUser(base+off, r.alloc(), write) {
			return false
		}
	}
	r.code = r.alloc()
	r.data = r.alloc()
	stack := r.alloc()
	r.data2 = r.alloc() // force a physical gap between adjacent user data VAs
	if r.code == 0 || r.data == 0 || r.data2 == 0 || stack == 0 {
		return false
	}
	check(r.data2 != r.data+4096, "noncontiguous physical data pages")
	start, end := addr(&processUserStart), addr(&processUserEnd)
	check(end > start && end-start < 4096, "process user image length")
	copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(r.code))), int(end-start)), unsafe.Slice((*byte)(unsafe.Pointer(uintptr(start))), int(end-start)))
	if !r.mapUser(0x40000000, r.code, mm.PTEValid|mm.PTERead|mm.PTEExec|mm.PTEUser|mm.PTEAccessed) || !r.mapUser(0x40001000, r.data, write|mm.PTEUser) || !r.mapUser(0x40002000, r.data2, write|mm.PTEUser) || !r.mapUser(0x40004000, stack, write|mm.PTEUser) {
		return false
	}
	space := processSpace(r)
	processBuffer[0] = 'p'
	processBuffer[1] = label
	processBuffer[2] = '\n'
	processBuffer[3] = 0
	n, status := space.CopyOut(0x40001ffe, processBuffer[:4])
	check(n == 4 && status == vm.OK, "process cross-page copyout")
	processBuffer[0] = 0
	n, status = space.CopyInstr(processBuffer[:], 0x40001ffe)
	check(n == 4 && status == vm.OK && processBuffer[0] == 'p' && processBuffer[1] == label, "process cross-page copyinstr")
	_, status = space.CopyOut(0x40000000, processBuffer[:1])
	check(status == vm.Permission, "process reject readonly copyout")
	_, status = space.CopyIn(processBuffer[:1], 0x40003000)
	check(status == vm.Unmapped, "process copy guard")
	// The high kernel-stack guard is absent and the stack itself lacks U.
	_, status = space.Walk(base-4096, vm.Read)
	check(status == vm.Unmapped, "process kernel stack guard")
	_, status = space.Walk(base, vm.Read)
	check(status == vm.Permission, "process kernel stack supervisor-only")
	r.protect(r.code)
	frame, statusProc := processTable.Frame(h)
	check(statusProc == proc.OK, "process frame setup")
	frame.EPC = 0x40000000
	frame.Status = 32
	frame.X[2] = 0x40005000
	frame.X[10] = h.PID
	return true
}

func saveProcessFrame(f *[36]uint64) uintptr {
	frame, e := processTable.Frame(processCurrent)
	check(e == proc.OK, "save process frame")
	*(*[36]uint64)(unsafe.Pointer(frame)) = *f
	return 1
}

// Unlike ecall, an interrupted user instruction must resume at the saved
// EPC. Advancing it here could skip an instruction on every time slice.
func preemptProcess(f *[36]uint64) uintptr {
	processRecords[processCurrent.Slot].preemptions++
	processEvent.Set(4)
	return saveProcessFrame(f)
}

// Fast calls return directly through the trap frame. Operations that may
// sleep or replace this address space save a continuation for the scheduler.
// Advance past ecall once, even if the operation later blocks and retries.
func handleProcessTrap(f *[36]uint64) uintptr {
	r := &processRecords[processCurrent.Slot]
	base := processStackBase(processCurrent)
	frameAddress := uint64(uintptr(unsafe.Pointer(f)))
	check(frameAddress >= base && frameAddress <= base+processStackSize-288, "trap uses private kernel stack")
	if f[34] == 8 {
		f[32] += 4
		switch f[17] {
		case 1: // write: copy the entire bounded buffer before emitting any byte
			if f[11] > uint64(len(processBuffer)) {
				f[10] = ^uint64(0)
				return 0
			}
			n, status := processSpace(r).CopyIn(processBuffer[:int(f[11])], f[10])
			if status != vm.OK {
				f[10] = ^uint64(0)
				return 0
			}
			for i := 0; i < n; i++ {
				putc(processBuffer[i])
			}
			r.writes++
			f[10] = uint64(n)
			return 0
		case 2:
			f[10] = processCurrent.PID
			return 0
		case 3:
			processExitCode = int64(f[10])
			processEvent.Set(2)
		case 4:
			r.yields++
			f[10] = 0
			processEvent.Set(1)
		case 5: // bounded timer sleep in milliseconds; zero is a no-op
			if f[10] > 1000 {
				f[10] = ^uint64(0)
				return 0
			}
			if f[10] == 0 {
				return 0
			}
			r.wakeDeadline = clockCounts() + f[10]*10000
			r.sleepArmed = true
			r.sleepRequests++
			f[10] = 0
			processEvent.Set(5)
		case 6:
			if !captureExec(r, f[10], f[11]) {
				r.execFailures++
				f[10] = ^uint64(0)
				return 0
			}
			processEvent.Set(6)
		case 7:
			processEvent.Set(7)
		case 8:
			r.waitStatusVA = f[10]
			r.waitPending = true
			processEvent.Set(8)
		case 9:
			if createPipeFDs(processCurrent, f[10]) {
				f[10] = 0
			} else {
				f[10] = ^uint64(0)
			}
			return 0
		case 10, 11:
			r.io = pendingPipeIO{active: true, write: f[17] == 11, fd: f[10], va: f[11], length: f[12]}
			processEvent.Set(9)
		case 12:
			if closeDescriptor(processCurrent, f[10]) {
				f[10] = 0
			} else {
				f[10] = ^uint64(0)
			}
			return 0
		case 13:
			f[10] = duplicateDescriptor(processCurrent, f[10])
			return 0
		case 14, 15, 16, 17, 18, 19, 20:
			f[10] = fileCall(processCurrent, f[17], f[10], f[11], f[12])
			return 0
		case 21:
			puts("OriginOS shutdown\n")
			stop(true)
		case 22:
			f[10] = systemInfo(f[10])
			return 0
		case 23:
			f[10] = relayCall(r, f[10], f[11], f[12])
			return 0
		case 25:
			if r.relayRole != relayHuginn || f[10] < 1 || f[10] > 4 || f[11] > 64 {
				f[10] = ^uint64(0)
				return 0
			}
			processEvent.Set(10)
		case 24:
			f[10] = displayCall(processCurrent, f[10], f[11], f[12], f[13], f[14], f[15])
			return 0
		default:
			f[10] = ^uint64(0)
			return 0
		}
	} else {
		r.faultCause, r.faultValue = f[34], f[35]
		processExitCode = -int64(f[34])
		processEvent.Set(3)
	}
	return saveProcessFrame(f) // restore scheduler before lifecycle changes
}

func testProcessRound(fault bool) {
	before := pages.Stats().Free
	a, ok := buildProcess('A')
	check(ok, "build process A")
	b, ok := buildProcess('B')
	if !ok {
		closeProcessFDs(a)
		processRecords[a.Slot].release()
		processTable.Abort(a)
	}
	check(ok, "build process B")
	ra, rb := &processRecords[a.Slot], &processRecords[b.Slot]
	check(ra.root != rb.root && ra.data != rb.data && ra.code != rb.code, "independent process resources")
	if fault {
		ra.faultAddress = rb.data
		frame, e := processTable.Frame(a)
		check(e == proc.OK, "fault process frame")
		frame.X[12] = rb.data
	}
	for _, h := range [...]proc.Handle{a, b} {
		r := &processRecords[h.Slot]
		check(processTable.Publish(h, proc.Resources{RootPA: r.root, KernelStackBase: processStackBase(h), KernelStackSize: processStackSize}) == proc.OK, "publish process")
	}
	dispatches, exits, faults := 0, 0, 0
	var last proc.Handle
	for exits < 2 {
		h, e := processTable.Pick()
		check(e == proc.OK, "pick runnable process")
		check((h == a || h == b) && h != last, "real process round robin")
		last = h
		dispatches++
		check(dispatches <= 8, "bounded cooperative progress")
		r := &processRecords[h.Slot]
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "resume process frame")
		satp, eMM := mm.SATP(r.root)
		check(eMM == mm.OK, "process satp")
		processCurrent = h
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(h)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		check(timerStatus()&2 != 0, "process restores scheduler SIE")
		switch processEvent.Get() {
		case 1:
			check(processTable.Yield(h) == proc.OK, "process yield")
		case 2, 3:
			if processEvent.Get() == 3 {
				faults++
				check(h == a && fault, "fault only terminates selected process")
				check(r.faultCause == 13 && r.faultValue == r.faultAddress, "process isolated physical alias fault")
			} else {
				check(processExitCode == 0, "user process successful exit")
			}
			check(r.yields == 3 && r.writes == 3, "process completed three user rounds")
			closeProcessFDs(h)
			check(processTable.Exit(h, processExitCode) == proc.OK, "process exit state")
			resources, code, e := processTable.Reap(h)
			check(e == proc.OK && resources.RootPA == r.root && code == processExitCode, "process reap resources")
			r.release()
			exits++
		default:
			check(false, "process returned without event")
		}
	}
	check(dispatches == 8 && (!fault && faults == 0 || fault && faults == 1), "process dispatch/fault counts")
	check(pages.Stats().Free == before && processTable.Stats().Free == proc.MaxProcs, "process pages and slots fully reclaimed")
}
func testProcesses() {
	testProcessRound(false)
	testProcessRound(true)
	puts("PASS processes: independent roots/stacks, 2 tasks x 3 yields, cross-page copies, fault isolation, no leaks\n")
	testPreemption()
	testSleepWake()
	testELFExec()
	testForkWait()
	testPipes()
}

// Only the scheduler changes sleep state. Time comparisons are valid for the
// bounded <=1s request horizon even if the hardware counter wraps.
func sleepDue(now, deadline uint64) bool { return int64(now-deadline) >= 0 }
func schedulerMask() uintptr             { return riscv.AsmFull("csrrci {}, sstatus, 2", nil) }
func schedulerUnmask(status uintptr) {
	if status&2 != 0 {
		riscv.Asm("csrsi sstatus, 2")
	}
}
func sleepCurrent(h proc.Handle) {
	r := &processRecords[h.Slot]
	status := schedulerMask()
	check(r.sleepArmed, "armed sleep request")
	// Check predicate and enqueue under the same critical section. A deadline
	// that expired during the trap/return does not require an actual block.
	if sleepDue(clockCounts(), r.wakeDeadline) {
		r.sleepArmed = false
		check(processTable.Yield(h) == proc.OK, "already-expired sleep runnable")
	} else {
		check(processTable.Sleep(h, h.PID) == proc.OK, "timer sleep state")
		r.sleepBlocks++
	}
	schedulerUnmask(status)
}
func wakeExpired() {
	now := clockCounts()
	for i := range processRecords {
		r := &processRecords[i]
		if !r.sleepArmed || !sleepDue(now, r.wakeDeadline) {
			continue
		}
		s, e := processTable.Get(r.handle)
		check(e == proc.OK && s.State == proc.Sleeping, "valid timer sleeper")
		n, e := processTable.Wake(r.handle.PID)
		check(e == proc.OK && n == 1, "wake expired timer sleeper")
		r.sleepArmed = false
		r.wakes++
	}
}

func testSleepWake() {
	before := pages.Stats().Free
	a, ok := buildProcess('A')
	check(ok, "build sleeper A")
	b, ok := buildProcess('B')
	if !ok {
		closeProcessFDs(a)
		processRecords[a.Slot].release()
		processTable.Abort(a)
	}
	check(ok, "build sleeper B")
	for i, h := range [...]proc.Handle{a, b} {
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "sleeper frame")
		frame.X[13] = 2
		frame.X[14] = uint64(20 + i*15)
		r := &processRecords[h.Slot]
		check(processTable.Publish(h, proc.Resources{RootPA: r.root, KernelStackBase: processStackBase(h), KernelStackSize: processStackSize}) == proc.OK, "publish sleeper")
	}
	processPreemptEnabled = true
	exits, dispatches, idles := 0, 0, 0
	deadline := clockCounts() + 30000000
	for exits < 2 {
		check(!sleepDue(clockCounts(), deadline), "sleep/wakeup bounded progress")
		status := schedulerMask()
		wakeExpired()
		h, e := processTable.Pick()
		if e == proc.NoRunnable {
			check(processTable.Stats().Sleeping > 0, "idle has sleepers")
			// Keep SIE masked between the condition check and WFI. Locally
			// enabled pending interrupts resume WFI; service after unmasking.
			idles++
			riscv.Asm("wfi")
			schedulerUnmask(status)
			continue
		}
		check(e == proc.OK, "pick sleeper runnable")
		schedulerUnmask(status)
		dispatches++
		check(dispatches <= 128, "bounded sleep dispatches")
		r := &processRecords[h.Slot]
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "resume sleeper frame")
		satp, err := mm.SATP(r.root)
		check(err == mm.OK, "sleeper satp")
		processCurrent = h
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(h)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		switch processEvent.Get() {
		case 4:
			check(processTable.Yield(h) == proc.OK, "preempted sleeper runnable")
		case 5:
			sleepCurrent(h)
		case 2:
			check(processExitCode == 0 && r.sleepRequests == 3 && r.sleepBlocks >= 1 && r.wakes == r.sleepBlocks && !r.sleepArmed, "real timer sleep/wake completed")
			closeProcessFDs(h)
			check(processTable.Exit(h, 0) == proc.OK, "sleeper exit")
			_, _, e = processTable.Reap(h)
			check(e == proc.OK, "sleeper reap")
			r.release()
			exits++
		default:
			check(false, "unexpected sleeper event")
		}
	}
	processPreemptEnabled = false
	check(idles > 0 && pages.Stats().Free == before && processTable.Stats().Free == proc.MaxProcs, "WFI idle and sleep no leaks")
	puts("PASS sleep/wakeup: two timed U tasks, zero/invalid duration, WFI idle, registers/data and no leaks\n")
}

func testPreemption() {
	before := pages.Stats().Free
	a, ok := buildProcess('A')
	check(ok, "build CPU task A")
	b, ok := buildProcess('B')
	if !ok {
		closeProcessFDs(a)
		processRecords[a.Slot].release()
		processTable.Abort(a)
	}
	check(ok, "build CPU task B")
	for _, h := range [...]proc.Handle{a, b} {
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "CPU task initial frame")
		frame.X[13] = 1 // run the CPU-bound program; it has no yield instruction
		r := &processRecords[h.Slot]
		check(processTable.Publish(h, proc.Resources{RootPA: r.root, KernelStackBase: processStackBase(h), KernelStackSize: processStackSize}) == proc.OK, "publish CPU task")
	}
	processPreemptEnabled = true
	exits, dispatches := 0, 0
	var last proc.Handle
	for exits < 2 {
		h, e := processTable.Pick()
		check(e == proc.OK, "pick CPU task")
		if exits == 0 && dispatches > 0 {
			check(h != last, "CPU tasks truly alternate")
		}
		last = h
		dispatches++
		check(dispatches <= 128, "bounded CPU scheduling")
		r := &processRecords[h.Slot]
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "CPU task frame")
		satp, err := mm.SATP(r.root)
		check(err == mm.OK, "CPU task SATP")
		processCurrent = h
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(h)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		check(timerStatus()&2 != 0, "preemption restores scheduler SIE")
		switch processEvent.Get() {
		case 4:
			check(processTable.Yield(h) == proc.OK, "preempted task runnable")
		case 2:
			check(processExitCode == 0 && r.preemptions >= 3 && r.yields == 0, "CPU task preempted without yield")
			closeProcessFDs(h)
			check(processTable.Exit(h, 0) == proc.OK, "CPU task exit")
			_, _, e = processTable.Reap(h)
			check(e == proc.OK, "CPU task reap")
			r.release()
			exits++
		default:
			check(false, "unexpected CPU task event")
		}
	}
	processPreemptEnabled = false
	check(dispatches >= 8 && pages.Stats().Free == before && processTable.Stats().Free == proc.MaxProcs, "preemption progress and no leaks")
	puts("PASS preemption: two CPU-bound U tasks, no yield, repeated timer switches, registers/data and no leaks\n")
}
