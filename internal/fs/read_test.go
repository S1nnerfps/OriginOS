package fs

import (
	"bytes"
	"originos/internal/diskfs"
	"strings"
	"testing"
)

type memoryDisk struct {
	data          []byte
	reads, writes int
	fail          bool
}

func (d *memoryDisk) ReadSector(s uint64, b []byte) bool {
	d.reads++
	if d.fail || s >= uint64(len(d.data)/512) || len(b) != 512 {
		return false
	}
	copy(b, d.data[s*512:(s+1)*512])
	return true
}
func (d *memoryDisk) WriteSector(uint64, []byte) bool { d.writes++; return false }
func (*memoryDisk) Flush() bool                       { return false }
func store32(b []byte, v uint32) {
	for i := 0; i < 4; i++ {
		b[i] = byte(v >> uint(i*8))
	}
}
func pattern(position uint64) byte { return byte((position*7 + 19) % 251) }

func fixture(t *testing.T) (*memoryDisk, diskfs.Super) {
	t.Helper()
	s, e := diskfs.Layout(1024, 128, 33)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	d := &memoryDisk{data: make([]byte, int(s.Blocks)*4096)}
	if diskfs.EncodeSuper(d.data[4096:8192], s) != diskfs.OK {
		t.Fatal("super")
	}
	for i := uint32(0); i < s.BitmapBlocks; i++ {
		diskfs.InitialBitmap(d.data[int(s.BitmapStart+i)*4096:int(s.BitmapStart+i+1)*4096], s, i)
	}
	mark := func(b uint32) { d.data[int(s.BitmapStart)*4096+int(b/8)] |= 1 << (b % 8) }
	node := func(id uint32, n diskfs.Inode) {
		if diskfs.EncodeInode(d.data[int(s.InodeStart)*4096+int(id)*128:int(s.InodeStart)*4096+int(id+1)*128], n) != diskfs.OK {
			t.Fatal("inode", id)
		}
	}
	entry := func(block, index, ino uint32, name string) {
		if diskfs.EncodeDirent(d.data[int(block)*4096+int(index)*32:int(block)*4096+int(index+1)*32], ino, name) != diskfs.OK {
			t.Fatal("entry")
		}
	}
	root := diskfs.Inode{Type: diskfs.TypeDirectory, Links: 3, Size: 128}
	root.Addresses[0] = s.DataStart
	node(1, root)
	entry(s.DataStart, 0, 1, ".")
	entry(s.DataStart, 1, 1, "..")
	entry(s.DataStart, 2, 2, "large")
	entry(s.DataStart, 3, 3, "sub")
	large := diskfs.Inode{Type: diskfs.TypeFile, Links: 1, Size: 13*4096 - 37}
	for i := uint32(0); i < 12; i++ {
		p := s.DataStart + 1 + i*2
		mark(p)
		large.Addresses[i] = p
		for n := uint64(0); n < 4096; n++ {
			d.data[uint64(p)*4096+n] = pattern(uint64(i)*4096 + n)
		}
	}
	large.Addresses[12] = s.DataStart + 30
	mark(large.Addresses[12])
	p := s.DataStart + 32
	mark(p)
	store32(d.data[int(large.Addresses[12])*4096:], p)
	for n := uint64(0); n < 4096-37; n++ {
		d.data[uint64(p)*4096+n] = pattern(12*4096 + n)
	}
	node(2, large)
	sub := diskfs.Inode{Type: diskfs.TypeDirectory, Links: 2, Size: 96}
	sub.Addresses[0] = s.DataStart + 40
	mark(sub.Addresses[0])
	node(3, sub)
	entry(sub.Addresses[0], 0, 3, ".")
	entry(sub.Addresses[0], 1, 1, "..")
	entry(sub.Addresses[0], 2, 4, "tiny")
	tiny := diskfs.Inode{Type: diskfs.TypeFile, Links: 1, Size: 5}
	tiny.Addresses[0] = s.DataStart + 42
	mark(tiny.Addresses[0])
	copy(d.data[int(tiny.Addresses[0])*4096:], "hello")
	node(4, tiny)
	return d, s
}
func mount(t *testing.T, d *memoryDisk, s diskfs.Super) *Volume {
	t.Helper()
	v := new(Volume)
	if e := v.Mount(d, uint64(s.Blocks)*8); e != OK {
		t.Fatal("mount", e)
	}
	return v
}

