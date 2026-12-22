package mm

// Sv39 base-format PTEs. Extensions such as Svnapot and Svpbmt are not enabled.
const (
	PTEValid uint64 = 1 << iota
	PTERead
	PTEWrite
	PTEExec
	PTEUser
	PTEGlobal
	PTEAccessed
	PTEDirty
	PTECOW // One of the two software-reserved RSW bits.
	PTESoftware
)

const (
	PTEFlagMask     = uint64(0x3ff)
	PTEPhysicalMask = (uint64(1) << 56) - 1
	PTEEncodedMask  = (uint64(1) << 54) - 1
	Sv39Mode        = uint64(8) << 60
)

// Canonical reports whether a virtual address is sign-extended from bit 38.
func Canonical(va uint64) bool {
	upper := va >> 39
	if va&(uint64(1)<<38) == 0 {
		return upper == 0
	}
	return upper == (uint64(1)<<25)-1
}

// VPN extracts a page-table index. level 0 is the 4KiB leaf, level 2 the root.
func VPN(va uint64, level uint8) (uint16, Error) {
	if !Canonical(va) {
		return 0, NonCanonical
	}
	if level > 2 {
		return 0, InvalidRange
	}
	return uint16((va >> (12 + 9*level)) & 511), OK
}

// MakePTE encodes an aligned physical address and valid base-format flags.
// Non-leaf entries must not set U/A/D, as required by the RISC-V base spec.
func MakePTE(pa, flags uint64) (uint64, Error) {
	if pa%PageSize != 0 {
		return 0, Unaligned
	}
	if pa&^PTEPhysicalMask != 0 {
		return 0, OutsideRange
	}
	if flags&^PTEFlagMask != 0 || flags&PTEValid == 0 {
		return 0, InvalidPTE
	}
	if flags&PTEWrite != 0 && flags&PTERead == 0 {
		return 0, InvalidPTE
	}
	if flags&(PTERead|PTEWrite|PTEExec) == 0 && flags&(PTEUser|PTEAccessed|PTEDirty) != 0 {
		return 0, InvalidPTE
	}
	return ((pa >> 12) << 10) | flags, OK
}

func PTEAddress(pte uint64) uint64 { return ((pte >> 10) & ((uint64(1) << 44) - 1)) << 12 }
func PTEFlags(pte uint64) uint64   { return pte & PTEFlagMask }
func PTELeaf(pte uint64) bool      { return pte&PTEValid != 0 && pte&(PTERead|PTEWrite|PTEExec) != 0 }

// SATP constructs an Sv39 satp value with ASID zero. The caller must issue
// sfence.vma after installation and provide page tables accessible to hardware.
func SATP(root uint64) (uint64, Error) {
	if root%PageSize != 0 {
		return 0, Unaligned
	}
	if root&^PTEPhysicalMask != 0 {
		return 0, OutsideRange
	}
	return Sv39Mode | (root >> 12), OK
}
