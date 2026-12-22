//go:build originos

package main

import (
	"originos/internal/diskfs"
	"originos/internal/file"
	"originos/internal/fs"
	"originos/internal/proc"
	"originos/internal/vm"
	"unsafe"
)

var openFiles file.Table
var filePath [fs.MaxPath + 1]byte

const openCreate = uint64(512)
const openTruncate = uint64(1024)

// The returned string borrows the shared filePath scratch buffer. Consume
// it synchronously; a later pathname copy overwrites the backing bytes.
func copyFilePath(h proc.Handle, va uint64) (string, bool) {
	n, e := processSpace(&processRecords[h.Slot]).CopyInstr(filePath[:], va)
	if e != vm.OK || n < 2 {
		return "", false
	}
	return unsafe.String(&filePath[0], n-1), true
}
func openFile(h proc.Handle, va, flags uint64) uint64 {
	if !diskMounted || flags&^(uint64(3)|openCreate|openTruncate) != 0 || flags&3 == 3 {
		return ^uint64(0)
	}
	slot := freeDescriptor(h)
	if slot < 0 {
		return ^uint64(0)
	}
	path, ok := copyFilePath(h, va)
	if !ok {
		return ^uint64(0)
	}
	readable, writable := flags&3 != 1, flags&3 != 0
	if flags&openTruncate != 0 && !writable {
		return ^uint64(0)
	}
	id, e := rootVolume.Lookup(path)
	if e == fs.NotFound && flags&openCreate != 0 {
		id, e = rootVolume.Create(path)
	}
	if e != fs.OK {
		return ^uint64(0)
	}
	node, e := rootVolume.Stat(id)
	if e != fs.OK || node.Type != diskfs.TypeFile && node.Type != diskfs.TypeDirectory || node.Type == diskfs.TypeDirectory && writable {
		return ^uint64(0)
	}
	end, err := openFiles.Open(id, readable, writable, node.Type == diskfs.TypeDirectory)
	if err != file.OK {
		return ^uint64(0)
	}
	if flags&openTruncate != 0 && rootVolume.Truncate(id) != fs.OK {
		openFiles.Close(end)
		return ^uint64(0)
	}
	processFDs[h.Slot][slot] = fileDescriptor{kind: fdRegular, file: end}
	return uint64(slot)
}

// Unlink removes the name, but an open file can outlive it. Reclaim checks
// whether the inode is orphaned after the last open reference disappears.
func closeRegular(end file.End) {
	id, last, e := openFiles.Close(end)
	check(e == file.OK, "regular descriptor reference")
	if last {
		check(rootVolume.Reclaim(id) == fs.OK, "last-close orphan reclaim")
	}
}

// dup and fork share the open-file offset. Commit only bytes actually
// transferred; a failed copy to user memory must leave the offset retryable.
func fileIO(h proc.Handle, d fileDescriptor, request pendingPipeIO, status uintptr) bool {
	info, e := openFiles.Inspect(d.file)
	if e != file.OK || info.Directory || request.write && !info.Writable || !request.write && !info.Readable {
		return finishIO(h, ^uint64(0), status)
	}
	buffer := processBuffer[:int(request.length)]
	var n int
	var err fs.Error
	if request.write {
		n, err = rootVolume.WriteAt(info.Inode, info.Offset, buffer)
	} else {
		n, err = rootVolume.ReadAt(info.Inode, info.Offset, buffer)
		if err == fs.EOF {
			err = fs.OK
		}
		if err == fs.OK && n > 0 {
			if _, e := processSpace(&processRecords[h.Slot]).CopyOut(request.va, buffer[:n]); e != vm.OK {
				return finishIO(h, ^uint64(0), status)
			}
		}
	}
	if err != fs.OK {
		return finishIO(h, ^uint64(0), status)
	}
	check(openFiles.SetOffset(d.file, info.Offset+uint64(n)) == file.OK, "regular offset commit")
	return finishIO(h, uint64(n), status)
}
func fileCall(h proc.Handle, number, a, b, c uint64) uint64 {
	if !diskMounted && number != 20 {
		return ^uint64(0)
	}
	if number == 14 {
		return openFile(h, a, b)
	}
	if number == 15 || number == 16 {
		path, ok := copyFilePath(h, a)
		if !ok {
			return ^uint64(0)
		}
		if number == 15 {
			if _, e := rootVolume.Mkdir(path); e == fs.OK {
				return 0
			}
			return ^uint64(0)
		}
		id, e := rootVolume.Lookup(path)
		if e != fs.OK {
			return ^uint64(0)
		}
		if openFiles.HasInode(id) {
			e = rootVolume.UnlinkOpen(path)
		} else {
			e = rootVolume.Unlink(path)
		}
		if e == fs.OK {
			return 0
		}
		return ^uint64(0)
	}
	if a >= maxFDs {
		return ^uint64(0)
	}
	d := processFDs[h.Slot][a]
	if number == 20 { // dup2 closes target only after retaining the source
		if b >= maxFDs || d.kind == fdNone {
			return ^uint64(0)
		}
		if a == b {
			return b
		}
		copy, ok := retainDescriptor(d)
		if !ok {
			return ^uint64(0)
		}
		closeDescriptor(h, b)
		processFDs[h.Slot][b] = copy
		return b
	}
	if d.kind != fdRegular {
		return ^uint64(0)
	}
	info, e := openFiles.Inspect(d.file)
	if e != file.OK {
		return ^uint64(0)
	}
	node, err := rootVolume.Stat(info.Inode)
	if err != fs.OK {
		return ^uint64(0)
	}
	switch number {
	case 17: // packed stat: uint64 size, uint32 inode, uint16 type/links
		encodePointer(processBuffer[:8], node.Size)
		encodePointer(processBuffer[8:16], uint64(info.Inode)|uint64(node.Type)<<32|uint64(node.Links)<<48)
		if _, e := processSpace(&processRecords[h.Slot]).CopyOut(b, processBuffer[:16]); e != vm.OK {
			return ^uint64(0)
		}
		return 0
	case 18: // one disk-format dirent; 1 record, 0 EOF, -1 error
		if !info.Directory || !info.Readable {
			return ^uint64(0)
		}
		index := info.Offset
		for index < node.Size/diskfs.DirentSize {
			entry, err := rootVolume.Entry(info.Inode, index)
			if err != fs.OK {
				return ^uint64(0)
			}
			index++
			if entry.Inode == 0 {
				continue
			}
			if diskfs.EncodeDirent(processBuffer[:32], entry.Inode, unsafe.String(&entry.Name[0], int(entry.Length))) != diskfs.OK {
				return ^uint64(0)
			}
			if _, e := processSpace(&processRecords[h.Slot]).CopyOut(b, processBuffer[:32]); e != vm.OK {
				return ^uint64(0)
			}
			check(openFiles.SetOffset(d.file, index) == file.OK, "directory cursor commit")
			return 1
		}
		return 0
	case 19: // absolute seek, no sparse holes; directory offset counts slots
		limit := node.Size
		if info.Directory {
			limit /= diskfs.DirentSize
		}
		if b > limit {
			return ^uint64(0)
		}
		if openFiles.SetOffset(d.file, b) != file.OK {
			return ^uint64(0)
		}
		return b
	}
	return ^uint64(0)
}
