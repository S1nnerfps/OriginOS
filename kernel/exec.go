//go:build originos

package main

import (
	"originos/internal/elf"
	"originos/internal/mm"
	"originos/internal/proc"
	"originos/internal/vm"
	"unsafe"
)

//go:extern origin_elf_first_start
var elfFirstStart [0]byte

//go:extern origin_elf_first_end
var elfFirstEnd [0]byte

//go:extern origin_elf_second_start
var elfSecondStart [0]byte

//go:extern origin_elf_second_end
var elfSecondEnd [0]byte

//go:extern origin_elf_fork_start
var elfForkStart [0]byte

//go:extern origin_elf_fork_end
var elfForkEnd [0]byte

//go:extern origin_elf_pipe_start
var elfPipeStart [0]byte

//go:extern origin_elf_pipe_end
var elfPipeEnd [0]byte

//go:extern origin_elf_reader_start
var elfReaderStart [0]byte

//go:extern origin_elf_reader_end
var elfReaderEnd [0]byte

//go:extern origin_elf_files_start
var elfFilesStart [0]byte

//go:extern origin_elf_files_end
var elfFilesEnd [0]byte

const elfStackBase = uint64(0x41001000) // one unmapped guard page below
const elfStackTop = elfStackBase + 4096

// One exec can be pending: the syscall returns directly to the scheduler and
// is fully processed before another user task is dispatched. Keep large
// scratch objects static for TinyGo gc=none, never on an interrupted stack.
var execCandidate, execRetired processRecord
var execFrame proc.TrapFrame
var execPath [257]byte
var execPathLength int
var diskExecImage [128 * 1024]byte
var execArguments struct {
	data    [4][64]byte
	lengths [4]int
	count   int
}
var execTarget uint8

func builtinELF(id uint8) []byte {
	lo, hi := addr(&elfFirstStart), addr(&elfFirstEnd)
	if id == 2 {
		lo, hi = addr(&elfSecondStart), addr(&elfSecondEnd)
	}
	if id == 4 {
		lo, hi = addr(&elfForkStart), addr(&elfForkEnd)
	}
	if id == 5 {
		lo, hi = addr(&elfPipeStart), addr(&elfPipeEnd)
	}
	if id == 6 {
		lo, hi = addr(&elfReaderStart), addr(&elfReaderEnd)
	}
	if id == 7 {
		lo, hi = addr(&elfFilesStart), addr(&elfFilesEnd)
	}
	if id != 1 && id != 2 && id != 3 && id != 4 && id != 5 && id != 6 && id != 7 {
		return nil
	}
	if id == 3 {
		hi = lo + 8
	} // deliberately malformed image for exec failure regression
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(lo))), int(hi-lo))
}
func execTwoArgs(a, b string) {
	execArguments.data = [4][64]byte{}
	execArguments.count = 2
	execArguments.lengths[0] = copy(execArguments.data[0][:], a) + 1
	execArguments.lengths[1] = copy(execArguments.data[1][:], b) + 1
}
func decodePointer(b []byte) uint64 {
	var v uint64
	for n := 0; n < 8; n++ {
		v |= uint64(b[n]) << uint(n*8)
	}
	return v
}
func encodePointer(b []byte, v uint64) {
	for n := 0; n < 8; n++ {
		b[n] = byte(v >> uint(n*8))
	}
}

// Snapshot path and argv while the old address space is active. The new
// image cannot dereference the caller's pointers. The scheduler consumes
// this single-hart scratch state before dispatching the next process.
func captureExec(r *processRecord, path, argv uint64) bool {
	space := processSpace(r)
	n, e := space.CopyInstr(execPath[:], path)
	if e != vm.OK {
		return false
	}
	execPathLength = n - 1
	var id uint8
	switch unsafe.String(&execPath[0], n-1) {
	case "/elf/first":
		id = 1
	case "/elf/second":
		id = 2
	case "/elf/bad":
		id = 3
	case "/elf/fork":
		id = 4
	case "/elf/pipe":
		id = 5
	case "/elf/reader":
		id = 6
	default:
		if !diskMounted || n < 2 || execPath[0] != '/' {
			return false
		}
		id = 8
	}
	execArguments.count = 0
	for i := 0; i <= len(execArguments.data); i++ {
		offset := uint64(i) * 8
		if argv > ^uint64(0)-offset {
			return false
		}
		_, e = space.CopyIn(processBuffer[:8], argv+offset)
		if e != vm.OK {
			return false
		}
		p := decodePointer(processBuffer[:8])
		if p == 0 {
			execTarget = id
			return true
		}
		if i == len(execArguments.data) {
			return false
		}
		n, e = space.CopyInstr(execArguments.data[i][:], p)
		if e != vm.OK {
			return false
		}
		execArguments.lengths[i] = n
		execArguments.count++
	}
	return false
}

