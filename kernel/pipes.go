//go:build originos

package main

import (
	"originos/internal/file"
	"originos/internal/pipe"
	"originos/internal/proc"
	"originos/internal/vm"
)

const maxFDs = 8
const (
	fdNone uint8 = iota
	fdConsoleRead
	fdConsoleWrite
	fdPipeRead
	fdPipeWrite
	fdRegular
)

type fileDescriptor struct {
	kind uint8
	end  pipe.End
	file file.End
}
type pendingPipeIO struct {
	active, waiting, write bool
	fd, va, length         uint64
	token                  pipe.Token
}

var processFDs [proc.MaxProcs][maxFDs]fileDescriptor
var kernelPipes pipe.Table

func initDescriptors(h proc.Handle) {
	fds := &processFDs[h.Slot]
	for i := range fds {
		check(fds[i].kind == fdNone, "reused slot has no descriptors")
	}
	fds[0].kind = fdConsoleRead
	fds[1].kind = fdConsoleWrite
	fds[2].kind = fdConsoleWrite
}
func freeDescriptor(h proc.Handle) int {
	for i := range processFDs[h.Slot] {
		if processFDs[h.Slot][i].kind == fdNone {
			return i
		}
	}
	return -1
}
func duplicateDescriptor(h proc.Handle, fd uint64) uint64 {
	if fd >= maxFDs || processFDs[h.Slot][fd].kind == fdNone {
		return ^uint64(0)
	}
	slot := freeDescriptor(h)
	if slot < 0 {
		return ^uint64(0)
	}
	d, ok := retainDescriptor(processFDs[h.Slot][fd])
	if !ok {
		return ^uint64(0)
	}
	processFDs[h.Slot][slot] = d
	return uint64(slot)
}

// A copied descriptor needs its own closeable reference, even though the
// pipe or open-file offset remains shared. Console descriptors own neither.
func retainDescriptor(d fileDescriptor) (fileDescriptor, bool) {
	if d.kind == fdPipeRead || d.kind == fdPipeWrite {
		end, e := kernelPipes.Retain(d.end)
		if e != pipe.OK {
			return fileDescriptor{}, false
		}
		d.end = end
	}
	if d.kind == fdRegular {
		end, e := openFiles.Retain(d.file)
		if e != file.OK {
			return fileDescriptor{}, false
		}
		d.file = end
	}
	return d, d.kind != fdNone
}

// The destination must start empty. Roll back the entire acquired prefix
// on failure so an unpublished child cannot keep a pipe writer alive.
func copyDescriptors(parent, child proc.Handle) bool {
	for i := range processFDs[child.Slot] {
		check(processFDs[child.Slot][i].kind == fdNone, "fork FD destination clear")
	}
	for i, d := range processFDs[parent.Slot] {
		if d.kind != fdNone {
			copy, ok := retainDescriptor(d)
			if !ok {
				closeProcessFDs(child)
				return false
			}
			d = copy
		}
		processFDs[child.Slot][i] = d
	}
	return true
}
func closeDescriptor(h proc.Handle, fd uint64) bool {
	if fd >= maxFDs {
		return false
	}
	d := processFDs[h.Slot][fd]
	if d.kind == fdNone {
		return false
	}
	processFDs[h.Slot][fd] = fileDescriptor{}
	if d.kind == fdPipeRead || d.kind == fdPipeWrite {
		info, e := kernelPipes.Inspect(d.end)
		check(e == pipe.OK, "valid descriptor reference")
		check(kernelPipes.Close(d.end) == pipe.OK, "close descriptor reference")
		wakePipe(info.Token)
	}
	if d.kind == fdRegular {
		closeRegular(d.file)
	}
	return true
}
func closeProcessFDs(h proc.Handle) {
	processRecords[h.Slot].io = pendingPipeIO{}
	for i := range processFDs[h.Slot] {
		closeDescriptor(h, uint64(i))
	}
}

