package fs

import (
	"originos/internal/blockcache"
	"originos/internal/diskfs"
)

func (v *Volume) canWrite() Error {
	if !v.ready {
		return NotMounted
	}
	if !v.writable {
		return ReadOnly
	}
	return OK
}
func (v *Volume) cacheError(e blockcache.Error) Error {
	v.last = e
	if e == blockcache.Full || e == blockcache.NoBuffers {
		return NoSpace
	}
	return StorageError
}
func (v *Volume) begin() Error {
	if e := v.canWrite(); e != OK {
		return e
	}
	e := v.cache.Begin()
	if e != blockcache.OK {
		return v.cacheError(e)
	}
	return OK
}
func (v *Volume) finish(e Error) Error {
	if e != OK {
		if a := v.cache.Abort(); a != blockcache.OK {
			return v.cacheError(a)
		}
		return e
	}
	if a := v.cache.Commit(); a != blockcache.OK {
		return v.cacheError(a)
	}
	return OK
}
func (v *Volume) writeBlock(block uint32, offset int, src []byte) Error {
	h, e := v.cache.Acquire(block)
	if e != blockcache.OK {
		return v.cacheError(e)
	}
	e = v.cache.Write(h, offset, src)
	released := v.cache.Release(h)
	if e != blockcache.OK {
		return v.cacheError(e)
	}
	if released != blockcache.OK {
		return v.cacheError(released)
	}
	return OK
}
func (v *Volume) storeInode(id uint32, node diskfs.Inode) Error {
	var raw [diskfs.InodeSize]byte
	if diskfs.EncodeInode(raw[:], node) != diskfs.OK {
		return Corrupt
	}
	return v.writeBlock(v.super.InodeStart+id/(diskfs.BlockSize/diskfs.InodeSize), int(id%(diskfs.BlockSize/diskfs.InodeSize))*diskfs.InodeSize, raw[:])
}
func (v *Volume) mark(block uint32, used bool) Error {
	if block <= v.super.DataStart || block >= v.super.Blocks {
		return Corrupt
	}
	bitmap := v.super.BitmapStart + block/(diskfs.BlockSize*8)
	offset := int(block % (diskfs.BlockSize * 8) / 8)
	var b [1]byte
	if e := v.readBlock(bitmap, offset, b[:]); e != OK {
		return e
	}
	mask := byte(1 << (block % 8))
	if (b[0]&mask != 0) == used {
		return Corrupt
	}
	if used {
		b[0] |= mask
	} else {
		b[0] &= ^mask
		if block < v.allocationHint {
			v.allocationHint = block
		}
	}
	return v.writeBlock(bitmap, offset, b[:])
}
func (v *Volume) allocateBlock() (uint32, Error) {
	if v.super.DataStart+1 >= v.super.Blocks {
		return 0, NoSpace
	}
	start := v.allocationHint
	if start <= v.super.DataStart || start >= v.super.Blocks {
		start = v.super.DataStart + 1
	}
	block := start
	for {
		used, e := v.allocated(block)
		if e != OK {
			return 0, e
		}
		if !used {
			if e := v.mark(block, true); e != OK {
				return 0, e
			}
			if e := v.writeBlock(block, 0, v.zero[:]); e != OK {
				return 0, e
			}
			v.allocationHint = block + 1
			return block, OK
		}
		block++
		if block == v.super.Blocks {
			block = v.super.DataStart + 1
		}
		if block == start {
			return 0, NoSpace
		}
	}
}
func (v *Volume) allocateInode() (uint32, Error) {
	for id := uint32(2); id < v.super.Inodes; id++ {
		_, e := v.Stat(id)
		if e == NotFound {
			return id, OK
		}
		if e != OK {
			return 0, e
		}
	}
	return 0, NoSpace
}
func (v *Volume) ensureBlock(node *diskfs.Inode, index uint64) (uint32, Error) {
	count := (node.Size + diskfs.BlockSize - 1) / diskfs.BlockSize
	if index < count {
		return v.mapBlock(*node, index)
	}
	if index != count || index >= diskfs.DirectBlocks+diskfs.BlockSize/4 {
		return 0, InvalidArgument
	}
	if index < diskfs.DirectBlocks {
		p, e := v.allocateBlock()
		if e != OK {
			return 0, e
		}
		node.Addresses[index] = p
		return p, OK
	}
	if node.Addresses[diskfs.DirectBlocks] == 0 {
		p, e := v.allocateBlock()
		if e != OK {
			return 0, e
		}
		node.Addresses[diskfs.DirectBlocks] = p
	}
	p, e := v.allocateBlock()
	if e != OK {
		return 0, e
	}
	var raw [4]byte
	for i := 0; i < 4; i++ {
		raw[i] = byte(p >> uint(i*8))
	}
	if e := v.writeBlock(node.Addresses[diskfs.DirectBlocks], int(index-diskfs.DirectBlocks)*4, raw[:]); e != OK {
		return 0, e
	}
	return p, OK
}
func (v *Volume) putData(node *diskfs.Inode, offset uint64, src []byte) Error {
	done := 0
	for done < len(src) {
		at := offset + uint64(done)
		block, e := v.ensureBlock(node, at/diskfs.BlockSize)
		if e != OK {
			return e
		}
		within := int(at % diskfs.BlockSize)
		n := len(src) - done
		if n > diskfs.BlockSize-within {
			n = diskfs.BlockSize - within
		}
		if e := v.writeBlock(block, within, src[done:done+n]); e != OK {
			return e
		}
		done += n
		if end := offset + uint64(done); end > node.Size {
			node.Size = end
		}
	}
	return OK
}
func (v *Volume) WriteAt(id uint32, offset uint64, src []byte) (int, Error) {
	if e := v.canWrite(); e != OK {
		return 0, e
	}
	node, e := v.Stat(id)
	if e != OK {
		return 0, e
	}
	if node.Type != diskfs.TypeFile {
		return 0, NotFile
	}
	if len(src) > diskfs.BlockSize || offset > node.Size || uint64(len(src)) > diskfs.MaxFileSize-offset {
		return 0, InvalidArgument
	}
	if len(src) == 0 {
		return 0, OK
	}
	if e := v.begin(); e != OK {
		return 0, e
	}
	e = v.putData(&node, offset, src)
	if e == OK {
		e = v.storeInode(id, node)
	}
	if e = v.finish(e); e != OK {
		return 0, e
	}
	return len(src), OK
}
func (v *Volume) parent(path string) (uint32, string, Error) {
	if len(path) < 2 || len(path) > MaxPath || path[0] != '/' || path[len(path)-1] == '/' {
		return 0, "", InvalidArgument
	}
	last := len(path) - 1
	for last > 0 && path[last] != '/' {
		last--
	}
	name := path[last+1:]
	if len(name) == 0 || len(name) > diskfs.MaxName || name == "." || name == ".." {
		return 0, "", InvalidArgument
	}
	for i := 0; i < len(name); i++ {
		if name[i] == 0 {
			return 0, "", InvalidArgument
		}
	}
	parent, e := v.Lookup(path[:last+1])
	if e != OK {
		return 0, "", e
	}
	node, e := v.Stat(parent)
	if e != OK {
		return 0, "", e
	}
	if node.Type != diskfs.TypeDirectory {
		return 0, "", NotDirectory
	}
	return parent, name, OK
}
func sameName(entry diskfs.Dirent, name string) bool {
	if int(entry.Length) != len(name) {
		return false
	}
	for i := 0; i < len(name); i++ {
		if entry.Name[i] != name[i] {
			return false
		}
	}
	return true
}
func (v *Volume) findSlot(parent uint32, name string) (uint64, uint32, Error) {
	node, e := v.Stat(parent)
	if e != OK {
		return 0, 0, e
	}
	emptySlot := node.Size / diskfs.DirentSize
	for index := uint64(0); index < node.Size/diskfs.DirentSize; index++ {
		entry, e := v.Entry(parent, index)
		if e != OK {
			return 0, 0, e
		}
		if entry.Inode == 0 {
			if emptySlot == node.Size/diskfs.DirentSize {
				emptySlot = index
			}
			continue
		}
		if sameName(entry, name) {
			return index, entry.Inode, OK
		}
	}
	return emptySlot, 0, OK
}
func (v *Volume) dirSlot(node *diskfs.Inode, index uint64, id uint32, name string) Error {
	var raw [diskfs.DirentSize]byte
	if diskfs.EncodeDirent(raw[:], id, name) != diskfs.OK {
		return InvalidArgument
	}
	return v.putData(node, index*diskfs.DirentSize, raw[:])
}
func (v *Volume) Create(path string) (uint32, Error) { return v.create(path, false) }
func (v *Volume) Mkdir(path string) (uint32, Error)  { return v.create(path, true) }
func (v *Volume) create(path string, directory bool) (uint32, Error) {
	if e := v.canWrite(); e != OK {
		return 0, e
	}
	parent, name, e := v.parent(path)
	if e != OK {
		return 0, e
	}
	slot, existing, e := v.findSlot(parent, name)
	if e != OK {
		return 0, e
	}
	if existing != 0 {
		return 0, Exists
	}
	if slot >= MaxDirectoryEntries {
		return 0, NoSpace
	}
	id, e := v.allocateInode()
	if e != OK {
		return 0, e
	}
	pnode, e := v.Stat(parent)
	if e != OK {
		return 0, e
	}
	if directory && pnode.Links == ^uint16(0) {
		return 0, NoSpace
	}
	node := diskfs.Inode{Type: diskfs.TypeFile, Links: 1, Generation: 1}
	if e := v.begin(); e != OK {
		return 0, e
	}
	if directory {
		node.Type = diskfs.TypeDirectory
		node.Links = 2
		e = v.dirSlot(&node, 0, id, ".")
		if e == OK {
			e = v.dirSlot(&node, 1, parent, "..")
		}
		pnode.Links++
	}
	if e == OK {
		e = v.storeInode(id, node)
	}
	if e == OK {
		e = v.dirSlot(&pnode, slot, id, name)
	}
	if e == OK {
		e = v.storeInode(parent, pnode)
	}
	if e = v.finish(e); e != OK {
		return 0, e
	}
	return id, OK
}
func (v *Volume) collect(node diskfs.Inode) (int, Error) {
	count := int((node.Size + diskfs.BlockSize - 1) / diskfs.BlockSize)
	for i := 0; i < count && i < diskfs.DirectBlocks; i++ {
		v.freeList[i] = node.Addresses[i]
	}
	if count > diskfs.DirectBlocks {
		if _, e := v.mapBlock(node, diskfs.DirectBlocks); e != OK {
			return 0, e
		}
		for i := diskfs.DirectBlocks; i < count; i++ {
			v.freeList[i] = word(v.indirect[(i-diskfs.DirectBlocks)*4:])
		}
		v.freeList[count] = node.Addresses[diskfs.DirectBlocks]
		count++
	}
	return count, OK
}
func (v *Volume) Unlink(path string) Error {
	return v.unlink(path, false)
}

