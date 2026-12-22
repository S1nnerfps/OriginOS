//go:build originos

// This independent M-mode probe never imports or modifies the live kernel.
package main

import (
	"device/riscv"
	"originos/internal/blockcache"
	"originos/internal/diskfs"
	"originos/internal/fs"
	"originos/internal/journal"
	"originos/internal/virtio"
	"runtime/volatile"
	"unsafe"
)

var workspace [8192]byte
var disk virtio.Block
var data [512]byte
var fsSuper [diskfs.BlockSize]byte
var transaction journal.Log
var journalWorkspace [journal.MaxEntries * diskfs.BlockSize]byte
var journalBlock [diskfs.BlockSize]byte
var journalIO journalDevice
var cachedDisk blockcache.Cache
var mountedFS fs.Volume

type journalDevice struct{ flushes, stopAfter uint32 }

func (*journalDevice) ReadSector(s uint64, b []byte) bool {
	return disk.ReadSector(s, b, timeout) == virtio.OK
}
func (*journalDevice) WriteSector(s uint64, b []byte) bool {
	return disk.WriteSector(s, b, timeout) == virtio.OK
}
func (d *journalDevice) Flush() bool {
	if disk.Flush(timeout) != virtio.OK {
		return false
	}
	d.flushes++
	if d.stopAfter != 0 && d.flushes == d.stopAfter {
		puts("PASS journal durable commit stop before home installation\n")
		finish(true)
	}
	return true
}

const timeout = uint64(10000000)

func now() uint64 { return volatile.LoadUint64((*uint64)(unsafe.Pointer(uintptr(0x200bff8)))) }
func puts(s string) {
	for i := 0; i < len(s); i++ {
		for volatile.LoadUint8((*uint8)(unsafe.Pointer(uintptr(0x10000005))))&32 == 0 {
		}
		volatile.StoreUint8((*uint8)(unsafe.Pointer(uintptr(0x10000000))), s[i])
	}
}
func finish(ok bool) {
	v := uint32(0x5555)
	if !ok {
		v = 0x13333
	}
	volatile.StoreUint32((*uint32)(unsafe.Pointer(uintptr(0x100000))), v)
	for {
		riscv.Asm("wfi")
	}
}
func check(ok bool, name string) {
	if !ok {
		puts("FAIL ")
		puts(name)
		puts("\n")
		finish(false)
	}
}
func main() {
	puts("OriginOS VirtIO block probe (M-mode)\n")
	base := uintptr(0)
	for p := uintptr(0x10001000); p <= 0x10008000; p += 4096 {
		if volatile.LoadUint32((*uint32)(unsafe.Pointer(p))) == 0x74726976 && volatile.LoadUint32((*uint32)(unsafe.Pointer(p+8))) == 2 {
			base = p
			break
		}
	}
	check(base != 0, "discover block MMIO")
	pointer := (uintptr(unsafe.Pointer(&workspace[0])) + 4095) &^ uintptr(4095)
	fullMemory := unsafe.Slice((*byte)(unsafe.Pointer(pointer)), 4097)
	memory := fullMemory[:4096]
	check(disk.Init(0, memory, now) == virtio.InvalidArgument, "null MMIO rejected")
	check(disk.Init(base+1, memory, now) == virtio.InvalidArgument, "unaligned MMIO rejected")
	check(disk.Init(base, fullMemory[1:], now) == virtio.InvalidArgument, "unaligned DMA workspace rejected")
	check(disk.Init(base, memory, nil) == virtio.InvalidArgument, "missing clock rejected")
	if volatile.LoadUint32((*uint32)(unsafe.Pointer(base+4))) == 1 {
		check(disk.Init(base, memory, now) == virtio.Unsupported, "legacy transport rejected")
		puts("PASS legacy transport rejected without DMA\n")
		finish(true)
	}
	check(disk.Init(base, memory, now) == virtio.OK, "modern MMIO init")
	check(disk.Init(base, memory, now) == virtio.InvalidArgument, "active instance reinit refused")
	check(disk.Reset(0) == virtio.InvalidArgument, "zero reset timeout rejected")
	if disk.Capacity() == 8192*8 {
		testFilesystem()
		finish(true)
	}
	check(disk.Capacity() == 2048, "capacity in 512-byte sectors")
	check(disk.ReadSector(0, data[:], timeout) == virtio.OK, "DMA read sector zero")
	for i := range data {
		check(data[i] == byte((i*17+3)%256), "sector zero contents")
	}
	check(disk.ReadSector(2048, data[:], timeout) == virtio.OutOfRange, "capacity boundary")
	check(disk.ReadSector(^uint64(0), data[:], timeout) == virtio.OutOfRange, "sector overflow")
	check(disk.ReadSector(0, data[:511], timeout) == virtio.InvalidArgument, "short read buffer")
	check(disk.ReadSector(0, data[:], 0) == virtio.InvalidArgument, "zero timeout")
	if disk.ReadOnly() {
		check(disk.WriteSector(1, data[:], timeout) == virtio.ReadOnly, "read-only write refused")
		for n := 0; n < 40; n++ {
			check(disk.ReadSector(uint64(n+1), data[:], timeout) == virtio.OK, "read persisted sectors in fresh guest")
			for i := range data {
				check(data[i] == byte((n*7+i*11+9)%256), "reboot persistence contents")
			}
		}
		puts("PASS readonly: read verified, write refused, reboot persistence\n")
	} else {
		for n := 0; n < 40; n++ {
			for i := range data {
				data[i] = byte((n*7 + i*11 + 9) % 256)
			}
			check(disk.WriteSector(uint64(n+1), data[:], timeout) == virtio.OK, "DMA write, split ring wrap")
			for i := range data {
				data[i] = 0
			}
			check(disk.ReadSector(uint64(n+1), data[:], timeout) == virtio.OK, "DMA read-back, split ring wrap")
			for i := range data {
				check(data[i] == byte((n*7+i*11+9)%256), "round-trip contents")
			}
		}
		check(disk.HasFlush(), "FLUSH negotiated")
		check(disk.Flush(timeout) == virtio.OK, "FLUSH completion")
		puts("PASS writable: DMA read/write, 80 requests, ring wrap, flush\n")
	}
	check(disk.Reset(timeout) == virtio.OK, "DMA quiescence reset")
	check(disk.ReadSector(0, data[:], timeout) == virtio.NotReady, "I/O rejected after reset")
	check(disk.Init(base, memory, now) == virtio.OK, "reinitialize after reset")
	check(disk.ReadSector(0, data[:], timeout) == virtio.OK, "read after reinit")
	check(disk.Reset(timeout) == virtio.OK, "final reset")
	puts("ALL VIRTIO TESTS PASSED\n")
	finish(true)
}

