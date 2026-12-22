//go:build originos

package virtio

import (
	"runtime/volatile"
	"unsafe"
)

const serialBufferSize = 256

// Console provides a polled port on a dedicated modern MMIO device.
// It uses one descriptor in each queue and requires a pinned workspace page.
type Console struct {
	base   uintptr
	now    func() uint64
	rx, tx serialQueue
	length int
	offset int
	ready  bool
}

type serialQueue struct {
	mem       uintptr
	available uint16
	used      uint16
}

func (d *Console) read(reg uintptr) uint32 {
	return volatile.LoadUint32((*uint32)(unsafe.Pointer(d.base + reg)))
}

func (d *Console) write(reg uintptr, value uint32) {
	volatile.StoreUint32((*uint32)(unsafe.Pointer(d.base+reg)), value)
}

func (d *Console) address(reg, addr uintptr) {
	d.write(reg, uint32(addr))
	d.write(reg+4, uint32(uint64(addr)>>32))
}

func (d *Console) setup(index uint32, queue *serialQueue) bool {
	d.write(0x30, index)
	if d.read(0x44) != 0 || d.read(0x34) < uint32(queueSize) {
		return false
	}
	d.write(0x38, uint32(queueSize))
	d.address(0x80, queue.mem)
	d.address(0x90, queue.mem+0x100)
	d.address(0xa0, queue.mem+0x200)
	store16(queue.mem+0x100, 1)
	fence()
	d.write(0x44, 1)
	return true
}

func (d *Console) Init(base uintptr, workspace []byte, now func() uint64) Error {
	if d.base != 0 || base == 0 || base%4 != 0 || len(workspace) < WorkspaceSize || now == nil {
		return InvalidArgument
	}
	mem := uintptr(unsafe.Pointer(&workspace[0]))
	if mem%4096 != 0 {
		return InvalidArgument
	}
	d.base, d.now = base, now
	if d.read(0) != 0x74726976 || d.read(4) != 2 || d.read(8) != 3 {
		return Unsupported
	}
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
	if d.read(0x10)&1 == 0 {
		return d.fail(Unsupported)
	}
	d.write(0x24, 0)
	d.write(0x20, 0)
	d.write(0x24, 1)
	d.write(0x20, 1)
	d.write(0x70, 11)
	if d.read(0x70) != 11 {
		return d.fail(DeviceFailure)
	}
	d.rx.mem, d.tx.mem = mem, mem+0x800
	if !d.setup(0, &d.rx) || !d.setup(1, &d.tx) {
		return d.fail(DeviceFailure)
	}
	d.write(0x70, 15)
	if d.read(0x70) != 15 {
		return d.fail(DeviceFailure)
	}
	d.ready = true
	d.submit(0, &d.rx, serialBufferSize, 2)
	return OK
}

func (d *Console) fail(err Error) Error {
	d.ready = false
	d.write(0x70, d.read(0x70)|128)
	return err
}

func (d *Console) Ready() bool { return d.ready }

func (d *Console) submit(index uint32, queue *serialQueue, length int, flags uint16) {
	mem := queue.mem
	store64(mem, uint64(mem+0x300))
	store32(mem+8, uint32(length))
	store16(mem+12, flags)
	store16(mem+0x104+uintptr(queue.available%queueSize)*2, 0)
	fence()
	queue.available++
	store16(mem+0x102, queue.available)
	fence()
	d.write(0x50, index)
}

func (d *Console) completion(queue *serialQueue) (int, Error) {
	index := load16(queue.mem + 0x202)
	if index == queue.used {
		return 0, NotReady
	}
	fence()
	slot := queue.mem + 0x204 + uintptr(queue.used%queueSize)*8
	if index != queue.used+1 || load32(slot) != 0 {
		return 0, d.fail(DeviceFailure)
	}
	length := load32(slot + 4)
	if length > serialBufferSize {
		return 0, d.fail(DeviceFailure)
	}
	queue.used++
	if pending := d.read(0x60) & 3; pending != 0 {
		d.write(0x64, pending)
	}
	return int(length), OK
}

// Peek receives available bytes without consuming them. Release them with
// Consume only after a successful user copyout.
func (d *Console) Peek(dst []byte) (int, Error) {
	if !d.ready {
		return 0, NotReady
	}
	if d.length == 0 {
		length, err := d.completion(&d.rx)
		if err == NotReady {
			return 0, OK
		}
		if err != OK {
			return 0, err
		}
		if length == 0 {
			d.submit(0, &d.rx, serialBufferSize, 2)
			return 0, OK
		}
		d.length = length
	}
	n := min(len(dst), d.length-d.offset)
	for i := range dst[:n] {
		dst[i] = volatile.LoadUint8((*uint8)(unsafe.Pointer(d.rx.mem + 0x300 + uintptr(d.offset+i))))
	}
	return n, OK
}

func (d *Console) Consume(n int) {
	d.offset += n
	if d.offset == d.length {
		d.offset, d.length = 0, 0
		d.submit(0, &d.rx, serialBufferSize, 2)
	}
}

func (d *Console) Write(data []byte, timeout uint64) Error {
	if !d.ready {
		return NotReady
	}
	if len(data) == 0 || len(data) > serialBufferSize {
		return InvalidArgument
	}
	for i, value := range data {
		volatile.StoreUint8((*uint8)(unsafe.Pointer(d.tx.mem+0x300+uintptr(i))), value)
	}
	d.submit(1, &d.tx, len(data), 0)
	start := d.now()
	for {
		length, err := d.completion(&d.tx)
		if err == OK {
			if length != 0 {
				return d.fail(DeviceFailure)
			}
			return OK
		}
		if err != NotReady {
			return err
		}
		if d.now()-start >= timeout {
			return d.fail(Timeout)
		}
	}
}
