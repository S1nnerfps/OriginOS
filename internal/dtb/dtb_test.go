package dtb

import (
	"encoding/binary"
	"testing"
)

type builder struct{ s, names []byte }

func word(n uint32) []byte        { b := make([]byte, 4); binary.BigEndian.PutUint32(b, n); return b }
func wide(n uint64) []byte        { b := make([]byte, 8); binary.BigEndian.PutUint64(b, n); return b }
func (b *builder) token(n uint32) { b.s = append(b.s, word(n)...) }
func (b *builder) pad() {
	for len(b.s)%4 != 0 {
		b.s = append(b.s, 0)
	}
}
func (b *builder) begin(s string) { b.token(1); b.s = append(b.s, s...); b.s = append(b.s, 0); b.pad() }
func (b *builder) prop(s string, v []byte) {
	off := len(b.names)
	b.names = append(b.names, s...)
	b.names = append(b.names, 0)
	b.token(3)
	b.token(uint32(len(v)))
	b.token(uint32(off))
	b.s = append(b.s, v...)
	b.pad()
}
func (b *builder) blob() []byte {
	b.token(9)
	h := make([]byte, 72)
	for i, v := range []uint32{0xd00dfeed, uint32(72 + len(b.s) + len(b.names)), 72, uint32(72 + len(b.s)), 40, 17, 16, 0, uint32(len(b.names)), uint32(len(b.s))} {
		binary.BigEndian.PutUint32(h[i*4:], v)
	}
	copy(h[40:], wide(0x80001000))
	copy(h[48:], wide(0x1000))
	return append(append(h, b.s...), b.names...)
}
func TestChunkedScanStackBoundary(t *testing.T) {
	for _, depth := range []int{MaxDepth / 2, MaxDepth/2 + 1, MaxDepth} {
		b := builder{}
		b.begin("")
		for i := 1; i < depth; i++ {
			b.begin("nested")
			b.prop("status", []byte("okay\x00"))
		}
		for i := 0; i < depth; i++ {
			b.token(2)
		}
		tree, e := Parse(b.blob())
		if e != OK {
			t.Fatalf("depth %d: %v", depth, e)
		}
		var reservations [1]Range
		nr, ns, e := tree.Discover(nil, reservations[:])
		if e != OK || nr != 0 || ns != 1 || reservations[0].Start != 0x80001000 {
			t.Fatalf("depth %d discover: %d %d %v", depth, nr, ns, e)
		}
	}
}

