package elf

import (
	"encoding/binary"
	"testing"
)

var policy = Policy{0x1000, 1 << 38}

func w16(b []byte, o int, v uint16) { binary.LittleEndian.PutUint16(b[o:], v) }
func w32(b []byte, o int, v uint32) { binary.LittleEndian.PutUint32(b[o:], v) }
func w64(b []byte, o int, v uint64) { binary.LittleEndian.PutUint64(b[o:], v) }
func ph(b []byte, n int, kind, flags uint32, off, va, filesz, memsz, align uint64) {
	p := 64 + n*56
	w32(b, p, kind)
	w32(b, p+4, flags)
	w64(b, p+8, off)
	w64(b, p+16, va)
	w64(b, p+32, filesz)
	w64(b, p+40, memsz)
	w64(b, p+48, align)
}
func fixture() []byte {
	b := make([]byte, 0x3011)
	copy(b, []byte{0x7f, 'E', 'L', 'F', 2, 1, 1})
	w16(b, 16, 2)
	w16(b, 18, 243)
	w32(b, 20, 1)
	w64(b, 24, 0x4000)
	w64(b, 32, 64)
	w32(b, 48, 1)
	w16(b, 52, 64)
	w16(b, 54, 56)
	w16(b, 56, 3)
	ph(b, 0, 1, Read|Execute, 0x1000, 0x4000, 5000, 5000, 4096)
	ph(b, 1, 4, 0, 0, 0, 0, 0, 0)
	ph(b, 2, 1, Read|Write, 0x3000, 0x7000, 17, 8192+77, 4096)
	for n := 0; n < 5000; n++ {
		b[0x1000+n] = byte(n%251 + 1)
	}
	for n := 0; n < 17; n++ {
		b[0x3000+n] = byte(200 + n)
	}
	return b
}
func TestParseAndPageContents(t *testing.T) {
	b := fixture()
	image, e := Parse(b, policy)
	if e != OK || image.Entry() != 0x4000 || image.SegmentCount() != 2 || image.PageCount() != 5 {
		t.Fatal(image, e)
	}
	var page [4096]byte
	for index := 0; index < image.SegmentCount(); index++ {
		s, e := image.Segment(index)
		if e != OK {
			t.Fatal(e)
		}
		for va := s.PageStart(); va < s.PageEnd(); va += 4096 {
			for k := range page {
				page[k] = 0xaa
			}
			flags, e := image.Page(index, va, page[:])
			if e != OK || flags != s.Flags {
				t.Fatal(flags, e)
			}
			for k, got := range page {
				at := va + uint64(k)
				want := byte(0)
				if at >= s.Virtual && at-s.Virtual < s.FileSize {
					want = b[s.FileOffset+at-s.Virtual]
				}
				if got != want {
					t.Fatalf("%x got %x want %x", at, got, want)
				}
			}
		}
	}
	if n := testing.AllocsPerRun(100, func() {
		im, e := Parse(b, policy)
		if e != OK {
			panic(e)
		}
		im.Segment(1)
		_, e = im.Page(1, 0x8000, page[:])
		if e != OK {
			panic(e)
		}
	}); n != 0 {
		t.Fatal(n)
	}
}
func TestUnalignedAndPureBSS(t *testing.T) {
	b := fixture()
	ph(b, 0, 1, Read|Execute, 0x1002, 0x4002, 10, 40, 4096)
	w64(b, 24, 0x4002)
	ph(b, 2, 1, Read|Write, 0, 0x7000, 0, 4096, 0)
	im, e := Parse(b, policy)
	if e != OK {
		t.Fatal(e)
	}
	var page [4096]byte
	im.Page(0, 0x4000, page[:])
	for n := range page {
		want := byte(0)
		if n >= 2 && n < 12 {
			want = b[0x1000+n]
		}
		if page[n] != want {
			t.Fatal(n, page[n], want)
		}
	}
	for n := range page {
		page[n] = 0xff
	}
	im.Page(1, 0x7000, page[:])
	if page != ([4096]byte{}) {
		t.Fatal("BSS not zero")
	}
}

