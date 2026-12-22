package fs

import (
	"bytes"
	"originos/internal/diskfs"
	"testing"
)

type writableDisk struct {
	memoryDisk
	stable       []byte
	flushes, cut int
}

func (d *writableDisk) WriteSector(s uint64, b []byte) bool {
	d.writes++
	if d.fail || len(b) != 512 || s >= uint64(len(d.data)/512) {
		return false
	}
	copy(d.data[s*512:(s+1)*512], b)
	return true
}
func (d *writableDisk) Flush() bool {
	if d.fail {
		return false
	}
	copy(d.stable, d.data)
	d.flushes++
	if d.cut != 0 && d.flushes == d.cut {
		d.fail = true
		return false
	}
	return true
}
func (d *writableDisk) reboot() { copy(d.data, d.stable); d.fail = false; d.cut = 0; d.flushes = 0 }
func emptyWritable(t *testing.T) (*writableDisk, diskfs.Super, *Volume) {
	return emptyWritableInodes(t, 128)
}
func emptyWritableInodes(t *testing.T, inodes uint32) (*writableDisk, diskfs.Super, *Volume) {
	t.Helper()
	s, e := diskfs.Layout(256, inodes, 33)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	d := &writableDisk{memoryDisk: memoryDisk{data: make([]byte, int(s.Blocks)*4096)}}
	diskfs.EncodeSuper(d.data[4096:8192], s)
	for i := uint32(0); i < s.BitmapBlocks; i++ {
		diskfs.InitialBitmap(d.data[int(s.BitmapStart+i)*4096:int(s.BitmapStart+i+1)*4096], s, i)
	}
	root := diskfs.Inode{Type: diskfs.TypeDirectory, Links: 2, Size: 64}
	root.Addresses[0] = s.DataStart
	diskfs.EncodeInode(d.data[int(s.InodeStart)*4096+128:int(s.InodeStart)*4096+256], root)
	diskfs.EncodeDirent(d.data[int(s.DataStart)*4096:int(s.DataStart)*4096+32], 1, ".")
	diskfs.EncodeDirent(d.data[int(s.DataStart)*4096+32:int(s.DataStart)*4096+64], 1, "..")
	d.stable = append([]byte(nil), d.data...)
	v := new(Volume)
	if v.MountReadWrite(d, uint64(s.Blocks)*8) != OK {
		t.Fatal("writable mount")
	}
	return d, s, v
}
func usedBlocks(d *writableDisk, s diskfs.Super) int {
	n := 0
	for b := uint32(0); b < s.Blocks; b++ {
		if d.data[int(s.BitmapStart)*4096+int(b/8)]&(1<<(b%8)) != 0 {
			n++
		}
	}
	return n
}

func TestNamespaceWriteReadRemountAndUnlink(t *testing.T) {
	d, s, v := emptyWritable(t)
	before := usedBlocks(d, s)
	dir, e := v.Mkdir("/notes")
	if e != OK {
		t.Fatal(e)
	}
	if _, e := v.Mkdir("/notes"); e != Exists {
		t.Fatal(e)
	}
	id, e := v.Create("/notes/file")
	if e != OK {
		t.Fatal(e)
	}
	var b [4096]byte
	for block := 0; block < 14; block++ {
		for i := range b {
			b[i] = byte((block*4096+i)*7 + 11)
		}
		if n, e := v.WriteAt(id, uint64(block*4096), b[:]); e != OK || n != 4096 {
			t.Fatal("append", block, n, e)
		}
	}
	patch := []byte("boundary")
	if n, e := v.WriteAt(id, 4093, patch); e != OK || n != len(patch) {
		t.Fatal("cross block overwrite", n, e)
	}
	d.reboot()
	v = new(Volume)
	if v.MountReadWrite(d, uint64(s.Blocks)*8) != OK {
		t.Fatal("remount")
	}
	if got, e := v.Lookup("/notes/file"); e != OK || got != id {
		t.Fatal(got, e)
	}
	if n, e := v.ReadAt(id, 4093, b[:len(patch)]); e != OK || n != len(patch) || !bytes.Equal(b[:n], patch) {
		t.Fatal("persisted patch", n, e)
	}
	if e := v.Unlink("/notes"); e != NotEmpty {
		t.Fatal(e)
	}
	if e := v.Unlink("/notes/file"); e != OK {
		t.Fatal(e)
	}
	if _, e := v.Lookup("/notes/file"); e != NotFound {
		t.Fatal(e)
	}
	if e := v.Unlink("/notes"); e != OK {
		t.Fatal(e)
	}
	if _, e := v.Stat(dir); e != NotFound {
		t.Fatal("directory inode not freed", e)
	}
	if usedBlocks(d, s) != before {
		t.Fatal("block leak", usedBlocks(d, s), before)
	}
	root, _ := v.Stat(1)
	if root.Links != 2 {
		t.Fatal("root links", root.Links)
	}
}

