package vm

import (
	"encoding/binary"
	"originos/internal/mm"
	"testing"
)

const userFlags = mm.PTEValid | mm.PTERead | mm.PTEWrite | mm.PTEUser | mm.PTEAccessed | mm.PTEDirty

type physical struct {
	data                         [0x9000]byte
	failRead, failWrite, failPTE bool
}

func (p *physical) ReadPTE(pa uint64) (uint64, bool) {
	if p.failPTE || pa > uint64(len(p.data))-8 || pa%8 != 0 {
		return 0, false
	}
	return binary.LittleEndian.Uint64(p.data[pa:]), true
}
func (p *physical) Read(pa uint64, b []byte) bool {
	if p.failRead || pa > uint64(len(p.data)) || uint64(len(b)) > uint64(len(p.data))-pa {
		return false
	}
	copy(b, p.data[pa:])
	return true
}
func (p *physical) Write(pa uint64, b []byte) bool {
	if p.failWrite || pa > uint64(len(p.data)) || uint64(len(b)) > uint64(len(p.data))-pa {
		return false
	}
	copy(p.data[pa:], b)
	return true
}
func (p *physical) set(at, pa, flags uint64) {
	binary.LittleEndian.PutUint64(p.data[at:], pa>>12<<10|flags)
}
func fixture() (*physical, Space) {
	p := &physical{}
	p.set(0x1000, 0x2000, mm.PTEValid)
	p.set(0x2000, 0x3000, mm.PTEValid)
	p.set(0x3000+4*8, 0x5000, userFlags)
	p.set(0x3000+5*8, 0x7000, userFlags)
	return p, Space{0x1000, p}
}
func TestWalkAndSuperpages(t *testing.T) {
	p, s := fixture()
	m, e := s.Walk(0x4123, Read)
	if e != OK || m.Physical != 0x5123 || m.PageSize != 4096 {
		t.Fatal(m, e)
	}
	p.set(0x2000, 0x200000, userFlags)
	m, e = s.Walk(0x12345, Write)
	if e != OK || m.Physical != 0x212345 || m.PageSize != 1<<21 {
		t.Fatal(m, e)
	}
	p.set(0x1000, 0x80000000, userFlags)
	m, e = s.Walk(0x1234567, Read)
	if e != OK || m.Physical != 0x81234567 || m.PageSize != 1<<30 {
		t.Fatal(m, e)
	}
	// Sign-extended upper canonical addresses can be user mapped by policy.
	p.set(0x1000+511*8, 0x80000000, userFlags)
	m, e = s.Walk(0xffffffffffffffff, Read)
	if e != OK || m.Physical != 0xbfffffff {
		t.Fatal(m, e)
	}
}
func TestWalkRejects(t *testing.T) {
	cases := []struct {
		name          string
		at, pa, flags uint64
		want          Error
	}{
		{"invalid", 0x3020, 0, 0, Unmapped},
		{"write without read", 0x3020, 0x5000, mm.PTEValid | mm.PTEWrite, InvalidPTE},
		{"supervisor", 0x3020, 0x5000, userFlags &^ mm.PTEUser, Permission},
		{"execute only", 0x3020, 0x5000, mm.PTEValid | mm.PTEExec | mm.PTEUser | mm.PTEAccessed, Permission},
		{"accessed", 0x3020, 0x5000, userFlags &^ mm.PTEAccessed, AccessedDirty},
		{"reserved high", 0x3020, 0x5000, userFlags | 1<<63, InvalidPTE},
		{"bad nonleaf", 0x1000, 0x2000, mm.PTEValid | mm.PTEUser, InvalidPTE},
		{"nonleaf A", 0x1000, 0x2000, mm.PTEValid | mm.PTEAccessed, InvalidPTE},
		{"nonleaf D", 0x1000, 0x2000, mm.PTEValid | mm.PTEDirty, InvalidPTE},
		{"bottom nonleaf", 0x3020, 0x5000, mm.PTEValid, InvalidPTE},
		{"unaligned 2M", 0x2000, 0x1000, userFlags, InvalidPTE},
		{"unaligned 1G", 0x1000, 0x200000, userFlags, InvalidPTE},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, s := fixture()
			p.set(c.at, c.pa, c.flags)
			if _, e := s.Walk(0x4000, Read); e != c.want {
				t.Fatalf("%v want %v", e, c.want)
			}
		})
	}
	p, s := fixture()
	p.set(0x3020, 0x5000, userFlags&^mm.PTEWrite)
	if _, e := s.Walk(0x4000, Write); e != Permission {
		t.Fatal(e)
	}
	p.set(0x3020, 0x5000, userFlags&^mm.PTEDirty)
	if _, e := s.Walk(0x4000, Write); e != AccessedDirty {
		t.Fatal(e)
	}
	if _, e := s.Walk(0x4000, Read); e != OK {
		t.Fatal(e)
	}
	if _, e := s.Walk(1<<39, Read); e != NonCanonical {
		t.Fatal(e)
	}
	if _, e := s.Walk(0x4000, Access(5)); e != Permission {
		t.Fatal(e)
	}
	p.failPTE = true
	if _, e := s.Walk(0x4000, Read); e != PhysicalFault {
		t.Fatal(e)
	}
	for _, bad := range []Space{{0, nil}, {1, p}, {1 << 56, p}} {
		if _, e := bad.Walk(0, Read); e != InvalidRoot {
			t.Fatal(e)
		}
	}
}
func TestCrossPageCopy(t *testing.T) {
	p, s := fixture()
	src := [4]byte{1, 2, 3, 4}
	var dst [4]byte
	if n, e := s.CopyOut(0x4ffe, src[:]); e != OK || n != 4 {
		t.Fatal(n, e)
	}
	if p.data[0x5ffe] != 1 || p.data[0x5fff] != 2 || p.data[0x7000] != 3 || p.data[0x7001] != 4 {
		t.Fatal("physical split")
	}
	if n, e := s.CopyIn(dst[:], 0x4ffe); e != OK || n != 4 || dst != src {
		t.Fatal(n, e, dst)
	}
	if a := testing.AllocsPerRun(100, func() {
		s.Walk(0x4000, Read)
		s.CopyOut(0x4ffe, src[:])
		s.CopyIn(dst[:], 0x4ffe)
		s.CopyInstr(dst[:], 0x4ffe)
	}); a != 0 {
		t.Fatal(a)
	}
	// Rejecting page 2 must preserve its contents; count page 1 only.
	p.set(0x3028, 0x7000, userFlags&^mm.PTEWrite)
	if n, e := s.CopyOut(0x4ffe, []byte{5, 6, 7, 8}); n != 2 || e != Permission || p.data[0x7000] != 3 {
		t.Fatal(n, e)
	}
	p.set(0x3028, 0, 0)
	if n, e := s.CopyIn(dst[:], 0x4ffe); n != 2 || e != Unmapped {
		t.Fatal(n, e)
	}
	p.failRead = true
	if n, e := s.CopyIn(dst[:], 0x4000); n != 0 || e != PhysicalFault {
		t.Fatal(n, e)
	}
	p.failWrite = true
	if n, e := s.CopyOut(0x4000, src[:]); n != 0 || e != PhysicalFault {
		t.Fatal(n, e)
	}
}
func TestRanges(t *testing.T) {
	_, s := fixture()
	var b [4]byte
	for _, tc := range []struct {
		va   uint64
		want Error
	}{{^uint64(0) - 1, Overflow}, {(1 << 38) - 2, NonCanonical}, {1 << 39, NonCanonical}} {
		if n, e := s.CopyIn(b[:], tc.va); n != 0 || e != tc.want {
			t.Fatal(n, e, tc)
		}
		if n, e := s.CopyOut(tc.va, b[:]); n != 0 || e != tc.want {
			t.Fatal(n, e, tc)
		}
	}
	if n, e := s.CopyIn(nil, 0x4000); n != 0 || e != OK {
		t.Fatal(n, e)
	}
	if n, e := s.CopyIn(nil, 1<<39); n != 0 || e != NonCanonical {
		t.Fatal(n, e)
	}
}
func TestCopyInstr(t *testing.T) {
	p, s := fixture()
	var dst [8]byte
	copy(p.data[0x5ffe:], []byte("ab"))
	copy(p.data[0x7000:], []byte("cd\x00zzz"))
	if n, e := s.CopyInstr(dst[:], 0x4ffe); n != 5 || e != OK || string(dst[:n]) != "abcd\x00" {
		t.Fatal(n, e, dst)
	}
	p.set(0x3028, 0, 0)
	p.data[0x5fff] = 0
	if n, e := s.CopyInstr(dst[:], 0x4ffe); n != 2 || e != OK {
		t.Fatal(n, e)
	}
	p.data[0x5fff] = 'b'
	if n, e := s.CopyInstr(dst[:], 0x4ffe); n != 2 || e != Unmapped {
		t.Fatal(n, e)
	}
	if n, e := s.CopyInstr(dst[:2], 0x4ffe); n != 2 || e != Unterminated {
		t.Fatal(n, e)
	}
	if n, e := s.CopyInstr(nil, 0x4000); n != 0 || e != Unterminated {
		t.Fatal(n, e)
	}
	if _, e := s.CopyInstr(dst[:], 1<<39); e != NonCanonical {
		t.Fatal(e)
	}
	p.failRead = true
	if n, e := s.CopyInstr(dst[:], 0x4000); n != 0 || e != PhysicalFault {
		t.Fatal(n, e)
	}
	p.failRead = false
	// Crossing the canonical hole or wrapping at the top is only rejected if
	// another byte is needed; a NUL on the last valid byte succeeds.
	for _, tc := range []struct {
		va   uint64
		root uint64
		want Error
	}{{(1 << 38) - 1, 255, NonCanonical}, {^uint64(0), 511, Overflow}} {
		p.set(0x1000+tc.root*8, 0, userFlags)
		p.set(0x1000, 0, userFlags)
		// Physical adapter for a huge mapping only supplies its last byte.
		adapter := &lastByte{v: 'x'}
		sp := Space{0, adapter}
		if n, e := sp.CopyInstr(dst[:2], tc.va); n != 1 || e != tc.want {
			t.Fatal(n, e, tc)
		}
		adapter.v = 0
		if n, e := sp.CopyInstr(dst[:2], tc.va); n != 1 || e != OK {
			t.Fatal(n, e)
		}
	}
}

type lastByte struct{ v byte }

func (p *lastByte) ReadPTE(uint64) (uint64, bool) { return userFlags, true }
func (p *lastByte) Read(_ uint64, b []byte) bool {
	for i := range b {
		b[i] = p.v
	}
	return true
}
func (p *lastByte) Write(uint64, []byte) bool { return true }