func TestLookupNestedDotAndTrailingSlash(t *testing.T) {
	d, s := fixture(t)
	v := mount(t, d, s)
	for path, want := range map[string]uint32{"/": 1, "////": 1, "/./large": 2, "/sub": 3, "/sub/": 3, "/sub/./tiny": 4, "/sub/../large": 2, "//sub///tiny": 4} {
		id, e := v.Lookup(path)
		if e != OK || id != want {
			t.Fatalf("%q => %d %v", path, id, e)
		}
	}
	for path, want := range map[string]Error{"": InvalidArgument, "relative": InvalidArgument, "/bad\x00name": InvalidArgument, "/missing": NotFound, "/large/": NotDirectory, "/large/child": NotDirectory, "/sub/missing": NotFound, "/1234567890123456789012345678": InvalidArgument} {
		if _, e := v.Lookup(path); e != want {
			t.Fatalf("%q: %v want%v", path, e, want)
		}
	}
	if d.writes != 0 || v.cache.Stats().Leases != 0 {
		t.Fatal("read-only mount wrote disk or leaked leases")
	}
}

func TestReadDirectIndirectCrossBlockAndEOF(t *testing.T) {
	d, s := fixture(t)
	v := mount(t, d, s)
	var b [64]byte
	for _, offset := range []uint64{0, 4090, 11*4096 + 4080, 12*4096 + 111} {
		n, e := v.ReadAt(2, offset, b[:])
		if e != OK || n != len(b) {
			t.Fatal(offset, n, e)
		}
		for i := range b {
			if b[i] != pattern(offset+uint64(i)) {
				t.Fatalf("offset %d byte %d", offset, i)
			}
		}
	}
	size := uint64(13*4096 - 37)
	n, e := v.ReadAt(2, size-10, b[:])
	if n != 10 || e != EOF {
		t.Fatal(n, e)
	}
	for i := 0; i < n; i++ {
		if b[i] != pattern(size-10+uint64(i)) {
			t.Fatal("EOF data")
		}
	}
	for _, off := range []uint64{size, size + 1, ^uint64(0)} {
		if n, e := v.ReadAt(2, off, b[:]); n != 0 || e != EOF {
			t.Fatal(off, n, e)
		}
	}
	if n, e := v.ReadAt(2, ^uint64(0), nil); n != 0 || e != OK {
		t.Fatal("empty read")
	}
	n, e = v.ReadAt(4, 0, b[:5])
	if n != 5 || e != OK || !bytes.Equal(b[:5], []byte("hello")) {
		t.Fatal(n, e)
	}
	if _, e := v.ReadAt(1, 0, b[:]); e != NotFile {
		t.Fatal("directory read", e)
	}
	if _, e := v.Entry(2, 0); e != NotDirectory {
		t.Fatal(e)
	}
	if _, e := v.Entry(1, 4); e != EOF {
		t.Fatal(e)
	}
	if v.cache.Stats().Leases != 0 {
		t.Fatal("lease leak")
	}
	whole := make([]byte, size)
	if n, e := v.ReadAt(2, 0, whole); e != OK || n != len(whole) {
		t.Fatal("read beyond cache capacity", n, e)
	}
	for i, value := range whole {
		if value != pattern(uint64(i)) {
			t.Fatal("whole file byte", i)
		}
	}
}

func TestDirectoryRelationsAndUnsupportedGeometry(t *testing.T) {
	for _, name := range []string{".", ".."} {
		d, s := fixture(t)
		index := 0
		if name == ".." {
			index = 1
		}
		p := int(s.DataStart+40)*4096 + index*32
		diskfs.EncodeDirent(d.data[p:p+32], 2, name)
		v := mount(t, d, s)
		if _, e := v.Lookup("/sub/" + name); e != Corrupt {
			t.Fatal(name, e)
		}
	}
	d, s := fixture(t)
	v := mount(t, d, s)
	if _, e := v.Lookup("/" + strings.Repeat("a", MaxPath)); e != InvalidArgument {
		t.Fatal("long path", e)
	}
	if _, e := v.Stat(0); e != NotFound {
		t.Fatal(e)
	}
	if _, e := v.Stat(s.Inodes); e != NotFound {
		t.Fatal(e)
	}
	var fresh Volume
	if _, e := fresh.Lookup("/"); e != NotMounted {
		t.Fatal(e)
	}
	huge, e := diskfs.Layout(MaxBlocks+1, 128, 33)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	diskfs.EncodeSuper(d.data[4096:8192], huge)
	if e := new(Volume).Mount(d, uint64(huge.Blocks)*8); e != Unsupported {
		t.Fatal("huge volume", e)
	}
}

