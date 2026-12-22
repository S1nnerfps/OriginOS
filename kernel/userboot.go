//go:build originos

package main

import (
	"originos/internal/diskfs"
	"originos/internal/fs"
	"originos/internal/proc"
	"unsafe"
)

// The returned slice aliases diskExecImage. Verify the role and load the
// image from these same bytes before another disk exec reuses the buffer.
func readDiskELF() []byte {
	if !diskMounted || execPathLength < 1 || execPathLength >= len(execPath) {
		return nil
	}
	id, e := rootVolume.Lookup(unsafe.String(&execPath[0], execPathLength))
	if e != fs.OK {
		return nil
	}
	node, e := rootVolume.Stat(id)
	if e != fs.OK || node.Type != diskfs.TypeFile || node.Size == 0 || node.Size > uint64(len(diskExecImage)) {
		return nil
	}
	image := diskExecImage[:int(node.Size)]
	n, e := rootVolume.ReadAt(id, 0, image)
	if e != fs.OK || n != len(image) {
		return nil
	}
	return image
}

// A missing init is a supported diagnostic boot. Once init is found,
// loading it and registering PID 1 as reaper are required for user mode.
func bootUserspace() bool {
	if !diskMounted {
		return false
	}
	if _, e := rootVolume.Lookup("/sbin/init"); e != fs.OK {
		return false
	}
	check(processTable.Stats().Free == proc.MaxProcs && allDescriptorsClosed(), "userspace starts with empty task table")
	// Diagnostics have ended and retain no live handles. Production init starts
	// in a fresh namespace at PID 1; later PID/lease allocation stays monotonic.
	processTable = proc.Table{}
	execPathLength = copy(execPath[:], "/sbin/init")
	execPath[execPathLength] = 0
	execTwoArgs("init", "boot")
	h, ok := launchELF(8)
	check(ok, "load disk init")
	check(processTable.SetReaper(h) == proc.OK, "register init reaper")
	puts("Starting disk /sbin/init as PID 1\n")
	check(runUserProcesses(0), "init exited successfully")
	puts("init exited; diagnostic monitor\n")
	return true
}
