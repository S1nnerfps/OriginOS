package diskfs

import (
	"bytes"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func layout(t *testing.T) Super {
	t.Helper()
	s, e := Layout(8192, 128, 33)
	if e != OK {
		t.Fatal(e)
	}
	return s
}

func TestLayoutBounds(t *testing.T) {
	s := layout(t)
	if s.BitmapStart != 35 || s.BitmapBlocks != 1 || s.InodeStart != 36 || s.InodeBlocks != 4 || s.DataStart != 40 {
		t.Fatal(s)
	}
	for _, a := range [][3]uint32{{0, 128, 33}, {6, 2, 2}, {8192, 1, 33}, {8192, 128, 1}, {8192, 128, 258}, {10, 0xffffffff, 33}} {
		if _, e := Layout(a[0], a[1], a[2]); e == OK {
			t.Fatalf("accepted %v", a)
		}
	}
	large, e := Layout(0xffffffff, 0xffffffff, 257)
	if e != OK || !large.Valid() || large.DataStart >= large.Blocks {
		t.Fatalf("wide arithmetic: %v %v", large, e)
	}
}

func TestSuperEndianCRCAndCorruption(t *testing.T) {
	if crc([]byte("123456789")) != 0xcbf43926 {
		t.Fatal("IEEE CRC vector")
	}
	s := layout(t)
	var raw [BlockSize]byte
	if EncodeSuper(raw[:], s) != OK || !bytes.Equal(raw[:8], []byte("ORIGINFS")) || !bytes.Equal(raw[12:16], []byte{0, 16, 0, 0}) {
		t.Fatal("wire representation")
	}
	if read32(raw[4092:]) != crc32.ChecksumIEEE(raw[:4092]) {
		t.Fatal("CRC mismatch")
	}
	got, e := DecodeSuper(raw[:])
	if e != OK || got != s {
		t.Fatal(got, e)
	}
	bad := raw
	bad[100] ^= 1
	if _, e := DecodeSuper(bad[:]); e != BadChecksum {
		t.Fatal(e)
	}
	bad = raw
	put32(bad[32:], 2)
	put32(bad[4092:], crc(bad[:4092]))
	if _, e := DecodeSuper(bad[:]); e != BadFormat {
		t.Fatal("overlapping layout", e)
	}
	bad = raw
	put32(bad[8:], 2)
	if _, e := DecodeSuper(bad[:]); e != Unsupported {
		t.Fatal(e)
	}
	for _, n := range []int{0, 39, 512, 4095} {
		if _, e := DecodeSuper(raw[:n]); e != InvalidArgument {
			t.Fatalf("length %d", n)
		}
	}
}

func TestInitialBitmapSpansAndPadding(t *testing.T) {
	s, e := Layout(32769, 128, 33)
	if e != OK || s.BitmapBlocks != 2 {
		t.Fatal(s, e)
	}
	var b [BlockSize]byte
	available := uint64(0)
	for page := uint32(0); page < s.BitmapBlocks; page++ {
		if InitialBitmap(b[:], s, page) != OK {
			t.Fatal("bitmap encode")
		}
		for bit := uint64(0); bit < BlockSize*8; bit++ {
			block := uint64(page)*BlockSize*8 + bit
			used := b[bit/8]&(1<<uint(bit%8)) != 0
			want := block <= uint64(s.DataStart) || block >= uint64(s.Blocks)
			if used != want {
				t.Fatalf("bit %d reserved=%v", block, used)
			}
			if !used {
				available++
			}
		}
	}
	if available != uint64(s.Blocks-s.DataStart-1) {
		t.Fatal(available)
	}
}

func TestInodesDenseDirectIndirectAndPointers(t *testing.T) {
	s := layout(t)
	n := Inode{Type: TypeFile, Links: 1, Generation: 77, Size: MaxFileSize}
	for i := range n.Addresses {
		n.Addresses[i] = s.DataStart + uint32(i)
	}
	var raw [InodeSize]byte
	if EncodeInode(raw[:], n) != OK || ValidateInode(s, n) != OK {
		t.Fatal("valid inode rejected")
	}
	if got, e := DecodeInode(raw[:]); e != OK || got != n {
		t.Fatal(got, e)
	}
	raw[10] ^= 1
	if _, e := DecodeInode(raw[:]); e != BadChecksum {
		t.Fatal(e)
	}
	bad := n
	bad.Addresses[3] = bad.Addresses[2]
	if ValidateInode(s, bad) != BadFormat {
		t.Fatal("duplicate blocks accepted")
	}
	bad = n
	bad.Addresses[0] = s.InodeStart
	if ValidateInode(s, bad) != OutOfRange {
		t.Fatal("metadata alias accepted")
	}
	bad = n
	bad.Size++
	if EncodeInode(raw[:], bad) != InvalidArgument {
		t.Fatal("oversized inode")
	}
	bad = n
	bad.Addresses[12] = 0
	if EncodeInode(raw[:], bad) != InvalidArgument {
		t.Fatal("missing indirect pointer")
	}
	var empty [InodeSize]byte
	if got, e := DecodeInode(empty[:]); e != OK || got != (Inode{}) {
		t.Fatal("sparse empty inode", got, e)
	}
	dev := Inode{Type: TypeDevice, Links: 1, Major: 1, Minor: 3}
	if EncodeInode(raw[:], dev) != OK {
		t.Fatal("device inode")
	}
	dev.Addresses[0] = s.DataStart
	if EncodeInode(raw[:], dev) != InvalidArgument {
		t.Fatal("device data pointer")
	}
}

func TestDirectoryNamesAndUnusedSlots(t *testing.T) {
	var b [DirentSize]byte
	for _, name := range []string{".", "..", "kernel", "文档", "123456789012345678901234567"} {
		if EncodeDirent(b[:], 1, name) != OK {
			t.Fatal(name)
		}
		got, e := DecodeDirent(b[:])
		if e != OK || got.Inode != 1 || string(got.Name[:got.Length]) != name {
			t.Fatal(name, e)
		}
	}
	for _, name := range []string{"", "a/b", "a\x00b", "1234567890123456789012345678"} {
		if EncodeDirent(b[:], 1, name) != InvalidArgument {
			t.Fatalf("accepted %q", name)
		}
	}
	EncodeDirent(b[:], 1, "a")
	b[6] = 1
	if _, e := DecodeDirent(b[:]); e != BadFormat {
		t.Fatal("noncanonical padding")
	}
	if EncodeDirent(b[:], 0, "") != OK {
		t.Fatal("unused slot")
	}
	if got, e := DecodeDirent(b[:]); e != OK || got != (Dirent{}) {
		t.Fatal(got, e)
	}
}

func TestCreateVerifyAndRefuseOverwrite(t *testing.T) {
	s := layout(t)
	path := filepath.Join(t.TempDir(), "originfs.img")
	if err := CreateEmpty(path, s); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, _ := f.Stat()
	if got, err := VerifyEmpty(f, info.Size()); err != nil || got != s {
		t.Fatal(got, err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := CreateEmpty(path, s); err == nil {
		t.Fatal("existing file overwritten")
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("existing file changed")
	}
	if _, err := VerifyEmpty(f, info.Size()-1); err == nil {
		t.Fatal("truncated length accepted")
	}
}

func TestImageMetadataCorruption(t *testing.T) {
	s := layout(t)
	for _, block := range []uint32{0, 1, 2, s.BitmapStart, s.InodeStart, s.DataStart} {
		path := filepath.Join(t.TempDir(), "bad.img")
		if err := CreateEmpty(path, s); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteAt([]byte{0xff}, int64(block)*BlockSize+7); err != nil {
			t.Fatal(err)
		}
		_, err = VerifyEmpty(f, int64(s.Blocks)*BlockSize)
		f.Close()
		if err == nil {
			t.Fatalf("corrupt block %d accepted", block)
		}
	}
}

func TestWireCodecsAllocateNothing(t *testing.T) {
	s := layout(t)
	var super [BlockSize]byte
	var inode [InodeSize]byte
	var dir [DirentSize]byte
	n := Inode{Type: TypeDirectory, Links: 2, Size: 64}
	n.Addresses[0] = s.DataStart
	if allocations := testing.AllocsPerRun(50, func() {
		EncodeSuper(super[:], s)
		DecodeSuper(super[:])
		EncodeInode(inode[:], n)
		DecodeInode(inode[:])
		EncodeDirent(dir[:], 1, "root")
		DecodeDirent(dir[:])
		InitialBitmap(super[:], s, 0)
	}); allocations != 0 {
		t.Fatal(allocations)
	}
}

func FuzzSuper(f *testing.F) {
	s, _ := Layout(8192, 128, 33)
	var b [BlockSize]byte
	EncodeSuper(b[:], s)
	f.Add(b[:])
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, raw []byte) {
		s, e := DecodeSuper(raw)
		if e == OK {
			var encoded [BlockSize]byte
			if EncodeSuper(encoded[:], s) != OK || !bytes.Equal(raw, encoded[:]) {
				t.Fatal("noncanonical valid superblock")
			}
		}
	})
}
