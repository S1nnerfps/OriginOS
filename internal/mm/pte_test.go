package mm

import "testing"

func TestCanonicalBoundaries(t *testing.T) {
	for _, va := range []uint64{0, (1 << 38) - 1, ^uint64(0), ^((uint64(1) << 38) - 1)} {
		if !Canonical(va) {
			t.Fatalf("canonical address rejected: %x", va)
		}
	}
	for _, va := range []uint64{1 << 38, (1 << 39) - 1, 1 << 39, ^((uint64(1) << 38) - 1) - 1} {
		if Canonical(va) {
			t.Fatalf("noncanonical address accepted: %x", va)
		}
		if _, e := VPN(va, 0); e != NonCanonical {
			t.Fatal(e)
		}
	}
	va := uint64(7)<<30 | uint64(11)<<21 | uint64(13)<<12 | 19
	for l, want := range []uint16{13, 11, 7} {
		if got, e := VPN(va, uint8(l)); e != OK || got != want {
			t.Fatal(l, got, e)
		}
	}
	if _, e := VPN(0, 3); e != InvalidRange {
		t.Fatal(e)
	}
}

func TestPTEEncoding(t *testing.T) {
	flags := PTEValid | PTERead | PTEWrite | PTEUser | PTEAccessed | PTEDirty | PTECOW
	for _, pa := range []uint64{0, 0x80000000, PTEPhysicalMask &^ (PageSize - 1)} {
		pte, e := MakePTE(pa, flags)
		if e != OK || PTEAddress(pte) != pa || PTEFlags(pte) != flags || !PTELeaf(pte) {
			t.Fatal(pa, pte, e)
		}
	}
	nonleaf, e := MakePTE(0x80001000, PTEValid)
	if e != OK || PTELeaf(nonleaf) {
		t.Fatal(nonleaf, e)
	}
	if PTELeaf(PTERead) {
		t.Fatal("invalid PTE marked leaf")
	}
	for _, flags := range []uint64{0, PTEValid | PTEWrite, PTEValid | PTEUser, PTEValid | PTEDirty, PTEValid | PTEAccessed, PTEValid | 1<<10} {
		if _, e := MakePTE(0, flags); e != InvalidPTE {
			t.Fatal(flags, e)
		}
	}
	if _, e := MakePTE(1, PTEValid); e != Unaligned {
		t.Fatal(e)
	}
	if _, e := MakePTE(1<<56, PTEValid); e != OutsideRange {
		t.Fatal(e)
	}
	if satp, e := SATP(0x80001000); e != OK || satp != 0x8000000000080001 {
		t.Fatal(satp, e)
	}
	if _, e := SATP(1); e != Unaligned {
		t.Fatal(e)
	}
	if _, e := SATP(1 << 56); e != OutsideRange {
		t.Fatal(e)
	}
}
