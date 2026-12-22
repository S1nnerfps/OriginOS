//go:build originos

// Package virtio implements a synchronous modern VirtIO MMIO block transport.
// The caller serializes operations and supplies pinned, identity-mapped DMA RAM.
package virtio

import (
	"device/riscv"
	"runtime/volatile"
	"unsafe"
)

type Error uint8

const (
	OK Error = iota
	InvalidArgument
	NotBlockDevice
	Unsupported
	DeviceFailure
	NotReady
	OutOfRange
	ReadOnly
	Timeout
	IOError
)

const SectorSize = 512
const WorkspaceSize = 4096
const queueSize = uint16(8)

// Block owns one split queue and one request at a time. Workspace must remain
// pinned until Reset succeeds, including after a timeout or device failure.
type Block struct {
	base, mem              uintptr
	now                    func() uint64
	capacity               uint64
	available, used        uint16
	readOnly, flush, ready bool
}

func (d *Block) read(reg uintptr) uint32 {
	return volatile.LoadUint32((*uint32)(unsafe.Pointer(d.base + reg)))
}
func (d *Block) write(reg uintptr, v uint32) {
	volatile.StoreUint32((*uint32)(unsafe.Pointer(d.base+reg)), v)
}
func load16(p uintptr) uint16     { return volatile.LoadUint16((*uint16)(unsafe.Pointer(p))) }
func load32(p uintptr) uint32     { return volatile.LoadUint32((*uint32)(unsafe.Pointer(p))) }
func store16(p uintptr, v uint16) { volatile.StoreUint16((*uint16)(unsafe.Pointer(p)), v) }
func store32(p uintptr, v uint32) { volatile.StoreUint32((*uint32)(unsafe.Pointer(p)), v) }
func store64(p uintptr, v uint64) { volatile.StoreUint64((*uint64)(unsafe.Pointer(p)), v) }
func fence()                      { riscv.Asm("fence iorw, iorw") }
func (d *Block) failed() Error {
	d.ready = false
	d.write(0x70, d.read(0x70)|128)
	return DeviceFailure
}
func (d *Block) address(reg, p uintptr) {
	d.write(reg, uint32(p))
	d.write(reg+4, uint32(uint64(p)>>32))
}

// Init only accepts modern MMIO version 2 and VIRTIO_F_VERSION_1. It never
// reinitializes an active instance; call Reset before reusing the workspace.
func (d *Block) Init(base uintptr, workspace []byte, now func() uint64) Error {
	if d.mem != 0 || base == 0 || base%4 != 0 || len(workspace) < WorkspaceSize || now == nil {
		return InvalidArgument
	}
	mem := uintptr(unsafe.Pointer(&workspace[0]))
	if mem%4096 != 0 {
		return InvalidArgument
	}
	if volatile.LoadUint32((*uint32)(unsafe.Pointer(base))) != 0x74726976 {
		return NotBlockDevice
	}
	if volatile.LoadUint32((*uint32)(unsafe.Pointer(base+4))) != 2 {
		return Unsupported
	}
	if volatile.LoadUint32((*uint32)(unsafe.Pointer(base+8))) != 2 {
		return NotBlockDevice
	}
	d.base, d.mem, d.now = base, mem, now
	// Reset must be observed before queue memory is initialized or repurposed.
	d.write(0x70, 0)
	start := now()
	for d.read(0x70) != 0 {
		if now()-start >= 10000000 {
			return Timeout
		}
	}
	for i := uintptr(0); i < WorkspaceSize; i += 8 {
		store64(mem+i, 0)
	}
	d.write(0x70, 1)
	d.write(0x70, 3)
	d.write(0x14, 1)
	high := d.read(0x10)
	if high&1 == 0 {
		d.failed()
		return Unsupported
	}
	d.write(0x14, 0)
	low := d.read(0x10)
	accepted := low & ((1 << 5) | (1 << 9))
	d.readOnly = accepted&(1<<5) != 0
	d.flush = accepted&(1<<9) != 0
	d.write(0x24, 0)
	d.write(0x20, accepted)
	d.write(0x24, 1)
	d.write(0x20, 1)
	d.write(0x70, 11)
	if d.read(0x70)&(8|64|128) != 8 {
		return d.failed()
	}
	d.write(0x30, 0)
	if d.read(0x44) != 0 || d.read(0x34) < uint32(queueSize) {
		return d.failed()
	}
	d.write(0x38, uint32(queueSize))
	d.address(0x80, mem)
	d.address(0x90, mem+0x100)
	d.address(0xa0, mem+0x200)
	store16(mem+0x100, 1) // suppress used-buffer notifications; polling driver
	fence()
	d.write(0x44, 1)
	stable := false
	for attempt := 0; attempt < 16; attempt++ {
		generation := d.read(0xfc)
		lo, hi := d.read(0x100), d.read(0x104)
		fence()
		if generation == d.read(0xfc) {
			d.capacity = uint64(hi)<<32 | uint64(lo)
			stable = true
			break
		}
	}
	if !stable || d.capacity == 0 {
		return d.failed()
	}
	d.available, d.used = 0, 0
	d.write(0x70, 15)
	if d.read(0x70) != (1 | 2 | 4 | 8) {
		return d.failed()
	}
	d.ready = true
	return OK
}