func testFilesystem() {
	for sector := uint64(0); sector < 8; sector++ {
		check(disk.ReadSector(8+sector, fsSuper[sector*512:(sector+1)*512], timeout) == virtio.OK, "read filesystem superblock")
	}
	super, e := diskfs.DecodeSuper(fsSuper[:])
	check(e == diskfs.OK && uint64(super.Blocks)*8 == disk.Capacity(), "decode filesystem geometry and CRC")
	check(disk.ReadSector(uint64(super.InodeStart)*8, data[:], timeout) == virtio.OK, "read root inode sector")
	node, e := diskfs.DecodeInode(data[diskfs.InodeSize : 2*diskfs.InodeSize])
	check(e == diskfs.OK && node.Type == diskfs.TypeDirectory && node.Links >= 2 && node.Size >= 64 && diskfs.ValidateInode(super, node) == diskfs.OK, "root inode")
	check(disk.ReadSector(uint64(node.Addresses[0])*8, data[:], timeout) == virtio.OK, "read root directory sector")
	dot, e := diskfs.DecodeDirent(data[:32])
	check(e == diskfs.OK && dot.Inode == 1 && dot.Length == 1 && dot.Name[0] == '.', "root dot entry")
	parent, e := diskfs.DecodeDirent(data[32:64])
	check(e == diskfs.OK && parent.Inode == 1 && parent.Length == 2 && parent.Name[0] == '.' && parent.Name[1] == '.', "root parent entry")
	check(disk.ReadSector(disk.Capacity()-1, data[:], timeout) == virtio.OK, "read probe control sector")
	if data[0] == 3 {
		testMountedFilesystem()
		return
	}
	if data[0] == 4 || data[0] == 5 {
		testWritableFilesystem(data[0])
		return
	}
	if data[0] == 1 || data[0] == 2 {
		testJournal(super, data[0])
		return
	}
	check(disk.Reset(timeout) == virtio.OK, "filesystem probe reset")
	puts("PASS OriginFS superblock/inode/root directory via VirtIO DMA\n")
}

