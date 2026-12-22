// Package diskfs defines the OriginFS v1 disk format. This file is usable in
// the freestanding kernel: all encoding is explicit and allocation-free.
package diskfs

const (
	BlockSize    = 4096
	InodeSize    = 128
	DirentSize   = 32
	MaxName      = 27
	DirectBlocks = 12
	Addresses    = 13
	Version      = 1
	MaxFileSize  = uint64(DirectBlocks+BlockSize/4) * BlockSize
)

type Error uint8

const (
	OK Error = iota
	InvalidArgument
	BadFormat
	BadChecksum
	Unsupported
	OutOfRange
)

type Super struct{ Blocks, Inodes, JournalBlocks, BitmapStart, BitmapBlocks, InodeStart, InodeBlocks, DataStart uint32 }
type Inode struct {
	Type, Links, Major, Minor uint16
	Size                      uint64
	Addresses                 [Addresses]uint32
	Generation                uint32
}
type Dirent struct {
	Inode  uint32
	Name   [MaxName + 1]byte
	Length uint8
}

const (
	TypeFree      = uint16(0)
	TypeFile      = uint16(1)
	TypeDirectory = uint16(2)
	TypeDevice    = uint16(3)
)

func read16(b []byte) uint16   { return uint16(b[0]) | uint16(b[1])<<8 }
func read32(b []byte) uint32   { return uint32(read16(b)) | uint32(read16(b[2:]))<<16 }
func read64(b []byte) uint64   { return uint64(read32(b)) | uint64(read32(b[4:]))<<32 }
func put16(b []byte, v uint16) { b[0] = byte(v); b[1] = byte(v >> 8) }
func put32(b []byte, v uint32) { put16(b, uint16(v)); put16(b[2:], uint16(v>>16)) }
func put64(b []byte, v uint64) { put32(b, uint32(v)); put32(b[4:], uint32(v>>32)) }
func zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}
func crc(b []byte) uint32 {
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

func Layout(blocks, inodes, journal uint32) (Super, Error) {
	if inodes < 2 || journal < 2 || journal > 257 {
		return Super{}, InvalidArgument
	}
	bitmap := (uint64(blocks) + BlockSize*8 - 1) / (BlockSize * 8)
	inodeBlocks := (uint64(inodes)*InodeSize + BlockSize - 1) / BlockSize
	bitmapStart := uint64(2) + uint64(journal)
	inodeStart := bitmapStart + bitmap
	dataStart := inodeStart + inodeBlocks
	if bitmap == 0 || dataStart >= uint64(blocks) {
		return Super{}, OutOfRange
	}
	return Super{blocks, inodes, journal, uint32(bitmapStart), uint32(bitmap), uint32(inodeStart), uint32(inodeBlocks), uint32(dataStart)}, OK
}
func (s Super) Valid() bool {
	expected, e := Layout(s.Blocks, s.Inodes, s.JournalBlocks)
	return e == OK && s == expected
}

func EncodeSuper(dst []byte, s Super) Error {
	if len(dst) != BlockSize || !s.Valid() {
		return InvalidArgument
	}
	zero(dst)
	copy(dst[:8], "ORIGINFS")
	values := [...]uint32{Version, BlockSize, s.Blocks, s.Inodes, 2, s.JournalBlocks, s.BitmapStart, s.BitmapBlocks, s.InodeStart, s.InodeBlocks, s.DataStart}
	for i, v := range values {
		put32(dst[8+i*4:], v)
	}
	put32(dst[BlockSize-4:], crc(dst[:BlockSize-4]))
	return OK
}
func DecodeSuper(src []byte) (Super, Error) {
	if len(src) != BlockSize {
		return Super{}, InvalidArgument
	}
	for i, c := range "ORIGINFS" {
		if src[i] != byte(c) {
			return Super{}, BadFormat
		}
	}
	if read32(src[8:]) != Version || read32(src[12:]) != BlockSize {
		return Super{}, Unsupported
	}
	if read32(src[BlockSize-4:]) != crc(src[:BlockSize-4]) {
		return Super{}, BadChecksum
	}
	s := Super{read32(src[16:]), read32(src[20:]), read32(src[28:]), read32(src[32:]), read32(src[36:]), read32(src[40:]), read32(src[44:]), read32(src[48:])}
	if read32(src[24:]) != 2 || !allZero(src[52:BlockSize-4]) || !s.Valid() {
		return Super{}, BadFormat
	}
	return s, OK
}

func validInode(n Inode) bool {
	if n.Type == TypeFree {
		return n == (Inode{})
	}
	// A zero-link regular file/directory is a durable open-unlink orphan.
	// Writable mounts reclaim these after journal replay, before opening files.
	if n.Type > TypeDevice || n.Size > MaxFileSize {
		return false
	}
	if n.Type == TypeDevice {
		if n.Size != 0 || n.Links == 0 {
			return false
		}
		for _, p := range n.Addresses {
			if p != 0 {
				return false
			}
		}
		return true
	}
	if n.Major != 0 || n.Minor != 0 || (n.Type == TypeDirectory && n.Size%DirentSize != 0) {
		return false
	}
	count := (n.Size + BlockSize - 1) / BlockSize
	for i := 0; i < DirectBlocks; i++ {
		if (uint64(i) < count) != (n.Addresses[i] != 0) {
			return false
		}
	}
	return (count > DirectBlocks) == (n.Addresses[DirectBlocks] != 0)
}
func ValidateInode(s Super, n Inode) Error {
	if !s.Valid() || !validInode(n) {
		return BadFormat
	}
	for i, p := range n.Addresses {
		if p != 0 {
			if p < s.DataStart || p >= s.Blocks {
				return OutOfRange
			}
			for j := 0; j < i; j++ {
				if p == n.Addresses[j] {
					return BadFormat
				}
			}
		}
	}
	return OK
}
func EncodeInode(dst []byte, n Inode) Error {
	if len(dst) != InodeSize || !validInode(n) {
		return InvalidArgument
	}
	zero(dst)
	if n.Type == TypeFree {
		return OK
	}
	put16(dst, n.Type)
	put16(dst[2:], n.Links)
	put16(dst[4:], n.Major)
	put16(dst[6:], n.Minor)
	put64(dst[8:], n.Size)
	for i, p := range n.Addresses {
		put32(dst[16+i*4:], p)
	}
	put32(dst[68:], n.Generation)
	put32(dst[124:], crc(dst[:124]))
	return OK
}
func DecodeInode(src []byte) (Inode, Error) {
	if len(src) != InodeSize {
		return Inode{}, InvalidArgument
	}
	if allZero(src) {
		return Inode{}, OK
	}
	if read32(src[124:]) != crc(src[:124]) {
		return Inode{}, BadChecksum
	}
	if !allZero(src[72:124]) {
		return Inode{}, BadFormat
	}
	n := Inode{Type: read16(src), Links: read16(src[2:]), Major: read16(src[4:]), Minor: read16(src[6:]), Size: read64(src[8:]), Generation: read32(src[68:])}
	for i := range n.Addresses {
		n.Addresses[i] = read32(src[16+i*4:])
	}
	if !validInode(n) || n.Type == TypeFree {
		return Inode{}, BadFormat
	}
	return n, OK
}

func EncodeDirent(dst []byte, inode uint32, name string) Error {
	if len(dst) != DirentSize || (inode == 0 && name != "") || (inode != 0 && (len(name) == 0 || len(name) > MaxName)) {
		return InvalidArgument
	}
	for i := range name {
		if name[i] == 0 || name[i] == '/' {
			return InvalidArgument
		}
	}
	zero(dst)
	put32(dst, inode)
	copy(dst[4:], name)
	return OK
}
func DecodeDirent(src []byte) (Dirent, Error) {
	if len(src) != DirentSize {
		return Dirent{}, InvalidArgument
	}
	n := Dirent{Inode: read32(src)}
	if n.Inode == 0 {
		if !allZero(src) {
			return Dirent{}, BadFormat
		}
		return n, OK
	}
	end := 0
	for end < MaxName+1 && src[4+end] != 0 {
		if src[4+end] == '/' {
			return Dirent{}, BadFormat
		}
		end++
	}
	if end == 0 || end > MaxName || !allZero(src[4+end:]) {
		return Dirent{}, BadFormat
	}
	copy(n.Name[:], src[4:4+end])
	n.Length = uint8(end)
	return n, OK
}

// InitialBitmap reserves every metadata block and the first data block for
// the root directory; bits beyond disk capacity are marked unavailable too.
func InitialBitmap(dst []byte, s Super, index uint32) Error {
	if len(dst) != BlockSize || !s.Valid() || index >= s.BitmapBlocks {
		return InvalidArgument
	}
	zero(dst)
	for bit := uint64(0); bit < BlockSize*8; bit++ {
		block := uint64(index)*BlockSize*8 + bit
		if block <= uint64(s.DataStart) || block >= uint64(s.Blocks) {
			dst[bit/8] |= 1 << uint(bit%8)
		}
	}
	return OK
}
