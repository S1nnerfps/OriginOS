//go:build originos

package main

import (
	"device/riscv"
	"originos/internal/mm"
	"originos/internal/pipe"
	"originos/internal/proc"
)

func testPipes() {
	before := pages.Stats().Free
	check(kernelPipes.Stats() == (pipe.Stats{}) && allDescriptorsClosed(), "pipe test starts without references")
	h, e := processTable.Alloc()
	check(e == proc.OK, "allocate pipeline ELF")
	execTwoArgs("pipe", "test")
	if !prepareELF(h, 5, 64) {
		execCandidate.release()
		processTable.Abort(h)
		check(false, "prepare pipeline ELF")
	}
	r := &processRecords[h.Slot]
	*r = execCandidate
	execCandidate = processRecord{}
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "pipeline initial frame")
	*frame = execFrame
	check(processTable.Publish(h, execResources(r)) == proc.OK, "publish pipeline")
	initDescriptors(h)
	processPreemptEnabled = true
	exits, execs, dispatches, idles := 0, 0, 0, 0
	readBlocked, writeBlocked, eofSeen, brokenSeen := false, false, false, false
	deadline := clockCounts() + 50000000
	for processTable.Stats().Free != proc.MaxProcs {
		check(!sleepDue(clockCounts(), deadline), "pipe bounded progress")
		status := schedulerMask()
		wakeExpired()
		picked, err := processTable.Pick()
		if err == proc.NoRunnable {
			check(processTable.Stats().Sleeping > 0, "pipe idle sleepers")
			idles++
			riscv.Asm("wfi")
			schedulerUnmask(status)
			continue
		}
		check(err == proc.OK, "pipe runnable pick")
		schedulerUnmask(status)
		r = &processRecords[picked.Slot]
		if r.waitPending && serviceWait(picked) {
			continue
		}
		if r.io.active && servicePipeIO(picked) {
			continue
		}
		dispatches++
		check(dispatches < 512, "pipe dispatch bound")
		frame, e = processTable.Frame(picked)
		check(e == proc.OK, "pipe resume frame")
		satp, code := mm.SATP(r.root)
		check(code == mm.OK, "pipe SATP")
		processCurrent = picked
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(picked)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		switch processEvent.Get() {
		case 1, 4:
			check(processTable.Yield(picked) == proc.OK, "pipe task yielded/preempted")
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
			check(processTable.Yield(picked) == proc.OK, "pipe exec runnable")
		case 7:
			if _, ok := forkProcess(picked, 64); !ok {
				frame, _ = processTable.Frame(picked)
				frame.X[10] = ^uint64(0)
			}
			check(processTable.Yield(picked) == proc.OK, "pipe fork parent runnable")
		case 8:
			if !serviceWait(picked) {
				check(processTable.Yield(picked) == proc.OK, "pipe parent wait complete")
			}
		case 9:
			if !servicePipeIO(picked) {
				check(processTable.Yield(picked) == proc.OK, "pipe IO complete runnable")
			}
		case 2, 3:
			if processEvent.Get() != 2 || processExitCode != 0 {
				puts("PIPE result pid=")
				number(picked.PID)
				puts(" exit=")
				hex(uint64(processExitCode))
				puts(" cause=")
				hex(r.faultCause)
				puts(" value=")
				hex(r.faultValue)
				puts("\n")
			}
			check(processEvent.Get() == 2 && processExitCode == 0, "pipeline user success")
			if picked == h {
				check(r.forks == 1 && r.waitReaps == 1, "pipeline fork/wait")
				writeBlocked = r.ioWriteBlocks > 0
				brokenSeen = r.pipeBroken == 1
			} else {
				readBlocked = r.ioReadBlocks > 0
				eofSeen = r.pipeEOF == 1
			}
			exits++
			finishFamilyProcess(picked, 0)
		default:
			check(false, "unexpected pipe event")
		}
	}
	processPreemptEnabled = false
	check(exits == 2 && execs == 1 && readBlocked && writeBlocked && eofSeen && brokenSeen && idles > 0, "pipe blocking/EOF/broken results")
	check(pages.Stats().Free == before && kernelPipes.Stats() == (pipe.Stats{}) && allDescriptorsClosed(), "pipe pages/FDs/references fully reclaimed")
	puts("PASS pipes: 640 bytes, blocked read/write, fork/exec FDs, EOF/broken, dup/close and no leaks\n")
}
