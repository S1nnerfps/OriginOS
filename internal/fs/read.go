// Package fs implements a bounded, allocation-free OriginFS read path.
// All operations must be serialized; never modify the device behind the cache.
package fs

import (
	"originos/internal/blockcache"
	"originos/internal/diskfs"
	"originos/internal/journal"
)

const MaxPath = 256
const MaxDirectoryEntries = 4096
const MaxBlocks = 1 << 20
const MaxInodes = 65536

type Error uint8

const (
	OK Error = iota
	InvalidArgument
	Unsupported
	NotMounted
	StorageError
	Corrupt
	NotFound
	NotDirectory
	NotFile
	EOF
	ReadOnly
	Exists
	NoSpace
	NotEmpty
)

// Volume embeds roughly 201 KiB of cache/scratch storage. Use a static kernel
// instance, not an automatic trap-stack variable. No live instance may be copied.
type Volume struct {
	cache          blockcache.Cache
	super          diskfs.Super
	superBytes     [diskfs.BlockSize]byte
	indirect       [diskfs.BlockSize]byte
	opened, ready  bool
	writable       bool
	allocationHint uint32
	zero           [diskfs.BlockSize]byte
	freeList       [diskfs.DirectBlocks + diskfs.BlockSize/4 + 1]uint32
	last           blockcache.Error
}

func (v *Volume) Mount(d journal.Device, sectors uint64) Error {
	return v.mount(d, sectors, false)
}
func (v *Volume) MountReadWrite(d journal.Device, sectors uint64) Error {
	return v.mount(d, sectors, true)
}
func (v *Volume) mount(d journal.Device, sectors uint64, writable bool) Error {
	if v.opened || d == nil || sectors < 16 || sectors%8 != 0 {
		return InvalidArgument
	}
	v.opened = true
	for i := 0; i < 8; i++ {
		if !d.ReadSector(8+uint64(i), v.superBytes[i*512:(i+1)*512]) {
			return StorageError
		}
	}
	s, e := diskfs.DecodeSuper(v.superBytes[:])
	if e != diskfs.OK {
		return Corrupt
	}
	if uint64(s.Blocks)*8 != sectors {
		return Corrupt
	}
	if s.Blocks > MaxBlocks || s.Inodes > MaxInodes {
		return Unsupported
	}
	if writable && s.JournalBlocks < 9 {
		return Unsupported
	}
	v.super = s
	v.last = v.cache.Open(d, s)
	if v.last != blockcache.OK {
		return StorageError
	}
	v.ready = true
	// Recovery completed before metadata is inspected or cached. Reserved blocks
	// and the root directory's initial block must all be marked allocated.
	for b := uint32(0); b <= s.DataStart; b++ {
		used, status := v.allocated(b)
		if status != OK || !used {
			v.ready = false
			if status != OK {
				return status
			}
			return Corrupt
		}
	}
	root, status := v.Stat(1)
	if status != OK || root.Type != diskfs.TypeDirectory || root.Links < 2 || root.Size < 64 {
		v.ready = false
		if status != OK {
			return status
		}
		return Corrupt
	}
	for i := uint64(0); i < 2; i++ {
		entry, status := v.Entry(1, i)
		if status != OK || entry.Inode != 1 || entry.Length != uint8(i+1) || entry.Name[0] != '.' || i == 1 && entry.Name[1] != '.' {
			v.ready = false
			if status != OK {
				return status
			}
			return Corrupt
		}
	}
	v.writable = writable
	v.allocationHint = s.DataStart + 1
	if writable {
		for id := uint32(2); id < s.Inodes; id++ {
			if status := v.Reclaim(id); status != OK {
				v.ready = false
				return status
			}
		}
	}
	return OK
}
func (v *Volume) Super() diskfs.Super              { return v.super }
func (v *Volume) LastCacheError() blockcache.Error { return v.last }
func (v *Volume) LastJournalError() journal.Error  { return v.cache.LastJournalError() }

