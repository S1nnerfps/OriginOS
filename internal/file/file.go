// Package file manages bounded shared open-file descriptions. The caller
// serializes operations and performs filesystem IO and user copies before
// committing a new offset. A live Table must not be copied or reset.
package file

const (
	MaxObjects = 32
	MaxRefs    = 128
)

type Error uint8

const (
	OK Error = iota
	Invalid
	Full
	NoReferences
	IDsExhausted
	Stale
)

// End owns one unique reference; copying an End does not retain ownership.
// Retain supplies a distinct lease over the same description and file offset.
type End struct {
	Slot uint16
	ID   uint64
}

type Info struct {
	Inode                         uint32
	Offset                        uint64
	Readable, Writable, Directory bool
}

type object struct {
	info Info
	refs uint16
}
type reference struct {
	id     uint64
	object uint16
}
type Table struct {
	objects [MaxObjects]object
	refs    [MaxRefs]reference
	lastID  uint64
}
type Stats struct{ Objects, References uint16 }

func (t *Table) lookup(e End) (*object, *reference, Error) {
	if e.ID == 0 || e.Slot >= MaxRefs {
		return nil, nil, Stale
	}
	r := &t.refs[e.Slot]
	if r.id != e.ID {
		return nil, nil, Stale
	}
	return &t.objects[r.object], r, OK
}
func (t *Table) freeRef() int {
	for i := range t.refs {
		if t.refs[i].id == 0 {
			return i
		}
	}
	return -1
}

// Open creates a fresh description at offset zero. Separate opens of the same
// inode have independent offsets; inode lifetime spans all such descriptions.
func (t *Table) Open(inode uint32, readable, writable, directory bool) (End, Error) {
	if inode == 0 || !readable && !writable || directory && writable {
		return End{}, Invalid
	}
	if t.lastID == ^uint64(0) {
		return End{}, IDsExhausted
	}
	slot := -1
	for i := range t.objects {
		if t.objects[i].refs == 0 {
			slot = i
			break
		}
	}
	if slot < 0 {
		return End{}, Full
	}
	r := t.freeRef()
	if r < 0 {
		return End{}, NoReferences
	}
	t.lastID++
	t.objects[slot] = object{info: Info{Inode: inode, Readable: readable, Writable: writable, Directory: directory}, refs: 1}
	t.refs[r] = reference{t.lastID, uint16(slot)}
	return End{uint16(r), t.lastID}, OK
}

func (t *Table) Retain(e End) (End, Error) {
	o, r, status := t.lookup(e)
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
	t.refs[slot] = reference{t.lastID, r.object}
	o.refs++
	return End{uint16(slot), t.lastID}, OK
}
func (t *Table) Inspect(e End) (Info, Error) {
	o, _, status := t.lookup(e)
	if status != OK {
		return Info{}, status
	}
	return o.info, OK
}
func (t *Table) SetOffset(e End, offset uint64) Error {
	o, _, status := t.lookup(e)
	if status != OK {
		return status
	}
	o.info.Offset = offset
	return OK
}
func (t *Table) HasInode(inode uint32) bool {
	if inode == 0 {
		return false
	}
	for i := range t.objects {
		if t.objects[i].refs != 0 && t.objects[i].info.Inode == inode {
			return true
		}
	}
	return false
}

// Close invalidates just this lease. last indicates that no description for
// the inode remains, including independent opens. The caller may then reclaim
// an unlinked inode; the table itself never mutates disk state.
func (t *Table) Close(e End) (inode uint32, last bool, err Error) {
	o, r, status := t.lookup(e)
	if status != OK {
		return 0, false, status
	}
	inode = o.info.Inode
	*r = reference{}
	o.refs--
	if o.refs == 0 {
		*o = object{}
	}
	return inode, !t.HasInode(inode), OK
}
func (t *Table) Stats() Stats {
	var s Stats
	for i := range t.objects {
		if t.objects[i].refs != 0 {
			s.Objects++
			s.References += t.objects[i].refs
		}
	}
	return s
}
