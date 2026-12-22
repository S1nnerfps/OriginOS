//go:build originos

package main

import (
	"originos/internal/dtb"
	"originos/internal/mm"
	"unsafe"
)

//go:extern origin_boot_dtb
var bootDTB uintptr

//go:extern _kernel_start
var kernelStart [0]byte

//go:extern _text_end
var textEnd [0]byte

//go:extern _rodata_start
var rodataStart [0]byte

//go:extern _rodata_end
var rodataEnd [0]byte

//go:extern _kernel_end
var kernelEnd [0]byte

//go:extern origin_probe_resume
var probeResume [0]byte

//go:linkname probeStore origin_probe_store
func probeStore(addr uintptr)

//go:linkname probeExec origin_probe_exec
func probeExec(addr uintptr)

var memoryRAM [16]dtb.Range
var memoryFree [128]dtb.Range
var memoryRAMCount int
var dtbStart, dtbEnd uint64
var memoryProbeCause, memoryProbeAddress uint64
var memoryProbePassed bool

func addr(p *[0]byte) uint64 { return uint64(uintptr(unsafe.Pointer(p))) }
func down(n uint64) uint64   { return n &^ 4095 }
func up(n uint64) uint64     { return (n + 4095) &^ 4095 }

// The DTB describes RAM banks, not a free list. Exclude reservations,
// the running image and the DTB itself before admitting whole frames to
// the allocator. Overlapping banks must not contribute the same page twice.
func discoverMemory() {
	// Before DTB discovery, only the fixed 128 MiB bootstrap window is trusted
	// for pointer dereference. Fail rather than reading arbitrary boot pointers.
	dtbStart = uint64(bootDTB)
	check(dtbStart >= 0x80000000 && dtbStart <= 0x88000000-40 && dtbStart%8 == 0, "boot DTB pointer")
	header := unsafe.Slice((*byte)(unsafe.Pointer(bootDTB)), 40)
	size := uint64(header[4])<<24 | uint64(header[5])<<16 | uint64(header[6])<<8 | uint64(header[7])
	check(size >= 40 && size <= 1024*1024 && size <= 0x88000000-dtbStart, "boot DTB length")
	dtbEnd = dtbStart + size
	tree, e := dtb.Parse(unsafe.Slice((*byte)(unsafe.Pointer(bootDTB)), int(size)))
	check(e == dtb.OK, "parse boot DTB")
	var reserved [64]dtb.Range
	n, nr, e := tree.Discover(memoryRAM[:], reserved[:])
	check(e == dtb.OK && n > 0, "discover DTB memory")
	// Sort and merge RAM, including duplicate and overlapping banks.
	for i := 1; i < n; i++ {
		for j := i; j > 0 && memoryRAM[j].Start < memoryRAM[j-1].Start; j-- {
			memoryRAM[j], memoryRAM[j-1] = memoryRAM[j-1], memoryRAM[j]
		}
	}
	merged := 0
	for i := 0; i < n; i++ {
		r := memoryRAM[i]
		end := r.Start + r.Size
		check(r.Start >= 0x80000000 && end <= 0x88000000, "RAM outside supported bootstrap window")
		if merged > 0 && r.Start <= memoryRAM[merged-1].Start+memoryRAM[merged-1].Size {
			last := &memoryRAM[merged-1]
			if end > last.Start+last.Size {
				last.Size = end - last.Start
			}
		} else {
			memoryRAM[merged] = r
			merged++
		}
	}
	memoryRAMCount = merged
	containsKernel, containsDTB := false, false
	for i := 0; i < merged; i++ {
		r := memoryRAM[i]
		end := r.Start + r.Size
		if addr(&kernelStart) >= r.Start && addr(&kernelEnd) <= end {
			containsKernel = true
		}
		if dtbStart >= r.Start && dtbEnd <= end {
			containsDTB = true
		}
	}
	check(containsKernel && containsDTB, "kernel and DTB belong to discovered RAM")
	free := &memoryFree
	count := merged
	copy(free[:], memoryRAM[:merged])
	// Subtract every firmware reservation plus the complete ELF/runtime/stack
	// and DTB extents before choosing a contiguous allocator arena.
	for i := 0; i < nr+2; i++ {
		var cut dtb.Range
		if i < nr {
			cut = reserved[i]
		} else if i == nr {
			cut = dtb.Range{Start: addr(&kernelStart), Size: addr(&kernelEnd) - addr(&kernelStart)}
		} else {
			cut = dtb.Range{Start: dtbStart, Size: size}
		}
		lo, hi := cut.Start, cut.Start+cut.Size
		for j := 0; j < count; j++ {
			r := free[j]
			end := r.Start + r.Size
			if hi <= r.Start || lo >= end {
				continue
			}
			switch {
			case lo <= r.Start && hi >= end:
				free[j] = free[count-1]
				count--
				j--
			case lo <= r.Start:
				free[j] = dtb.Range{Start: hi, Size: end - hi}
			case hi >= end:
				free[j].Size = lo - r.Start
			default:
				check(count < len(free), "reservation fragments capacity")
				free[j].Size = lo - r.Start
				free[count] = dtb.Range{Start: hi, Size: end - hi}
				count++
			}
		}
	}
	var bestStart, bestSize uint64
	for i := 0; i < count; i++ {
		lo, hi := up(free[i].Start), down(free[i].Start+free[i].Size)
		if hi > lo && hi-lo > bestSize {
			bestStart, bestSize = lo, hi-lo
		}
	}
	check(bestSize >= 128*mm.PageSize, "usable RAM for page tables")
	if bestSize > mm.MaxPages*mm.PageSize {
		bestSize = mm.MaxPages * mm.PageSize
	}
	check(pages.Init(bestStart, bestStart+bestSize) == mm.OK, "DTB-derived physical arena")
	puts("DTB memory: ")
	number(uint64(merged))
	puts(" bank(s); arena ")
	hex(bestStart)
	puts("..")
	hex(bestStart + bestSize)
	puts("; DTB ")
	hex(dtbStart)
	puts(" reserved\n")
}