func (v *Volume) readBlock(block uint32, offset int, b []byte) Error {
	h, e := v.cache.Acquire(block)
	if e != blockcache.OK {
		v.last = e
		return StorageError
	}
	e = v.cache.Read(h, offset, b)
	released := v.cache.Release(h)
	if e != blockcache.OK {
		v.last = e
		return StorageError
	}
	if released != blockcache.OK {
		v.last = released
		return StorageError
	}
	return OK
}
func (v *Volume) allocated(block uint32) (bool, Error) {
	if block >= v.super.Blocks {
		return false, Corrupt
	}
	bitmap := v.super.BitmapStart + block/(diskfs.BlockSize*8)
	var value [1]byte
	e := v.readBlock(bitmap, int((block%(diskfs.BlockSize*8))/8), value[:])
	if e != OK {
		return false, e
	}
	return value[0]&(1<<(block%8)) != 0, OK
}
func (v *Volume) dataBlock(block uint32) Error {
	if block < v.super.DataStart || block >= v.super.Blocks {
		return Corrupt
	}
	used, e := v.allocated(block)
	if e != OK {
		return e
	}
	if !used {
		return Corrupt
	}
	return OK
}

func (v *Volume) Stat(number uint32) (diskfs.Inode, Error) {
	if !v.ready {
		return diskfs.Inode{}, NotMounted
	}
	if number == 0 || number >= v.super.Inodes {
		return diskfs.Inode{}, NotFound
	}
	var raw [diskfs.InodeSize]byte
	block := v.super.InodeStart + number/(diskfs.BlockSize/diskfs.InodeSize)
	offset := int(number%(diskfs.BlockSize/diskfs.InodeSize)) * diskfs.InodeSize
	if e := v.readBlock(block, offset, raw[:]); e != OK {
		return diskfs.Inode{}, e
	}
	node, e := diskfs.DecodeInode(raw[:])
	if e != diskfs.OK {
		return diskfs.Inode{}, Corrupt
	}
	if node.Type == diskfs.TypeFree {
		return diskfs.Inode{}, NotFound
	}
	if diskfs.ValidateInode(v.super, node) != diskfs.OK {
		return diskfs.Inode{}, Corrupt
	}
	if node.Type == diskfs.TypeDirectory && node.Size/diskfs.DirentSize > MaxDirectoryEntries {
		return diskfs.Inode{}, Unsupported
	}
	for _, block := range node.Addresses {
		if block != 0 {
			if e := v.dataBlock(block); e != OK {
				return diskfs.Inode{}, e
			}
		}
	}
	return node, OK
}
func word(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}
func (v *Volume) mapBlock(node diskfs.Inode, index uint64) (uint32, Error) {
	if index < diskfs.DirectBlocks {
		return node.Addresses[index], OK
	}
	if e := v.readBlock(node.Addresses[diskfs.DirectBlocks], 0, v.indirect[:]); e != OK {
		return 0, e
	}
	count := (node.Size+diskfs.BlockSize-1)/diskfs.BlockSize - diskfs.DirectBlocks
	for i := uint64(0); i < count; i++ {
		block := word(v.indirect[i*4:])
		if block == node.Addresses[diskfs.DirectBlocks] {
			return 0, Corrupt
		}
		if e := v.dataBlock(block); e != OK {
			return 0, e
		}
		for _, direct := range node.Addresses {
			if direct == block {
				return 0, Corrupt
			}
		}
		for j := uint64(0); j < i; j++ {
			if word(v.indirect[j*4:]) == block {
				return 0, Corrupt
			}
		}
	}
	for i := count * 4; i < diskfs.BlockSize; i++ {
		if v.indirect[i] != 0 {
			return 0, Corrupt
		}
	}
	return word(v.indirect[(index-diskfs.DirectBlocks)*4:]), OK
}
func (v *Volume) readNode(node diskfs.Inode, offset uint64, dst []byte) (int, Error) {
	if len(dst) == 0 {
		return 0, OK
	}
	if offset >= node.Size {
		return 0, EOF
	}
	want := len(dst)
	if uint64(want) > node.Size-offset {
		want = int(node.Size - offset)
	}
	done := 0
	for done < want {
		position := offset + uint64(done)
		block, e := v.mapBlock(node, position/diskfs.BlockSize)
		if e != OK {
			return done, e
		}
		within := int(position % diskfs.BlockSize)
		n := want - done
		if n > diskfs.BlockSize-within {
			n = diskfs.BlockSize - within
		}
		if e := v.readBlock(block, within, dst[done:done+n]); e != OK {
			return done, e
		}
		done += n
	}
	if done < len(dst) {
		return done, EOF
	}
	return done, OK
}
func (v *Volume) ReadAt(number uint32, offset uint64, dst []byte) (int, Error) {
	node, e := v.Stat(number)
	if e != OK {
		return 0, e
	}
	if node.Type != diskfs.TypeFile {
		return 0, NotFile
	}
	return v.readNode(node, offset, dst)
}
func (v *Volume) Entry(number uint32, index uint64) (diskfs.Dirent, Error) {
	node, e := v.Stat(number)
	if e != OK {
		return diskfs.Dirent{}, e
	}
	if node.Type != diskfs.TypeDirectory {
		return diskfs.Dirent{}, NotDirectory
	}
	if index >= node.Size/diskfs.DirentSize {
		return diskfs.Dirent{}, EOF
	}
	var raw [diskfs.DirentSize]byte
	if _, e := v.readNode(node, index*diskfs.DirentSize, raw[:]); e != OK {
		return diskfs.Dirent{}, e
	}
	entry, status := diskfs.DecodeDirent(raw[:])
	if status != diskfs.OK || entry.Inode >= v.super.Inodes {
		return diskfs.Dirent{}, Corrupt
	}
	if entry.Inode != 0 {
		child, e := v.Stat(entry.Inode)
		if e != OK {
			if e == NotFound {
				return diskfs.Dirent{}, Corrupt
			}
			return diskfs.Dirent{}, e
		}
		if entry.Length == 1 && entry.Name[0] == '.' && entry.Inode != number {
			return diskfs.Dirent{}, Corrupt
		}
		if entry.Length == 2 && entry.Name[0] == '.' && entry.Name[1] == '.' && child.Type != diskfs.TypeDirectory {
			return diskfs.Dirent{}, Corrupt
		}
	}
	return entry, OK
}
func (v *Volume) Lookup(path string) (uint32, Error) {
	if !v.ready {
		return 0, NotMounted
	}
	if len(path) == 0 || len(path) > MaxPath || path[0] != '/' {
		return 0, InvalidArgument
	}
	for i := 0; i < len(path); i++ {
		if path[i] == 0 {
			return 0, InvalidArgument
		}
	}
	number := uint32(1)
	position := 1
	for position < len(path) {
		if path[position] == '/' {
			position++
			continue
		}
		end := position
		for end < len(path) && path[end] != '/' {
			end++
		}
		if end-position > diskfs.MaxName {
			return 0, InvalidArgument
		}
		node, e := v.Stat(number)
		if e != OK {
			return 0, e
		}
		if node.Type != diskfs.TypeDirectory {
			return 0, NotDirectory
		}
		found := false
		for i := uint64(0); i < node.Size/diskfs.DirentSize; i++ {
			entry, e := v.Entry(number, i)
			if e != OK {
				return 0, e
			}
			if entry.Inode == 0 || int(entry.Length) != end-position {
				continue
			}
			match := true
			for j := 0; j < int(entry.Length); j++ {
				if entry.Name[j] != path[position+j] {
					match = false
					break
				}
			}
			if match {
				number = entry.Inode
				found = true
				break
			}
		}
		if !found {
			return 0, NotFound
		}
		position = end
	}
	if path[len(path)-1] == '/' {
		node, e := v.Stat(number)
		if e != OK {
			return 0, e
		}
		if node.Type != diskfs.TypeDirectory {
			return 0, NotDirectory
		}
	}
	return number, OK
}
