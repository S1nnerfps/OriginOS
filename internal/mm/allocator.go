// Package mm contains allocation-free physical-memory primitives. Callers must
// serialize access (disable interrupts or hold a lock); this package takes no locks.
package mm

const (
	PageSize = uint64(4096)
	MaxPages = 4096
)

// Error is a small status code, avoiding runtime allocation in kernel paths.
type Error uint8

const (
	OK Error = iota
	InvalidRange
	Unaligned
	TooManyPages
	NotInitialized
	OutOfMemory
	OutsideRange
	NotAllocated
	RefOverflow
	InvalidPTE
	NonCanonical
)

// Allocator tracks ownership, not page contents. Alloc never zeroes memory.
// Free releases a reference and makes a page available when its count reaches 0.
type Allocator struct {
	start uint64
	end   uint64
	refs  [MaxPages]uint16
	total uint32
	free  uint32
	next  uint32
}

type Stats struct {
	Start uint64
	End   uint64
	Total uint32
	Free  uint32
	Used  uint32
}

// Init installs the aligned half-open physical range [start,end). Validation
// precedes mutation, so a failed Init leaves the existing allocator untouched.
// A successful Init discards all previous ownership; only initialize at boot.
func (a *Allocator) Init(start, end uint64) Error {
	if end <= start {
		return InvalidRange
	}
	if start%PageSize != 0 || end%PageSize != 0 {
		return Unaligned
	}
	count := (end - start) / PageSize
	if count > MaxPages {
		return TooManyPages
	}
	a.start, a.end = start, end
	a.total, a.free, a.next = uint32(count), uint32(count), 0
	for i := range a.refs {
		a.refs[i] = 0
	}
	return OK
}

func (a *Allocator) Alloc() (uint64, Error) {
	if a.total == 0 {
		return 0, NotInitialized
	}
	if a.free == 0 {
		return 0, OutOfMemory
	}
	for i := uint32(0); i < a.total; i++ {
		idx := (a.next + i) % a.total
		if a.refs[idx] == 0 {
			a.refs[idx] = 1
			a.free--
			a.next = (idx + 1) % a.total
			return a.start + uint64(idx)*PageSize, OK
		}
	}
	return 0, OutOfMemory
}

func (a *Allocator) index(pa uint64) (uint32, Error) {
	if a.total == 0 {
		return 0, NotInitialized
	}
	if pa%PageSize != 0 {
		return 0, Unaligned
	}
	if pa < a.start || pa >= a.end {
		return 0, OutsideRange
	}
	return uint32((pa - a.start) / PageSize), OK
}

func (a *Allocator) Free(pa uint64) Error {
	i, err := a.index(pa)
	if err != OK {
		return err
	}
	if a.refs[i] == 0 {
		return NotAllocated
	}
	a.refs[i]--
	if a.refs[i] == 0 {
		a.free++
		a.next = i
	}
	return OK
}

// IncRef retains an allocated page, e.g. when fork shares a COW mapping.
func (a *Allocator) IncRef(pa uint64) Error {
	i, err := a.index(pa)
	if err != OK {
		return err
	}
	if a.refs[i] == 0 {
		return NotAllocated
	}
	if a.refs[i] == ^uint16(0) {
		return RefOverflow
	}
	a.refs[i]++
	return OK
}

func (a *Allocator) RefCount(pa uint64) (uint16, Error) {
	i, err := a.index(pa)
	if err != OK {
		return 0, err
	}
	return a.refs[i], OK
}

func (a *Allocator) Stats() Stats {
	return Stats{Start: a.start, End: a.end, Total: a.total, Free: a.free, Used: a.total - a.free}
}