func TestMalformedHeaders(t *testing.T) {
	cases := []struct {
		name   string
		change func([]byte)
		want   Error
	}{
		{"magic", func(b []byte) { b[0] = 0 }, BadHeader},
		{"32bit", func(b []byte) { b[4] = 1 }, Unsupported},
		{"big endian", func(b []byte) { b[5] = 2 }, Unsupported},
		{"ident version", func(b []byte) { b[6] = 2 }, Unsupported},
		{"OS ABI", func(b []byte) { b[7] = 3 }, Unsupported},
		{"ABI version", func(b []byte) { b[8] = 1 }, Unsupported},
		{"shared", func(b []byte) { w16(b, 16, 3) }, Unsupported},
		{"wrong machine", func(b []byte) { w16(b, 18, 62) }, Unsupported},
		{"version", func(b []byte) { w32(b, 20, 2) }, Unsupported},
		{"float ABI", func(b []byte) { w32(b, 48, 4) }, Unsupported},
		{"unknown flags", func(b []byte) { w32(b, 48, 1<<31) }, Unsupported},
		{"ehsize", func(b []byte) { w16(b, 52, 63) }, BadHeader},
		{"phsize", func(b []byte) { w16(b, 54, 55) }, BadHeader},
		{"no headers", func(b []byte) { w16(b, 56, 0) }, Unsupported},
		{"too many", func(b []byte) { w16(b, 56, 65) }, Unsupported},
		{"extended numbering", func(b []byte) { w16(b, 56, 0xffff) }, Unsupported},
		{"ph offset", func(b []byte) { w64(b, 32, 63) }, BadHeader},
		{"ph overflow", func(b []byte) { w64(b, 32, ^uint64(0)) }, Truncated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := fixture()
			c.change(b)
			if im, e := Parse(b, policy); e != c.want || im.blob != nil || im.count != 0 {
				t.Fatalf("%v want %v", e, c.want)
			}
		})
	}
}

func TestInvalidSegments(t *testing.T) {
	cases := []struct {
		name   string
		change func([]byte)
		want   Error
	}{
		{"dynamic", func(b []byte) { w32(b, 120, 2) }, Unsupported},
		{"interp", func(b []byte) { w32(b, 120, 3) }, Unsupported},
		{"TLS", func(b []byte) { w32(b, 120, 7) }, Unsupported},
		{"stack executable", func(b []byte) { w32(b, 120, 0x6474e551); w32(b, 124, Execute) }, Permission},
		{"file overflow", func(b []byte) { w64(b, 72, ^uint64(0)) }, Truncated},
		{"file too long", func(b []byte) { w64(b, 96, uint64(len(b))) }, Truncated},
		{"empty", func(b []byte) { w64(b, 104, 0) }, BadSegment},
		{"filesz above memsz", func(b []byte) { w64(b, 104, 4096) }, BadSegment},
		{"below policy", func(b []byte) { w64(b, 80, 0) }, BadSegment},
		{"above policy", func(b []byte) { w64(b, 80, 1<<38) }, BadSegment},
		{"address wrap", func(b []byte) { w64(b, 80, ^uint64(0)-4095) }, BadSegment},
		{"memsz overflow", func(b []byte) { w64(b, 104, ^uint64(0)) }, BadSegment},
		{"non power alignment", func(b []byte) { w64(b, 112, 3) }, BadSegment},
		{"align mismatch", func(b []byte) { w64(b, 112, 8192) }, BadSegment},
		{"page mismatch", func(b []byte) { w64(b, 80, 0x4002); w64(b, 112, 1) }, BadSegment},
		{"W+X", func(b []byte) { w32(b, 68, Read|Write|Execute) }, Permission},
		{"execute only", func(b []byte) { w32(b, 68, Execute) }, Permission},
		{"unknown permission", func(b []byte) { w32(b, 68, Read|Execute|8) }, Permission},
		{"overlap", func(b []byte) { w64(b, 192, 0x5000) }, Overlap},
		{"unsorted", func(b []byte) { w64(b, 192, 0x2000) }, Overlap},
		{"entry in data", func(b []byte) { w64(b, 24, 0x7000) }, BadEntry},
		{"entry in BSS", func(b []byte) { w64(b, 104, 8192); w64(b, 24, 0x6000-4) }, BadEntry},
		{"entry odd", func(b []byte) { w64(b, 24, 0x4001) }, BadEntry},
		{"entry non RVC", func(b []byte) { w32(b, 48, 0); w64(b, 24, 0x4002) }, BadEntry},
		{"no loads", func(b []byte) { w32(b, 64, 0); w32(b, 176, 0) }, BadEntry},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := fixture()
			c.change(b)
			if _, e := Parse(b, policy); e != c.want {
				t.Fatalf("%v want %v", e, c.want)
			}
		})
	}
}