// Construct the candidate off to the side. On any failure the caller must
// release partial allocations; the current process still owns its old image.
func prepareELF(h proc.Handle, id uint8, limit int) bool {
	execCandidate = processRecord{handle: h, allocationLimit: limit}
	execFrame = proc.TrapFrame{}
	data := builtinELF(id)
	if id == 8 {
		data = readDiskELF()
		execCandidate.relayRole = diskELFRelayRole(h, data)
	}
	image, e := elf.Parse(data, elf.Policy{MinVA: 0x40000000, MaxVA: 0x41000000})
	if e != elf.OK || image.PageCount() > 32 {
		return false
	}
	r := &execCandidate
	r.root = r.alloc()
	if r.root == 0 {
		return false
	}
	table(r.root)[0] = table(root)[0]
	table(r.root)[2] = table(root)[2]
	write := mm.PTEValid | mm.PTERead | mm.PTEWrite | mm.PTEAccessed | mm.PTEDirty
	for off := uint64(0); off < processStackSize; off += 4096 {
		if !r.mapUser(processStackBase(h)+off, r.alloc(), write) {
			return false
		}
	}
	for index := 0; index < image.SegmentCount(); index++ {
		segment, status := image.Segment(index)
		if status != elf.OK {
			return false
		}
		for va := segment.PageStart(); va < segment.PageEnd(); va += 4096 {
			pa := r.alloc()
			if pa == 0 {
				return false
			}
			flags, status := image.Page(index, va, unsafe.Slice((*byte)(unsafe.Pointer(uintptr(pa))), 4096))
			if status != elf.OK {
				return false
			}
			pteFlags := mm.PTEValid | mm.PTEUser | mm.PTEAccessed
			if flags&elf.Read != 0 {
				pteFlags |= mm.PTERead
			}
			if flags&elf.Write != 0 {
				pteFlags |= mm.PTEWrite | mm.PTEDirty
			}
			if flags&elf.Execute != 0 {
				pteFlags |= mm.PTEExec
				if r.code == 0 {
					r.code = pa
				}
			}
			if !r.mapUser(va, pa, pteFlags) {
				return false
			}
			if flags&elf.Write == 0 {
				r.protect(pa)
			}
		}
	}
	if !r.mapUser(elfStackBase, r.alloc(), write|mm.PTEUser) {
		return false
	}
	space := processSpace(r)
	var pointers [4]uint64
	sp := elfStackTop
	for i := 0; i < execArguments.count; i++ {
		n := execArguments.lengths[i]
		if n < 1 || n > 64 {
			return false
		}
		sp -= uint64(n)
		pointers[i] = sp
		if _, e := space.CopyOut(sp, execArguments.data[i][:n]); e != vm.OK {
			return false
		}
	}
	sp = (sp - uint64((execArguments.count+1)*8)) &^ 15
	if sp < elfStackBase {
		return false
	}
	for i := 0; i <= execArguments.count; i++ {
		p := uint64(0)
		if i < execArguments.count {
			p = pointers[i]
		}
		encodePointer(processBuffer[:8], p)
		if _, e := space.CopyOut(sp+uint64(i*8), processBuffer[:8]); e != vm.OK {
			return false
		}
	}
	if _, e := space.Walk(image.Entry(), vm.Write); e != vm.Permission {
		return false
	}
	if _, e := space.Walk(elfStackBase-4096, vm.Read); e != vm.Unmapped {
		return false
	}
	execFrame.EPC = image.Entry()
	execFrame.Status = 32
	execFrame.X[2] = sp
	execFrame.X[10] = uint64(execArguments.count)
	execFrame.X[11] = sp
	return true
}

func execResources(r *processRecord) proc.Resources {
	return proc.Resources{RootPA: r.root, KernelStackBase: processStackBase(r.handle), KernelStackSize: processStackSize}
}

