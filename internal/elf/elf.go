// Package elf validates static RV64 executables and prepares individual pages.
// It performs no allocation, mapping, relocation, or execution. Input bytes
// must remain immutable and alive for the lifetime of the returned Image.
package elf

const (
	PageSize                 = uint64(4096)
	MaxProgramHeaders        = 64
	Execute           uint32 = 1
	Write             uint32 = 2
	Read              uint32 = 4
)

type Error uint8

const (
	OK Error = iota
	Truncated
	BadHeader
	Unsupported
	BadPolicy
	BadSegment
	Permission
	Overlap
	BadEntry
	InvalidIndex
	InvalidPage
)

// Policy gives the page-aligned, half-open allowed low-half Sv39 user range.
// Its zero value is invalid. Reserve null/stack/guard regions in the caller.
type Policy struct{ MinVA, MaxVA uint64 }

type Segment struct {
	Virtual, MemorySize, FileOffset, FileSize, Align uint64
	Flags                                            uint32
}

func (s Segment) PageStart() uint64 { return s.Virtual &^ (PageSize - 1) }
func (s Segment) PageEnd() uint64   { return (s.Virtual + s.MemorySize + PageSize - 1) &^ (PageSize - 1) }

type Image struct {
	blob         []byte
	phoff        uint64
	phnum        uint16
	count        int
	entry, pages uint64
}

func le16(b []byte) uint16                 { return uint16(b[0]) | uint16(b[1])<<8 }
func le32(b []byte) uint32                 { return uint32(le16(b)) | uint32(le16(b[2:]))<<16 }
func le64(b []byte) uint64                 { return uint64(le32(b)) | uint64(le32(b[4:]))<<32 }
func bounded(off, size, total uint64) bool { return off <= total && size <= total-off }
func segment(b []byte) Segment {
	return Segment{Virtual: le64(b[16:]), MemorySize: le64(b[40:]), FileOffset: le64(b[8:]), FileSize: le64(b[32:]), Align: le64(b[48:]), Flags: le32(b[4:])}
}

