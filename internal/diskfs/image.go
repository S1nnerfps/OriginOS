//go:build !originos

package diskfs

import (
	"fmt"
	"io"
	"os"
)

// CreateEmpty refuses existing files and makes a fresh, zero-filled image.
// A partial image is removed if construction fails. Successful metadata is
// synced before return; this is a formatter, not a journal implementation.
func CreateEmpty(path string, s Super) (err error) {
	if !s.Valid() {
		return fmt.Errorf("invalid filesystem geometry")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(path)
		}
	}()
	if err = f.Truncate(int64(s.Blocks) * BlockSize); err != nil {
		return err
	}
	var b [BlockSize]byte
	write := func(block uint32) error {
		n, e := f.WriteAt(b[:], int64(block)*BlockSize)
		if e != nil {
			return e
		}
		if n != len(b) {
			return io.ErrShortWrite
		}
		return nil
	}
	EncodeSuper(b[:], s)
	if err = write(1); err != nil {
		return err
	}
	for i := uint32(0); i < s.BitmapBlocks; i++ {
		InitialBitmap(b[:], s, i)
		if err = write(s.BitmapStart + i); err != nil {
			return err
		}
	}
	zero(b[:])
	root := Inode{Type: TypeDirectory, Links: 2, Size: 2 * DirentSize, Generation: 1}
	root.Addresses[0] = s.DataStart
	EncodeInode(b[InodeSize:2*InodeSize], root)
	if err = write(s.InodeStart); err != nil {
		return err
	}
	zero(b[:])
	EncodeDirent(b[:DirentSize], 1, ".")
	EncodeDirent(b[DirentSize:2*DirentSize], 1, "..")
	if err = write(s.DataStart); err != nil {
		return err
	}
	return f.Sync()
}

// VerifyEmpty validates initial metadata, root directory and exact file size.
// It does not claim to check a populated filesystem or replay transactions.
func VerifyEmpty(r io.ReaderAt, size int64) (Super, error) {
	var b [BlockSize]byte
	read := func(block uint32) error {
		n, e := r.ReadAt(b[:], int64(block)*BlockSize)
		if n == len(b) {
			return nil
		}
		if e != nil {
			return e
		}
		return io.ErrUnexpectedEOF
	}
	if e := read(1); e != nil {
		return Super{}, e
	}
	s, e := DecodeSuper(b[:])
	if e != OK {
		return Super{}, fmt.Errorf("superblock: status %d", e)
	}
	if size != int64(s.Blocks)*BlockSize {
		return Super{}, fmt.Errorf("image size differs from superblock")
	}
	for block := uint32(0); block < s.BitmapStart; block++ {
		if block == 1 {
			continue
		}
		if err := read(block); err != nil {
			return Super{}, err
		}
		if !allZero(b[:]) {
			return Super{}, fmt.Errorf("boot/journal must be empty")
		}
	}
	var expected [BlockSize]byte
	for i := uint32(0); i < s.BitmapBlocks; i++ {
		if err := read(s.BitmapStart + i); err != nil {
			return Super{}, err
		}
		InitialBitmap(expected[:], s, i)
		if b != expected {
			return Super{}, fmt.Errorf("bitmap differs from empty layout")
		}
	}
	for i := uint32(0); i < s.InodeBlocks; i++ {
		if err := read(s.InodeStart + i); err != nil {
			return Super{}, err
		}
		for slot := 0; slot < BlockSize/InodeSize; slot++ {
			number := uint64(i)*(BlockSize/InodeSize) + uint64(slot)
			raw := b[slot*InodeSize : (slot+1)*InodeSize]
			if number == 1 {
				n, status := DecodeInode(raw)
				want := Inode{Type: TypeDirectory, Links: 2, Size: 2 * DirentSize, Generation: 1}
				want.Addresses[0] = s.DataStart
				if status != OK || n != want || ValidateInode(s, n) != OK {
					return Super{}, fmt.Errorf("invalid root inode")
				}
			} else if !allZero(raw) {
				return Super{}, fmt.Errorf("unexpected allocated inode")
			}
		}
	}
	if err := read(s.DataStart); err != nil {
		return Super{}, err
	}
	zero(expected[:])
	EncodeDirent(expected[:DirentSize], 1, ".")
	EncodeDirent(expected[DirentSize:2*DirentSize], 1, "..")
	if b != expected {
		return Super{}, fmt.Errorf("invalid root directory")
	}
	return s, nil
}