func createPipeFDs(h proc.Handle, out uint64) bool {
	a, b := -1, -1
	for i := range processFDs[h.Slot] {
		if processFDs[h.Slot][i].kind == fdNone {
			if a < 0 {
				a = i
			} else {
				b = i
				break
			}
		}
	}
	if b < 0 {
		return false
	}
	r, w, e := kernelPipes.Create()
	if e != pipe.OK {
		return false
	}
	encodePointer(processBuffer[:8], uint64(a)|uint64(b)<<32)
	if _, status := processSpace(&processRecords[h.Slot]).CopyOut(out, processBuffer[:8]); status != vm.OK {
		kernelPipes.Close(r)
		kernelPipes.Close(w)
		return false
	}
	processFDs[h.Slot][a] = fileDescriptor{kind: fdPipeRead, end: r}
	processFDs[h.Slot][b] = fileDescriptor{kind: fdPipeWrite, end: w}
	return true
}
func wakePipe(token pipe.Token) {
	for i := range processRecords {
		r := &processRecords[i]
		if !r.io.active || !r.io.waiting || r.io.token != token {
			continue
		}
		s, e := processTable.Get(r.handle)
		check(e == proc.OK && s.State == proc.Sleeping && !r.waitPending && !r.sleepArmed, "pipe waiter reason")
		n, e := processTable.Wake(r.handle.PID)
		check(e == proc.OK && n == 1, "wake pipe waiter")
		r.io.waiting = false
	}
}

// Complete the saved syscall and restore the interrupt state exactly once.
// False tells the scheduler that the task did not go back to sleep.
func finishIO(h proc.Handle, result uint64, status uintptr) bool {
	r := &processRecords[h.Slot]
	r.io = pendingPipeIO{}
	frame, e := processTable.Frame(h)
	check(e == proc.OK, "fd IO return frame")
	frame.X[10] = result
	schedulerUnmask(status)
	return false
}

// Called only on the scheduler stack. Conditions, queue mutation and sleeping
// share one masked-SIE critical section; wakeups recheck rather than assume IO.
func servicePipeIO(h proc.Handle) bool {
	r := &processRecords[h.Slot]
	status := schedulerMask()
	check(r.io.active && !r.waitPending && !r.sleepArmed, "valid pending fd IO")
	request := r.io
	if request.fd >= maxFDs || request.length > uint64(len(processBuffer)) {
		return finishIO(h, ^uint64(0), status)
	}
	d := processFDs[h.Slot][request.fd]
	if d.kind == fdNone || request.write && (d.kind != fdConsoleWrite && d.kind != fdPipeWrite && d.kind != fdRegular) || !request.write && (d.kind != fdConsoleRead && d.kind != fdPipeRead && d.kind != fdRegular) {
		return finishIO(h, ^uint64(0), status)
	}
	if request.length == 0 {
		return finishIO(h, 0, status)
	}
	buffer := processBuffer[:int(request.length)]
	if request.write {
		if _, e := processSpace(r).CopyIn(buffer, request.va); e != vm.OK {
			return finishIO(h, ^uint64(0), status)
		}
		if d.kind == fdConsoleWrite {
			for _, b := range buffer {
				putc(b)
			}
			r.writes++
			return finishIO(h, request.length, status)
		}
	} else if d.kind == fdConsoleRead {
		return consoleRead(h, request, status)
	}
	if d.kind == fdRegular {
		return fileIO(h, d, request, status)
	}
	info, e := kernelPipes.Inspect(d.end)
	check(e == pipe.OK, "fd IO lease")
	var n int
	if request.write {
		n, e = kernelPipes.Write(d.end, buffer)
	} else {
		n, e = kernelPipes.Peek(d.end, buffer)
	}
	if e == pipe.WouldBlock {
		r.io.token = info.Token
		r.io.waiting = true
		if wouldDeadlock(h) {
			return finishIO(h, ^uint64(0)-1, status)
		}
		if request.write {
			r.ioWriteBlocks++
		} else {
			r.ioReadBlocks++
		}
		check(processTable.Sleep(h, h.PID) == proc.OK, "pipe condition sleep")
		schedulerUnmask(status)
		return true
	}
	if e == pipe.Broken {
		r.pipeBroken++
		return finishIO(h, ^uint64(0), status)
	}
	check(e == pipe.OK, "pipe IO result")
	if !request.write {
		if n != 0 {
			if _, e := processSpace(r).CopyOut(request.va, buffer[:n]); e != vm.OK {
				return finishIO(h, ^uint64(0), status)
			}

			// Peek leaves bytes queued until CopyOut succeeds. A bad destination
			// must not steal data from a later reader.
			check(kernelPipes.Consume(d.end, n) == pipe.OK, "commit pipe read after copyout")
		} else {
			r.pipeEOF++
		}
	}
	wakePipe(info.Token)
	return finishIO(h, uint64(n), status)
}
func allDescriptorsClosed() bool {
	for i := range processFDs {
		for j := range processFDs[i] {
			if processFDs[i][j].kind != fdNone {
				return false
			}
		}
	}
	return true
}
