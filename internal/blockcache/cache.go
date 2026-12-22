// Package blockcache provides a bounded, single-writer transactional block cache.
// Serialize calls and hold the filesystem transaction lock across Begin/Commit.
package blockcache

import (
	"originos/internal/diskfs"
	"originos/internal/journal"
)

const Capacity = 16
const MaxLeases = 32

type Error uint8

const (
	OK Error = iota
	InvalidArgument
	NotReady
	Busy
	NoBuffers
	NoLeases
	IDsExhausted
	StaleLease
	NoTransaction
	Full
	IOError
	JournalError
	Poisoned
)

type Lease struct {
	Slot uint16
	ID   uint64
}
type line struct {
	block        uint32
	refs         uint16
	age          uint8
	valid, dirty bool
}
type borrow struct {
	id     uint64
	line   uint16
	active bool
}
type Stats struct {
	Hits, Loads, Evictions uint64
	Valid, Dirty, Leases   uint16
}

// Cache contains about 193 KiB of fixed storage. Declare it globally in the
// kernel, never on a small trap stack. Failed instances require device recovery
// and a fresh cache; do not reset a live cache or copy its leases across caches.
type Cache struct {
	device                          journal.Device
	super                           diskfs.Super
	log                             journal.Log
	data                            [Capacity][diskfs.BlockSize]byte
	logData                         [journal.MaxEntries * diskfs.BlockSize]byte
	lines                           [Capacity]line
	leases                          [MaxLeases]borrow
	nextID                          uint64
	stats                           Stats
	last                            journal.Error
	dirtyLimit                      int
	opened, ready, active, poisoned bool
}

