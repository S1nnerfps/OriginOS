//go:build originos

package main

import (
	"originos/internal/fs"
	"originos/internal/virtio"
	"runtime/volatile"
	"unsafe"
)

var rootDisk virtio.Block
var rootVolume fs.Volume
var diskMounted bool
var diskIO diskDevice

const diskTimeout = uint64(10000000)

type diskDevice struct{}

func (*diskDevice) ReadSector(s uint64, b []byte) bool {
	return rootDisk.ReadSector(s, b, diskTimeout) == virtio.OK
}
func (*diskDevice) WriteSector(s uint64, b []byte) bool {
	return rootDisk.WriteSector(s, b, diskTimeout) == virtio.OK
}
func (*diskDevice) Flush() bool { return rootDisk.Flush(diskTimeout) == virtio.OK }

// Publish diskMounted only after journal recovery. A present disk without
// Flush cannot guarantee the ordering between log data and commit records.
func initStorage() {
	var base uintptr
	for p := uintptr(0x10001000); p <= 0x10008000; p += 4096 {
		if volatile.LoadUint32((*uint32)(unsafe.Pointer(p))) == 0x74726976 && volatile.LoadUint32((*uint32)(unsafe.Pointer(p+8))) == 2 {
			base = p
			break
		}
	}
	if base == 0 {
		puts("Storage: no disk; diagnostic monitor only\n")
		return
	}
	// Allocator pages are pinned, supervisor-only and identity mapped in every
	// process. The synchronous driver bounces through this single DMA page.
	workspace := page()
	check(rootDisk.Init(base, unsafe.Slice((*byte)(unsafe.Pointer(uintptr(workspace))), 4096), clockCounts) == virtio.OK, "initialize S-mode VirtIO block")
	check(!rootDisk.ReadOnly() && rootDisk.HasFlush(), "writable disk with durable flush")
	check(rootVolume.MountReadWrite(&diskIO, rootDisk.Capacity()) == fs.OK, "mount and recover root OriginFS")
	diskMounted = true
	puts("Storage: OriginFS mounted read/write in S-mode\n")
}