// Parse accepts ELF64 little-endian ET_EXEC for RISC-V LP64 soft-float, with
// optional compressed instructions. It rejects dynamic linking/TLS/unknown
// program types, W+X, unreadable loads, unsorted loads and shared load pages.
// Only file-backed executable bytes may contain the entry point.
func Parse(blob []byte, policy Policy) (Image, Error) {
	var image Image
	if policy.MinVA >= policy.MaxVA || policy.MaxVA > 1<<38 || policy.MinVA%PageSize != 0 || policy.MaxVA%PageSize != 0 {
		return image, BadPolicy
	}
	if len(blob) < 64 {
		return image, Truncated
	}
	if blob[0] != 0x7f || blob[1] != 'E' || blob[2] != 'L' || blob[3] != 'F' {
		return image, BadHeader
	}
	if blob[4] != 2 || blob[5] != 1 || blob[6] != 1 || blob[7] != 0 || blob[8] != 0 || le16(blob[16:]) != 2 || le16(blob[18:]) != 243 || le32(blob[20:]) != 1 || le32(blob[48:])&^uint32(1) != 0 {
		return image, Unsupported
	}
	if le16(blob[52:]) != 64 || le16(blob[54:]) != 56 {
		return image, BadHeader
	}
	phoff, phnum := le64(blob[32:]), le16(blob[56:])
	if phnum == 0 || phnum > MaxProgramHeaders {
		return image, Unsupported
	}
	if phoff < 64 {
		return image, BadHeader
	}
	if !bounded(phoff, uint64(phnum)*56, uint64(len(blob))) {
		return image, Truncated
	}
	image = Image{blob: blob, phoff: phoff, phnum: phnum, entry: le64(blob[24:])}
	entryOK := false
	var priorEnd uint64
	for i := uint16(0); i < phnum; i++ {
		b := blob[phoff+uint64(i)*56:]
		kind := le32(b)
		s := segment(b)
		if kind == 0 {
			continue
		} // PT_NULL contents are unspecified
		if !bounded(s.FileOffset, s.FileSize, uint64(len(blob))) {
			return Image{}, Truncated
		}
		switch kind {
		case 1: // PT_LOAD
			if s.MemorySize == 0 || s.FileSize > s.MemorySize || s.Virtual < policy.MinVA || s.Virtual >= policy.MaxVA || s.MemorySize > policy.MaxVA-s.Virtual {
				return Image{}, BadSegment
			}
			if s.Align > 1 && (s.Align&(s.Align-1) != 0 || s.Virtual%s.Align != s.FileOffset%s.Align) {
				return Image{}, BadSegment
			}
			// All loads must also satisfy the ABI page congruence rule.
			if s.Virtual%PageSize != s.FileOffset%PageSize {
				return Image{}, BadSegment
			}
			if s.Flags&^uint32(7) != 0 || s.Flags&Read == 0 || s.Flags&(Write|Execute) == Write|Execute {
				return Image{}, Permission
			}
			if image.count != 0 && s.PageStart() < priorEnd {
				return Image{}, Overlap
			}
			priorEnd = s.PageEnd()
			image.count++
			image.pages += (s.PageEnd() - s.PageStart()) / PageSize
			if s.Flags&Execute != 0 && image.entry >= s.Virtual && image.entry-s.Virtual < s.FileSize {
				entryOK = true
			}
		case 4, 6, 0x6474e550, 0x70000003: // NOTE, PHDR, GNU_EH_FRAME, RISCV_ATTRIBUTES
			// Metadata only. No kernel pointers are taken from these headers.
		case 0x6474e551: // GNU_STACK; caller provides its own fixed NX stack
			if s.Flags&Execute != 0 {
				return Image{}, Permission
			}
		default:
			return Image{}, Unsupported
		}
	}
	align := uint64(4)
	if le32(blob[48:])&1 != 0 {
		align = 2
	}
	if image.count == 0 || !entryOK || image.entry%align != 0 {
		return Image{}, BadEntry
	}
	return image, OK
}

func (i Image) Entry() uint64     { return i.entry }
func (i Image) SegmentCount() int { return i.count }
func (i Image) PageCount() uint64 { return i.pages }

// Segment returns a validated PT_LOAD by load ordinal, skipping metadata.
func (i Image) Segment(index int) (Segment, Error) {
	if index < 0 || index >= i.count {
		return Segment{}, InvalidIndex
	}
	for n := uint16(0); n < i.phnum; n++ {
		b := i.blob[i.phoff+uint64(n)*56:]
		if le32(b) == 1 {
			if index == 0 {
				return segment(b), OK
			}
			index--
		}
	}
	return Segment{}, InvalidIndex
}

// Page initializes one entire 4 KiB page: file-backed segment bytes are copied,
// and BSS, prefixes and trailing padding are zeroed. Validate first, then write;
// errors leave dst unchanged. The caller supplies private non-aliasing storage.
// Result flags are ELF PF_R/PF_W/PF_X, NOT Sv39 PTE flags.
func (i Image) Page(index int, va uint64, dst []byte) (uint32, Error) {
	s, e := i.Segment(index)
	if e != OK {
		return 0, e
	}
	if len(dst) != int(PageSize) || va%PageSize != 0 || va < s.PageStart() || va >= s.PageEnd() {
		return 0, InvalidPage
	}
	for n := range dst {
		dst[n] = 0
	}
	start, end := va, va+PageSize
	if start < s.Virtual {
		start = s.Virtual
	}
	fileEnd := s.Virtual + s.FileSize
	if end > fileEnd {
		end = fileEnd
	}
	if start < end {
		off := s.FileOffset + start - s.Virtual
		copy(dst[start-va:end-va], i.blob[off:off+end-start])
	}
	return s.Flags, OK
}