func mapPage(va, pa, flags uint64) {
	current := root
	for level := uint(2); level > 0; level-- {
		index := (va >> (12 + level*9)) & 511
		entry := table(current)[index]
		if entry&mm.PTEValid == 0 {
			next := page()
			table(current)[index] = pte(next, mm.PTEValid)
			current = next
		} else {
			check(!mm.PTELeaf(entry), "map over huge leaf")
			current = mm.PTEAddress(entry)
		}
	}
	slot := &table(current)[(va>>12)&511]
	check(*slot == 0, "duplicate mapping")
	*slot = pte(pa, flags)
}

func protectCodeAlias(pa uint64) {
	current := root
	for level := uint(2); level > 0; level-- {
		current = mm.PTEAddress(table(current)[(pa>>(12+level*9))&511])
	}
	table(current)[(pa>>12)&511] = pte(pa, mm.PTEValid|mm.PTERead|mm.PTEAccessed)
}

func mapKernel() {
	read := mm.PTEValid | mm.PTERead | mm.PTEAccessed
	write := read | mm.PTEWrite | mm.PTEDirty
	for i := 0; i < memoryRAMCount; i++ {
		r := memoryRAM[i]
		for p := up(r.Start); p < down(r.Start+r.Size); p += 4096 {
			flags := write
			switch {
			case p >= addr(&kernelStart) && p < addr(&textEnd):
				flags = read | mm.PTEExec
			case p >= addr(&rodataStart) && p < addr(&rodataEnd):
				flags = read
			case p >= down(dtbStart) && p < up(dtbEnd):
				flags = read
			}
			mapPage(p, p, flags)
		}
	}
	for _, p := range [...]uint64{0x100000, 0x10000000, uint64(fwConfigBase), 0xc000000, 0xc002000, 0xc201000} {
		mapPage(p, p, write)
	}
	for p := uint64(0x10001000); p <= 0x10008000; p += 4096 {
		mapPage(p, p, write)
	}
	mapPage(0x200b000, 0x200b000, read)
}

func testKernelPermissions() {
	memoryProbeCause, memoryProbeAddress = 15, addr(&kernelStart)
	memoryProbePassed = false
	probeStore(uintptr(memoryProbeAddress))
	check(memoryProbePassed, "kernel text read-only")
	memoryProbeCause, memoryProbeAddress = 15, addr(&rodataStart)
	memoryProbePassed = false
	probeStore(uintptr(memoryProbeAddress))
	check(memoryProbePassed, "kernel rodata read-only")
	p := page()
	memoryProbeCause, memoryProbeAddress = 12, p
	memoryProbePassed = false
	probeExec(uintptr(p))
	check(memoryProbePassed, "kernel data non-executable")
	memoryProbeCause = 0
	check(pages.Free(p) == mm.OK, "release permission test page")
	puts("PASS kernel permissions: text RX, rodata R, data RW/NX\n")
}
