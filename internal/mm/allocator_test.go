package mm

import "testing"

func TestExhaustionAndReuse(t *testing.T) {
	var a Allocator
	if _, e := a.Alloc(); e != NotInitialized {
		t.Fatal(e)
	}
	if e := a.Init(0x80000000, 0x80000000+3*PageSize); e != OK {
		t.Fatal(e)
	}
	var pages [3]uint64
	for i := range pages {
		pa, e := a.Alloc()
		if e != OK || pa != 0x80000000+uint64(i)*PageSize {
			t.Fatal(pa, e)
		}
		pages[i] = pa
	}
	if _, e := a.Alloc(); e != OutOfMemory {
		t.Fatal(e)
	}
	if e := a.Free(pages[1]); e != OK {
		t.Fatal(e)
	}
	if pa, e := a.Alloc(); e != OK || pa != pages[1] {
		t.Fatal(pa, e)
	}
	if s := a.Stats(); s.Total != 3 || s.Used != 3 || s.Free != 0 {
		t.Fatal(s)
	}
	for _, pa := range pages {
		if e := a.Free(pa); e != OK {
			t.Fatal(e)
		}
	}
	if s := a.Stats(); s.Free != s.Total || s.Used != 0 {
		t.Fatal(s)
	}
}

func TestReferenceOwnership(t *testing.T) {
	var a Allocator
	a.Init(0, PageSize)
	pa, e := a.Alloc()
	if pa != 0 || e != OK {
		t.Fatal(pa, e)
	} // Address zero is valid: use status.
	if e = a.IncRef(pa); e != OK {
		t.Fatal(e)
	}
	if n, e := a.RefCount(pa); n != 2 || e != OK {
		t.Fatal(n, e)
	}
	if e = a.Free(pa); e != OK {
		t.Fatal(e)
	}
	if _, e = a.Alloc(); e != OutOfMemory {
		t.Fatal(e)
	}
	if e = a.Free(pa); e != OK {
		t.Fatal(e)
	}
	if e = a.Free(pa); e != NotAllocated {
		t.Fatal(e)
	}
	if e = a.IncRef(pa); e != NotAllocated {
		t.Fatal(e)
	}
	if n, e := a.RefCount(pa); n != 0 || e != OK {
		t.Fatal(n, e)
	}
}

func TestInvalidInputIsNonDestructive(t *testing.T) {
	var a Allocator
	a.Init(PageSize, 3*PageSize)
	pa, _ := a.Alloc()
	before := a.Stats()
	for _, tc := range []struct {
		start, end uint64
		err        Error
	}{
		{0, 0, InvalidRange}, {2 * PageSize, PageSize, InvalidRange},
		{1, PageSize, Unaligned}, {0, PageSize + 1, Unaligned},
		{0, (MaxPages + 1) * PageSize, TooManyPages},
	} {
		if e := a.Init(tc.start, tc.end); e != tc.err {
			t.Fatal(tc, e)
		}
		if after := a.Stats(); after != before {
			t.Fatal(before, after)
		}
	}
	for _, tc := range []struct {
		pa  uint64
		err Error
	}{
		{pa + 1, Unaligned}, {0, OutsideRange}, {3 * PageSize, OutsideRange},
		{2 * PageSize, NotAllocated},
	} {
		if e := a.Free(tc.pa); e != tc.err {
			t.Fatal(tc, e)
		}
		if e := a.IncRef(tc.pa); e != tc.err {
			t.Fatal(tc, e)
		}
	}
	if after := a.Stats(); after != before {
		t.Fatal(before, after)
	}
}

func TestFullCapacityAndRefOverflow(t *testing.T) {
	var a Allocator
	if e := a.Init(0, MaxPages*PageSize); e != OK {
		t.Fatal(e)
	}
	for i := 0; i < MaxPages; i++ {
		if _, e := a.Alloc(); e != OK {
			t.Fatal(i, e)
		}
	}
	if _, e := a.Alloc(); e != OutOfMemory {
		t.Fatal(e)
	}
	for i := 0; i < 65534; i++ {
		if e := a.IncRef(0); e != OK {
			t.Fatal(i, e)
		}
	}
	if e := a.IncRef(0); e != RefOverflow {
		t.Fatal(e)
	}
	if n, e := a.RefCount(0); n != 65535 || e != OK {
		t.Fatal(n, e)
	}
	for i := 0; i < 65535; i++ {
		if e := a.Free(0); e != OK {
			t.Fatal(i, e)
		}
	}
	if s := a.Stats(); s.Free != 1 {
		t.Fatal(s)
	}
}