func (d *Block) Capacity() uint64 { return d.capacity }
func (d *Block) ReadOnly() bool   { return d.readOnly }
func (d *Block) HasFlush() bool   { return d.flush }

func (d *Block) descriptor(index uint16, addr uintptr, length uint32, flags, next uint16) {
	p := d.mem + uintptr(index)*16
	store64(p, uint64(addr))
	store32(p+8, length)
	store16(p+12, flags)
	store16(p+14, next)
}

func (d *Block) submit(kind uint32, sector uint64, timeout uint64) Error {
	if !d.ready {
		return NotReady
	}
	if timeout == 0 || timeout > 1<<63 {
		return InvalidArgument
	}
	if d.read(0x70)&(64|128) != 0 {
		return d.failed()
	}
	request, status, bounce := d.mem+0x300, d.mem+0x320, d.mem+0x400
	store32(request, kind)
	store32(request+4, 0)
	store64(request+8, sector)
	volatile.StoreUint8((*uint8)(unsafe.Pointer(status)), 255)
	next := uint16(1)
	if kind == 4 {
		next = 2
	}
	d.descriptor(0, request, 16, 1, next)
	if kind != 4 {
		flags := uint16(1)
		if kind == 0 {
			flags |= 2
		}
		d.descriptor(1, bounce, SectorSize, flags, 2)
	}
	d.descriptor(2, status, 1, 2, 0)
	avail := d.mem + 0x100
	store16(avail+4+uintptr(d.available%queueSize)*2, 0)
	fence()
	d.available++
	store16(avail+2, d.available)
	fence()
	d.write(0x50, 0)
	start := d.now()
	used := d.mem + 0x200
	for load16(used+2) == d.used {
		if d.now()-start >= timeout {
			d.ready = false
			d.write(0x70, d.read(0x70)|128)
			return Timeout
		}
		if d.read(0x70)&(64|128) != 0 {
			return d.failed()
		}
	}
	fence()
	if load16(used+2) != d.used+1 {
		return d.failed()
	}
	element := used + 4 + uintptr(d.used%queueSize)*8
	if load32(element) != 0 {
		return d.failed()
	}
	length := load32(element + 4)
	completion := volatile.LoadUint8((*uint8)(unsafe.Pointer(status)))
	d.used++
	pending := d.read(0x60) & 3
	if pending != 0 {
		d.write(0x64, pending)
	}
	if completion == 1 {
		return IOError
	}
	if completion == 2 {
		return Unsupported
	}
	if completion != 0 || length < 1 || (kind == 0 && length < SectorSize+1) {
		return d.failed()
	}
	return OK
}

func (d *Block) ReadSector(sector uint64, dst []byte, timeout uint64) Error {
	if !d.ready {
		return NotReady
	}
	if len(dst) != SectorSize {
		return InvalidArgument
	}
	if sector >= d.capacity {
		return OutOfRange
	}
	e := d.submit(0, sector, timeout)
	if e != OK {
		return e
	}
	for i := uintptr(0); i < SectorSize; i++ {
		dst[i] = volatile.LoadUint8((*uint8)(unsafe.Pointer(d.mem + 0x400 + i)))
	}
	return OK
}
func (d *Block) WriteSector(sector uint64, src []byte, timeout uint64) Error {
	if !d.ready {
		return NotReady
	}
	if len(src) != SectorSize {
		return InvalidArgument
	}
	if sector >= d.capacity {
		return OutOfRange
	}
	if d.readOnly {
		return ReadOnly
	}
	for i := uintptr(0); i < SectorSize; i++ {
		volatile.StoreUint8((*uint8)(unsafe.Pointer(d.mem+0x400+i)), src[i])
	}
	return d.submit(1, sector, timeout)
}
func (d *Block) Flush(timeout uint64) Error {
	if !d.ready {
		return NotReady
	}
	if !d.flush {
		return Unsupported
	}
	return d.submit(4, 0, timeout)
}

// Reset quiesces DMA before releasing the workspace. Failure leaves it pinned.
func (d *Block) Reset(timeout uint64) Error {
	if d.mem == 0 {
		return NotReady
	}
	if timeout == 0 || timeout > 1<<63 {
		return InvalidArgument
	}
	d.ready = false
	d.write(0x70, 0)
	start := d.now()
	for d.read(0x70) != 0 {
		if d.now()-start >= timeout {
			return Timeout
		}
	}
	fence()
	*d = Block{}
	return OK
}
