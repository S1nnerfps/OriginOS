package blockcache

import (
	"bytes"
	"originos/internal/diskfs"
	"testing"
)

type medium struct {
	bytes                          []byte
	reads, writes, flushes         int
	failRead, failWrite, failFlush bool
}

func (d *medium) ReadSector(s uint64, b []byte) bool {
	d.reads++
	if d.failRead || len(b) != 512 || s >= uint64(len(d.bytes)/512) {
		return false
	}
	copy(b, d.bytes[s*512:(s+1)*512])
	return true
}
func (d *medium) WriteSector(s uint64, b []byte) bool {
	d.writes++
	if d.failWrite || len(b) != 512 || s >= uint64(len(d.bytes)/512) {
		return false
	}
	copy(d.bytes[s*512:(s+1)*512], b)
	return true
}
func (d *medium) Flush() bool { d.flushes++; return !d.failFlush }
func setup(t *testing.T, journalBlocks uint32) (*Cache, *medium, diskfs.Super) {
	t.Helper()
	s, e := diskfs.Layout(256, 32, journalBlocks)
	if e != diskfs.OK {
		t.Fatal(e)
	}
	d := &medium{bytes: make([]byte, 256*4096)}
	for block := s.BitmapStart; block < s.Blocks; block++ {
		for n := 0; n < 4096; n++ {
			d.bytes[int(block)*4096+n] = byte(block)
		}
	}
	c := new(Cache)
	if c.Open(d, s) != OK {
		t.Fatal("cache open")
	}
	return c, d, s
}
func acquire(t *testing.T, c *Cache, block uint32) Lease {
	t.Helper()
	h, e := c.Acquire(block)
	if e != OK {
		t.Fatal(block, e)
	}
	return h
}

func TestHitAndUniqueLeaseLifetime(t *testing.T) {
	c, d, s := setup(t, 33)
	before := d.reads
	a := acquire(t, c, s.DataStart)
	b := acquire(t, c, s.DataStart)
	if a == b || d.reads != before+8 || c.Stats().Hits != 1 {
		t.Fatal("not a shared cached block")
	}
	var data [4]byte
	if c.Read(a, 4092, data[:]) != OK || data[0] != byte(s.DataStart) {
		t.Fatal("read")
	}
	if c.Release(a) != OK || c.Release(a) != StaleLease || c.Read(a, 0, data[:]) != StaleLease {
		t.Fatal("released lease accepted")
	}
	if c.Read(b, 0, data[:]) != OK || c.Release(b) != OK {
		t.Fatal("duplicate release stole another lease")
	}
	next := acquire(t, c, s.DataStart)
	if next.ID == a.ID || c.Release(a) != StaleLease {
		t.Fatal("ABA lease")
	}
	c.Release(next)
}

func TestPinnedLRUEvictionAndRanks(t *testing.T) {
	c, _, s := setup(t, 33)
	pinned := acquire(t, c, s.DataStart)
	for i := 1; i < Capacity; i++ {
		h := acquire(t, c, s.DataStart+uint32(i))
		c.Release(h)
	}
	// Repeatedly replace clean lines while the oldest line remains referenced.
	// Rank compaction must avoid bounded-age overflow and preserve the pinned page.
	for i := 0; i < 1000; i++ {
		h := acquire(t, c, s.DataStart+uint32(Capacity+i%80))
		c.Release(h)
		for _, l := range c.lines {
			if l.valid && l.age >= Capacity {
				t.Fatal("LRU age overflow", l.age)
			}
		}
	}
	c.Release(pinned)
	old := c.Stats().Loads
	h := acquire(t, c, s.DataStart+200)
	c.Release(h)
	h = acquire(t, c, s.DataStart)
	c.Release(h)
	if c.Stats().Loads != old+2 {
		t.Fatal("oldest released page not evicted")
	}
}

func TestAllReferencedAndLeaseCapacity(t *testing.T) {
	c, _, s := setup(t, 33)
	var held [Capacity]Lease
	for i := range held {
		held[i] = acquire(t, c, s.DataStart+uint32(i))
	}
	if _, e := c.Acquire(s.DataStart + 100); e != NoBuffers {
		t.Fatal(e)
	}
	for _, h := range held {
		c.Release(h)
	}
	var leases [MaxLeases]Lease
	for i := range leases {
		leases[i] = acquire(t, c, s.DataStart)
	}
	if _, e := c.Acquire(s.DataStart); e != NoLeases {
		t.Fatal(e)
	}
	for _, h := range leases {
		c.Release(h)
	}
	if c.Stats().Leases != 0 {
		t.Fatal("lease leak")
	}
	c.nextID = ^uint64(0)
	if _, e := c.Acquire(s.DataStart); e != IDsExhausted {
		t.Fatal(e)
	}
}

