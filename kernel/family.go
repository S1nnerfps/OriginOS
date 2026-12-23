//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/mm"
	"originos/internal/proc"
	"originos/internal/vm"
	"unsafe"
)

// Publish is the commit point. Build the address space and acquire FD
// references before exposing the PID to the parent. On failure, release
// acquired resources before returning the slot to the process table.
func forkProcess(parent proc.Handle, limit int) (proc.Handle, bool) {
	h, e := processTable.AllocChild(parent)
	if e != proc.OK {
		return proc.Handle{}, false
	}
	if !copyForkImage(parent, h, limit) {
		processRecords[h.Slot].release()
		check(processTable.Abort(h) == proc.OK, "abort fork candidate")
		return proc.Handle{}, false
	}
	childFrame, e := processTable.Frame(h)
	check(e == proc.OK, "fork child frame")
	parentFrame, e := processTable.Frame(parent)
	check(e == proc.OK, "fork parent frame")
	*childFrame = *parentFrame
	childFrame.X[10] = 0
	if !copyDescriptors(parent, h) {
		processRecords[h.Slot].release()
		processTable.Abort(h)
		return proc.Handle{}, false
	}
	if processTable.Publish(h, execResources(&processRecords[h.Slot])) != proc.OK {
		closeProcessFDs(h)
		processRecords[h.Slot].release()
		processTable.Abort(h)
		return proc.Handle{}, false
	}
	parentFrame.X[10] = h.PID
	processRecords[parent.Slot].forks++
	return h, true
}

func copyForkImage(parent, child proc.Handle, limit int) bool {
	source := &processRecords[parent.Slot]
	r := &processRecords[child.Slot]
	*r = processRecord{handle: child, allocationLimit: limit}
	if source.relayRole == relayInit {
		r.relayRole = relayInitChild
	}
	r.root = r.alloc()
	if r.root == 0 {
		return false
	}
	table(r.root)[0] = table(root)[0]
	table(r.root)[2] = table(root)[2]
	write := mm.PTEValid | mm.PTERead | mm.PTEWrite | mm.PTEAccessed | mm.PTEDirty
	for off := uint64(0); off < processStackSize; off += 4096 {
		if !r.mapUser(processStackBase(child)+off, r.alloc(), write) {
			return false
		}
	}
	// All supported user mappings occupy root slot 1 and use 4 KiB leaves.
	// Shared supervisor subtrees and kernel stacks are never copied as user data.
	entry := table(source.root)[1]
	if entry&mm.PTEValid == 0 || mm.PTELeaf(entry) {
		return false
	}
	level1 := mm.PTEAddress(entry)
	for i := uint64(0); i < 512; i++ {
		entry = table(level1)[i]
		if entry&mm.PTEValid == 0 {
			continue
		}
		if mm.PTELeaf(entry) {
			return false
		}
		level0 := mm.PTEAddress(entry)
		for j := uint64(0); j < 512; j++ {
			leaf := table(level0)[j]
			if leaf&mm.PTEValid == 0 {
				continue
			}
			if !mm.PTELeaf(leaf) || leaf&mm.PTEUser == 0 {
				return false
			}
			oldPA := mm.PTEAddress(leaf)
			if !physicalAllowed(oldPA, 4096) {
				return false
			}
			pa := oldPA
			if leaf&mm.PTEWrite == 0 {
				// A read-only user PTE alone is insufficient. The parent's
				// ownership must also keep the kernel alias read-only.
				if !source.ownsReadOnly(pa) || !r.retainReadOnly(pa) {
					return false
				}
			} else {
				pa = r.alloc()
				if pa == 0 {
					return false
				}
				copy(unsafe.Slice((*byte)(unsafe.Pointer(uintptr(pa))), 4096), unsafe.Slice((*byte)(unsafe.Pointer(uintptr(oldPA))), 4096))
			}
			va := uint64(0x40000000) | (i << 21) | (j << 12)
			if !r.mapUser(va, pa, mm.PTEFlags(leaf)) {
				return false
			}
			if leaf&mm.PTEExec != 0 && r.code == 0 {
				r.code = pa
			}
		}
	}
	return true
}

