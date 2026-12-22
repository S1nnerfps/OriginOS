// Package journal implements a bounded redo log for OriginFS. Calls must be
// serialized. The device must honor Flush and atomically write 512-byte sectors.
package journal

import "originos/internal/diskfs"

const MaxEntries = 32
const SectorSize = 512
const sectorsPerBlock = diskfs.BlockSize / SectorSize

type Error uint8

const (
	OK Error = iota
	InvalidArgument
	NotReady
	Busy
	NoTransaction
	Full
	IOError
	Corrupt
	Poisoned
)

type Device interface {
	ReadSector(uint64, []byte) bool
	WriteSector(uint64, []byte) bool
	Flush() bool
}

// Log's workspace is caller-owned and pinned throughout a transaction/recovery.
// After an I/O failure the instance is poisoned: quiesce/reset the device, then
// open a fresh Log to recover. Do not reuse DMA buffers on an unresolved timeout.
type Log struct {
	device                  Device
	super                   diskfs.Super
	workspace               []byte
	targets                 [MaxEntries]uint32
	header                  [SectorSize]byte
	count, capacity         int
	active, ready, poisoned bool
}

func checksum(b []byte) uint32 {
	v := ^uint32(0)
	for _, c := range b {
		v ^= uint32(c)
		for i := 0; i < 8; i++ {
			mask := uint32(0) - (v & 1)
			v = (v >> 1) ^ (0xedb88320 & mask)
		}
	}
	return ^v
}
func get32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}
func put32(b []byte, v uint32) {
	for i := 0; i < 4; i++ {
		b[i] = byte(v >> uint(i*8))
	}
}
func clear(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
func empty(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
func (l *Log) fail(e Error) Error     { l.poisoned = true; l.ready = false; return e }
func (l *Log) home(block uint32) bool { return block >= l.super.BitmapStart && block < l.super.Blocks }
func (l *Log) buffer(index int) []byte {
	return l.workspace[index*diskfs.BlockSize : (index+1)*diskfs.BlockSize]
}
func (l *Log) readBlock(block uint32, b []byte) bool {
	for i := 0; i < sectorsPerBlock; i++ {
		if !l.device.ReadSector(uint64(block)*sectorsPerBlock+uint64(i), b[i*SectorSize:(i+1)*SectorSize]) {
			return false
		}
	}
	return true
}
func (l *Log) writeBlock(block uint32, b []byte) bool {
	for i := 0; i < sectorsPerBlock; i++ {
		if !l.device.WriteSector(uint64(block)*sectorsPerBlock+uint64(i), b[i*SectorSize:(i+1)*SectorSize]) {
			return false
		}
	}
	return true
}
func (l *Log) headerSector() uint64 { return 2 * sectorsPerBlock }

// Open validates geometry and replays an existing committed transaction before
// permitting Begin. An all-zero commit sector means there is nothing to replay.
func (l *Log) Open(device Device, s diskfs.Super, workspace []byte) Error {
	if l.device != nil || device == nil || !s.Valid() {
		return InvalidArgument
	}
	capacity := int(s.JournalBlocks - 1)
	if capacity > MaxEntries {
		capacity = MaxEntries
	}
	if len(workspace) < capacity*diskfs.BlockSize {
		return InvalidArgument
	}
	l.device, l.super, l.workspace, l.capacity = device, s, workspace, capacity
	if !device.ReadSector(l.headerSector(), l.header[:]) {
		return l.fail(IOError)
	}
	if empty(l.header[:]) {
		l.ready = true
		return OK
	}
	for i, c := range "ORIGLOG1" {
		if l.header[i] != byte(c) {
			return l.fail(Corrupt)
		}
	}
	count := get32(l.header[12:])
	if get32(l.header[8:]) != 1 || count == 0 || count > uint32(capacity) || get32(l.header[508:]) != checksum(l.header[:508]) || !empty(l.header[16:32]) || !empty(l.header[32+int(count)*8:508]) {
		return l.fail(Corrupt)
	}
	l.count = int(count)
	for i := 0; i < l.count; i++ {
		target := get32(l.header[32+i*8:])
		if !l.home(target) {
			return l.fail(Corrupt)
		}
		for j := 0; j < i; j++ {
			if l.targets[j] == target {
				return l.fail(Corrupt)
			}
		}
		l.targets[i] = target
		if !l.readBlock(3+uint32(i), l.buffer(i)) {
			return l.fail(IOError)
		}
		if checksum(l.buffer(i)) != get32(l.header[36+i*8:]) {
			return l.fail(Corrupt)
		}
	}
	// All payloads must validate before any home block is overwritten.
	if e := l.install(); e != OK {
		return e
	}
	l.ready = true
	l.count = 0
	return OK
}

// Begin stages a single transaction in the workspace supplied to Open.
// The caller must serialize access through Commit or Abort.
func (l *Log) Begin() Error {
	if l.poisoned {
		return Poisoned
	}
	if !l.ready {
		return NotReady
	}
	if l.active {
		return Busy
	}
	l.active = true
	l.count = 0
	return OK
}

// WriteBlock copies a complete home-block image into the transaction.
// Repeated writes replace the staged copy, so capacity counts distinct blocks.
func (l *Log) WriteBlock(block uint32, data []byte) Error {
	if l.poisoned {
		return Poisoned
	}
	if !l.active {
		return NoTransaction
	}
	if len(data) != diskfs.BlockSize || !l.home(block) {
		return InvalidArgument
	}
	index := 0
	for index < l.count && l.targets[index] != block {
		index++
	}
	if index == l.count {
		if l.count == l.capacity {
			return Full
		}
		l.targets[index] = block
		l.count++
	}
	copy(l.buffer(index), data)
	return OK
}

// Abort discards staged blocks before commit. It cannot undo an I/O error
// once the commit sector may have reached the device.
func (l *Log) Abort() Error {
	if l.poisoned {
		return Poisoned
	}
	if !l.active {
		return NoTransaction
	}
	l.active = false
	l.count = 0
	return OK
}

// Commit and recovery share this replay path. Keep the commit sector until
// all home blocks are durable so a second crash can replay the same images.
func (l *Log) install() Error {
	for i := 0; i < l.count; i++ {
		if !l.writeBlock(l.targets[i], l.buffer(i)) {
			return l.fail(IOError)
		}
	}
	if !l.device.Flush() {
		return l.fail(IOError)
	}
	clear(l.header[:])
	if !l.device.WriteSector(l.headerSector(), l.header[:]) || !l.device.Flush() {
		return l.fail(IOError)
	}
	return OK
}

// Commit makes the redo record durable before installing its home blocks.
// An I/O error leaves the outcome uncertain. Recover with a fresh Log rather
// than resubmitting an operation that could already have taken effect.
func (l *Log) Commit() Error {
	if l.poisoned {
		return Poisoned
	}
	if !l.active {
		return NoTransaction
	}
	if l.count == 0 {
		l.active = false
		return OK
	}
	clear(l.header[:])
	copy(l.header[:8], "ORIGLOG1")
	put32(l.header[8:], 1)
	put32(l.header[12:], uint32(l.count))
	for i := 0; i < l.count; i++ {
		if !l.writeBlock(3+uint32(i), l.buffer(i)) {
			return l.fail(IOError)
		}
		put32(l.header[32+i*8:], l.targets[i])
		put32(l.header[36+i*8:], checksum(l.buffer(i)))
	}
	// Log data durable -> committed header durable -> home blocks durable ->
	// empty header durable. The header fits entirely in one atomic sector.
	if !l.device.Flush() {
		return l.fail(IOError)
	}
	put32(l.header[508:], checksum(l.header[:508]))
	if !l.device.WriteSector(l.headerSector(), l.header[:]) || !l.device.Flush() {
		return l.fail(IOError)
	}
	if e := l.install(); e != OK {
		return e
	}
	l.active = false
	l.count = 0
	return OK
}