func TestPolicyAndOutputValidation(t *testing.T) {
	for _, p := range []Policy{{}, {0x2000, 0x1000}, {1, 4096}, {0, 4097}, {0, (1 << 38) + 4096}} {
		if _, e := Parse(fixture(), p); e != BadPolicy {
			t.Fatal(p, e)
		}
	}
	im, e := Parse(fixture(), policy)
	if e != OK {
		t.Fatal(e)
	}
	var page [4096]byte
	page[0] = 0xaa
	for _, index := range []int{-1, 2, 100} {
		if _, e := im.Segment(index); e != InvalidIndex {
			t.Fatal(e)
		}
		if _, e := im.Page(index, 0x4000, page[:]); e != InvalidIndex {
			t.Fatal(e)
		}
	}
	for _, va := range []uint64{0x3fff, 0x3000, 0x6000, ^uint64(0)} {
		if _, e := im.Page(0, va, page[:]); e != InvalidPage || page[0] != 0xaa {
			t.Fatal(va, e)
		}
	}
	if _, e := im.Page(0, 0x4000, page[:5]); e != InvalidPage || page[0] != 0xaa {
		t.Fatal(e)
	}
	if _, e := (Image{}).Page(0, 0, page[:]); e != InvalidIndex {
		t.Fatal(e)
	}
	// Valid optional metadata, NULL contents ignored, no section headers needed.
	for _, kind := range []uint32{0, 6, 0x6474e550, 0x70000003, 0x6474e551} {
		b := fixture()
		w32(b, 120, kind)
		if _, e := Parse(b, policy); e != OK {
			t.Fatal(kind, e)
		}
	}
	b := fixture()
	w32(b, 48, 0)
	if _, e := Parse(b, policy); e != OK {
		t.Fatal(e)
	}
}

func TestAllTruncations(t *testing.T) {
	b := fixture()
	for n := 0; n < len(b); n++ {
		if _, e := Parse(b[:n], policy); e == OK {
			t.Fatal("accepted truncated file", n)
		}
	}
}

func TestPagePolicyEdges(t *testing.T) {
	b := fixture()
	// Disjoint byte ranges sharing a physical mapping granule are rejected.
	ph(b, 0, 1, Read|Execute, 0x1000, 0x4000, 8, 8, 4096)
	ph(b, 2, 1, Read|Write, 0x3008, 0x4008, 1, 8, 4096)
	if _, e := Parse(b, policy); e != Overlap {
		t.Fatal(e)
	}
	// The last user page may end exactly at the exclusive low-half limit.
	ph(b, 2, 1, Read|Write, 0x3000, (1<<38)-4096, 17, 4096, 4096)
	im, e := Parse(b, policy)
	if e != OK {
		t.Fatal(e)
	}
	var page [4096]byte
	if _, e = im.Page(1, (1<<38)-4096, page[:]); e != OK || page[0] != 200 || page[17] != 0 {
		t.Fatal(e)
	}
	// Loading one extra byte beyond that limit must fail before page creation.
	w64(b, 176+40, 4097)
	if _, e = Parse(b, policy); e != BadSegment {
		t.Fatal(e)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(fixture())
	f.Add([]byte("\x7fELF"))
	f.Fuzz(func(t *testing.T, b []byte) {
		im, e := Parse(b, policy)
		if e != OK {
			return
		}
		if im.SegmentCount() < 1 || im.SegmentCount() > MaxProgramHeaders {
			t.Fatal("count")
		}
		var page [4096]byte
		for n := 0; n < im.SegmentCount(); n++ {
			s, e := im.Segment(n)
			if e != OK {
				t.Fatal(e)
			}
			for _, va := range []uint64{s.PageStart(), s.PageEnd() - 4096} {
				if _, e := im.Page(n, va, page[:]); e != OK {
					t.Fatal(e)
				}
			}
		}
	})
}
