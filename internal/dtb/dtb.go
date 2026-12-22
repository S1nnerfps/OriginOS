// Package dtb discovers physical memory without heap allocation. The caller
// retains ownership of the immutable blob and supplies all output storage.
package dtb

const MaxDepth = 32

type Error uint8

const (
	OK Error = iota
	BadHeader
	Truncated
	BadStructure
	BadString
	Unsupported
	Overflow
	Capacity
)

// Range is a half-open physical range [Start, Start+Size).
type Range struct{ Start, Size uint64 }

// Tree is valid only while the original blob remains unchanged and accessible.
// Its zero value is invalid. Version 17-compatible blobs are supported.
type Tree struct {
	blob                    []byte
	structure, strings      []byte
	reserve                 uint32
	ramCount, reservedCount int
}

func u32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}
func u64(b []byte) uint64                 { return uint64(u32(b))<<32 | uint64(u32(b[4:])) }
func within(off, size, total uint32) bool { return off <= total && size <= total-off }
func overlaps(a, n, b, m uint32) bool {
	return n != 0 && m != 0 && uint64(a) < uint64(b)+uint64(m) && uint64(b) < uint64(a)+uint64(n)
}

// Parse validates the entire tree, reservation map, strings and reg tuples.
// It allocates no storage and never follows addresses from the blob.
func Parse(blob []byte) (Tree, Error) {
	var t Tree
	if len(blob) < 40 {
		return t, Truncated
	}
	if u32(blob) != 0xd00dfeed {
		return t, BadHeader
	}
	total, so, st, ro := u32(blob[4:]), u32(blob[8:]), u32(blob[12:]), u32(blob[16:])
	ss, sz := u32(blob[32:]), u32(blob[36:])
	if uint64(total) > uint64(len(blob)) {
		return t, Truncated
	}
	if total < 40 || so < 40 || st < 40 || ro < 40 || so%4 != 0 || ro%8 != 0 || sz%4 != 0 || !within(so, sz, total) || !within(st, ss, total) || !within(ro, 16, total) || overlaps(so, sz, st, ss) {
		return t, BadHeader
	}
	if u32(blob[20:]) < 17 || u32(blob[24:]) > 17 || u32(blob[24:]) > u32(blob[20:]) {
		return t, Unsupported
	}
	t.blob, t.structure, t.strings, t.reserve = blob[:total], blob[so:so+sz], blob[st:st+ss], ro
	// A terminator is mandatory and may not be borrowed from another block.
	for p := ro; ; p += 16 {
		if !within(p, 16, total) {
			return Tree{}, Truncated
		}
		if overlaps(p, 16, so, sz) || overlaps(p, 16, st, ss) {
			return Tree{}, BadHeader
		}
		a, n := u64(blob[p:]), u64(blob[p+8:])
		if a == 0 && n == 0 {
			break
		}
		if n > ^uint64(0)-a {
			return Tree{}, Overflow
		}
		if n != 0 {
			t.reservedCount++
		}
	}
	r, n, e := t.scan(nil, nil, false)
	if e != OK {
		return Tree{}, e
	}
	t.ramCount, t.reservedCount = r, n+t.reservedCount
	return t, OK
}

// Counts returns the required output lengths. Reserved includes both the FDT
// reservation map and enabled /reserved-memory children, without coalescing.
func (t Tree) Counts() (ram, reserved int) { return t.ramCount, t.reservedCount }
func (t Tree) TotalSize() uint32           { return uint32(len(t.blob)) }

// Discover writes only after capacity checks. Pass slices with sufficient LEN,
// not merely capacity. On failure, ignore outputs. No sorting or page rounding
// is applied; subtract all reservations (and the kernel/DTB) before allocation.
func (t Tree) Discover(ram, reserved []Range) (int, int, Error) {
	if len(t.blob) == 0 {
		return 0, 0, BadHeader
	}
	if len(ram) < t.ramCount || len(reserved) < t.reservedCount {
		return t.ramCount, t.reservedCount, Capacity
	}
	n := 0
	for p := t.reserve; ; p += 16 {
		a, s := u64(t.blob[p:]), u64(t.blob[p+8:])
		if a == 0 && s == 0 {
			break
		}
		if s != 0 {
			reserved[n] = Range{a, s}
			n++
		}
	}
	r, k, e := t.scan(ram, reserved[n:], true)
	return r, n + k, e
}

type node struct {
	ac, sc                                                  uint32 // cell widths for this node's children, default 2/1
	reg                                                     []byte
	memory, reservedRoot, reservedChild, disabled, children bool
	hasReg, hasRanges, dynamic                              bool
}

func equal(b []byte, s string) bool {
	if len(b) != len(s) {
		return false
	}
	for i := range b {
		if b[i] != s[i] {
			return false
		}
	}
	return true
}
func named(b []byte, s string) bool {
	return equal(b, s) || len(b) > len(s) && b[len(s)] == '@' && equal(b[:len(s)], s)
}
func cstring(b []byte) ([]byte, int, bool) {
	for i, c := range b {
		if c == 0 {
			return b[:i], i + 1, true
		}
	}
	return nil, 0, false
}
func cells(b []byte, n uint32) uint64 {
	if n == 2 {
		return u64(b)
	}
	if n == 1 {
		return uint64(u32(b))
	}
	return 0
}