func (c *Cache) Open(d journal.Device, s diskfs.Super) Error {
	if c.opened || d == nil || !s.Valid() {
		return InvalidArgument
	}
	c.opened = true
	c.device = d
	c.super = s
	c.dirtyLimit = int(s.JournalBlocks - 1)
	if c.dirtyLimit > Capacity {
		c.dirtyLimit = Capacity
	}
	c.last = c.log.Open(d, s, c.logData[:])
	if c.last != journal.OK {
		c.poisoned = true
		return JournalError
	}
	c.ready = true
	return OK
}
func (c *Cache) status() Error {
	if c.poisoned {
		return Poisoned
	}
	if !c.ready {
		return NotReady
	}
	return OK
}
func (c *Cache) LastJournalError() journal.Error { return c.last }
func (c *Cache) Stats() Stats                    { return c.stats }
func (c *Cache) lookup(h Lease) (int, Error) {
	if e := c.status(); e != OK {
		return 0, e
	}
	if h.Slot >= MaxLeases || h.ID == 0 {
		return 0, StaleLease
	}
	l := c.leases[h.Slot]
	if !l.active || l.id != h.ID {
		return 0, StaleLease
	}
	return int(l.line), OK
}
func (c *Cache) touch(index int) {
	age := c.lines[index].age
	for i := range c.lines {
		if i != index && c.lines[i].valid && c.lines[i].age < age {
			c.lines[i].age++
		}
	}
	c.lines[index].age = 0
}
func (c *Cache) normalize() {
	var ranks [Capacity]uint8
	for i := range c.lines {
		if c.lines[i].valid {
			for j := range c.lines {
				if c.lines[j].valid && c.lines[j].age < c.lines[i].age {
					ranks[i]++
				}
			}
		}
	}
	for i := range c.lines {
		c.lines[i].age = ranks[i]
	}
}
func (c *Cache) Acquire(block uint32) (Lease, Error) {
	if e := c.status(); e != OK {
		return Lease{}, e
	}
	// Superblock and journal are accessed directly during Open/recovery. Do not
	// cache them: their internal writes would otherwise create stale aliases.
	if block < c.super.BitmapStart || block >= c.super.Blocks {
		return Lease{}, InvalidArgument
	}
	if c.nextID == ^uint64(0) {
		return Lease{}, IDsExhausted
	}
	lease := -1
	for i := range c.leases {
		if !c.leases[i].active {
			lease = i
			break
		}
	}
	if lease < 0 {
		return Lease{}, NoLeases
	}
	index := -1
	for i := range c.lines {
		if c.lines[i].valid && c.lines[i].block == block {
			index = i
			c.stats.Hits++
			break
		}
	}
	if index < 0 {
		for i := range c.lines {
			if !c.lines[i].valid {
				index = i
				break
			}
		}
		if index < 0 {
			for i := range c.lines {
				l := c.lines[i]
				if l.refs == 0 && !l.dirty && (index < 0 || l.age > c.lines[index].age) {
					index = i
				}
			}
		}
		if index < 0 {
			return Lease{}, NoBuffers
		}
		if c.lines[index].valid {
			c.stats.Evictions++
			c.stats.Valid--
		}
		c.lines[index] = line{}
		c.normalize()
		for sector := 0; sector < 8; sector++ {
			if !c.device.ReadSector(uint64(block)*8+uint64(sector), c.data[index][sector*512:(sector+1)*512]) {
				c.poisoned = true
				c.normalize()
				return Lease{}, IOError
			}
		}
		c.lines[index] = line{block: block, valid: true, age: Capacity}
		c.stats.Valid++
		c.stats.Loads++
	}
	c.touch(index)
	c.lines[index].refs++
	c.stats.Leases++
	c.nextID++
	c.leases[lease] = borrow{id: c.nextID, line: uint16(index), active: true}
	return Lease{uint16(lease), c.nextID}, OK
}
func (c *Cache) Release(h Lease) Error {
	index, e := c.lookup(h)
	if e != OK {
		return e
	}
	c.lines[index].refs--
	c.leases[h.Slot].active = false
	c.stats.Leases--
	return OK
}
func (c *Cache) Read(h Lease, offset int, dst []byte) Error {
	index, e := c.lookup(h)
	if e != OK {
		return e
	}
	if offset < 0 || offset > diskfs.BlockSize || len(dst) > diskfs.BlockSize-offset {
		return InvalidArgument
	}
	copy(dst, c.data[index][offset:offset+len(dst)])
	c.touch(index)
	return OK
}
func (c *Cache) Begin() Error {
	if e := c.status(); e != OK {
		return e
	}
	if c.active {
		return Busy
	}
	c.last = c.log.Begin()
	if c.last != journal.OK {
		c.poisoned = true
		return JournalError
	}
	c.active = true
	return OK
}
func (c *Cache) Write(h Lease, offset int, src []byte) Error {
	index, e := c.lookup(h)
	if e != OK {
		return e
	}
	if !c.active {
		return NoTransaction
	}
	if offset < 0 || offset > diskfs.BlockSize || len(src) > diskfs.BlockSize-offset {
		return InvalidArgument
	}
	if len(src) == 0 {
		return OK
	}
	if !c.lines[index].dirty {
		if int(c.stats.Dirty) >= c.dirtyLimit {
			return Full
		}
		c.lines[index].dirty = true
		c.stats.Dirty++
	}
	copy(c.data[index][offset:offset+len(src)], src)
	c.touch(index)
	return OK
}
func (c *Cache) Commit() Error {
	if e := c.status(); e != OK {
		return e
	}
	if !c.active {
		return NoTransaction
	}
	if c.stats.Leases != 0 {
		return Busy
	}
	for i := range c.lines {
		if c.lines[i].dirty {
			c.last = c.log.WriteBlock(c.lines[i].block, c.data[i][:])
			if c.last != journal.OK {
				c.poisoned = true
				return JournalError
			}
		}
	}
	c.last = c.log.Commit()
	if c.last != journal.OK {
		c.poisoned = true
		return JournalError
	}
	for i := range c.lines {
		c.lines[i].dirty = false
	}
	c.stats.Dirty = 0
	c.active = false
	return OK
}
func (c *Cache) Abort() Error {
	if e := c.status(); e != OK {
		return e
	}
	if !c.active {
		return NoTransaction
	}
	if c.stats.Leases != 0 {
		return Busy
	}
	c.last = c.log.Abort()
	if c.last != journal.OK {
		c.poisoned = true
		return JournalError
	}
	for i := range c.lines {
		if c.lines[i].dirty {
			c.lines[i] = line{}
			c.stats.Valid--
		}
	}
	c.stats.Dirty = 0
	c.active = false
	c.normalize()
	return OK
}