func TestTransactionReadOwnWritesCommitAndAbort(t *testing.T) {
	c, d, s := setup(t, 33)
	h := acquire(t, c, s.DataStart)
	patch := []byte{1, 2, 3}
	var read [3]byte
	if c.Write(h, 7, patch) != NoTransaction || c.Begin() != OK || c.Begin() != Busy {
		t.Fatal("transaction states")
	}
	if c.Write(h, 7, patch) != OK || c.Read(h, 7, read[:]) != OK || !bytes.Equal(read[:], patch) {
		t.Fatal("read own write")
	}
	if d.bytes[int(s.DataStart)*4096+7] != byte(s.DataStart) {
		t.Fatal("uncommitted home write")
	}
	if c.Commit() != Busy || c.Abort() != Busy {
		t.Fatal("live lease ignored")
	}
	c.Release(h)
	if c.Commit() != OK || d.bytes[int(s.DataStart)*4096+7] != 1 || c.Stats().Dirty != 0 {
		t.Fatal("commit")
	}
	loads := c.Stats().Loads
	h = acquire(t, c, s.DataStart)
	if c.Stats().Loads != loads {
		t.Fatal("committed cache dropped")
	}
	c.Begin()
	c.Write(h, 7, []byte{99})
	c.Release(h)
	before := d.writes
	if c.Abort() != OK || d.writes != before {
		t.Fatal("abort wrote storage")
	}
	h = acquire(t, c, s.DataStart)
	if c.Read(h, 7, read[:]) != OK || read[0] != 1 {
		t.Fatal("aborted data leaked")
	}
	c.Release(h)
	if c.Commit() != NoTransaction || c.Abort() != NoTransaction {
		t.Fatal("idle transition")
	}
}

func TestDirtyCapacityAndNoEviction(t *testing.T) {
	c, d, s := setup(t, 3)
	c.Begin()
	for i := 0; i < 2; i++ {
		h := acquire(t, c, s.DataStart+uint32(i))
		if c.Write(h, 0, []byte{77}) != OK {
			t.Fatal("dirty")
		}
		c.Release(h)
	}
	h := acquire(t, c, s.DataStart+2)
	if c.Write(h, 0, []byte{99}) != Full {
		t.Fatal("journal capacity")
	}
	var b [1]byte
	c.Read(h, 0, b[:])
	if b[0] != byte(s.DataStart+2) {
		t.Fatal("failed write mutated cache")
	}
	c.Release(h)
	for i := 0; i < 100; i++ {
		h = acquire(t, c, s.DataStart+10+uint32(i))
		c.Release(h)
	}
	if c.Stats().Dirty != 2 {
		t.Fatal("dirty eviction")
	}
	if c.Commit() != OK || d.bytes[int(s.DataStart)*4096] != 77 {
		t.Fatal("dirty commit")
	}
	c, _, s = setup(t, 33)
	c.Begin()
	for i := 0; i < Capacity; i++ {
		h = acquire(t, c, s.DataStart+uint32(i))
		c.Write(h, 0, []byte{1})
		c.Release(h)
	}
	if _, e := c.Acquire(s.DataStart + 100); e != NoBuffers {
		t.Fatal("all dirty slots evicted", e)
	}
	if c.Abort() != OK || c.Stats().Valid != 0 {
		t.Fatal("abort invalidation")
	}
}

func TestFailuresAndUnsafeArguments(t *testing.T) {
	var unopened Cache
	if unopened.Begin() != NotReady {
		t.Fatal("zero cache")
	}
	c, d, s := setup(t, 33)
	if c.Open(d, s) != InvalidArgument {
		t.Fatal("live reopen")
	}
	for _, block := range []uint32{0, 1, 2, s.BitmapStart - 1, s.Blocks} {
		if _, e := c.Acquire(block); e != InvalidArgument {
			t.Fatal(block, e)
		}
	}
	h := acquire(t, c, s.DataStart)
	c.Begin()
	for _, offset := range []int{-1, 4096, 4097} {
		if c.Write(h, offset, []byte{1}) != InvalidArgument {
			t.Fatal(offset)
		}
		if c.Read(h, offset, []byte{0}) != InvalidArgument {
			t.Fatal(offset)
		}
	}
	if c.Write(h, 4096, nil) != OK {
		t.Fatal("empty boundary write")
	}
	c.Write(h, 0, []byte{1})
	c.Release(h)
	d.failWrite = true
	if c.Commit() != JournalError || c.Begin() != Poisoned {
		t.Fatal("commit failure usable")
	}
	c, d, s = setup(t, 33)
	d.failRead = true
	if _, e := c.Acquire(s.DataStart); e != IOError {
		t.Fatal(e)
	}
	if _, e := c.Acquire(s.DataStart); e != Poisoned {
		t.Fatal(e)
	}
	d = &medium{bytes: make([]byte, 256*4096), failRead: true}
	var broken Cache
	if broken.Open(d, s) != JournalError || broken.Begin() != Poisoned {
		t.Fatal("failed recovery usable")
	}
}

func TestCacheOperationsAllocateNothing(t *testing.T) {
	c, _, s := setup(t, 33)
	var b [1]byte
	if allocations := testing.AllocsPerRun(100, func() {
		h, _ := c.Acquire(s.DataStart)
		c.Read(h, 0, b[:])
		c.Release(h)
		c.Begin()
		h, _ = c.Acquire(s.DataStart)
		c.Write(h, 0, b[:])
		c.Release(h)
		c.Commit()
		c.Begin()
		h, _ = c.Acquire(s.DataStart)
		c.Write(h, 0, b[:])
		c.Release(h)
		c.Abort()
	}); allocations != 0 {
		t.Fatal(allocations)
	}
}
