package pipe

import "testing"

func TestFIFOAndPeerClose(t *testing.T) {
	var tab Table
	r, w, e := tab.Create()
	if e != OK {
		t.Fatal(e)
	}
	var src, dst [Capacity]byte
	for i := range src {
		src[i] = byte(i)
	}
	if _, e := tab.Peek(r, dst[:]); e != WouldBlock {
		t.Fatal(e)
	}
	for round := 0; round < 20; round++ {
		if n, e := tab.Write(w, src[:]); n != Capacity || e != OK {
			t.Fatal(n, e)
		}
		if n, e := tab.Write(w, src[:1]); n != 0 || e != WouldBlock {
			t.Fatal(n, e)
		}
		if n, e := tab.Peek(r, dst[:100]); n != 100 || e != OK {
			t.Fatal(n, e)
		}
		for i := 0; i < 100; i++ {
			if dst[i] != src[i] {
				t.Fatal(i)
			}
		}
		before := tab
		if n, e := tab.Peek(r, dst[:100]); n != 100 || e != OK || tab != before {
			t.Fatal("peek consumed", n, e)
		}
		tab.Consume(r, 100)
		if n, e := tab.Write(w, src[:150]); n != 100 || e != OK {
			t.Fatal(n, e)
		}
		tab.Peek(r, dst[:])
		for i := 0; i < Capacity; i++ {
			want := byte(i + 100)
			if i >= 156 {
				want = byte(i - 156)
			}
			if dst[i] != want {
				t.Fatal(round, i, dst[i], want)
			}
		}
		tab.Consume(r, Capacity)
	}
	tab.Write(w, src[:3])
	tab.Close(w)
	if n, e := tab.Peek(r, dst[:]); n != 3 || e != OK {
		t.Fatal(n, e)
	}
	tab.Consume(r, 3)
	if n, e := tab.Peek(r, dst[:]); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	tab.Close(r)
	if tab.Stats() != (Stats{}) {
		t.Fatal(tab.Stats())
	}
	r, w, _ = tab.Create()
	tab.Close(r)
	if n, e := tab.Write(w, src[:]); n != 0 || e != Broken {
		t.Fatal(n, e)
	}
	if n, e := tab.Write(w, nil); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	tab.Close(w)
}
func TestUniqueReferencesAndFailures(t *testing.T) {
	var tab Table
	r, w, _ := tab.Create()
	other, e := tab.Retain(r)
	if e != OK {
		t.Fatal(e)
	}
	a, _ := tab.Inspect(r)
	b, _ := tab.Inspect(other)
	if a.Token != b.Token || a.Readers != 2 || a.Writers != 1 {
		t.Fatal(a, b)
	}
	dupWriter, e := tab.Retain(w)
	if e != OK {
		t.Fatal(e)
	}
	info, _ := tab.Inspect(dupWriter)
	if info.Writers != 2 {
		t.Fatal(info)
	}
	tab.Close(dupWriter)
	tab.Close(r)
	before := tab
	if e := tab.Close(r); e != Stale || tab != before {
		t.Fatal(e)
	}
	if _, e := tab.Retain(r); e != Stale {
		t.Fatal(e)
	}
	if _, e := tab.Inspect(r); e != Stale {
		t.Fatal(e)
	}
	if _, e := tab.Peek(w, nil); e != Permission {
		t.Fatal(e)
	}
	if e := tab.Consume(w, 0); e != Permission {
		t.Fatal(e)
	}
	if _, e := tab.Write(other, nil); e != Permission {
		t.Fatal(e)
	}
	for _, n := range []int{-1, 1} {
		before = tab
		if e := tab.Consume(other, n); e != InvalidCount || tab != before {
			t.Fatal(e)
		}
	}
	if n, e := tab.Peek(other, nil); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	tab.Close(other)
	tab.Close(w)
	fresh, freshW, _ := tab.Create()
	if fresh == r {
		t.Fatal("reused endpoint ID")
	}
	for _, end := range []End{r, {}, {MaxRefs, 1}} {
		if _, e := tab.Peek(end, nil); e != Stale {
			t.Fatal(e)
		}
		if e := tab.Consume(end, 0); e != Stale {
			t.Fatal(e)
		}
		if _, e := tab.Write(end, nil); e != Stale {
			t.Fatal(e)
		}
	}
	tab.Close(fresh)
	tab.Close(freshW)
}
func TestCapacityAndIDs(t *testing.T) {
	var tab Table
	var ends [MaxRefs]End
	r, w, _ := tab.Create()
	ends[0], ends[1] = r, w
	for i := 2; i < MaxRefs; i++ {
		var e Error
		ends[i], e = tab.Retain(r)
		if e != OK {
			t.Fatal(e)
		}
	}
	before := tab
	if _, e := tab.Retain(w); e != NoReferences || tab != before {
		t.Fatal(e)
	}
	if _, _, e := tab.Create(); e != NoReferences || tab != before {
		t.Fatal(e)
	}
	for _, end := range ends {
		tab.Close(end)
	}
	for i := 0; i < MaxPipes; i++ {
		_, _, e := tab.Create()
		if e != OK {
			t.Fatal(e)
		}
	}
	if _, _, e := tab.Create(); e != Full {
		t.Fatal(e)
	}
	var exhausted Table
	exhausted.lastID = ^uint64(0) - 1
	before = exhausted
	if _, _, e := exhausted.Create(); e != IDsExhausted || exhausted != before {
		t.Fatal(e)
	}
	exhausted.lastID = ^uint64(0) - 2
	r, w, e := exhausted.Create()
	if e != OK {
		t.Fatal(e)
	}
	if _, e = exhausted.Retain(r); e != IDsExhausted {
		t.Fatal(e)
	}
	exhausted.Close(r)
	exhausted.Close(w)
}
func TestZeroAllocation(t *testing.T) {
	var tab Table
	var data [8]byte
	if n := testing.AllocsPerRun(100, func() {
		r, w, e := tab.Create()
		if e != OK {
			panic(e)
		}
		dup, e := tab.Retain(r)
		if e != OK {
			panic(e)
		}
		tab.Write(w, data[:])
		tab.Peek(r, data[:])
		tab.Consume(r, 8)
		tab.Inspect(w)
		tab.Stats()
		tab.Close(r)
		tab.Close(dup)
		tab.Close(w)
	}); n != 0 {
		t.Fatal(n)
	}
}