func testWritableFilesystem(phase byte) {
	journalIO = journalDevice{}
	check(!disk.ReadOnly() && mountedFS.MountReadWrite(&journalIO, disk.Capacity()) == fs.OK, "mount writable filesystem")
	if phase == 4 {
		_, e := mountedFS.Mkdir("/work")
		check(e == fs.OK, "mkdir persisted namespace")
		id, e := mountedFS.Create("/work/data")
		check(e == fs.OK, "create persisted file")
		for block := 0; block < 13; block++ {
			for i := range journalBlock {
				journalBlock[i] = byte((block*4096+i)*5 + 23)
			}
			count := 4096
			if block == 12 {
				count = 37
			}
			n, e := mountedFS.WriteAt(id, uint64(block*4096), journalBlock[:count])
			check(e == fs.OK && n == count, "append direct/indirect file")
		}
		copy(data[:8], "change!!")
		n, e := mountedFS.WriteAt(id, 4093, data[:8])
		check(e == fs.OK && n == 8, "cross-block overwrite")
		check(mountedFS.Unlink("/work") == fs.NotEmpty, "reject nonempty directory unlink")
		_, e = mountedFS.Create("/work/data")
		check(e == fs.Exists, "duplicate name")
		puts("PASS writable OriginFS create/mkdir/write/indirect durable\n")
	} else {
		id, e := mountedFS.Lookup("/work/data")
		check(e == fs.OK, "lookup persisted namespace after reboot")
		size := uint64(12*4096 + 37)
		for offset := uint64(0); offset < size; {
			count := uint64(len(data))
			if count > size-offset {
				count = size - offset
			}
			n, e := mountedFS.ReadAt(id, offset, data[:count])
			check(e == fs.OK && n == int(count), "read all persisted file bytes")
			for i := 0; i < n; i++ {
				position := offset + uint64(i)
				want := byte(position*5 + 23)
				if position >= 4093 && position < 4101 {
					want = "change!!"[position-4093]
				}
				check(data[i] == want, "persisted file byte")
			}
			offset += count
		}
		check(mountedFS.Unlink("/work/data") == fs.OK, "unlink indirect file")
		check(mountedFS.Unlink("/work") == fs.OK, "unlink empty directory")
		_, e = mountedFS.Lookup("/work")
		check(e == fs.NotFound, "namespace removed")
		fresh, e := mountedFS.Create("/fresh")
		check(e == fs.OK, "reuse freed inode")
		data[0] = 'z'
		n, e := mountedFS.WriteAt(fresh, 0, data[:1])
		check(e == fs.OK && n == 1, "reuse freed block")
		node, e := mountedFS.Stat(fresh)
		check(e == fs.OK, "stat reallocated file")
		check(disk.ReadSector(uint64(node.Addresses[0])*8, data[:], timeout) == virtio.OK && data[0] == 'z', "read reallocated sector")
		for _, value := range data[1:] {
			check(value == 0, "new allocation zeroed")
		}
		check(mountedFS.Unlink("/fresh") == fs.OK, "remove reused file")
		puts("PASS writable OriginFS reboot/read/unlink/reclaim/zero-reuse\n")
	}
	check(disk.Reset(timeout) == virtio.OK, "writable filesystem reset")
}

func testMountedFilesystem() {
	journalIO = journalDevice{}
	check(mountedFS.Mount(&journalIO, disk.Capacity()) == fs.OK, "mount populated OriginFS")
	id, e := mountedFS.Lookup("//sub/.././large")
	check(e == fs.OK && id == 2, "nested path and parent lookup")
	_, e = mountedFS.Lookup("/large/")
	check(e == fs.NotDirectory, "reject trailing slash on regular file")
	_, e = mountedFS.Lookup("/missing")
	check(e == fs.NotFound, "missing file")
	for _, offset := range [...]uint64{4090, 12*4096 - 16, 12*4096 + 111} {
		n, e := mountedFS.ReadAt(2, offset, data[:64])
		check(e == fs.OK && n == 64, "read cross block/indirect")
		for i := 0; i < n; i++ {
			check(data[i] == byte(((offset+uint64(i))*7+19)%251), "actual file data")
		}
	}
	size := uint64(13*4096 - 37)
	n, e := mountedFS.ReadAt(2, size-10, data[:64])
	check(n == 10 && e == fs.EOF, "file partial EOF")
	n, e = mountedFS.ReadAt(2, ^uint64(0), data[:64])
	check(n == 0 && e == fs.EOF, "file offset overflow")
	id, e = mountedFS.Lookup("/sub/tiny")
	check(e == fs.OK && id == 4, "nested tiny file lookup")
	n, e = mountedFS.ReadAt(id, 0, data[:5])
	check(n == 5 && e == fs.OK && data[0] == 'h' && data[1] == 'e' && data[2] == 'l' && data[3] == 'l' && data[4] == 'o', "nested file contents")
	check(disk.Reset(timeout) == virtio.OK, "mounted filesystem probe reset")
	puts("PASS OriginFS mount/path/direct-indirect/EOF via VirtIO\n")
}