func fixture(ac, sc uint32) []byte {
	b := builder{}
	b.begin("")
	b.prop("#address-cells", word(ac))
	b.prop("#size-cells", word(sc))
	reg := func(a, s uint64) []byte {
		v := wide(a)
		if ac == 1 {
			v = v[4:]
		}
		w := wide(s)
		if sc == 1 {
			w = w[4:]
		}
		return append(v, w...)
	}
	b.begin("memory@80000000")
	b.prop("reg", append(reg(0x80000000, 0x8000000), reg(0x10000000, 0x1000)...))
	b.token(2)
	b.begin("reserved-memory")
	b.prop("#address-cells", word(ac))
	b.prop("#size-cells", word(sc))
	b.prop("ranges", nil)
	b.begin("firmware@80000000")
	b.prop("reg", reg(0x80000000, 0x1000))
	b.token(2)
	b.begin("disabled@90000000")
	b.prop("status", []byte("disabled\x00"))
	b.prop("reg", []byte{1})
	b.token(2)
	b.token(2)
	b.token(2)
	return b.blob()
}
func TestDiscover(t *testing.T) {
	for _, width := range [][2]uint32{{1, 1}, {1, 2}, {2, 1}, {2, 2}} {
		blob := fixture(width[0], width[1])
		tree, e := Parse(blob)
		if e != OK {
			t.Fatalf("%v: %v", width, e)
		}
		var ram, res [2]Range
		r, n, e := tree.Discover(ram[:], res[:])
		if e != OK || r != 2 || n != 2 || ram[0] != (Range{0x80000000, 0x8000000}) || res[0] != (Range{0x80001000, 0x1000}) || res[1] != (Range{0x80000000, 0x1000}) {
			t.Fatalf("%v %v %v %v %v", r, n, e, ram, res)
		}
		r, n = tree.Counts()
		if r != 2 || n != 2 || tree.TotalSize() != uint32(len(blob)) {
			t.Fatal("metadata")
		}
		canary := [1]Range{{1, 2}}
		if _, _, e = tree.Discover(canary[:], res[:]); e != Capacity || canary[0] != (Range{1, 2}) {
			t.Fatal("capacity mutated output")
		}
		if alloc := testing.AllocsPerRun(100, func() {
			x, e := Parse(blob)
			if e != OK {
				panic(e)
			}
			_, _, e = x.Discover(ram[:], res[:])
			if e != OK {
				panic(e)
			}
		}); alloc != 0 {
			t.Fatalf("allocations: %v", alloc)
		}
	}
}
func TestTruncationsAndMutation(t *testing.T) {
	good := fixture(2, 2)
	for i := 0; i < len(good); i++ {
		if _, e := Parse(good[:i]); e == OK {
			t.Fatalf("accepted prefix %d", i)
		}
	}
	for i := range good {
		for _, v := range []byte{0, 0xff, 0x7f} {
			b := append([]byte(nil), good...)
			b[i] = v
			tree, e := Parse(b)
			if e == OK {
				r, n := tree.Counts()
				_, _, e = tree.Discover(make([]Range, r), make([]Range, n))
				if e != OK {
					t.Fatal(e)
				}
			}
		}
	}
}
func TestBadHeaders(t *testing.T) {
	for _, x := range []struct {
		off  int
		v    uint32
		want Error
	}{
		{0, 0, BadHeader}, {4, 0xffffffff, Truncated}, {8, 73, BadHeader}, {12, 72, BadHeader}, {16, 41, BadHeader}, {20, 16, Unsupported}, {24, 18, Unsupported}, {36, 0xffffffff, BadHeader},
	} {
		b := fixture(2, 2)
		binary.BigEndian.PutUint32(b[x.off:], x.v)
		if _, e := Parse(b); e != x.want {
			t.Fatalf("offset %d: %v want %v", x.off, e, x.want)
		}
	}
	b := fixture(2, 2)
	copy(b[56:72], wide(1))
	if _, e := Parse(b); e != BadHeader {
		t.Fatalf("unterminated reservations %v", e)
	}
	b = fixture(2, 2)
	copy(b[40:], wide(^uint64(0)))
	if _, e := Parse(b); e != Overflow {
		t.Fatal(e)
	}
}
func TestMalformedStructure(t *testing.T) {
	cases := []struct {
		name  string
		build func(*builder)
		want  Error
	}{
		{"token", func(b *builder) { b.token(42) }, BadStructure},
		{"missing end node", func(b *builder) { b.begin("") }, BadStructure},
		{"unbalanced", func(b *builder) { b.token(2) }, BadStructure},
		{"wrong root", func(b *builder) { b.begin("root"); b.token(2) }, BadStructure},
		{"bad string offset", func(b *builder) { b.begin(""); b.token(3); b.token(0); b.token(99); b.token(2) }, BadString},
		{"truncated prop", func(b *builder) { b.begin(""); b.token(3); b.token(0xffffffff); b.token(0) }, Truncated},
		{"late property", func(b *builder) { b.begin(""); b.begin("a"); b.token(2); b.prop("reg", nil); b.token(2) }, BadStructure},
		{"depth", func(b *builder) {
			b.begin("")
			for i := 0; i < MaxDepth; i++ {
				b.begin("a")
			}
		}, BadStructure},
		{"bad cells", func(b *builder) { b.begin(""); b.prop("#size-cells", nil); b.token(2) }, BadStructure},
		{"unsupported cells", func(b *builder) {
			b.begin("")
			b.prop("#address-cells", word(3))
			b.begin("memory")
			b.prop("reg", make([]byte, 16))
			b.token(2)
			b.token(2)
		}, Unsupported},
		{"missing reg", func(b *builder) { b.begin(""); b.begin("memory"); b.token(2); b.token(2) }, Unsupported},
		{"bad reg", func(b *builder) { b.begin(""); b.begin("memory"); b.prop("reg", []byte{1}); b.token(2); b.token(2) }, BadStructure},
		{"reg overflow", func(b *builder) {
			b.begin("")
			b.begin("memory")
			b.prop("reg", append(wide(^uint64(0)), word(2)...))
			b.token(2)
			b.token(2)
		}, Overflow},
		{"translated reservation", func(b *builder) {
			b.begin("")
			b.begin("reserved-memory")
			b.prop("ranges", word(0))
			b.token(2)
			b.token(2)
		}, Unsupported},
		{"dynamic reservation", func(b *builder) {
			b.begin("")
			b.begin("reserved-memory")
			b.prop("ranges", nil)
			b.begin("dynamic")
			b.prop("size", word(4096))
			b.token(2)
			b.token(2)
			b.token(2)
		}, Unsupported},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := builder{}
			c.build(&b)
			if _, e := Parse(b.blob()); e != c.want {
				t.Fatalf("%v want %v", e, c.want)
			}
		})
	}
	if _, _, e := (Tree{}).Discover(nil, nil); e != BadHeader {
		t.Fatal(e)
	}
}

func TestDefaultsAndDeviceType(t *testing.T) {
	b := builder{}
	b.begin("")
	b.token(4)
	b.begin("ram")
	b.prop("device_type", []byte("memory\x00"))
	b.prop("reg", append(wide(0x100000000), word(4096)...))
	b.token(2)
	b.token(2)
	tree, e := Parse(b.blob())
	if e != OK {
		t.Fatal(e)
	}
	var ram [1]Range
	var reserved [1]Range
	_, _, e = tree.Discover(ram[:], reserved[:])
	if e != OK || ram[0].Start != 0x100000000 {
		t.Fatal(ram, e)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(fixture(2, 2))
	f.Add(fixture(1, 1))
	f.Fuzz(func(t *testing.T, b []byte) {
		tree, e := Parse(b)
		if e != OK {
			return
		}
		r, n := tree.Counts()
		_, _, e = tree.Discover(make([]Range, r), make([]Range, n))
		if e != OK {
			t.Fatal(e)
		}
	})
}