func TestMountRejectsBadMetadataAndCapacity(t *testing.T) {
	d, s := fixture(t)
	var v Volume
	if v.Mount(nil, uint64(s.Blocks)*8) != InvalidArgument {
		t.Fatal("nil device")
	}
	if v.Mount(d, uint64(s.Blocks)*8+1) != InvalidArgument {
		t.Fatal("unaligned capacity")
	}
	if v.Mount(d, uint64(s.Blocks)*8+8) != Corrupt {
		t.Fatal("capacity mismatch")
	}
	for _, change := range []func(*memoryDisk, diskfs.Super){
		func(d *memoryDisk, s diskfs.Super) { d.data[4096+100] ^= 1 },
		func(d *memoryDisk, s diskfs.Super) { d.data[int(s.BitmapStart)*4096] &= ^byte(1) },
		func(d *memoryDisk, s diskfs.Super) { d.data[int(s.InodeStart)*4096+128+5] ^= 1 },
		func(d *memoryDisk, s diskfs.Super) {
			diskfs.EncodeDirent(d.data[int(s.DataStart)*4096:int(s.DataStart)*4096+32], 2, ".")
		},
	} {
		d, s := fixture(t)
		change(d, s)
		if e := new(Volume).Mount(d, uint64(s.Blocks)*8); e != Corrupt {
			t.Fatal("bad mount metadata", e)
		}
	}
}

func TestRejectUnallocatedAliasedAndMalformedIndirect(t *testing.T) {
	for _, change := range []func(*memoryDisk, diskfs.Super){
		func(d *memoryDisk, s diskfs.Super) {
			p := s.DataStart + 32
			d.data[int(s.BitmapStart)*4096+int(p/8)] &= ^(1 << (p % 8))
		},
		func(d *memoryDisk, s diskfs.Super) { store32(d.data[int(s.DataStart+30)*4096:], s.DataStart+1) },
		func(d *memoryDisk, s diskfs.Super) { store32(d.data[int(s.DataStart+30)*4096:], s.InodeStart) },
		func(d *memoryDisk, s diskfs.Super) { store32(d.data[int(s.DataStart+30)*4096:], s.DataStart+30) },
		func(d *memoryDisk, s diskfs.Super) { d.data[int(s.DataStart+30)*4096+7] = 1 },
	} {
		d, s := fixture(t)
		change(d, s)
		v := mount(t, d, s)
		var b [1]byte
		if _, e := v.ReadAt(2, 12*4096, b[:]); e != Corrupt {
			t.Fatal("bad indirect data", e)
		}
		if v.cache.Stats().Leases != 0 {
			t.Fatal("lease leak")
		}
	}
}

func TestDanglingDirentAndDeviceFailure(t *testing.T) {
	d, s := fixture(t)
	diskfs.EncodeDirent(d.data[int(s.DataStart)*4096+64:int(s.DataStart)*4096+96], 5, "dangling")
	v := mount(t, d, s)
	if _, e := v.Lookup("/dangling"); e != Corrupt {
		t.Fatal("dangling entry", e)
	}
	d, s = fixture(t)
	v = mount(t, d, s)
	d.fail = true
	var b [1]byte
	if _, e := v.ReadAt(2, 0, b[:]); e != StorageError {
		t.Fatal("read error", e)
	}
	if v.cache.Stats().Leases != 0 {
		t.Fatal("failed read leaked lease")
	}
}

func TestReadPathNoAllocations(t *testing.T) {
	d, s := fixture(t)
	v := mount(t, d, s)
	var b [64]byte
	if allocations := testing.AllocsPerRun(100, func() { v.Lookup("/sub/../large"); v.ReadAt(2, 12*4096, b[:]); v.Entry(1, 2); v.Stat(4) }); allocations != 0 {
		t.Fatal(allocations)
	}
}