func testJournal(super diskfs.Super, phase byte) {
	check(!disk.ReadOnly() && disk.HasFlush(), "journal requires writable flush device")
	journalIO = journalDevice{}
	if phase == 1 {
		check(transaction.Open(&journalIO, super, journalWorkspace[:]) == journal.OK, "open journal")
	} else {
		check(cachedDisk.Open(&journalIO, super) == blockcache.OK, "cache recovers journal before serving reads")
	}
	if phase == 1 {
		check(transaction.Begin() == journal.OK, "begin journal")
		for i := range journalBlock {
			journalBlock[i] = 0x6a
		}
		check(transaction.WriteBlock(super.DataStart+1, journalBlock[:]) == journal.OK, "stage journal first block")
		for i := range journalBlock {
			journalBlock[i] = 0xb5
		}
		check(transaction.WriteBlock(super.DataStart+2, journalBlock[:]) == journal.OK, "stage journal second block")
		journalIO.flushes = 0
		journalIO.stopAfter = 2
		transaction.Commit()
		check(false, "did not stop at durable commit")
	}
	for block := uint64(0); block < 2; block++ {
		want := byte(0x6a)
		if block == 1 {
			want = 0xb5
		}
		for sector := uint64(0); sector < 8; sector++ {
			check(disk.ReadSector((uint64(super.DataStart)+1+block)*8+sector, data[:], timeout) == virtio.OK, "recovered home sector read")
			for _, value := range data {
				check(value == want, "recovered home content")
			}
		}
	}
	check(disk.ReadSector(16, data[:], timeout) == virtio.OK, "read cleared commit sector")
	for _, value := range data {
		check(value == 0, "commit sector cleared")
	}
	testCache(super)
	check(disk.Reset(timeout) == virtio.OK, "journal probe reset")
	puts("PASS journal recovered two home blocks after guest restart\n")
}

func testCache(super diskfs.Super) {
	block := super.DataStart + 1
	a, e := cachedDisk.Acquire(block)
	check(e == blockcache.OK, "cache first acquire")
	b, e := cachedDisk.Acquire(block)
	check(e == blockcache.OK && a != b, "cache unique leases")
	check(cachedDisk.Stats().Loads == 1 && cachedDisk.Stats().Hits == 1, "cache avoids repeated DMA read")
	check(cachedDisk.Release(a) == blockcache.OK && cachedDisk.Release(a) == blockcache.StaleLease, "cache rejects duplicate release")
	check(cachedDisk.Read(b, 31, data[:1]) == blockcache.OK && data[0] == 0x6a, "second lease survives duplicate release")
	check(cachedDisk.Release(b) == blockcache.OK, "release second lease")
	check(cachedDisk.Begin() == blockcache.OK, "cache begin abort transaction")
	a, e = cachedDisk.Acquire(block)
	check(e == blockcache.OK, "cache acquire to abort")
	data[0] = 0xee
	check(cachedDisk.Write(a, 31, data[:1]) == blockcache.OK, "cache stage abort patch")
	check(cachedDisk.Read(a, 31, data[:1]) == blockcache.OK && data[0] == 0xee, "cache read own writes")
	check(cachedDisk.Commit() == blockcache.Busy, "cache commit requires released leases")
	check(cachedDisk.Release(a) == blockcache.OK && cachedDisk.Abort() == blockcache.OK, "cache abort")
	a, e = cachedDisk.Acquire(block)
	check(e == blockcache.OK, "cache reload aborted block")
	check(cachedDisk.Read(a, 31, data[:1]) == blockcache.OK && data[0] == 0x6a, "aborted cache data not visible")
	check(cachedDisk.Begin() == blockcache.OK, "cache begin commit transaction")
	data[0] = '1'
	data[1] = '2'
	data[2] = '3'
	check(cachedDisk.Write(a, 17, data[:3]) == blockcache.OK, "cache stage durable patch")
	check(cachedDisk.Release(a) == blockcache.OK && cachedDisk.Commit() == blockcache.OK, "cache journal commit")
	check(disk.ReadSector(uint64(block)*8, data[:], timeout) == virtio.OK && data[17] == '1' && data[18] == '2' && data[19] == '3' && data[31] == 0x6a, "cache commit on actual device")
	for n := uint32(0); n < blockcache.Capacity+1; n++ {
		a, e = cachedDisk.Acquire(super.DataStart + 10 + n)
		check(e == blockcache.OK, "cache eviction load")
		check(cachedDisk.Release(a) == blockcache.OK, "cache eviction release")
	}
	a, e = cachedDisk.Acquire(block)
	check(e == blockcache.OK, "cache reload after eviction")
	check(cachedDisk.Read(a, 17, data[:3]) == blockcache.OK && data[0] == '1' && data[1] == '2' && data[2] == '3', "evicted block reloads committed data")
	check(cachedDisk.Release(a) == blockcache.OK && cachedDisk.Stats().Dirty == 0 && cachedDisk.Stats().Leases == 0, "cache leaves no dirty/reference state")
	puts("PASS block cache: shared hits, unique leases, abort rollback, journal commit, eviction reload\n")
}
