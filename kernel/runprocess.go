//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/file"
	"originos/internal/mm"
	"originos/internal/proc"
)

// Build an unpublished root process. Until Publish succeeds the candidate
// owns its pages; aborting the table slot alone would leak the image.
func launchELF(id uint8) (proc.Handle, bool) {
	h, e := processTable.Alloc()
	if e != proc.OK {
		return h, false
	}
	if !prepareELF(h, id, 64) {
		execCandidate.release()
		processTable.Abort(h)
		return proc.Handle{}, false
	}
	processRecords[h.Slot] = execCandidate
	execCandidate = processRecord{}
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "launch ELF frame")
	*frame = execFrame
	check(processTable.Publish(h, execResources(&processRecords[h.Slot])) == proc.OK, "launch ELF publish")
	initDescriptors(h)
	return h, true
}

// The normal single-hart scheduler, also used for user filesystem acceptance.
// All lifecycle changes run on the scheduler stack and inactive process SATP.
func runUserProcesses(deadline uint64) bool {
	processPreemptEnabled = true
	success := true
	var hint proc.Handle
	for processTable.Stats().Free != proc.MaxProcs {
		check(deadline == 0 || !sleepDue(clockCounts(), deadline), "user scheduler deadline")
		status := schedulerMask()
		wakeExpired()
		wakeConsole()
		h, preferred, e := processTable.PickWithHint(hint)
		hint = proc.Handle{}
		if preferred {
			taskStats.boosts++
		}
		if e == proc.NoRunnable {
			check(processTable.Stats().Sleeping > 0, "scheduler idle has sleepers")
			riscv.Asm("wfi")
			schedulerUnmask(status)
			continue
		}
		check(e == proc.OK, "scheduler pick")
		schedulerUnmask(status)
		r := &processRecords[h.Slot]
		// A wakeup makes the task runnable, not the syscall complete. Retry on
		// this stack before restoring user registers. A true return means the
		// handler blocked again and the next Pick must choose another task.
		if r.waitPending && serviceWait(h) {
			continue
		}
		if r.io.active && servicePipeIO(h) {
			continue
		}
		frame, e := processTable.Frame(h)
		check(e == proc.OK, "scheduler frame")
		satp, err := mm.SATP(r.root)
		check(err == mm.OK, "scheduler SATP")
		processCurrent = h
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(h)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}

		// These are scheduler events, not a7 syscall numbers. For example,
		// SYS_YIELD (4) produces event 1; event 4 is timer preemption.
		switch processEvent.Get() {
		case 1, 4:
			check(processTable.Yield(h) == proc.OK, "scheduler yield")
		case 5:
			sleepCurrent(h)
		case 6:
			kind, limit := r.taskKind, 64
			if kind != 0 {
				limit = r.allocationLimit
			}
			if !replaceELF(h, execTarget, limit) {
				r.execFailures++
				frame, _ = processTable.Frame(h)
				frame.X[10] = ^uint64(0)
				if kind != 0 {
					taskStats.execFailed++
				}
			} else if kind != 0 {
				r.taskKind = kind
				taskStats.observe(kind, r.count)
			}
			check(processTable.Yield(h) == proc.OK, "scheduler exec yield")
		case 10: // Verified task fork, including its resource check, is one scheduler event.
			hint = dispatchTask(h, frame)
			check(processTable.Yield(h) == proc.OK, "scheduler task yield")
		case 7:
			if _, ok := forkProcess(h, 64); !ok {
				frame, _ = processTable.Frame(h)
				frame.X[10] = ^uint64(0)
			}
			check(processTable.Yield(h) == proc.OK, "scheduler fork yield")
		case 8:
			if !serviceWait(h) {
				check(processTable.Yield(h) == proc.OK, "scheduler wait yield")
			}
		case 9:
			if !servicePipeIO(h) {
				check(processTable.Yield(h) == proc.OK, "scheduler IO yield")
			}
		case 2, 3:
			if processEvent.Get() == 3 {
				puts("USER FAULT pid=")
				number(h.PID)
				puts(" cause=")
				hex(r.faultCause)
				puts(" pc=")
				hex(frame.EPC)
				puts("\n")
			}
			if processEvent.Get() == 3 || processExitCode != 0 {
				// Nonzero child exits are valid wait statuses; report only root failures.
				snapshot, e := processTable.Get(h)
				check(e == proc.OK, "scheduler exit snapshot")
				if snapshot.Parent.PID == 0 {
					success = false
					puts("USER exit pid=")
					number(h.PID)
					puts(" code=")
					hex(uint64(processExitCode))
					puts(" cause=")
					hex(r.faultCause)
					puts("\n")
				}
			}
			if r.taskKind != 0 {
				taskStats.finished++
			}
			finishFamilyProcess(h, processExitCode)
		default:
			check(false, "scheduler unknown event")
		}
	}
	processPreemptEnabled = false
	return success
}
func testFiles() {
	if !diskMounted {
		return
	}
	before := pages.Stats().Free
	execTwoArgs("files", "test")
	_, ok := launchELF(7)
	check(ok, "load filesystem user test")
	check(runUserProcesses(clockCounts()+50000000), "filesystem user success")
	check(pages.Stats().Free == before && allDescriptorsClosed() && openFiles.Stats() == (file.Stats{}), "filesystem pages/FDs reclaimed")
	puts("PASS files: S-mode disk, user FD/dup/fork offsets, unlink-open, directory, truncate and no leaks\n")
}