// Complete a pending wait, or sleep under the same predicate/exit serialization.
// A failed status copy leaves the child Zombie and all its resources intact.
func serviceWait(h proc.Handle) bool {
	r := &processRecords[h.Slot]
	status := schedulerMask()
	check(r.waitPending && !r.sleepArmed, "valid pending wait")
	child, e := processTable.WaitChild(h)
	if e == proc.WouldBlock {
		r.waiting = true
		if wouldDeadlock(h) {
			r.waiting, r.waitPending = false, false
			frame, err := processTable.Frame(h)
			check(err == proc.OK, "deadlock wait return")
			frame.X[10] = ^uint64(0) - 1
			schedulerUnmask(status)
			return false
		}
		r.waitBlocks++
		check(processTable.Sleep(h, h.PID) == proc.OK, "parent waits for child")
		schedulerUnmask(status)
		return true
	}
	frame, err := processTable.Frame(h)
	check(err == proc.OK, "wait return frame")
	r.waitPending = false
	r.waiting = false
	if e == proc.NoChildren {
		r.waitNoChildren++
		frame.X[10] = ^uint64(0)
		schedulerUnmask(status)
		return false
	}
	check(e == proc.OK, "wait child predicate")
	if r.waitStatusVA != 0 {
		code := uint32(child.ExitCode)
		for i := 0; i < 4; i++ {
			processBuffer[i] = byte(code >> uint(i*8))
		}
		if _, copyError := processSpace(r).CopyOut(r.waitStatusVA, processBuffer[:4]); copyError != vm.OK {
			r.waitStatusErrors++
			frame.X[10] = ^uint64(0)
			schedulerUnmask(status)
			return false
		}
	}
	resources, code, e := processTable.ReapChild(h, child.Handle)
	check(e == proc.OK && code == child.ExitCode && resources.RootPA == processRecords[child.Handle.Slot].root, "wait reaps owned child")
	processRecords[child.Handle.Slot].release()
	r.waitReaps++
	frame.X[10] = child.Handle.PID
	schedulerUnmask(status)
	return false
}

// Drop live endpoints at exit, not at wait. A parent may need EOF to
// finish reading before it can reap this child.
func finishFamilyProcess(h proc.Handle, code int64) {
	status := schedulerMask()
	s, e := processTable.Get(h)
	check(e == proc.OK, "exit family snapshot")
	releaseDisplay(h)
	closeProcessFDs(h)
	check(processTable.Exit(h, code) == proc.OK, "family exit state")
	if s.Parent.PID != 0 {
		parent, e := processTable.Get(s.Parent)
		check(e == proc.OK, "live parent or adopted orphan")
		r := &processRecords[s.Parent.Slot]
		if r.waiting {
			check(parent.State == proc.Sleeping && r.waitPending && !r.sleepArmed, "waiting parent wake reason")
			n, e := processTable.Wake(s.Parent.PID)
			check(e == proc.OK && n == 1, "wake waiting parent")
			r.waiting = false
		}
	}
	// Reparenting can give init an already-zombie child. Wake its wait predicate
	// even when the exiting task's original parent was somebody else.
	init := processTable.Reaper()
	if init.PID != 0 {
		r := &processRecords[init.Slot]
		if r.waiting {
			n, e := processTable.Wake(init.PID)
			check(e == proc.OK && n == 1, "wake adopting init")
			r.waiting = false
		}
	}
	schedulerUnmask(status)
	reapKernelOrphans()
}
func reapKernelOrphans() {
	for i := range processRecords {
		r := &processRecords[i]
		if r.handle.PID == 0 {
			continue
		}
		s, e := processTable.Get(r.handle)
		check(e == proc.OK, "owned family record")
		if s.State == proc.Zombie && s.Parent.PID == 0 {
			_, _, e = processTable.Reap(s.Handle)
			check(e == proc.OK, "kernel reaps orphan")
			r.release()
		}
	}
}