func (t Tree) scan(ram, res []Range, write bool) (int, int, Error) {
	// TinyGo moves individual stack allocations larger than 1024 bytes to
	// the heap. Keep the 32-level, reentrant parser in two small local chunks.
	var lower, upper [MaxDepth / 2]node
	depth, p, r, n := 0, 0, 0, 0
	rootSeen, rootEnded := false, false
	b := t.structure
	for p < len(b) {
		if len(b)-p < 4 {
			return r, n, Truncated
		}
		token := u32(b[p:])
		p += 4
		switch token {
		case 1: // BEGIN_NODE
			if rootEnded || depth == MaxDepth {
				return r, n, BadStructure
			}
			name, k, ok := cstring(b[p:])
			if !ok {
				return r, n, BadString
			}
			p += (k + 3) &^ 3
			if p > len(b) {
				return r, n, Truncated
			}
			v := node{ac: 2, sc: 1}
			if depth == 0 {
				if rootSeen || len(name) != 0 {
					return r, n, BadStructure
				}
				rootSeen = true
			} else {
				var parent node
				if depth-1 < MaxDepth/2 {
					parent = lower[depth-1]
				} else {
					parent = upper[depth-1-MaxDepth/2]
				}
				parent.children = true
				if depth-1 < MaxDepth/2 {
					lower[depth-1] = parent
				} else {
					upper[depth-1-MaxDepth/2] = parent
				}
				v.disabled = parent.disabled
				v.memory = depth == 1 && named(name, "memory")
				v.reservedRoot = depth == 1 && equal(name, "reserved-memory")
				v.reservedChild = parent.reservedRoot
			}
			if depth < MaxDepth/2 {
				lower[depth] = v
			} else {
				upper[depth-MaxDepth/2] = v
			}
			depth++
		case 2: // END_NODE
			if depth == 0 {
				return r, n, BadStructure
			}
			depth--
			var v node
			if depth < MaxDepth/2 {
				v = lower[depth]
			} else {
				v = upper[depth-MaxDepth/2]
			}
			if !v.disabled && (v.memory || v.reservedChild) {
				if !v.hasReg {
					if v.memory || v.dynamic {
						return r, n, Unsupported
					}
				} else {
					if depth == 0 {
						return r, n, BadStructure
					}
					var parent node
					if depth-1 < MaxDepth/2 {
						parent = lower[depth-1]
					} else {
						parent = upper[depth-1-MaxDepth/2]
					}
					if parent.ac < 1 || parent.ac > 2 || parent.sc < 1 || parent.sc > 2 {
						return r, n, Unsupported
					}
					stride := int(parent.ac+parent.sc) * 4
					if len(v.reg) == 0 || len(v.reg)%stride != 0 {
						return r, n, BadStructure
					}
					for j := 0; j < len(v.reg); j += stride {
						a, s := cells(v.reg[j:], parent.ac), cells(v.reg[j+int(parent.ac)*4:], parent.sc)
						if s > ^uint64(0)-a {
							return r, n, Overflow
						}
						if s == 0 {
							continue
						}
						if v.memory {
							if write {
								ram[r] = Range{a, s}
							}
							r++
						} else {
							if write {
								res[n] = Range{a, s}
							}
							n++
						}
					}
				}
			}
			if v.reservedRoot && !v.disabled && !v.hasRanges {
				return r, n, Unsupported
			}
			if depth == 0 {
				rootEnded = true
			}
		case 3: // PROP
			if depth == 0 || len(b)-p < 8 {
				return r, n, BadStructure
			}
			length, off := u32(b[p:]), u32(b[p+4:])
			p += 8
			if uint64(length) > uint64(len(b)-p) {
				return r, n, Truncated
			}
			value := b[p : p+int(length)]
			padded := (uint64(length) + 3) &^ uint64(3)
			if padded > uint64(len(b)-p) {
				return r, n, Truncated
			}
			p += int(padded)
			if uint64(off) >= uint64(len(t.strings)) {
				return r, n, BadString
			}
			name, _, ok := cstring(t.strings[off:])
			if !ok {
				return r, n, BadString
			}
			var v node
			if depth-1 < MaxDepth/2 {
				v = lower[depth-1]
			} else {
				v = upper[depth-1-MaxDepth/2]
			}
			if v.children {
				return r, n, BadStructure
			}
			switch {
			case equal(name, "#address-cells"), equal(name, "#size-cells"):
				if len(value) != 4 {
					return r, n, BadStructure
				}
				width := u32(value)
				if equal(name, "#address-cells") {
					v.ac = width
				} else {
					v.sc = width
				}
			case equal(name, "reg"):
				if v.hasReg {
					return r, n, BadStructure
				}
				v.reg = value
				v.hasReg = true
			case equal(name, "device_type"):
				if depth == 2 && equal(value, "memory\x00") {
					v.memory = true
				}
			case equal(name, "status"):
				if !equal(value, "okay\x00") && !equal(value, "ok\x00") {
					v.disabled = true
				}
			case equal(name, "ranges"):
				v.hasRanges = true
				if v.reservedRoot && len(value) != 0 {
					return r, n, Unsupported
				}
			case equal(name, "size"):
				v.dynamic = true
			}
			if depth-1 < MaxDepth/2 {
				lower[depth-1] = v
			} else {
				upper[depth-1-MaxDepth/2] = v
			}
		case 4: // NOP
		case 9: // END
			if !rootSeen || !rootEnded || depth != 0 || p != len(b) {
				return r, n, BadStructure
			}
			return r, n, OK
		default:
			return r, n, BadStructure
		}
	}
	return r, n, BadStructure
}