func TestFailureRollbackAndReadOnlyPolicy(t *testing.T) {
	d, s, v := emptyWritable(t)
	readonly := new(Volume)
	if readonly.Mount(d, uint64(s.Blocks)*8) != OK {
		t.Fatal("read-only mount")
	}
	if _, e := readonly.Create("/no"); e != ReadOnly {
		t.Fatal(e)
	}
	before := append([]byte(nil), d.data...)
	for _, name := range []string{"/", "/.", "/..", "relative", "/bad/", "/a\x00b"} {
		if _, e := v.Create(name); e != InvalidArgument {
			t.Fatal(name, e)
		}
	}
	if !bytes.Equal(before, d.data) {
		t.Fatal("invalid request wrote disk")
	}
	id, e := v.Create("/f")
	if e != OK {
		t.Fatal(e)
	}
	if _, e := v.WriteAt(id, 1, []byte{1}); e != InvalidArgument {
		t.Fatal("hole", e)
	}
	var huge [4097]byte
	if _, e := v.WriteAt(id, 0, huge[:]); e != InvalidArgument {
		t.Fatal("unbounded transaction", e)
	}
	if _, e := v.Create("/f/x"); e != NotDirectory {
		t.Fatal(e)
	}
	// Exhaust all free block bits. Mkdir must roll back metadata and namespace.
	for b := s.DataStart + 1; b < s.Blocks; b++ {
		d.data[int(s.BitmapStart)*4096+int(b/8)] |= 1 << (b % 8)
	}
	copy(d.stable, d.data)
	v = new(Volume)
	if v.MountReadWrite(d, uint64(s.Blocks)*8) != OK {
		t.Fatal("full disk mount")
	}
	before = append([]byte(nil), d.data...)
	if _, e := v.Mkdir("/full"); e != NoSpace {
		t.Fatal("ENOSPC", e)
	}
	if !bytes.Equal(before, d.data) {
		t.Fatal("ENOSPC mutated disk")
	}
	if _, e := v.Lookup("/full"); e != NotFound {
		t.Fatal(e)
	}
}

func TestMkdirCrashRecoveryAtDurabilityBoundaries(t *testing.T) {
	for cut := 1; cut <= 4; cut++ {
		d, s, v := emptyWritable(t)
		d.flushes = 0
		d.cut = cut
		if _, e := v.Mkdir("/atomic"); e != StorageError {
			t.Fatal("expected ambiguous I/O failure", cut, e)
		}
		d.reboot()
		v = new(Volume)
		if e := v.MountReadWrite(d, uint64(s.Blocks)*8); e != OK {
			t.Fatal("recovery mount", cut, e)
		}
		id, e := v.Lookup("/atomic")
		if cut == 1 {
			if e != NotFound {
				t.Fatal("pre-commit visible", id, e)
			}
		} else {
			if e != OK {
				t.Fatal("committed directory missing", cut, e)
			}
			parent, e := v.Lookup("/atomic/..")
			if e != OK || parent != 1 {
				t.Fatal("recovered parent", cut, e)
			}
			root, _ := v.Stat(1)
			if root.Links != 3 {
				t.Fatal("recovered link count", cut, root.Links)
			}
		}
	}
}

func TestDirectoryGrowthSlotReuseAndZeroedReallocation(t *testing.T) {
	_, _, v := emptyWritableInodes(t, 256)
	// Create enough entries to grow the root into a second directory block.
	var name [5]byte
	copy(name[:], "/f000")
	for i := 0; i < 127; i++ {
		name[2] = byte('0' + i/100)
		name[3] = byte('0' + i/10%10)
		name[4] = byte('0' + i%10)
		if _, e := v.Create(string(name[:])); e != OK {
			t.Fatal(i, e)
		}
	}
	root, _ := v.Stat(1)
	if root.Size <= 4096 {
		t.Fatal("directory did not cross block boundary")
	}
	if e := v.Unlink("/f000"); e != OK {
		t.Fatal(e)
	}
	id, e := v.Create("/reuse")
	if e != OK {
		t.Fatal(e)
	}
	var b [4096]byte
	for i := range b {
		b[i] = 0xa5
	}
	if _, e := v.WriteAt(id, 0, b[:]); e != OK {
		t.Fatal(e)
	}
	if e := v.Unlink("/reuse"); e != OK {
		t.Fatal(e)
	}
	id, e = v.Create("/fresh")
	if e != OK {
		t.Fatal(e)
	}
	if _, e := v.WriteAt(id, 0, []byte{'x'}); e != OK {
		t.Fatal(e)
	}
	node, _ := v.Stat(id)
	var raw [64]byte
	if e := v.readBlock(node.Addresses[0], 1, raw[:]); e != OK {
		t.Fatal(e)
	}
	for _, value := range raw {
		if value != 0 {
			t.Fatal("reallocated block leaked old bytes")
		}
	}
}

func TestMutationsAllocateNothing(t *testing.T) {
	_, _, v := emptyWritable(t)
	var b [1]byte
	if allocations := testing.AllocsPerRun(20, func() {
		id, e := v.Create("/zero")
		if e == OK {
			v.WriteAt(id, 0, b[:])
			v.Unlink("/zero")
		}
	}); allocations != 0 {
		t.Fatal(allocations)
	}
}