// UnlinkOpen removes the name but retains a zero-link inode until its final
// open reference closes. Caller serializes against opens and calls Reclaim.
func (v *Volume) UnlinkOpen(path string) Error {
	return v.unlink(path, true)
}
func (v *Volume) unlink(path string, keep bool) Error {
	if e := v.canWrite(); e != OK {
		return e
	}
	parent, name, e := v.parent(path)
	if e != OK {
		return e
	}
	slot, id, e := v.findSlot(parent, name)
	if e != OK {
		return e
	}
	if id == 0 {
		return NotFound
	}
	node, e := v.Stat(id)
	if e != OK {
		return e
	}
	pnode, e := v.Stat(parent)
	if e != OK {
		return e
	}
	if node.Type == diskfs.TypeDirectory {
		for i := uint64(2); i < node.Size/diskfs.DirentSize; i++ {
			entry, e := v.Entry(id, i)
			if e != OK {
				return e
			}
			if entry.Inode != 0 {
				return NotEmpty
			}
		}
		if node.Links != 2 || pnode.Links < 3 {
			return Corrupt
		}
	}
	release := node.Type == diskfs.TypeDirectory || node.Links == 1
	count := 0
	if release && !keep {
		count, e = v.collect(node)
		if e != OK {
			return e
		}
	}
	if e := v.begin(); e != OK {
		return e
	}
	e = v.dirSlot(&pnode, slot, 0, "")
	if node.Type == diskfs.TypeDirectory {
		pnode.Links--
	}
	if e == OK {
		e = v.storeInode(parent, pnode)
	}
	if release && !keep {
		for i := 0; i < count && e == OK; i++ {
			e = v.mark(v.freeList[i], false)
		}
		if e == OK {
			e = v.storeInode(id, diskfs.Inode{})
		}
	} else {
		if release {
			node.Links = 0
		} else {
			node.Links--
		}
		if e == OK {
			e = v.storeInode(id, node)
		}
	}
	return v.finish(e)
}

