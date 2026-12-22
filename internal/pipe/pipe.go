// Package pipe supplies bounded, allocation-free anonymous byte streams.
// Callers serialize every operation, including Peek/copyout/Consume sequences.
package pipe

const (
	MaxPipes = 4
	MaxRefs  = 128
	Capacity = 256
)

type Error uint8

const (
	OK Error = iota
	Full
	NoReferences
	IDsExhausted
	Stale
	Permission
	WouldBlock
	Broken
	InvalidCount
)

type Mode uint8

const (
	Reader Mode = 1
	Writer Mode = 2
)

// End names one unique owned reference. Copying it does not retain ownership.
// Retain returns a distinct End; Close invalidates only the reference closed.
type End struct {
	Slot uint16
	ID   uint64
}
type Token struct {
	Slot uint16
	ID   uint64
}
type Info struct {
	Token                      Token
	Mode                       Mode
	Readers, Writers, Buffered uint16
}
type reference struct {
	id   uint64
	pipe uint16
	mode Mode
}
type stream struct {
	id                            uint64
	readers, writers, head, count uint16
	data                          [Capacity]byte
}
type Table struct {
	streams [MaxPipes]stream
	refs    [MaxRefs]reference
	lastID  uint64
}

func (t *Table) lookup(e End) (*stream, *reference, Error) {
	if e.ID == 0 || e.Slot >= MaxRefs {
		return nil, nil, Stale
	}
	r := &t.refs[e.Slot]
	if r.id != e.ID {
		return nil, nil, Stale
	}
	return &t.streams[r.pipe], r, OK
}
func (t *Table) freeRef() int {
	for i := range t.refs {
		if t.refs[i].id == 0 {
			return i
		}
	}
	return -1
}

func (t *Table) Create() (End, End, Error) {
	if t.lastID > ^uint64(0)-2 {
		return End{}, End{}, IDsExhausted
	}
	slot := -1
	for i := range t.streams {
		if t.streams[i].readers == 0 && t.streams[i].writers == 0 {
			slot = i
			break
		}
	}
	if slot < 0 {
		return End{}, End{}, Full
	}
	a, b := -1, -1
	for i := range t.refs {
		if t.refs[i].id == 0 {
			if a < 0 {
				a = i
			} else {
				b = i
				break
			}
		}
	}
	if b < 0 {
		return End{}, End{}, NoReferences
	}
	t.lastID++
	rid := t.lastID
	t.lastID++
	wid := t.lastID
	t.streams[slot] = stream{id: rid, readers: 1, writers: 1}
	t.refs[a] = reference{rid, uint16(slot), Reader}
	t.refs[b] = reference{wid, uint16(slot), Writer}
	return End{uint16(a), rid}, End{uint16(b), wid}, OK
}
func (t *Table) Retain(e End) (End, Error) {
	s, r, status := t.lookup(e)
	if status != OK {
		return End{}, status
	}
	if t.lastID == ^uint64(0) {
		return End{}, IDsExhausted
	}
	slot := t.freeRef()
	if slot < 0 {
		return End{}, NoReferences
	}
	t.lastID++
	t.refs[slot] = reference{t.lastID, r.pipe, r.mode}
	if r.mode == Reader {
		s.readers++
	} else {
		s.writers++
	}
	return End{uint16(slot), t.lastID}, OK
}
func (t *Table) Inspect(e End) (Info, Error) {
	s, r, status := t.lookup(e)
	if status != OK {
		return Info{}, status
	}
	return Info{Token{r.pipe, s.id}, r.mode, s.readers, s.writers, s.count}, OK
}
func (t *Table) Close(e End) Error {
	s, r, status := t.lookup(e)
	if status != OK {
		return status
	}
	if r.mode == Reader {
		s.readers--
	} else {
		s.writers--
	}
	*r = reference{}
	if s.readers == 0 && s.writers == 0 {
		*s = stream{}
	}
	return OK
}

// Peek leaves bytes queued until Consume commits a successful external copy.
// Empty with writers returns WouldBlock; empty without writers is EOF (0,OK).
func (t *Table) Peek(e End, dst []byte) (int, Error) {
	s, r, status := t.lookup(e)
	if status != OK {
		return 0, status
	}
	if r.mode != Reader {
		return 0, Permission
	}
	if len(dst) == 0 {
		return 0, OK
	}
	if s.count == 0 {
		if s.writers != 0 {
			return 0, WouldBlock
		}
		return 0, OK
	}
	n := len(dst)
	if n > int(s.count) {
		n = int(s.count)
	}
	for i := 0; i < n; i++ {
		dst[i] = s.data[(int(s.head)+i)%Capacity]
	}
	return n, OK
}
func (t *Table) Consume(e End, n int) Error {
	s, r, status := t.lookup(e)
	if status != OK {
		return status
	}
	if r.mode != Reader {
		return Permission
	}
	if n < 0 || n > int(s.count) {
		return InvalidCount
	}
	s.head = uint16((int(s.head) + n) % Capacity)
	s.count -= uint16(n)
	return OK
}

// Write may accept a prefix; a full ring returns WouldBlock without mutation.
// No readers returns Broken; a zero-byte write on a live writer succeeds.
func (t *Table) Write(e End, src []byte) (int, Error) {
	s, r, status := t.lookup(e)
	if status != OK {
		return 0, status
	}
	if r.mode != Writer {
		return 0, Permission
	}
	if len(src) == 0 {
		return 0, OK
	}
	if s.readers == 0 {
		return 0, Broken
	}
	if s.count == Capacity {
		return 0, WouldBlock
	}
	n := len(src)
	if n > Capacity-int(s.count) {
		n = Capacity - int(s.count)
	}
	for i := 0; i < n; i++ {
		s.data[(int(s.head)+int(s.count)+i)%Capacity] = src[i]
	}
	s.count += uint16(n)
	return n, OK
}

type Stats struct{ Pipes, References uint16 }

func (t *Table) Stats() Stats {
	var out Stats
	for i := range t.streams {
		if t.streams[i].readers != 0 || t.streams[i].writers != 0 {
			out.Pipes++
		}
	}
	for i := range t.refs {
		if t.refs[i].id != 0 {
			out.References++
		}
	}
	return out
}