func testForkWait() {
	before := pages.Stats().Free
	h, e := processTable.Alloc()
	check(e == proc.OK, "allocate fork ELF")
	execTwoArgs("fork", "test")
	if !prepareELF(h, 4, 64) {
		execCandidate.release()
		processTable.Abort(h)
		check(false, "load fork ELF")
	}
	parentRecord := &processRecords[h.Slot]
	*parentRecord = execCandidate
	originalCode := parentRecord.code
	execCandidate = processRecord{}
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "fork ELF initial frame")
	*frame = execFrame
	check(processTable.Publish(h, execResources(parentRecord)) == proc.OK, "publish fork ELF")
	initDescriptors(h)
	picked, e := processTable.Pick()
	check(e == proc.OK && picked == h, "fork rollback pick")
	frame, e = processTable.Frame(h)
	check(e == proc.OK, "fork rollback frame")
	oldFrame, free := *frame, pages.Stats().Free
	_, ok := forkProcess(h, 24)
	check(!ok, "fork partial allocation failure")
	check(*frame == oldFrame && pages.Stats().Free == free, "fork rollback parent/frame/pages")
	refs, status := pages.RefCount(originalCode)
	check(status == mm.OK && refs == 1 && *codeAliasPTE(originalCode)&mm.PTEWrite == 0, "fork rollback retained parent protection")
	_, e = processTable.WaitChild(h)
	check(e == proc.NoChildren, "failed fork leaves no child")
	check(processTable.Yield(h) == proc.OK, "fork parent runnable")
	processPreemptEnabled = true
	exits, execs, idles, dispatches := 0, 0, 0, 0
	parentChecked, orphanChecked := false, false
	deadline := clockCounts() + 50000000
	for processTable.Stats().Free != proc.MaxProcs {
		check(!sleepDue(clockCounts(), deadline), "family bounded progress")
		status := schedulerMask()
		wakeExpired()
		picked, e = processTable.Pick()
		if e == proc.NoRunnable {
			check(processTable.Stats().Sleeping > 0, "family idle sleepers")
			idles++
			riscv.Asm("wfi")
			schedulerUnmask(status)
			continue
		}
		check(e == proc.OK, "family runnable pick")
		schedulerUnmask(status)
		r := &processRecords[picked.Slot]
		if r.waitPending && serviceWait(picked) {
			continue
		}
		dispatches++
		check(dispatches < 256, "family dispatch limit")
		frame, e = processTable.Frame(picked)
		check(e == proc.OK, "family resume frame")
		satp, err := mm.SATP(r.root)
		check(err == mm.OK, "family satp")
		processCurrent = picked
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(picked)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		switch processEvent.Get() {
		case 1, 4:
			check(processTable.Yield(picked) == proc.OK, "family yield/preempt")
		case 5:
			sleepCurrent(picked)
		case 6:
			if replaceELF(picked, execTarget, 64) {
				execs++
			} else {
				r.execFailures++
				frame, _ = processTable.Frame(picked)
				frame.X[10] = ^uint64(0)
			}
			check(processTable.Yield(picked) == proc.OK, "family exec runnable")
		case 7:
			if picked == h {
				refs, status := pages.RefCount(originalCode)
				check(status == mm.OK && refs == 1 && *codeAliasPTE(originalCode)&mm.PTEWrite == 0, "previous child dropped shared reference")
			}
			freeBefore := pages.Stats().Free
			child, ok := forkProcess(picked, 64)
			if !ok {
				frame, _ = processTable.Frame(picked)
				frame.X[10] = ^uint64(0)
			} else if picked == h && r.forks == 1 {
				image := &processRecords[child.Slot]
				readOnly, shared := 0, 0
				for i := 0; i < image.count; i++ {
					if image.readOnly&(uint64(1)<<uint(i)) != 0 {
						readOnly++
						refs, status := pages.RefCount(image.owned[i])
						check(status == mm.OK && refs > 0, "fork diagnostic page reference")
						if refs > 1 {
							shared++
						}
					}
				}
				check(readOnly > 0 && shared == readOnly && image.code == originalCode, "fork shares immutable pages")
				puts("FORK image pages: allocated=")
				number(uint64(freeBefore - pages.Stats().Free))
				puts(" readonly=")
				number(uint64(readOnly))
				puts(" shared=")
				number(uint64(shared))
				puts("\n")
			}
			check(processTable.Yield(picked) == proc.OK, "fork parent runnable")
		case 8:
			if !serviceWait(picked) {
				check(processTable.Yield(picked) == proc.OK, "wait complete runnable")
			}
		case 2, 3:
			exits++
			check(processEvent.Get() == 2, "family user program has no fault")
			if picked == h {
				check(processExitCode == 0 && r.forks == 3 && r.waitReaps == 2 && r.waitBlocks >= 1 && r.waitStatusErrors == 1 && r.waitNoChildren == 1, "parent fork/wait user results")
				parentChecked = true
			} else {
				s, e := processTable.Get(picked)
				check(e == proc.OK, "child exit metadata")
				if s.Parent.PID == 0 {
					check(processExitCode == 7, "orphan exit result")
					orphanChecked = true
				} else {
					check(processExitCode == 0 || processExitCode == 42, "child status result")
				}
			}
			finishFamilyProcess(picked, processExitCode)
			if picked == h {
				refs, status := pages.RefCount(originalCode)
				check(status == mm.OK && refs == 1 && *codeAliasPTE(originalCode)&mm.PTEWrite == 0, "orphan retains protected shared code")
			}
		default:
			check(false, "unexpected family event")
		}
	}
	processPreemptEnabled = false
	refs, status = pages.RefCount(originalCode)
	check(status == mm.OK && refs == 0 && *codeAliasPTE(originalCode)&mm.PTEWrite != 0, "last shared reference restored the free-page alias")
	check(parentChecked && orphanChecked && exits == 4 && execs == 1 && idles > 0 && pages.Stats().Free == before, "family lifecycle/exec/no leaks")
	puts("PASS fork/wait: shared read-only pages, private writes, wait retry, child exec, orphan reap, allocation rollback\n")
}