// ReplaceResources commits the new address space without changing PID or
// FD ownership. Keep the retired image alive until the new frame and page
// ownership have been installed on the scheduler stack.
func replaceELF(h proc.Handle, id uint8, limit int) bool {
	if !prepareELF(h, id, limit) {
		execCandidate.release()
		return false
	}
	r := &processRecords[h.Slot]
	old, e := processTable.ReplaceResources(h, execResources(&execCandidate))
	if e != proc.OK {
		execCandidate.release()
		return false
	}
	check(old.RootPA == r.root, "exec replaced expected old image")
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "exec commit frame")
	*frame = execFrame
	execCandidate.execs = r.execs + 1
	execCandidate.execFailures = r.execFailures
	execCandidate.writes = r.writes
	execCandidate.yields = r.yields
	execCandidate.preemptions = r.preemptions
	execCandidate.forks = r.forks
	execCandidate.waitReaps = r.waitReaps
	execCandidate.waitBlocks = r.waitBlocks
	execCandidate.waitStatusErrors = r.waitStatusErrors
	execCandidate.waitNoChildren = r.waitNoChildren
	execRetired = *r
	*r = execCandidate
	execCandidate = processRecord{}
	oldCode := execRetired.code
	oldRefs, status := pages.RefCount(oldCode)
	check(status == mm.OK && oldRefs != 0, "exec old image reference")
	releaseDisplay(h)
	execRetired.release() // original SATP/stack is inactive; committed PID stays
	refs, status := pages.RefCount(oldCode)
	check(status == mm.OK && refs == oldRefs-1, "exec old image reference released")
	return true
}

func testELFExec() {
	before := pages.Stats().Free
	h, e := processTable.Alloc()
	check(e == proc.OK, "allocate ELF process")
	execTwoArgs("first", "hello")
	if !prepareELF(h, 1, 64) {
		execCandidate.release()
		processTable.Abort(h)
		check(false, "prepare initial ELF")
	}
	r := &processRecords[h.Slot]
	*r = execCandidate
	execCandidate = processRecord{}
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "initial ELF frame")
	*frame = execFrame
	check(processTable.Publish(h, execResources(r)) == proc.OK, "publish ELF process")
	initDescriptors(h)
	picked, e := processTable.Pick()
	check(e == proc.OK && picked == h, "pick ELF rollback probe")
	frame, e = processTable.Frame(h)
	check(e == proc.OK, "ELF rollback frame")
	oldRoot, oldFrame, free := r.root, *frame, pages.Stats().Free
	execTwoArgs("second", "done")
	check(!replaceELF(h, 2, 24), "exec middle-allocation failure")
	check(r.root == oldRoot && *frame == oldFrame && pages.Stats().Free == free, "failed exec preserves image/frame/pages")
	s, e := processTable.Get(h)
	check(e == proc.OK && s.Handle == h && s.Resources.RootPA == oldRoot, "failed exec preserves PID/resources")
	check(processTable.Yield(h) == proc.OK, "rollback task runnable")
	processPreemptEnabled = true
	for dispatches := 0; ; dispatches++ {
		check(dispatches < 128, "ELF exec bounded progress")
		picked, e = processTable.Pick()
		check(e == proc.OK && picked == h, "same ELF PID scheduled")
		frame, e = processTable.Frame(h)
		check(e == proc.OK, "ELF resume frame")
		satp, status := mm.SATP(r.root)
		check(status == mm.OK, "ELF satp")
		processCurrent = h
		processEvent.Set(0)
		processEnter(frame, uintptr(processStackBase(h)+processStackSize), uintptr(satp))
		processCurrent = proc.Handle{}
		switch processEvent.Get() {
		case 1, 4:
			check(processTable.Yield(h) == proc.OK, "ELF yielded/preempted")
		case 6:
			if !replaceELF(h, execTarget, 64) {
				r.execFailures++
				frame, e = processTable.Frame(h)
				check(e == proc.OK, "failed exec return frame")
				frame.X[10] = ^uint64(0)
			}
			check(processTable.Yield(h) == proc.OK, "post-exec runnable")
		case 2:
			if processExitCode != 0 || r.execs != 1 || r.execFailures != 7 || r.writes != 2 || r.yields != 1 {
				puts("ELF result: exit=")
				hex(uint64(processExitCode))
				puts(" execs=")
				number(r.execs)
				puts(" failures=")
				number(r.execFailures)
				puts(" writes=")
				number(r.writes)
				puts(" yields=")
				number(r.yields)
				puts("\n")
			}
			check(processExitCode == 0 && r.execs == 1 && r.execFailures == 7 && r.writes == 2 && r.yields == 1, "ELF exec user results")
			check(r.root != oldRoot, "successful exec switched image")
			closeProcessFDs(h)
			check(processTable.Exit(h, 0) == proc.OK, "ELF exit")
			_, _, e = processTable.Reap(h)
			check(e == proc.OK, "ELF reap")
			r.release()
			processPreemptEnabled = false
			check(pages.Stats().Free == before && processTable.Stats().Free == proc.MaxProcs, "ELF exec full reclaim")
			puts("PASS ELF exec: real ET_EXEC/argv/BSS, same PID replacement, invalid/allocation rollback, no leaks\n")
			return
		default:
			check(false, "unexpected ELF process event")
		}
	}
}
