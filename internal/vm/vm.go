// Package vm provides allocation-free Sv39 user translation and copying.
// The caller serializes page-table and physical-memory access for the entire
// operation. This package never dereferences a physical address itself.
package vm

import "originos/internal/mm"

type Error uint8

const (
	OK Error = iota
	NonCanonical
	Overflow
	InvalidRoot
	Unmapped
	InvalidPTE
	Permission
	AccessedDirty
	PhysicalFault
	Unterminated
)

type Access uint8

const (
	Read Access = iota
	Write
)

// Memory is a trusted physical-memory adapter. It must reject inaccessible
// addresses, MMIO, and out-of-bounds ranges before touching memory. ReadPTE
// reads one aligned 64-bit PTE. Read/Write transfer the entire slice on success.
// On false they may have partially transferred data; callers discard it.
// Implementations must not allocate if used in allocation-free kernel paths.
type Memory interface {
	ReadPTE(pa uint64) (uint64, bool)
	Read(pa uint64, dst []byte) bool
	Write(pa uint64, src []byte) bool
}

type Space struct {
	Root   uint64
	Memory Memory
}
type Mapping struct {
	Physical uint64 // translated address including the offset
	PageSize uint64 // 4 KiB, 2 MiB or 1 GiB
	Flags    uint64
}

// Walk validates a user-accessible leaf, including superpage alignment,
// reserved bits, U/R/W and A/D. It never changes PTEs or handles COW faults.
func (s Space) Walk(va uint64, access Access) (Mapping, Error) {
	var out Mapping
	if !mm.Canonical(va) {
		return out, NonCanonical
	}
	if s.Memory == nil || s.Root%mm.PageSize != 0 || s.Root&^mm.PTEPhysicalMask != 0 {
		return out, InvalidRoot
	}
	if access != Read && access != Write {
		return out, Permission
	}
	table := s.Root
	for level := 2; level >= 0; level-- {
		index := (va >> uint(12+9*level)) & 511
		pte, ok := s.Memory.ReadPTE(table + index*8)
		if !ok {
			return out, PhysicalFault
		}
		if pte&mm.PTEValid == 0 {
			return out, Unmapped
		}
		if pte&^mm.PTEEncodedMask != 0 || pte&mm.PTEWrite != 0 && pte&mm.PTERead == 0 {
			return out, InvalidPTE
		}
		pa := mm.PTEAddress(pte)
		if mm.PTELeaf(pte) {
			size := uint64(1) << uint(12+9*level)
			if pa&(size-1) != 0 {
				return out, InvalidPTE
			}
			if pte&mm.PTEUser == 0 || pte&mm.PTERead == 0 || access == Write && pte&mm.PTEWrite == 0 {
				return out, Permission
			}
			if pte&mm.PTEAccessed == 0 || access == Write && pte&mm.PTEDirty == 0 {
				return out, AccessedDirty
			}
			return Mapping{pa | (va & (size - 1)), size, mm.PTEFlags(pte)}, OK
		}
		if pte&(mm.PTEUser|mm.PTEAccessed|mm.PTEDirty) != 0 || level == 0 {
			return out, InvalidPTE
		}
		table = pa
	}
	return out, InvalidPTE
}

func validRange(va uint64, n int) Error {
	if !mm.Canonical(va) {
		return NonCanonical
	}
	if n == 0 {
		return OK
	}
	if uint64(n-1) > ^uint64(0)-va {
		return Overflow
	}
	last := va + uint64(n-1)
	if !mm.Canonical(last) || va>>38 != last>>38 {
		return NonCanonical
	}
	return OK
}

// CopyIn copies user bytes to dst. CopyOut copies src to user memory. Both
// return bytes completed before any fault; they are not transactional. A range
// overflow/noncanonical range is rejected before any memory access.
func (s Space) CopyIn(dst []byte, va uint64) (int, Error)  { return s.copy(va, dst, Read) }
func (s Space) CopyOut(va uint64, src []byte) (int, Error) { return s.copy(va, src, Write) }

func (s Space) copy(va uint64, b []byte, access Access) (int, Error) {
	if e := validRange(va, len(b)); e != OK {
		return 0, e
	}
	n := 0
	for n < len(b) {
		m, e := s.Walk(va, access)
		if e != OK {
			return n, e
		}
		k := int(mm.PageSize - va&(mm.PageSize-1))
		if k > len(b)-n {
			k = len(b) - n
		}
		var ok bool
		if access == Read {
			ok = s.Memory.Read(m.Physical, b[n:n+k])
		} else {
			ok = s.Memory.Write(m.Physical, b[n:n+k])
		}
		if !ok {
			return n, PhysicalFault
		}
		n += k
		if n < len(b) {
			va += uint64(k)
		}
	}
	return n, OK
}

// CopyInstr copies through the first NUL, returning the length INCLUDING NUL.
// It checks one page at a time, so a NUL before an unmapped page succeeds.
// Only dst[:n] is the returned string; bytes later in dst may also be written.
// Full buffer without NUL returns Unterminated. Faults return completed bytes.
func (s Space) CopyInstr(dst []byte, va uint64) (int, Error) {
	if !mm.Canonical(va) {
		return 0, NonCanonical
	}
	n := 0
	for n < len(dst) {
		m, e := s.Walk(va, Read)
		if e != OK {
			return n, e
		}
		k := int(mm.PageSize - va&(mm.PageSize-1))
		if k > len(dst)-n {
			k = len(dst) - n
		}
		if !s.Memory.Read(m.Physical, dst[n:n+k]) {
			return n, PhysicalFault
		}
		for j := 0; j < k; j++ {
			if dst[n+j] == 0 {
				return n + j + 1, OK
			}
		}
		n += k
		if n < len(dst) {
			if uint64(k) > ^uint64(0)-va {
				return n, Overflow
			}
			next := va + uint64(k)
			if !mm.Canonical(next) || next>>38 != va>>38 {
				return n, NonCanonical
			}
			va = next
		}
	}
	return n, Unterminated
}