// Reclaim is legal only with no live open references. It is idempotent for
// linked/free inodes, and is also used to clean crash-orphans during mount.
func (v *Volume) Reclaim(id uint32) Error {
	if e := v.canWrite(); e != OK {
		return e
	}
	if id < 2 {
		return InvalidArgument
	}
	node, e := v.Stat(id)
	if e == NotFound {
		return OK
	}
	if e != OK {
		return e
	}
	if node.Links != 0 {
		return OK
	}
	count, e := v.collect(node)
	if e != OK {
		return e
	}
	if e = v.begin(); e != OK {
		return e
	}
	for i := 0; i < count && e == OK; i++ {
		e = v.mark(v.freeList[i], false)
	}
	if e == OK {
		e = v.storeInode(id, diskfs.Inode{})
	}
	return v.finish(e)
}

// Truncate releases all file data atomically while preserving inode identity,
// links and open descriptions. Only truncation to zero is currently supported.
func (v *Volume) Truncate(id uint32) Error {
	if e := v.canWrite(); e != OK {
		return e
	}
	node, e := v.Stat(id)
	if e != OK {
		return e
	}
	if node.Type != diskfs.TypeFile {
		return NotFile
	}
	count, e := v.collect(node)
	if e != OK {
		return e
	}
	if e = v.begin(); e != OK {
		return e
	}
	for i := 0; i < count && e == OK; i++ {
		e = v.mark(v.freeList[i], false)
	}
	node.Size = 0
	node.Addresses = [diskfs.Addresses]uint32{}
	if e == OK {
		e = v.storeInode(id, node)
	}
	return v.finish(e)
}
