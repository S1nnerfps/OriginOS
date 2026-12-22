package file

import "testing"

func mustOpen(t *testing.T, table *Table, inode uint32) End {
	t.Helper()
	e, status := table.Open(inode, true, true, false)
	if status != OK {
		t.Fatal(status)
	}
	return e
}
func TestSharedAndIndependentOffsets(t *testing.T) {
	var table Table
	a := mustOpen(t, &table, 7)
	b, status := table.Retain(a)
	if status != OK || b == a {
		t.Fatal("distinct retained lease", status)
	}
	c := mustOpen(t, &table, 7)
	if table.SetOffset(a, 91) != OK {
		t.Fatal("offset")
	}
	bi, status := table.Inspect(b)
	if status != OK || bi.Offset != 91 || bi.Inode != 7 || !bi.Readable || !bi.Writable || bi.Directory {
		t.Fatal(bi, status)
	}
	ci, status := table.Inspect(c)
	if status != OK || ci.Offset != 0 {
		t.Fatal("independent open", ci, status)
	}
	if table.Stats() != (Stats{2, 3}) {
		t.Fatal(table.Stats())
	}
	for _, e := range []End{a, b} {
		inode, last, status := table.Close(e)
		if status != OK || inode != 7 || last {
			t.Fatal(inode, last, status)
		}
	}
	if !table.HasInode(7) {
		t.Fatal("independent open protects inode")
	}
	inode, last, status := table.Close(c)
	if status != OK || inode != 7 || !last || table.HasInode(7) || table.Stats() != (Stats{}) {
		t.Fatal(inode, last, status, table.Stats())
	}
}
func TestStaleAndSlotReuse(t *testing.T) {
	var table Table
	for _, e := range []End{{}, {MaxRefs, 1}, {0, 19}} {
		if _, status := table.Inspect(e); status != Stale {
			t.Fatal(status)
		}
	}
	a := mustOpen(t, &table, 2)
	b, status := table.Retain(a)
	if status != OK {
		t.Fatal(status)
	}
	if _, _, status = table.Close(a); status != OK {
		t.Fatal(status)
	}
	c := mustOpen(t, &table, 3)
	if c.Slot != a.Slot || c.ID == a.ID {
		t.Fatal("lease identity not renewed")
	}
	if _, _, status = table.Close(a); status != Stale {
		t.Fatal("double close accepted")
	}
	if table.SetOffset(a, 100) != Stale {
		t.Fatal("stale offset accepted")
	}
	if _, status = table.Retain(a); status != Stale {
		t.Fatal("stale retain accepted")
	}
	bi, status := table.Inspect(b)
	if status != OK || bi.Inode != 2 || bi.Offset != 0 {
		t.Fatal("retained lease affected", bi, status)
	}
	ci, status := table.Inspect(c)
	if status != OK || ci.Inode != 3 {
		t.Fatal(ci, status)
	}
}
func TestExhaustionIsAtomic(t *testing.T) {
	var table Table
	var ends [MaxObjects]End
	for i := range ends {
		ends[i] = mustOpen(t, &table, uint32(i+1))
	}
	before := table.Stats()
	if _, status := table.Open(90, true, false, false); status != Full || table.Stats() != before {
		t.Fatal("object exhaustion", status, table.Stats())
	}
	for table.Stats().References < MaxRefs {
		if _, status := table.Retain(ends[0]); status != OK {
			t.Fatal(status)
		}
	}
	before = table.Stats()
	if _, status := table.Retain(ends[0]); status != NoReferences || table.Stats() != before {
		t.Fatal(status)
	}
	// Free an object without freeing a lease overall, then Open reaches its
	// independent reference limit and must not consume the free object.
	if _, _, status := table.Close(ends[1]); status != OK {
		t.Fatal(status)
	}
	if _, status := table.Retain(ends[0]); status != OK {
		t.Fatal(status)
	}
	before = table.Stats()
	if _, status := table.Open(99, true, false, false); status != NoReferences || table.Stats() != before {
		t.Fatal(status, table.Stats())
	}
}
func TestValidationAndIDExhaustion(t *testing.T) {
	var table Table
	if table.HasInode(0) {
		t.Fatal("reserved inode must never be live")
	}
	for _, mode := range []Info{{}, {Inode: 1}, {Inode: 1, Writable: true, Directory: true}, {Inode: 1, Readable: true, Writable: true, Directory: true}} {
		if _, s := table.Open(mode.Inode, mode.Readable, mode.Writable, mode.Directory); s != Invalid {
			t.Fatal(mode, s)
		}
	}
	a, s := table.Open(1, true, false, true)
	if s != OK {
		t.Fatal(s)
	}
	info, s := table.Inspect(a)
	if s != OK || !info.Directory || info.Writable {
		t.Fatal(info, s)
	}
	table.lastID = ^uint64(0)
	before := table.Stats()
	if _, s = table.Open(2, true, false, false); s != IDsExhausted {
		t.Fatal(s)
	}
	if _, s = table.Retain(a); s != IDsExhausted || table.Stats() != before {
		t.Fatal(s)
	}
	if _, last, s := table.Close(a); s != OK || !last {
		t.Fatal(last, s)
	}
}
func TestZeroAllocations(t *testing.T) {
	var table Table
	if count := testing.AllocsPerRun(100, func() {
		a, s := table.Open(42, true, true, false)
		if s != OK {
			panic("open")
		}
		b, s := table.Retain(a)
		if s != OK {
			panic("retain")
		}
		if table.SetOffset(a, 64) != OK {
			panic("offset")
		}
		if _, s = table.Inspect(b); s != OK {
			panic("inspect")
		}
		if _, last, s := table.Close(a); s != OK || last {
			panic("close first")
		}
		if _, last, s := table.Close(b); s != OK || !last {
			panic("close last")
		}
	}); count != 0 {
		t.Fatal(count)
	}
}
